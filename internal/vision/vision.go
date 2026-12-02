// Package vision asks one configured vision model about local images.
//
// Protocol shapes are selectively adapted from Magpie internal/gateway/chat.go,
// internal/gateway/responses.go, internal/gateway/anthropic.go,
// internal/gateway/gemini.go, internal/gateway/vision_mcp.go, and
// internal/provider/gemini_api.go at commit
// 4534561f6bb8f8353a67801fbe864a6502517022; the vision system prompts and
// data-URL handling follow vision_mcp.go at commit
// 74563e10410e4e3fe3a90cad4f06fc2f5ea38707. HTTP safety helpers are adapted
// from Satchel internal/imagegen/imagegen.go, itself adapted from Magpie
// internal/gateway/draw.go at that baseline. Magpie is Copyright (c) 2026
// yetone, MIT licensed; see THIRD_PARTY_NOTICES.md.
package vision

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	maxImageCount = 4
	maxImageBytes = 20 << 20
)

// Durations are variables so tests can exercise the timeout paths without
// waiting minutes; production never changes them.
var (
	requestTimeout = 3 * time.Minute
	visionWaitMost = 10 * time.Minute
)

// visionSystem and visionAskSystem are copied from Magpie internal/gateway/
// vision.go (visionSystem) and internal/gateway/vision_mcp.go (visionAskSystem)
// at commit 74563e10410e4e3fe3a90cad4f06fc2f5ea38707.
const visionSystem = `You describe images for an AI model that cannot see them. It will answer the user from your description alone, so leave nothing out that it may need.
- Transcribe all text exactly as written, keeping its layout: code, terminal output, error messages, logs, UI labels, menus, file names, numbers.
- For a screenshot of an app or page: which app or page it is, its layout, and the state of what is on it (selected, disabled, checked, highlighted, error states).
- For a chart or table: its kind, axes and labels, and every value you can read.
- For a diagram: its elements and how they are connected.
- For a photo or drawing: what it shows, with the details that matter.
Describe only what is there. Don't guess at what can't be read, say it can't be read. Don't answer questions or give advice. No preamble.`

const visionAskSystem = `You look at an image for an AI agent that cannot see it, and answer what it asks about the image from what the image shows.
- Transcribe text exactly as written wherever the answer needs it: code, terminal output, error messages, UI labels, numbers.
- Say so when what is asked can't be read or isn't in the image; don't guess.
No preamble.`

const defaultQuestion = `Describe this image.`

// Provider is one configured vision route. BaseURL may include a gateway path;
// the protocol's version path is added only when its path is empty.
type Provider struct {
	API        string
	BaseURL    string
	APIKey     string
	Model      string
	Headers    map[string]string
	HTTPClient *http.Client
}

// Answer is the model's visible text response.
type Answer struct {
	Text string
}

type redactedError struct {
	message string
	cause   error
}

func (err *redactedError) Error() string { return err.message }
func (err *redactedError) Unwrap() error { return err.cause }

type image struct {
	data     string
	mimeType string
	rawURL   string
}

// source returns the exact data URL the agent supplied, or a rebuilt one for
// local and downloaded images.
func (image image) source() string {
	if image.rawURL != "" {
		return image.rawURL
	}
	return dataURL(image)
}

// Ask sends 1–4 local images and one question using a non-streaming protocol.
// An empty or whitespace-only question requests a complete description and OCR.
func Ask(ctx context.Context, provider Provider, paths []string, question string) (Answer, error) {
	return ask(ctx, provider, question, func(ctx context.Context) ([]image, error) {
		return loadImages(ctx, paths)
	})
}

// Analyze sends one local path, HTTP(S) URL, or data URL. Local paths may be
// absolute, relative to the process working directory, prefixed with file://,
// or start with ~/. Remote images are downloaded through the public-address
// guard, never by the provider. Data URLs pass through unchanged.
func Analyze(ctx context.Context, provider Provider, imageRef, prompt string) (Answer, error) {
	return analyzeWithDownloader(ctx, provider, imageRef, prompt, nil)
}

func analyzeWithDownloader(ctx context.Context, provider Provider, imageRef, prompt string, downloader *imageDownloader) (Answer, error) {
	return ask(ctx, provider, prompt, func(ctx context.Context) ([]image, error) {
		return loadImage(ctx, downloader, imageRef)
	})
}

func ask(ctx context.Context, provider Provider, question string, load func(context.Context) ([]image, error)) (answer Answer, err error) {
	defer func() {
		if err != nil {
			message := redactText(err.Error(), provider)
			if message != err.Error() {
				err = &redactedError{message: message, cause: err}
			}
		}
	}()

	provider.API = strings.ToLower(strings.TrimSpace(provider.API))
	provider.Model = strings.TrimSpace(provider.Model)
	switch provider.API {
	case "openai-completions", "openai-responses", "anthropic-messages", "google-generative-ai":
	default:
		return Answer{}, fmt.Errorf("unsupported vision API %q", provider.API)
	}
	if provider.Model == "" {
		return Answer{}, errors.New("vision model is required")
	}

	ctx, cancel := context.WithTimeout(ctx, visionWaitMost)
	defer cancel()
	images, err := load(ctx)
	if err != nil {
		return Answer{}, err
	}
	system := visionAskSystem
	question = strings.TrimSpace(question)
	if question == "" {
		system, question = visionSystem, defaultQuestion
	}
	request, err := buildRequest(provider, images, system, question)
	if err != nil {
		return Answer{}, err
	}
	attemptCtx, cancelAttempt := context.WithTimeout(ctx, requestTimeout)
	defer cancelAttempt()
	body, err := post(attemptCtx, provider, request)
	if err != nil {
		return Answer{}, err
	}
	text, err := request.parse(body)
	if err != nil {
		return Answer{}, fmt.Errorf("%s response: %w", provider.API, err)
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return Answer{}, fmt.Errorf("%s returned no text%s", provider.API, upstreamDetails(provider, body))
	}
	return Answer{Text: text}, nil
}

func loadImages(ctx context.Context, paths []string) ([]image, error) {
	if len(paths) == 0 {
		return nil, errors.New("at least one image path is required")
	}
	if len(paths) > maxImageCount {
		return nil, fmt.Errorf("at most %d images are allowed (got %d)", maxImageCount, len(paths))
	}
	images := make([]image, 0, len(paths))
	var total int64
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !filepath.IsAbs(path) {
			return nil, fmt.Errorf("image path %q must be absolute", path)
		}
		data, err := readImage(path, maxImageBytes-total)
		if err != nil {
			return nil, err
		}
		total += int64(len(data))
		mimeType := sniffImage(data)
		if mimeType == "" {
			return nil, fmt.Errorf("image %q must be PNG, JPEG, GIF, or WebP (checked by magic bytes)", path)
		}
		images = append(images, image{data: base64.StdEncoding.EncodeToString(data), mimeType: mimeType})
	}
	return images, nil
}

func readImage(path string, remaining int64) ([]byte, error) {
	// Stat before Open as well as after: opening a FIFO can block before its
	// non-regular type would otherwise be rejected.
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("stat image %q: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("image %q is not a regular file", path)
	}
	if info.Size() > remaining {
		return nil, fmt.Errorf("images exceed the %d MiB total budget", maxImageBytes>>20)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open image %q: %w", path, err)
	}
	info, err = file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("not a regular file")
	}
	if err == nil && info.Size() > remaining {
		err = fmt.Errorf("images exceed the %d MiB total budget", maxImageBytes>>20)
	}
	var data []byte
	if err == nil {
		data, err = io.ReadAll(io.LimitReader(file, remaining+1))
	}
	closeErr := file.Close()
	if err != nil {
		return nil, fmt.Errorf("read image %q: %w", path, err)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close image %q: %w", path, closeErr)
	}
	if int64(len(data)) > remaining {
		return nil, fmt.Errorf("images exceed the %d MiB total budget", maxImageBytes>>20)
	}
	return data, nil
}

func sniffImage(data []byte) string {
	switch {
	case len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		return "image/png"
	case len(data) >= 3 && bytes.Equal(data[:3], []byte{0xff, 0xd8, 0xff}):
		return "image/jpeg"
	case len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a"):
		return "image/gif"
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp"
	default:
		return ""
	}
}
