package cli

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"satchel/internal/config"
	"satchel/internal/imagegen"
	"satchel/internal/localfile"
	"satchel/internal/mcpserver"
)

func RunMCP(ctx context.Context) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	imageDir := ""
	if cfg.Tools.GenerateImage {
		if route, err := config.ResolveImage(cfg); err == nil {
			imageDir = route.OutputDir
		}
	}
	videoDir := ""
	if cfg.Tools.GenerateImage {
		if route, err := config.ResolveVideo(cfg); err == nil {
			videoDir = route.OutputDir
		}
	}
	server := mcpserver.New(mcpserver.Options{
		Modules:        currentModules(cfg),
		AnalyzeImage:   analyzeImage,
		Generate:       generateImage,
		GenerateVideo:  generateVideo,
		WebSearch:      webSearch,
		WebFetch:       webFetch,
		GenerationWait: 20 * time.Second,
		ImageOutputDir: imageDir,
		VideoOutputDir: videoDir,
	})
	return server.Serve(ctx, &mcp.StdioTransport{})
}

func generateImage(ctx context.Context, input mcpserver.GenerateInput) (mcpserver.GenerationResult, error) {
	cfg, err := config.Load()
	if err != nil {
		return mcpserver.GenerationResult{}, err
	}
	route, err := config.ResolveImage(cfg)
	if err != nil {
		return mcpserver.GenerationResult{}, err
	}
	references, err := resolveMediaPaths(input.ReferenceImages)
	if err != nil {
		return mcpserver.GenerationResult{}, err
	}
	tier, err := imagegen.ImageTier(input.Resolution, input.Size, route.Resolution)
	if err != nil {
		return mcpserver.GenerationResult{}, err
	}
	images, err := imagegen.Generate(ctx, imagegen.Provider{
		API: route.API, BaseURL: route.BaseURL, APIKey: route.APIKey,
		Model: route.Model, Headers: route.Headers,
	}, imagegen.Request{
		Prompt: input.Prompt, Images: references, N: int(input.N), Size: input.Size,
		Quality: input.Quality, Complexity: input.Complexity, Background: input.Background,
		Resolution: tier,
	})
	if err != nil {
		return mcpserver.GenerationResult{}, err
	}
	outputImages := make([]mcpserver.OutputImage, 0, len(images))
	var pixels []string
	revised, modelText := "", ""
	for _, image := range images {
		outputImages = append(outputImages, mcpserver.OutputImage{Data: image.Data, MIMEType: image.MIMEType})
		if px := mcpserver.PixelsOf(image.Data); px != "" {
			pixels = append(pixels, px)
		}
		if revised == "" {
			revised = strings.TrimSpace(image.RevisedPrompt)
		}
		if modelText == "" {
			modelText = strings.TrimSpace(image.Text)
		}
	}
	paths, saveErr := mcpserver.SaveGenerationImages(route.OutputDir, input.Path, input.Prompt, outputImages)
	var notSaved []string
	if saveErr != nil && len(paths) > 0 {
		notSaved = append(notSaved, saveErr.Error())
		saveErr = nil
	}
	if saveErr != nil {
		return mcpserver.GenerationResult{}, saveErr
	}
	if len(paths) == 0 {
		return mcpserver.GenerationResult{}, errors.New("provider returned no usable generated images")
	}
	return mcpserver.GenerationResult{
		Kind: "image", Files: paths, Model: route.Model, Pixels: pixels,
		Tier: tier, RevisedPrompt: revised, NotSaved: notSaved, Text: modelText,
	}, nil
}

func resolveMediaPaths(references []string) ([]string, error) {
	out := make([]string, len(references))
	for i, reference := range references {
		reference = strings.TrimSpace(reference)
		if reference == "" || hasRemoteMediaScheme(reference) {
			out[i] = reference
			continue
		}
		resolved, err := localfile.Resolve(reference)
		if err != nil {
			return nil, err
		}
		out[i] = resolved
	}
	return out, nil
}

func hasRemoteMediaScheme(reference string) bool {
	lower := strings.ToLower(reference)
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "data:")
}
