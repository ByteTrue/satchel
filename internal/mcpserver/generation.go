package mcpserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sort"
	"sync"
	"time"
)

const (
	maxActiveGenerations = 8
	maxGenerationResults = 1024
)

var errTooManyGenerations = errors.New("too many generation tasks are already running; collect a pending result or try again later")

type generationResult = GenerationResult

type generationMeta struct {
	Kind      string
	OutputDir string
	Started   time.Time
}

type generationStart struct {
	ID      string
	Pending bool
	Result  generationResult
	Meta    generationMeta
}

type generationRun func(context.Context) (generationResult, error)

// generationProgress is called while a tool call is waiting for a generation.
// It gets the request context, the task id, and the time since the task began.
type generationProgress func(context.Context, string, time.Duration)

// ResumableGenerationError is returned by a generation run that stopped
// waiting for a remote task without cancelling it. Resume starts the next
// bounded wait for that same task.
type ResumableGenerationError struct {
	Err    error
	Resume func(context.Context) (generationResult, error)
}

func (e *ResumableGenerationError) Error() string {
	if e == nil || e.Err == nil {
		return "generation is still running"
	}
	return e.Err.Error()
}

func (e *ResumableGenerationError) Unwrap() error { return e.Err }

type generationJob struct {
	id     string
	ctx    context.Context
	done   chan struct{}
	cancel context.CancelFunc
	meta   generationMeta

	result        generationResult
	err           error
	resume        generationRun
	resumable     bool
	pendingNotice bool
	running       bool
	removed       bool
	counted       bool
	finishedAt    time.Time
}

type generationManager struct {
	ctx    context.Context
	cancel context.CancelFunc
	wait   time.Duration

	progressEvery time.Duration

	mu     sync.Mutex
	jobs   map[string]*generationJob
	active int
	now    func() time.Time
}

func newGenerationManager(parent context.Context, wait time.Duration) *generationManager {
	ctx, cancel := context.WithCancel(parent)
	return &generationManager{
		ctx: ctx, cancel: cancel, wait: wait,
		progressEvery: 5 * time.Second,
		jobs:          make(map[string]*generationJob), now: time.Now,
	}
}

func (m *generationManager) Start(ctx context.Context, kind, outputDir string, run generationRun, progress ...generationProgress) (generationStart, error) {
	m.mu.Lock()
	m.pruneLocked()
	if m.active >= maxActiveGenerations {
		m.mu.Unlock()
		return generationStart{}, errTooManyGenerations
	}
	id, err := generationID()
	if err != nil {
		m.mu.Unlock()
		return generationStart{}, err
	}
	jobCtx, cancel := context.WithCancel(m.ctx)
	job := &generationJob{
		id: id, ctx: jobCtx, cancel: cancel,
		meta: generationMeta{Kind: kind, OutputDir: outputDir, Started: m.now()},
	}
	m.jobs[id] = job
	m.active++
	job.counted = true
	m.launchLocked(job, run)
	notify := firstProgress(progress)
	stop := m.watch(ctx, id, job.meta.Started, notify)
	m.mu.Unlock()
	defer stop()

	timer := time.NewTimer(m.wait)
	defer timer.Stop()
	select {
	case <-job.done:
		return m.startResult(id, job)
	case <-timer.C:
		return generationStart{ID: id, Pending: true, Meta: job.meta}, nil
	case <-ctx.Done():
		m.mu.Lock()
		finished := !job.finishedAt.IsZero() || job.resumable
		select {
		case <-job.done:
			finished = true
		default:
		}
		m.mu.Unlock()
		if finished {
			// The job completed concurrently with the caller's cancellation.
			// Keep its result instead of deleting it as a cancelled job.
			return m.startResult(id, job)
		}
		m.cancelAndRemove(id, job)
		return generationStart{}, ctx.Err()
	}
}

// startResult reports a job that finished during Start's initial wait.
func (m *generationManager) startResult(id string, job *generationJob) (generationStart, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	start := generationStart{ID: id, Meta: job.meta, Result: job.result}
	if job.resumable {
		// The initial wait hit its budget but the remote task is alive. The
		// caller gets the id; generation_result reports the next wait's outcome.
		start.Pending = true
		start.Result = generationResult{}
		return start, nil
	}
	start.ID = ""
	return start, job.err
}

func (m *generationManager) Wait(ctx context.Context, id string, progress ...generationProgress) (generationResult, generationMeta, bool, error) {
	m.mu.Lock()
	m.pruneLocked()
	job := m.jobs[id]
	if job == nil {
		m.mu.Unlock()
		return generationResult{}, generationMeta{}, false, errors.New("unknown or expired generation task " + id)
	}
	if !job.running && job.resumable {
		if job.pendingNotice {
			job.pendingNotice = false
			err := job.err
			meta := job.meta
			m.mu.Unlock()
			return generationResult{}, meta, false, err
		}
		if m.active >= maxActiveGenerations {
			meta := job.meta
			m.mu.Unlock()
			return generationResult{}, meta, false, errTooManyGenerations
		}
		run := job.resume
		job.resume = nil
		m.active++
		job.counted = true
		m.launchLocked(job, run)
	}
	done := job.done
	meta := job.meta
	notify := firstProgress(progress)
	stop := m.watch(ctx, id, meta.Started, notify)
	m.mu.Unlock()
	defer stop()

	timer := time.NewTimer(m.wait)
	defer timer.Stop()
	select {
	case <-done:
		m.mu.Lock()
		result, err := job.result, job.err
		meta = job.meta
		if job.resumable {
			job.pendingNotice = false
			m.mu.Unlock()
			return generationResult{}, meta, false, err
		}
		m.mu.Unlock()
		return result, meta, false, err
	case <-timer.C:
		return generationResult{}, meta, true, nil
	case <-ctx.Done():
		return generationResult{}, generationMeta{}, false, ctx.Err()
	}
}

func (m *generationManager) Close() { m.cancel() }

func firstProgress(progress []generationProgress) generationProgress {
	if len(progress) == 0 {
		return nil
	}
	return progress[0]
}

// watch sends progress every m.progressEvery until stop is called. It belongs
// to one tool call: the returned stop cancels the ticker when that call ends.
func (m *generationManager) watch(ctx context.Context, id string, started time.Time, notify generationProgress) func() {
	if notify == nil {
		return func() {}
	}
	watchCtx, cancel := context.WithCancel(ctx)
	every := m.progressEvery
	if every <= 0 {
		every = 5 * time.Second
	}
	go func() {
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			select {
			case <-watchCtx.Done():
				return
			case <-ticker.C:
				notify(watchCtx, id, m.now().Sub(started))
			}
		}
	}()
	return cancel
}

func (m *generationManager) launchLocked(job *generationJob, run generationRun) {
	done := make(chan struct{})
	job.done = done
	job.running = true
	job.resumable = false
	job.pendingNotice = false
	job.result = generationResult{}
	job.err = nil
	job.finishedAt = time.Time{}
	go m.run(job, run, done)
}

func (m *generationManager) run(job *generationJob, run generationRun, done chan struct{}) {
	result, err := run(job.ctx)
	m.finish(job, done, result, err)
}

func (m *generationManager) finish(job *generationJob, done chan struct{}, result generationResult, err error) {
	m.mu.Lock()
	if job.removed {
		m.mu.Unlock()
		close(done)
		return
	}
	job.running = false
	job.result = result
	job.err = err
	var pending *ResumableGenerationError
	if errors.As(err, &pending) && pending.Resume != nil {
		job.resume = generationRun(pending.Resume)
		job.resumable = true
		job.pendingNotice = true
		// Resumable jobs no longer hold an active slot, but they are still
		// evictable so abandoned remote tasks cannot grow the map forever.
		job.finishedAt = m.now()
	} else {
		job.resume = nil
		job.resumable = false
		job.pendingNotice = false
		job.finishedAt = m.now()
	}
	m.releaseLocked(job)
	m.mu.Unlock()
	close(done)
}

func (m *generationManager) cancelAndRemove(id string, job *generationJob) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if job.removed || !job.finishedAt.IsZero() {
		return
	}
	job.removed = true
	job.cancel()
	delete(m.jobs, id)
	m.releaseLocked(job)
}

// releaseLocked releases the concurrency slot held by job. Each job may hold
// at most one slot, so finish and cancelAndRemove cannot decrement twice.
func (m *generationManager) releaseLocked(job *generationJob) {
	if !job.counted {
		return
	}
	job.counted = false
	if m.active > 0 {
		m.active--
	}
}

func (m *generationManager) pruneLocked() {
	if len(m.jobs) <= maxGenerationResults {
		return
	}
	finished := make([]*generationJob, 0, len(m.jobs))
	for _, job := range m.jobs {
		if !job.finishedAt.IsZero() {
			finished = append(finished, job)
		}
	}
	sort.Slice(finished, func(i, j int) bool {
		return finished[i].finishedAt.Before(finished[j].finishedAt)
	})
	for _, job := range finished {
		if len(m.jobs) <= maxGenerationResults {
			return
		}
		delete(m.jobs, job.id)
	}
}

func generationID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
