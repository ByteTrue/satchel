package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"satchel/internal/config"
	"satchel/internal/mcpserver"
	"satchel/internal/video"
)

func generateVideo(ctx context.Context, input mcpserver.VideoInput) (mcpserver.GenerationResult, error) {
	cfg, err := config.Load()
	if err != nil {
		return mcpserver.GenerationResult{}, err
	}
	route, err := config.ResolveVideo(cfg)
	if err != nil {
		return mcpserver.GenerationResult{}, err
	}
	references, err := resolveMediaPaths(input.ReferenceImages)
	if err != nil {
		return mcpserver.GenerationResult{}, err
	}
	first, err := resolveMediaPaths([]string{input.Image})
	if err != nil {
		return mcpserver.GenerationResult{}, err
	}
	outputDir := route.OutputDir
	target, err := mcpserver.GenerationTarget(outputDir, input.Path, input.Prompt, ".mp4", 0, 1)
	if err != nil {
		return mcpserver.GenerationResult{}, err
	}
	if outputDir == "" {
		// A path was given, so the target names the directory to report while
		// waiting even when no default output directory is configured.
		outputDir = filepath.Dir(target)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return mcpserver.GenerationResult{}, err
	}
	task, err := video.Start(ctx, video.Provider{
		API: route.API, BaseURL: route.BaseURL, APIKey: route.APIKey,
		Model: route.Model, Headers: route.Headers,
	}, video.Request{
		Prompt: input.Prompt, Seconds: input.Seconds.Value, Size: input.Size,
		Image: first[0], ReferenceImages: references,
	})
	if err != nil {
		return mcpserver.GenerationResult{}, err
	}
	return waitVideoTask(ctx, task, target, outputDir, input.Path, input.Prompt, route.Model, input.Seconds.Value)
}

func waitVideoTask(ctx context.Context, task *video.Task, target, outputDir, requestedPath, prompt, model string, seconds int) (mcpserver.GenerationResult, error) {
	for {
		waitCtx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		result, err := task.Wait(waitCtx, target)
		cancel()
		if errors.Is(err, os.ErrExist) {
			target, err = mcpserver.GenerationTarget(outputDir, requestedPath, prompt, ".mp4", 0, 1)
			if err != nil {
				return mcpserver.GenerationResult{}, err
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return mcpserver.GenerationResult{}, err
			}
			continue
		}
		if err != nil {
			if ctx.Err() != nil {
				_ = task.Cancel(context.Background())
				return mcpserver.GenerationResult{}, ctx.Err()
			}
			var pending *video.PendingError
			if errors.As(err, &pending) {
				return mcpserver.GenerationResult{}, &mcpserver.ResumableGenerationError{
					Err: err,
					Resume: func(resumeCtx context.Context) (mcpserver.GenerationResult, error) {
						return waitVideoTask(resumeCtx, task, target, outputDir, requestedPath, prompt, model, seconds)
					},
				}
			}
			return mcpserver.GenerationResult{}, err
		}
		return mcpserver.GenerationResult{
			Kind: "video", Files: []string{result.Path}, Model: model, Seconds: seconds,
		}, nil
	}
}
