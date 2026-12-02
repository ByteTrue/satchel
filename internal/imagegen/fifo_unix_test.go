//go:build unix

package imagegen

import (
	"context"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestLoadReferencesRejectsFIFOWithoutBlocking(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "image.pipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := loadReferences(context.Background(), nil, []string{fifo})
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("loadReferences(FIFO) error = %v, want not a regular file", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("loadReferences blocked opening a FIFO")
	}
}
