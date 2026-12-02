package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

func TestGenerationManagerImmediateAndPending(t *testing.T) {
	immediate := newGenerationManager(context.Background(), time.Second)
	defer immediate.Close()
	start, err := immediate.Start(context.Background(), "image", "/tmp", func(context.Context) (generationResult, error) {
		return generationResult{Text: "done", Files: []string{"/tmp/a.png"}}, nil
	})
	if err != nil || start.Pending || start.ID != "" || start.Result.Text != "done" {
		t.Fatalf("immediate start = %+v, %v", start, err)
	}

	m := newGenerationManager(context.Background(), 15*time.Millisecond)
	defer m.Close()
	release := make(chan struct{})
	start, err = m.Start(context.Background(), "image", "/tmp", func(ctx context.Context) (generationResult, error) {
		select {
		case <-release:
			return generationResult{Text: "finished"}, nil
		case <-ctx.Done():
			return generationResult{}, ctx.Err()
		}
	})
	if err != nil || !start.Pending || start.ID == "" {
		t.Fatalf("pending start = %+v, %v", start, err)
	}
	close(release)

	got, _, pending, err := m.Wait(context.Background(), start.ID)
	if err != nil || pending || got.Text != "finished" {
		t.Fatalf("Wait = %+v, %v, %v", got, pending, err)
	}
}

func TestGenerationManagerInitialCancellationCancelsJob(t *testing.T) {
	m := newGenerationManager(context.Background(), time.Second)
	defer m.Close()
	started := make(chan struct{})
	cancelled := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())

	go func() {
		<-started
		cancel()
	}()
	_, err := m.Start(ctx, "image", "/tmp", func(ctx context.Context) (generationResult, error) {
		close(started)
		<-ctx.Done()
		close(cancelled)
		return generationResult{}, ctx.Err()
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Start error = %v", err)
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("job was not cancelled")
	}
}

func TestGenerationManagerWaitCancellationKeepsJob(t *testing.T) {
	m := newGenerationManager(context.Background(), 20*time.Millisecond)
	defer m.Close()
	release := make(chan struct{})
	var cancelled atomic.Bool
	start, err := m.Start(context.Background(), "image", "/tmp", func(ctx context.Context) (generationResult, error) {
		select {
		case <-release:
			return generationResult{Text: "ok"}, nil
		case <-ctx.Done():
			cancelled.Store(true)
			return generationResult{}, ctx.Err()
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	// Start returned immediately, so use a fresh long-running job for the cancellation check.
	if !start.Pending {
		t.Fatal("expected a pending job")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _, _, err = m.Wait(ctx, start.ID)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Wait error = %v", err)
	}
	close(release)
	got, _, pending, err := m.Wait(context.Background(), start.ID)
	if err != nil || pending || got.Text != "ok" || cancelled.Load() {
		t.Fatalf("job after caller cancellation = %+v, %v, %v; cancelled=%v", got, pending, err, cancelled.Load())
	}
}

func TestGenerationManagerResumesResumableJob(t *testing.T) {
	m := newGenerationManager(context.Background(), 10*time.Millisecond)
	defer m.Close()
	release := make(chan struct{})
	var resumed atomic.Int32
	start, err := m.Start(context.Background(), "video", "/tmp", func(context.Context) (generationResult, error) {
		<-release
		return generationResult{}, &ResumableGenerationError{
			Err: errors.New("video is still being made"),
			Resume: func(context.Context) (generationResult, error) {
				resumed.Add(1)
				return generationResult{Text: "finished"}, nil
			},
		}
	})
	if err != nil || !start.Pending {
		t.Fatalf("Start = %+v, %v", start, err)
	}
	close(release)
	_, _, _, err = m.Wait(context.Background(), start.ID)
	var pending *ResumableGenerationError
	if !errors.As(err, &pending) || resumed.Load() != 0 {
		t.Fatalf("first Wait = %v, resumed=%d", err, resumed.Load())
	}
	got, _, pendingNow, err := m.Wait(context.Background(), start.ID)
	if err != nil || pendingNow || got.Text != "finished" || resumed.Load() != 1 {
		t.Fatalf("resumed Wait = %+v, %v, %v, resumed=%d", got, pendingNow, err, resumed.Load())
	}
}

func TestGenerationManagerResumableReleasesActiveSlot(t *testing.T) {
	m := newGenerationManager(context.Background(), 10*time.Millisecond)
	defer m.Close()
	release := make(chan struct{})
	start, err := m.Start(context.Background(), "video", "/tmp", func(context.Context) (generationResult, error) {
		<-release
		return generationResult{}, &ResumableGenerationError{
			Err:    errors.New("video is still being made"),
			Resume: func(context.Context) (generationResult, error) { return generationResult{Text: "done"}, nil },
		}
	})
	if err != nil || !start.Pending {
		t.Fatalf("Start = %+v, %v", start, err)
	}
	close(release)
	_, _, _, err = m.Wait(context.Background(), start.ID)
	var pending *ResumableGenerationError
	if !errors.As(err, &pending) {
		t.Fatalf("first Wait = %v", err)
	}
	m.mu.Lock()
	active := m.active
	m.mu.Unlock()
	if active != 0 {
		t.Fatalf("active slots after resumable wait = %d, want 0", active)
	}
	got, _, pendingNow, err := m.Wait(context.Background(), start.ID)
	if err != nil || pendingNow || got.Text != "done" {
		t.Fatalf("resumed Wait = %+v, %v, %v", got, pendingNow, err)
	}
}

func TestGenerationManagerResumeRespectsLimit(t *testing.T) {
	m := newGenerationManager(context.Background(), time.Second)
	defer m.Close()
	m.active = maxActiveGenerations
	job := &generationJob{
		id: "resume-limit", ctx: context.Background(), cancel: func() {},
		resumable: true, resume: func(context.Context) (generationResult, error) { return generationResult{}, nil },
	}
	m.jobs[job.id] = job
	_, _, _, err := m.Wait(context.Background(), job.id)
	if !errors.Is(err, errTooManyGenerations) {
		t.Fatalf("Wait error = %v, want %v", err, errTooManyGenerations)
	}
}

func TestGenerationManagerCancelAfterFinishDoesNotDoubleRelease(t *testing.T) {
	m := newGenerationManager(context.Background(), time.Second)
	defer m.Close()
	job := &generationJob{id: "finished", ctx: context.Background(), cancel: func() {}, counted: true}
	m.jobs[job.id] = job
	m.active = 1
	m.finish(job, make(chan struct{}), generationResult{Text: "done"}, nil)
	m.cancelAndRemove(job.id, job)
	m.mu.Lock()
	active := m.active
	_, kept := m.jobs[job.id]
	m.mu.Unlock()
	if active != 0 {
		t.Fatalf("active slots after finish and cancel = %d, want 0", active)
	}
	if !kept {
		t.Fatal("cancelAndRemove deleted a completed job")
	}
}

func TestGenerationManagerPrunesOldestResult(t *testing.T) {
	m := newGenerationManager(context.Background(), time.Second)
	defer m.Close()
	base := time.Now().Add(-time.Hour)
	for index := 0; index < maxGenerationResults+1; index++ {
		id := fmt.Sprintf("job-%04d", index)
		m.jobs[id] = &generationJob{id: id, finishedAt: base.Add(time.Duration(index) * time.Second)}
	}
	m.pruneLocked()
	if len(m.jobs) != maxGenerationResults {
		t.Fatalf("kept %d results", len(m.jobs))
	}
	if _, ok := m.jobs["job-0000"]; ok {
		t.Fatal("oldest result was kept")
	}
	if _, ok := m.jobs[fmt.Sprintf("job-%04d", maxGenerationResults)]; !ok {
		t.Fatal("newest result was pruned")
	}
}

func TestGenerationManagerPrunesResumableJobs(t *testing.T) {
	m := newGenerationManager(context.Background(), time.Second)
	defer m.Close()
	base := time.Now().Add(-time.Hour)
	for index := 0; index < maxGenerationResults; index++ {
		id := fmt.Sprintf("job-%04d", index)
		m.jobs[id] = &generationJob{id: id, finishedAt: base.Add(time.Duration(index) * time.Second)}
	}
	m.jobs["resumable"] = &generationJob{
		id: "resumable", resumable: true, finishedAt: base.Add(-time.Second),
		resume: func(context.Context) (generationResult, error) { return generationResult{}, nil },
	}
	m.pruneLocked()
	if _, ok := m.jobs["resumable"]; ok {
		t.Fatal("abandoned resumable job was kept after the result budget was exceeded")
	}
	if len(m.jobs) != maxGenerationResults {
		t.Fatalf("kept %d jobs, want %d", len(m.jobs), maxGenerationResults)
	}
}

func TestGenerationManagerCloseCancelsJobs(t *testing.T) {
	m := newGenerationManager(context.Background(), time.Millisecond)
	cancelled := make(chan struct{})
	start, err := m.Start(context.Background(), "image", "/tmp", func(ctx context.Context) (generationResult, error) {
		<-ctx.Done()
		close(cancelled)
		return generationResult{}, ctx.Err()
	})
	if err != nil || !start.Pending {
		t.Fatalf("Start = %+v, %v", start, err)
	}
	m.Close()
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("Close did not cancel the job")
	}
}
