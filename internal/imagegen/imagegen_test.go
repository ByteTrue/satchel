package imagegen

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var testPNG = mustBase64("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==")

func mustBase64(value string) []byte {
	data, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		panic(err)
	}
	return data
}

func writeImage(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestGenerateValidatesBeforeNetwork(t *testing.T) {
	provider := Provider{API: "openai", BaseURL: "http://127.0.0.1:1", Model: "gpt-image-1"}
	text := writeImage(t, "not-image.txt", []byte("not an image"))
	big := writeImage(t, "big.png", testPNG)
	if err := os.Truncate(big, maxReferenceBytes+1); err != nil {
		t.Fatal(err)
	}
	tooMany := make([]string, maxReferenceImages+1)
	for i := range tooMany {
		tooMany[i] = filepath.Join(string(filepath.Separator), fmt.Sprintf("%d.png", i))
	}

	tests := []struct {
		name     string
		provider Provider
		request  Request
		want     string
	}{
		{name: "provider API", provider: Provider{API: "other", Model: "m"}, request: Request{Prompt: "x"}, want: "unsupported"},
		{name: "model", provider: Provider{API: "openai"}, request: Request{Prompt: "x"}, want: "model"},
		{name: "prompt", provider: provider, request: Request{Prompt: "  "}, want: "prompt"},
		{name: "n", provider: provider, request: Request{Prompt: "x", N: maxImages + 1}, want: "at most 8"},
		{name: "reference count", provider: provider, request: Request{Prompt: "x", Images: tooMany}, want: "reference images"},
		{name: "missing relative reference", provider: provider, request: Request{Prompt: "x", Images: []string{"relative.png"}}, want: "stat reference image"},
		{name: "reference MIME", provider: provider, request: Request{Prompt: "x", Images: []string{text}}, want: "PNG, JPEG, GIF, or WebP"},
		{name: "reference size", provider: provider, request: Request{Prompt: "x", Images: []string{big}}, want: "exceeds"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := Generate(context.Background(), test.provider, test.request)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Generate() error = %v, want substring %q", err, test.want)
			}
		})
	}
}

func TestLoadReferencesAcceptsLocalForms(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("HOME", filepath.Join(root, "home"))
	if err := os.MkdirAll(filepath.Join(root, "home"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("relative.png", testPNG, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "home", "home.png"), testPNG, 0o600); err != nil {
		t.Fatal(err)
	}
	data := "data:image/png;base64," + base64.StdEncoding.EncodeToString(testPNG)
	values := []string{
		"relative.png",
		"file://" + filepath.Join(root, "relative.png"),
		"~/home.png",
		data,
	}
	refs, err := loadReferences(context.Background(), nil, values)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) != len(values) {
		t.Fatalf("loaded %d references, want %d", len(refs), len(values))
	}
	for i, ref := range refs {
		if ref.mimeType != "image/png" || len(ref.data) != len(testPNG) {
			t.Errorf("reference %d = %d bytes, %s", i, len(ref.data), ref.mimeType)
		}
	}
}

func TestLoadReferencesRejectsMalformedDataURL(t *testing.T) {
	for _, value := range []string{
		"data:image/png,not-base64",
		"data:text/plain;base64," + base64.StdEncoding.EncodeToString(testPNG),
		"data:image/png;base64,bm90LWEtcG5n",
	} {
		if _, err := loadReferences(context.Background(), nil, []string{value}); err == nil {
			t.Errorf("data URL %q was accepted", value)
		}
	}
}

func TestGeneratePassesOrIgnoresQualityAndBackground(t *testing.T) {
	for _, api := range []string{"gemini", "dashscope", "ark", "openrouter"} {
		t.Run(api, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var payload map[string]json.RawMessage
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Errorf("decode request: %v", err)
				}
				_, hasQuality := payload["quality"]
				_, hasBackground := payload["background"]
				// OpenRouter's images API takes both; the others take neither,
				// so they leave them out instead of refusing the request.
				if want := api == "openrouter"; hasQuality != want || hasBackground != want {
					t.Errorf("%s payload quality/background = %t/%t, want %t", api, hasQuality, hasBackground, want)
				}
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"error":{"message":"stop"}}`)
			}))
			defer server.Close()
			_, err := Generate(context.Background(), Provider{
				API: api, BaseURL: server.URL, Model: "image-model", HTTPClient: server.Client(),
			}, Request{Prompt: "draw", Quality: "high", Background: "transparent"})
			if err == nil || strings.Contains(err.Error(), "unsupported") {
				t.Fatalf("Generate() error = %v, want the upstream error", err)
			}
		})
	}
}

func TestGenerateExplainsDrawingTimeout(t *testing.T) {
	old := requestTimeout
	requestTimeout = 30 * time.Millisecond
	defer func() { requestTimeout = old }()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		fmt.Fprintf(w, `{"data":[{"b64_json":%q}]}`, base64.StdEncoding.EncodeToString(testPNG))
	}))
	defer server.Close()
	_, err := Generate(context.Background(), Provider{
		API: "openai", BaseURL: server.URL, Model: "gpt-image-2", HTTPClient: server.Client(),
	}, Request{Prompt: "draw"})
	if err == nil || !strings.Contains(err.Error(), "longer than 15 minutes") {
		t.Fatalf("Generate() error = %v, want the drawing limit", err)
	}
}

func TestGenerateRedactsUpstreamErrors(t *testing.T) {
	const apiKey = "sk-live-test-secret"
	const headerSecret = "custom-header-secret"
	for _, api := range []string{"openai", "gemini", "dashscope", "ark", "openrouter"} {
		for _, status := range []int{http.StatusTooManyRequests, http.StatusOK} {
			t.Run(fmt.Sprintf("%s/status_%d", api, status), func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(status)
					fmt.Fprintf(w, `{"error":{"message":%q}}`, "rejected "+apiKey+" and "+headerSecret)
				}))
				defer server.Close()
				_, err := Generate(context.Background(), Provider{
					API: api, BaseURL: server.URL, APIKey: apiKey, Model: "image-model",
					Headers: map[string]string{"X-Custom": headerSecret}, HTTPClient: server.Client(),
				}, Request{Prompt: "draw"})
				if err == nil {
					t.Fatal("Generate() succeeded, want an upstream error")
				}
				message := err.Error()
				if strings.Contains(message, apiKey) || strings.Contains(message, headerSecret) {
					t.Fatalf("error leaked a secret: %s", message)
				}
				if !strings.Contains(message, "[REDACTED]") {
					t.Fatalf("error did not show redaction: %s", message)
				}
			})
		}
	}
}
