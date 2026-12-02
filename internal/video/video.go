// Package video implements Satchel's narrow video-generation protocols.
//
// Protocol mapping is selectively adapted from Magpie internal/gateway/video.go
// at commit 4534561f6bb8f8353a67801fbe864a6502517022 and the task lifecycle
// from Magpie internal/imagemcp/imagemcp.go at commit
// 74563e10410e4e3fe3a90cad4f06fc2f5ea38707. Magpie is Copyright (c) 2026
// yetone, MIT licensed; see THIRD_PARTY_NOTICES.md.
package video

import (
	"context"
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
	maxVideoBytes        = int64(512 << 20)
	maxReferenceImages   = 8
	maxReferenceBytes    = int64(20 << 20)
	requestTimeout       = 5 * time.Minute
	videoDownloadTimeout = 5 * time.Minute
	referenceTimeout     = 2 * time.Minute
	defaultPollInterval  = 5 * time.Second
	defaultBusyBase      = 5 * time.Second
	defaultBusyMost      = time.Minute
	maxBusyWait          = 10 * time.Minute
)

// Provider is one configured video-generation route. BaseURL includes any
// gateway path; the selected API's default path is added when its path is empty.
type Provider struct {
	API        string
	BaseURL    string
	APIKey     string
	Model      string
	Headers    map[string]string
	HTTPClient *http.Client
}

// Request is one video generation. Seconds is zero for the model default, or
// 1–15. Image is the first frame; ReferenceImages supply subject references.
// Every image is an absolute local path, an HTTP(S) URL, or a base64 data URL.
type Request struct {
	Prompt          string
	Seconds         int
	Size            string
	Image           string
	ReferenceImages []string
}

// Result identifies the exclusively created MP4.
type Result struct {
	Path string
}

// PendingError says a video was not ready within one wait budget. The remote
// task keeps running; Wait can be called again to continue waiting for it.
type PendingError struct {
	ID     string
	Waited time.Duration
}

func (e *PendingError) Error() string {
	return fmt.Sprintf("the video (%s) wasn't ready after %s; call generation_result with id %q later to wait for it again", e.ID, e.Waited, e.ID)
}

// Unwrap keeps the deadline visible to callers that use errors.Is.
func (e *PendingError) Unwrap() error { return context.DeadlineExceeded }

// Task is a created remote video. It deliberately outlives one Wait call:
// Wait returning PendingError does not cancel the vendor task.
type Task struct {
	api     videoAPI
	id      string
	options taskOptions
}

type taskOptions struct {
	downloader   *videoDownloader
	pollInterval time.Duration
	busyBase     time.Duration
	busyMost     time.Duration
	sleep        func(context.Context, time.Duration) error
}

func defaultTaskOptions() taskOptions {
	return taskOptions{
		pollInterval: defaultPollInterval,
		busyBase:     defaultBusyBase,
		busyMost:     defaultBusyMost,
		sleep:        sleepContext,
	}
}

// Start creates a video and returns a task that can be waited on repeatedly.
func Start(ctx context.Context, provider Provider, request Request) (*Task, error) {
	return startTask(ctx, provider, request, defaultTaskOptions())
}

// Generate creates a video, waits for it, and downloads its MP4. It is the
// synchronous convenience wrapper; callers that need to survive a wait
// timeout use Start and Task.Wait directly.
func Generate(ctx context.Context, provider Provider, request Request, outputPath string) (Result, error) {
	return generate(ctx, provider, request, outputPath, nil, defaultPollInterval)
}

func generate(ctx context.Context, provider Provider, request Request, outputPath string, downloader *videoDownloader, pollInterval time.Duration) (Result, error) {
	outputPath = filepath.Clean(strings.TrimSpace(outputPath))
	if !filepath.IsAbs(outputPath) {
		return Result{}, errors.New("video outputPath must be an absolute path")
	}
	if err := absentOutput(outputPath); err != nil {
		return Result{}, err
	}
	options := defaultTaskOptions()
	options.downloader = downloader
	options.pollInterval = pollInterval
	task, err := startTask(ctx, provider, request, options)
	if err != nil {
		return Result{}, err
	}
	result, err := task.Wait(ctx, outputPath)
	if err != nil {
		if ctx.Err() != nil {
			_ = task.Cancel(ctx)
			return Result{}, ctx.Err()
		}
		return Result{}, err
	}
	return result, nil
}

func startTask(ctx context.Context, provider Provider, request Request, options taskOptions) (*Task, error) {
	provider.API = strings.ToLower(strings.TrimSpace(provider.API))
	provider.Model = strings.TrimSpace(provider.Model)
	if provider.API != "openai-videos" && provider.API != "ark" {
		return nil, fmt.Errorf("unsupported video API %q", provider.API)
	}
	if provider.Model == "" {
		return nil, errors.New("video model is required")
	}
	if strings.TrimSpace(request.Prompt) == "" {
		return nil, errors.New("video prompt is required")
	}
	if request.Seconds < 0 || request.Seconds > 15 {
		return nil, errors.New("video seconds must be from 1 to 15, or zero for the model default")
	}
	if len(request.ReferenceImages) > maxReferenceImages {
		return nil, fmt.Errorf("at most %d reference images are allowed", maxReferenceImages)
	}
	request.Size = strings.TrimSpace(request.Size)
	if provider.API == "ark" {
		if _, _, err := arkSize(request.Size); err != nil {
			return nil, err
		}
	}
	base, err := normalizeBase(provider)
	if err != nil {
		return nil, err
	}

	var first *referenceImage
	if strings.TrimSpace(request.Image) != "" {
		ref, err := loadReference(ctx, options.downloader, request.Image)
		if err != nil {
			return nil, fmt.Errorf("load first-frame image: %w", err)
		}
		first = &ref
	}
	refs := make([]referenceImage, 0, len(request.ReferenceImages))
	for _, value := range request.ReferenceImages {
		ref, err := loadReference(ctx, options.downloader, value)
		if err != nil {
			return nil, fmt.Errorf("load reference image: %w", err)
		}
		refs = append(refs, ref)
	}

	api := videoAPI{provider: provider, base: base}
	id, err := api.create(ctx, request, first, refs)
	if err != nil {
		return nil, err
	}
	return &Task{api: api, id: id, options: options}, nil
}

// ID returns the vendor's task id.
func (t *Task) ID() string { return t.id }

// Wait polls until the video finishes or ctx ends. A deadline returns a
// PendingError and leaves the remote task running; a cancellation just stops
// this wait. Only a completed video creates outputPath, exclusively.
func (t *Task) Wait(ctx context.Context, outputPath string) (Result, error) {
	outputPath = filepath.Clean(strings.TrimSpace(outputPath))
	if !filepath.IsAbs(outputPath) {
		return Result{}, errors.New("video outputPath must be an absolute path")
	}
	if err := absentOutput(outputPath); err != nil {
		return Result{}, err
	}
	started := time.Now()
	busy := 0
	for {
		state, err := t.api.status(ctx, t.id)
		if err != nil {
			if status, ok := err.(*upstreamStatusError); ok && (status.code == http.StatusTooManyRequests || status.code == http.StatusServiceUnavailable) {
				busy++
				wait := busyAfter(status.retryAfter, busy, t.options.busyBase, t.options.busyMost)
				if err := t.options.sleep(ctx, wait); err != nil {
					return Result{}, t.waitError(started, ctx, err)
				}
				continue
			}
			return Result{}, t.waitError(started, ctx, err)
		}
		busy = 0
		switch strings.ToLower(strings.TrimSpace(state.Status)) {
		case "completed", "succeeded", "done":
			if err := t.save(ctx, outputPath, state); err != nil {
				return Result{}, t.waitError(started, ctx, err)
			}
			return Result{Path: outputPath}, nil
		case "failed", "expired", "cancelled", "canceled":
			return Result{}, state.failure(t.api.provider)
		case "", "queued", "pending", "in_progress", "running", "processing":
			// Poll again below. An omitted status is Magpie's queued default.
		default:
			return Result{}, fmt.Errorf("%s returned unknown video status %q", t.api.provider.API, cleanUpstreamText(t.api.provider, state.Status))
		}

		if err := t.options.sleep(ctx, t.options.pollInterval); err != nil {
			return Result{}, t.waitError(started, ctx, err)
		}
	}
}

func (t *Task) waitError(started time.Time, ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) && ctx.Err() != nil {
		return &PendingError{ID: t.id, Waited: time.Since(started)}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// Cancel asks the vendor to stop a task. It is best effort and bounded.
func (t *Task) Cancel(ctx context.Context) error {
	cancelCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return t.api.cancel(cancelCtx, t.id)
}

func (t *Task) save(ctx context.Context, outputPath string, state videoState) error {
	if err := absentOutput(outputPath); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(outputPath), ".satchel-video-*.mp4")
	if err != nil {
		return fmt.Errorf("create video output: %w", err)
	}
	tempName := temp.Name()
	closed := false
	defer func() {
		if !closed {
			_ = temp.Close()
		}
		_ = os.Remove(tempName)
	}()

	rawURL := state.videoURL()
	switch {
	case rawURL != "":
		err = downloadVideo(ctx, t.options.downloader, rawURL, temp)
	case t.api.provider.API == "openai-videos":
		err = t.api.content(ctx, t.id, temp, t.options.downloader)
	default:
		err = errors.New("Ark completed the video but returned no video URL")
	}
	if err != nil {
		return err
	}
	if err := temp.Sync(); err != nil {
		return fmt.Errorf("sync video output: %w", err)
	}
	if err := temp.Chmod(0o644); err != nil {
		return fmt.Errorf("set video output permissions: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close video output: %w", err)
	}
	closed = true
	// A hard link is atomic and exclusive: an existing destination is never
	// replaced, and a failed download never leaves a partial MP4 behind.
	// Some filesystems (FAT/exFAT/SMB) do not support hard links; fall back to
	// an exclusive create-and-copy after the download has completed.
	if err := os.Link(tempName, outputPath); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("create video output: %w", err)
		}
		if copyErr := copyExclusive(tempName, outputPath); copyErr != nil {
			return fmt.Errorf("create video output: %w", copyErr)
		}
	}
	_ = os.Remove(tempName)
	return nil
}

// copyExclusive copies src to a new dst without replacing an existing file.
// The partial destination is removed if the copy fails.
func copyExclusive(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	done := false
	defer func() {
		if !done {
			_ = out.Close()
			_ = os.Remove(dst)
		}
	}()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	if err := out.Sync(); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	done = true
	return nil
}

func absentOutput(path string) error {
	_, err := os.Lstat(path)
	switch {
	case err == nil:
		return os.ErrExist
	case errors.Is(err, os.ErrNotExist):
		return nil
	default:
		return err
	}
}

func busyAfter(retryAfter string, times int, base, most time.Duration) time.Duration {
	if times < 1 {
		times = 1
	}
	grown := base << min(times-1, 5)
	wait := min(grown, max(most, base))
	if seconds, err := parseRetryAfter(retryAfter); err == nil && seconds > 0 {
		wait = max(wait, min(seconds, maxBusyWait))
	}
	return wait
}

func sleepContext(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
