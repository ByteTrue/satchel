package video

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type sleepLog struct {
	mu    sync.Mutex
	waits []time.Duration
}

func (s *sleepLog) sleep(ctx context.Context, duration time.Duration) error {
	s.mu.Lock()
	s.waits = append(s.waits, duration)
	s.mu.Unlock()
	return ctx.Err()
}

func (s *sleepLog) recorded() []time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]time.Duration(nil), s.waits...)
}

func TestVideoTaskBusyBackoff(t *testing.T) {
	var polls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/videos":
			_, _ = w.Write([]byte("{\"id\":\"busy-video\"}"))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/videos/busy-video":
			switch polls.Add(1) {
			case 1:
				w.Header().Set("Retry-After", "2")
				w.WriteHeader(http.StatusTooManyRequests)
			case 2:
				w.WriteHeader(http.StatusServiceUnavailable)
			default:
				_, _ = w.Write([]byte("{\"status\":\"completed\"}"))
			}
		case r.Method == http.MethodGet && r.URL.Path == "/v1/videos/busy-video/content":
			_, _ = w.Write(testMP4)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	sleeper := &sleepLog{}
	task, err := startTask(context.Background(), Provider{
		API: "openai-videos", BaseURL: server.URL + "/v1", Model: "video-test", HTTPClient: server.Client(),
	}, Request{Prompt: "busy"}, taskOptions{
		pollInterval: time.Millisecond,
		busyBase:     10 * time.Millisecond,
		busyMost:     40 * time.Millisecond,
		sleep:        sleeper.sleep,
	})
	if err != nil {
		t.Fatal(err)
	}
	output := videoOutputPath(t)
	result, err := task.Wait(context.Background(), output)
	if err != nil {
		t.Fatal(err)
	}
	if result.Path != output || polls.Load() != 3 {
		t.Fatalf("result=%+v polls=%d", result, polls.Load())
	}
	waits := sleeper.recorded()
	if len(waits) != 2 || waits[0] != 2*time.Second || waits[1] != 20*time.Millisecond {
		t.Fatalf("busy waits = %v, want [2s 20ms]", waits)
	}
}

func TestVideoTaskWaitTimeoutCanResume(t *testing.T) {
	var complete atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/videos":
			_, _ = w.Write([]byte("{\"id\":\"slow-video\"}"))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/videos/slow-video":
			if complete.Load() {
				_, _ = w.Write([]byte("{\"status\":\"completed\"}"))
				return
			}
			_, _ = w.Write([]byte("{\"status\":\"running\"}"))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/videos/slow-video/content":
			_, _ = w.Write(testMP4)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	task, err := startTask(context.Background(), Provider{
		API: "openai-videos", BaseURL: server.URL + "/v1", Model: "video-test", HTTPClient: server.Client(),
	}, Request{Prompt: "slow"}, taskOptions{
		pollInterval: time.Millisecond,
		sleep:        sleepContext,
	})
	if err != nil {
		t.Fatal(err)
	}
	output := videoOutputPath(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err = task.Wait(ctx, output)
	var pending *PendingError
	if !errors.As(err, &pending) {
		t.Fatalf("Wait error = %v, want PendingError", err)
	}
	if pending.ID != "slow-video" || !strings.Contains(err.Error(), "\"slow-video\"") || !strings.Contains(err.Error(), "wasn't ready after") {
		t.Fatalf("pending error = %v", err)
	}
	if entries, err := os.ReadDir(filepath.Dir(output)); err != nil || len(entries) != 0 {
		t.Fatalf("output directory during generation = %v, %v", entries, err)
	}

	complete.Store(true)
	result, err := task.Wait(context.Background(), output)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(result.Path)
	if err != nil || string(data) != string(testMP4) {
		t.Fatalf("resumed output = %d bytes, %v", len(data), err)
	}
}

func TestVideoTaskDownloadFailureLeavesNoFile(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/videos":
			_, _ = w.Write([]byte("{\"id\":\"bad-content\"}"))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/videos/bad-content":
			_, _ = w.Write([]byte("{\"status\":\"completed\"}"))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/videos/bad-content/content":
			http.Error(w, "no video", http.StatusBadGateway)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	task, err := startTask(context.Background(), Provider{
		API: "openai-videos", BaseURL: server.URL + "/v1", Model: "video-test", HTTPClient: server.Client(),
	}, Request{Prompt: "bad"}, taskOptions{pollInterval: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	output := videoOutputPath(t)
	if _, err := task.Wait(context.Background(), output); err == nil {
		t.Fatal("failed download succeeded")
	}
	if entries, err := os.ReadDir(filepath.Dir(output)); err != nil || len(entries) != 0 {
		t.Fatalf("download failure left files: %v, %v", entries, err)
	}
}

func TestVideoTaskDownloadTimeoutCanResume(t *testing.T) {
	var contentRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/videos":
			_, _ = w.Write([]byte("{\"id\":\"slow-content\"}"))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/videos/slow-content":
			_, _ = w.Write([]byte("{\"status\":\"completed\"}"))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/videos/slow-content/content":
			if contentRequests.Add(1) == 1 {
				<-r.Context().Done()
				return
			}
			_, _ = w.Write(testMP4)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	task, err := startTask(context.Background(), Provider{
		API: "openai-videos", BaseURL: server.URL + "/v1", Model: "video-test", HTTPClient: server.Client(),
	}, Request{Prompt: "slow content"}, taskOptions{pollInterval: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	output := videoOutputPath(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err = task.Wait(ctx, output)
	var pending *PendingError
	if !errors.As(err, &pending) {
		t.Fatalf("Wait error = %v, want PendingError", err)
	}
	if entries, err := os.ReadDir(filepath.Dir(output)); err != nil || len(entries) != 0 {
		t.Fatalf("output directory after download timeout = %v, %v", entries, err)
	}
	result, err := task.Wait(context.Background(), output)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(result.Path)
	if err != nil || string(data) != string(testMP4) {
		t.Fatalf("resumed output = %d bytes, %v", len(data), err)
	}
}

func TestVideoTaskNeverOverwrites(t *testing.T) {
	var polls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_, _ = w.Write([]byte(fmt.Sprintf("{\"id\":\"existing-%d\"}", polls.Load())))
			return
		}
		polls.Add(1)
		_, _ = w.Write([]byte("{\"status\":\"running\"}"))
	}))
	defer server.Close()
	task, err := startTask(context.Background(), Provider{
		API: "openai-videos", BaseURL: server.URL + "/v1", Model: "video-test", HTTPClient: server.Client(),
	}, Request{Prompt: "keep"}, taskOptions{pollInterval: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	output := videoOutputPath(t)
	if err := os.WriteFile(output, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := task.Wait(context.Background(), output); !errors.Is(err, os.ErrExist) {
		t.Fatalf("existing output error = %v", err)
	}
	data, err := os.ReadFile(output)
	if err != nil || string(data) != "keep" {
		t.Fatalf("existing output = %q, %v", data, err)
	}
	if polls.Load() != 0 {
		t.Fatal("existing output reached the provider")
	}
}
