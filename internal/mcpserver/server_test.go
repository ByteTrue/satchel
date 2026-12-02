package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMagpieToolSchemas(t *testing.T) {
	server := New(Options{Modules: ModuleState{Vision: true, Image: true, WebSearch: true}})
	session := connectTestClient(t, server)
	list, err := session.ListTools(context.Background(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	tools := make(map[string]*mcp.Tool)
	for _, tool := range list.Tools {
		tools[tool.Name] = tool
	}
	for _, name := range []string{"analyze_image", "generate_image", "generate_video", "generation_result", "web_search", "web_fetch"} {
		if tools[name] == nil {
			t.Errorf("missing Magpie tool %q", name)
		}
	}
	if tools["image_ask"] != nil {
		t.Error("legacy image_ask is exposed")
	}
	assertSchema := func(name string, required string, check func(map[string]any)) {
		t.Helper()
		data, err := json.Marshal(tools[name].InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		var schema map[string]any
		if err := json.Unmarshal(data, &schema); err != nil {
			t.Fatal(err)
		}
		requiredJSON, _ := json.Marshal(schema["required"])
		if !strings.Contains(string(requiredJSON), strconv.Quote(required)) {
			t.Errorf("%s required = %s", name, requiredJSON)
		}
		check(schema)
	}
	assertSchema("analyze_image", "image", func(schema map[string]any) {
		properties := schema["properties"].(map[string]any)
		if got := properties["image"].(map[string]any)["description"]; got != "The image: an absolute path to an image file on this computer (PNG, JPEG, GIF or WebP), an http(s) URL, or a data URL (data:image/png;base64,...)." {
			t.Errorf("analyze_image image description = %q", got)
		}
		if got := properties["prompt"].(map[string]any)["description"]; got != "What to find out about the image. Without it the image is described in full: its text transcribed, its layout, charts and diagrams." {
			t.Errorf("analyze_image prompt description = %q", got)
		}
	})
	analyze := tools["analyze_image"]
	if analyze.Title != "Analyze image" {
		t.Errorf("analyze_image title = %q", analyze.Title)
	}
	if analyze.Description != "Looks at an image and answers in text: what the prompt asks of it, or, with no prompt, a full description with all its text transcribed. Use it to read screenshots, error dialogs, charts, diagrams and photos when you can't see images yourself." {
		t.Errorf("analyze_image description = %q", analyze.Description)
	}
	if analyze.Annotations == nil || !analyze.Annotations.ReadOnlyHint || analyze.Annotations.OpenWorldHint == nil || *analyze.Annotations.OpenWorldHint {
		t.Errorf("analyze_image annotations = %+v", analyze.Annotations)
	}
	wantInstructions := "analyze_image looks at an image with the configured vision model and answers in text: for a model or agent that can't see images, or to read a screenshot, chart or diagram." +
		"\n" + "web_search searches the web with the search APIs configured in Satchel (run satchel setup to choose them). web_fetch reads a page it found, by its URL."
	if got := session.InitializeResult().Instructions; got != wantInstructions {
		t.Errorf("initialize instructions = %q", got)
	}
	assertSchema("generate_image", "prompt", func(schema map[string]any) {
		properties := schema["properties"].(map[string]any)
		n := properties["n"].(map[string]any)
		if _, found := n["minimum"]; found {
			t.Errorf("generate_image n has a minimum: %+v", n)
		}
		if _, found := n["maximum"]; found {
			t.Errorf("generate_image n has a maximum: %+v", n)
		}
		if got := n["description"]; got != "How many images (default 1)." {
			t.Errorf("generate_image n description = %q", got)
		}
		for name, want := range map[string]string{
			"prompt":           "What to draw, or how to change the reference images.",
			"size":             "WIDTHxHEIGHT (1024x1024, 1536x1024, 1024x1536) or an aspect ratio (16:9). Default: the model's.",
			"reference_images": "Images to edit or draw from: local paths or public HTTP(S) URLs.",
			"quality":          "low, medium, high, xhigh, max or auto, for models that take it (xhigh and max: GPT Image 2.5 and later).",
			"complexity":       "low, medium or high: how much detail GPT Image 2.6 and later put in (default high).",
			"background":       "transparent, opaque or auto, for models that take it.",
			"resolution":       "How large to draw: 1K, 2K or 4K on the long side, with size's aspect ratio, for models that take it; auto for the model's own. Default: the user's setting.",
		} {
			if got := properties[name].(map[string]any)["description"]; got != want {
				t.Errorf("generate_image %s description = %q", name, got)
			}
		}
		assertEnum(t, properties["resolution"], []any{"1K", "2K", "4K", "auto"})
		assertEnum(t, properties["complexity"], []any{"low", "medium", "high"})
		assertEnum(t, properties["quality"], []any{"low", "medium", "high", "xhigh", "max", "auto"})
	})
	assertSchema("generate_video", "prompt", func(schema map[string]any) {
		properties := schema["properties"].(map[string]any)
		seconds := properties["seconds"].(map[string]any)
		if _, found := seconds["minimum"]; found {
			t.Errorf("generate_video seconds has a minimum: %+v", seconds)
		}
		if _, found := seconds["maximum"]; found {
			t.Errorf("generate_video seconds has a maximum: %+v", seconds)
		}
		for name, want := range map[string]string{
			"prompt":           "What happens in the video: the subject, its motion, the camera.",
			"seconds":          "Length in whole seconds (1-15). Default: the model's (about 8).",
			"size":             "An aspect ratio (16:9, 9:16, 1:1, 4:3, 3:4, 3:2, 2:3) or WIDTHxHEIGHT (1280x720; its shorter side picks 480p, 720p or 1080p). Default: the model's.",
			"image":            "An image to animate, the video's first frame: a local path or public HTTP(S) URL.",
			"reference_images": "Images the video's subjects are drawn from: local paths or public HTTP(S) URLs.",
		} {
			if got := properties[name].(map[string]any)["description"]; got != want {
				t.Errorf("generate_video %s description = %q", name, got)
			}
		}
	})
	assertSchema("generation_result", "id", func(schema map[string]any) {
		if got := schema["properties"].(map[string]any)["id"].(map[string]any)["description"]; got != "The id generate_image or generate_video answered with." {
			t.Errorf("generation_result id description = %q", got)
		}
	})
	assertImageToolMetadata(t, tools)
	assertSchema("web_search", "query", func(schema map[string]any) {
		properties := schema["properties"].(map[string]any)
		if _, found := properties["max_results"]; found {
			t.Error("web_search exposes non-Magpie max_results")
		}
		for _, name := range []string{"count", "allowed_domains", "blocked_domains", "recency_days", "images", "search_context_size"} {
			if properties[name] == nil {
				t.Errorf("web_search has no %s", name)
			}
		}
		count := properties["count"].(map[string]any)
		if _, found := count["minimum"]; found {
			t.Errorf("web_search count has a minimum: %+v", count)
		}
		if _, found := count["maximum"]; found {
			t.Errorf("web_search count has a maximum: %+v", count)
		}
		if got := count["description"]; got != "How many results to return, 1 to 20 (6 when not given)" {
			t.Errorf("web_search count description = %q", got)
		}
		recency := properties["recency_days"].(map[string]any)
		if got := recency["minimum"]; got != float64(0) {
			t.Errorf("web_search recency_days minimum = %v, want 0", got)
		}
		if got := properties["allowed_domains"].(map[string]any)["description"]; got != `Only return pages from these sites, e.g. ["docs.python.org"]` {
			t.Errorf("web_search allowed_domains description = %q", got)
		}
		assertEnum(t, properties["search_context_size"], []any{"low", "medium", "high"})
	})
	search := tools["web_search"]
	if search.Title != "Web search" {
		t.Errorf("web_search title = %q", search.Title)
	}
	if search.Description != "Search the web for current information: news, releases, documentation, prices, anything after your training or that you are unsure of. Returns what the pages found say, with their URLs. Cite the URLs you use." {
		t.Errorf("web_search description = %q", search.Description)
	}
	if search.Annotations == nil || !search.Annotations.ReadOnlyHint || search.Annotations.OpenWorldHint == nil || !*search.Annotations.OpenWorldHint {
		t.Errorf("web_search annotations = %+v", search.Annotations)
	}
	assertSchema("web_fetch", "url", func(schema map[string]any) {
		properties := schema["properties"].(map[string]any)
		for name, want := range map[string]string{
			"url":       "The page's http:// or https:// URL",
			"max_chars": "At most this many characters (default 20000, at most 100000)",
			"offset":    "The character to start from, to read on in a long page (default 0)",
		} {
			if got := properties[name].(map[string]any)["description"]; got != want {
				t.Errorf("web_fetch %s description = %q", name, got)
			}
		}
	})
	fetch := tools["web_fetch"]
	if fetch.Title != "Web fetch" {
		t.Errorf("web_fetch title = %q", fetch.Title)
	}
	if fetch.Description != "Fetch a web page by its http(s) URL and return its text (an HTML page as Markdown, with its links). A long page comes in parts: the answer says the offset to read on from." {
		t.Errorf("web_fetch description = %q", fetch.Description)
	}
	if fetch.Annotations == nil || !fetch.Annotations.ReadOnlyHint || fetch.Annotations.OpenWorldHint == nil || !*fetch.Annotations.OpenWorldHint {
		t.Errorf("web_fetch annotations = %+v", fetch.Annotations)
	}
}

func TestGenerateImageEndToEndOverMCP(t *testing.T) {
	server := New(Options{Modules: ModuleState{Image: true}, Generate: func(_ context.Context, input GenerateInput) (GenerationResult, error) {
		if input.Prompt != "a cat" || input.N != 1 {
			return GenerationResult{}, errors.New("unexpected input")
		}
		return GenerationResult{Text: "provider finished", Files: []string{"/tmp/cat.png"}}, nil
	}, GenerationWait: time.Second})
	session := connectTestClient(t, server)
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "generate_image", Arguments: map[string]any{"prompt": "a cat"},
	})
	if err != nil || result.IsError {
		t.Fatalf("CallTool = %+v, %v", result, err)
	}
	text := resultText(t, result)
	for _, want := range []string{"provider finished", "/tmp/cat.png"} {
		if !strings.Contains(text, want) {
			t.Errorf("result %q does not contain %q", text, want)
		}
	}
}

func TestGenerationTaskRoundTripOverMCP(t *testing.T) {
	release := make(chan struct{})
	server := New(Options{Modules: ModuleState{Image: true}, Generate: func(ctx context.Context, _ GenerateInput) (GenerationResult, error) {
		select {
		case <-release:
			return GenerationResult{Files: []string{"/tmp/slow.png"}}, nil
		case <-ctx.Done():
			return GenerationResult{}, ctx.Err()
		}
	}, GenerationWait: 20 * time.Millisecond})
	session := connectTestClient(t, server)
	first, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "generate_image", Arguments: map[string]any{"prompt": "slow"},
	})
	if err != nil || first.IsError {
		t.Fatalf("first CallTool = %+v, %v", first, err)
	}
	structured, ok := first.StructuredContent.(map[string]any)
	if !ok || structured["status"] != "pending" || structured["id"] == "" {
		t.Fatalf("pending structured result = %#v", first.StructuredContent)
	}
	close(release)
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "generation_result", Arguments: map[string]any{"id": structured["id"]},
	})
	if err != nil || result.IsError || !strings.Contains(resultText(t, result), "/tmp/slow.png") {
		t.Fatalf("generation_result = %+v, %v", result, err)
	}
}

func TestDisabledGenerationIsNotListedOrCallable(t *testing.T) {
	called := false
	server := New(Options{Generate: func(context.Context, GenerateInput) (GenerationResult, error) {
		called = true
		return GenerationResult{}, nil
	}, GenerationWait: time.Millisecond})
	session := connectTestClient(t, server)
	list, listErr := session.ListTools(context.Background(), &mcp.ListToolsParams{})
	if listErr == nil && len(list.Tools) != 0 {
		t.Fatalf("only management tools should be listed: %+v", list.Tools)
	}
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "generate_image", Arguments: map[string]any{"prompt": "should not run"},
	})
	if err == nil && (result == nil || !result.IsError) {
		t.Fatalf("disabled tool call succeeded: %+v", result)
	}
	if called {
		t.Fatal("disabled GenerateFunc was called")
	}
}

func TestGenerateImageValidation(t *testing.T) {
	server := New(Options{Modules: ModuleState{Image: true}, Generate: func(context.Context, GenerateInput) (GenerationResult, error) {
		t.Fatal("generator called for invalid input")
		return GenerationResult{}, nil
	}, GenerationWait: time.Millisecond})
	session := connectTestClient(t, server)
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "generate_image", Arguments: map[string]any{"prompt": " "}})
	if err != nil {
		t.Fatal(err)
	}
	if !result.IsError {
		t.Fatalf("empty prompt succeeded: %+v", result)
	}
}

func TestGenerateImageArgumentNormalization(t *testing.T) {
	tests := []struct {
		name       string
		arguments  map[string]any
		wantN      int
		wantRes    string
		wantDetail string
	}{
		{name: "absent", arguments: map[string]any{"prompt": "x"}, wantN: 1},
		{name: "zero", arguments: map[string]any{"prompt": "x", "n": 0}, wantN: 1},
		{name: "negative", arguments: map[string]any{"prompt": "x", "n": -2}, wantN: 1},
		{name: "five", arguments: map[string]any{"prompt": "x", "n": 5}, wantN: 4},
		{name: "hundred", arguments: map[string]any{"prompt": "x", "n": 100}, wantN: 4},
		{name: "numeric string", arguments: map[string]any{"prompt": "x", "n": "8"}, wantN: 4},
		{name: "fraction", arguments: map[string]any{"prompt": "x", "n": 3.7}, wantN: 3},
		{name: "resolution and detail", arguments: map[string]any{"prompt": "x", "resolution": "2K", "quality": "xhigh", "complexity": "high"}, wantN: 1, wantRes: "2K", wantDetail: "high"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var got GenerateInput
			server := New(Options{Modules: ModuleState{Image: true}, Generate: func(_ context.Context, input GenerateInput) (GenerationResult, error) {
				got = input
				return GenerationResult{Files: []string{"/tmp/out.png"}}, nil
			}, GenerationWait: time.Millisecond})
			session := connectTestClient(t, server)
			result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "generate_image", Arguments: test.arguments})
			if err != nil || result.IsError {
				t.Fatalf("CallTool = %+v, %v", result, err)
			}
			if int(got.N) != test.wantN {
				t.Errorf("n = %d, want %d", got.N, test.wantN)
			}
			if test.wantRes != "" && got.Resolution != test.wantRes {
				t.Errorf("resolution = %q, want %q", got.Resolution, test.wantRes)
			}
			if test.wantDetail != "" && got.Complexity != test.wantDetail {
				t.Errorf("complexity = %q, want %q", got.Complexity, test.wantDetail)
			}
		})
	}
}

func TestGenerateVideoSecondsArgument(t *testing.T) {
	tests := []struct {
		name      string
		arguments map[string]any
		want      int
		wantError string
	}{
		{name: "absent", arguments: map[string]any{"prompt": "x"}},
		{name: "integer", arguments: map[string]any{"prompt": "x", "seconds": 6}, want: 6},
		{name: "whole float", arguments: map[string]any{"prompt": "x", "seconds": 6.0}, want: 6},
		{name: "numeric string", arguments: map[string]any{"prompt": "x", "seconds": "6"}, want: 6},
		{name: "zero", arguments: map[string]any{"prompt": "x", "seconds": 0}, wantError: "seconds is a whole number from 1 to 15, not 0"},
		{name: "too long", arguments: map[string]any{"prompt": "x", "seconds": 20}, wantError: "seconds is a whole number from 1 to 15, not 20"},
		{name: "fraction", arguments: map[string]any{"prompt": "x", "seconds": 6.5}, wantError: "seconds is a whole number from 1 to 15, not 6.5"},
		{name: "fraction string", arguments: map[string]any{"prompt": "x", "seconds": "6.5"}, wantError: "seconds is a whole number from 1 to 15, not \"6.5\""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := -1
			server := New(Options{Modules: ModuleState{Image: true}, GenerateVideo: func(_ context.Context, input VideoInput) (GenerationResult, error) {
				got = input.Seconds.Value
				return GenerationResult{Files: []string{"/tmp/out.mp4"}}, nil
			}, GenerationWait: time.Millisecond})
			session := connectTestClient(t, server)
			result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "generate_video", Arguments: test.arguments})
			if err != nil {
				t.Fatal(err)
			}
			if test.wantError != "" {
				if !result.IsError {
					t.Fatalf("invalid seconds succeeded: %+v", result)
				}
				if text := resultText(t, result); text != test.wantError {
					t.Errorf("error = %q, want %q", text, test.wantError)
				}
				return
			}
			if result.IsError {
				t.Fatalf("valid seconds failed: %s", resultText(t, result))
			}
			if got != test.want {
				t.Errorf("seconds = %d, want %d", got, test.want)
			}
		})
	}
}

func TestWebSearchArgumentNormalization(t *testing.T) {
	tests := []struct {
		name       string
		arguments  map[string]any
		wantCount  int
		wantDays   int
		wantImages bool
		wantSize   string
	}{
		{name: "absent", arguments: map[string]any{"query": "x"}, wantCount: 6},
		{name: "twelve", arguments: map[string]any{"query": "x", "count": 12}, wantCount: 12},
		{name: "too many", arguments: map[string]any{"query": "x", "count": 50}, wantCount: 20},
		{name: "zero", arguments: map[string]any{"query": "x", "count": 0}, wantCount: 1},
		{name: "numeric string", arguments: map[string]any{"query": "x", "count": "8"}, wantCount: 8},
		{name: "fraction", arguments: map[string]any{"query": "x", "count": 9.7}, wantCount: 9},
		{name: "not a number", arguments: map[string]any{"query": "x", "count": "many"}, wantCount: 6},
		{name: "no recency", arguments: map[string]any{"query": "x", "recency_days": 0}, wantCount: 6},
		{name: "one day", arguments: map[string]any{"query": "x", "recency_days": 1}, wantCount: 6, wantDays: 1},
		{name: "recency cap", arguments: map[string]any{"query": "x", "recency_days": 9999}, wantCount: 6, wantDays: 3650},
		{name: "scope", arguments: map[string]any{"query": "x", "allowed_domains": []any{"example.com"}, "blocked_domains": []any{"spam.test"}, "recency_days": 9999, "images": true, "search_context_size": "high"}, wantCount: 6, wantDays: 3650, wantImages: true, wantSize: "high"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var got WebSearchInput
			server := New(Options{Modules: ModuleState{WebSearch: true}, WebSearch: func(_ context.Context, input WebSearchInput) (WebSearchResult, error) {
				got = input
				return WebSearchResult{Text: ""}, nil
			}})
			session := connectTestClient(t, server)
			result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "web_search", Arguments: test.arguments})
			if err != nil || result.IsError {
				t.Fatalf("CallTool = %+v, %v", result, err)
			}
			if int(got.Count) != test.wantCount {
				t.Errorf("count = %d, want %d", got.Count, test.wantCount)
			}
			if int(got.RecencyDays) != test.wantDays {
				t.Errorf("recency_days = %d, want %d", got.RecencyDays, test.wantDays)
			}
			if got.Images != test.wantImages {
				t.Errorf("images = %v, want %v", got.Images, test.wantImages)
			}
			if got.SearchContextSize != test.wantSize {
				t.Errorf("search_context_size = %q, want %q", got.SearchContextSize, test.wantSize)
			}
		})
	}
}

func TestWebSearchContextSizeNormalization(t *testing.T) {
	tests := map[string]string{"low": "low", "MEDIUM": "medium", " high ": "high", "verbose": ""}
	for input, want := range tests {
		t.Run(input, func(t *testing.T) {
			var got WebSearchInput
			_, _, err := runWebSearch(context.Background(), func(_ context.Context, input WebSearchInput) (WebSearchResult, error) {
				got = input
				return WebSearchResult{}, nil
			}, WebSearchInput{Query: "x", SearchContextSize: input})
			if err != nil {
				t.Fatal(err)
			}
			if got.SearchContextSize != want {
				t.Errorf("search_context_size = %q, want %q", got.SearchContextSize, want)
			}
			if got.Count != 6 {
				t.Errorf("count = %d, want 6", got.Count)
			}
		})
	}
}

func assertEnum(t *testing.T, property any, want []any) {
	t.Helper()
	got, ok := property.(map[string]any)["enum"].([]any)
	if !ok {
		t.Fatalf("property has no enum: %+v", property)
	}
	if len(got) != len(want) {
		t.Fatalf("enum = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("enum[%d] = %v, want %v", i, got[i], want[i])
		}
	}
}

func assertImageToolMetadata(t *testing.T, tools map[string]*mcp.Tool) {
	t.Helper()
	image := tools["generate_image"]
	if image.Title != "Generate image" {
		t.Errorf("generate_image title = %q", image.Title)
	}
	if image.Annotations == nil || image.Annotations.ReadOnlyHint || image.Annotations.DestructiveHint == nil || *image.Annotations.DestructiveHint || image.Annotations.OpenWorldHint == nil || !*image.Annotations.OpenWorldHint {
		t.Errorf("generate_image annotations = %+v", image.Annotations)
	}
	video := tools["generate_video"]
	if video.Title != "Generate video" {
		t.Errorf("generate_video title = %q", video.Title)
	}
	if video.Annotations == nil || video.Annotations.ReadOnlyHint || video.Annotations.DestructiveHint == nil || *video.Annotations.DestructiveHint || video.Annotations.OpenWorldHint == nil || !*video.Annotations.OpenWorldHint {
		t.Errorf("generate_video annotations = %+v", video.Annotations)
	}
	result := tools["generation_result"]
	if result.Title != "Generation result" {
		t.Errorf("generation_result title = %q", result.Title)
	}
	if result.Annotations == nil || !result.Annotations.ReadOnlyHint || result.Annotations.OpenWorldHint == nil || *result.Annotations.OpenWorldHint {
		t.Errorf("generation_result annotations = %+v", result.Annotations)
	}
}

func TestAnalyzeImageToolAndSwitch(t *testing.T) {
	server := New(Options{Modules: ModuleState{Vision: true}, AnalyzeImage: func(_ context.Context, input AnalyzeImageInput) (AnalyzeImageResult, error) {
		if input.Image != "/tmp/image.png" || input.Prompt != "what is here" {
			t.Errorf("analyze_image input = %+v", input)
		}
		return AnalyzeImageResult{Text: "a test image"}, nil
	}})
	session := connectTestClient(t, server)
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "analyze_image", Arguments: map[string]any{"image": "/tmp/image.png", "prompt": "what is here"}})
	if err != nil || result.IsError || resultText(t, result) != "a test image" {
		t.Fatalf("analyze_image = %+v, %v", result, err)
	}

	disabled := New(Options{Modules: ModuleState{Image: true}})
	session = connectTestClient(t, disabled)
	list, err := session.ListTools(context.Background(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		if tool.Name == "analyze_image" || tool.Name == "image_ask" {
			t.Fatalf("unexpected vision tool %q", tool.Name)
		}
	}
	result, err = session.CallTool(context.Background(), &mcp.CallToolParams{Name: "analyze_image", Arguments: map[string]any{"image": "/tmp/image.png"}})
	if err == nil && !result.IsError {
		t.Fatal("disabled analyze_image executed")
	}
}

func TestWebModuleControlsBothTools(t *testing.T) {
	server := New(Options{
		Modules: ModuleState{WebSearch: true},
		WebSearch: func(context.Context, WebSearchInput) (WebSearchResult, error) {
			return WebSearchResult{Text: "search ok", Provider: "fake"}, nil
		},
		WebFetch: func(context.Context, WebFetchInput) (WebFetchResult, error) {
			return WebFetchResult{Text: "fetch ok", URL: "https://example.test"}, nil
		},
	})
	session := connectTestClient(t, server)
	search, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "web_search", Arguments: map[string]any{"query": "test"}})
	if err != nil || search.IsError || resultText(t, search) != "search ok" {
		t.Fatalf("web_search = %+v, %v", search, err)
	}
	fetch, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "web_fetch", Arguments: map[string]any{"url": "https://example.test"}})
	if err != nil || fetch.IsError || resultText(t, fetch) != "fetch ok" {
		t.Fatalf("web_fetch = %+v, %v", fetch, err)
	}
}

func TestWebFetchArgumentNormalization(t *testing.T) {
	for _, test := range []struct {
		name  string
		input int
		want  int
	}{
		{"absent", 0, 20_000},
		{"zero", 0, 20_000},
		{"negative", -5, 20_000},
		{"exact default", 20_000, 20_000},
		{"exact cap", 100_000, 100_000},
		{"over cap", 100_001, 100_000},
	} {
		t.Run(test.name, func(t *testing.T) {
			var captured WebFetchInput
			fetch := func(_ context.Context, input WebFetchInput) (WebFetchResult, error) {
				captured = input
				return WebFetchResult{URL: input.URL}, nil
			}
			_, _, err := runWebFetch(context.Background(), fetch, WebFetchInput{URL: "https://example.test", MaxChars: test.input})
			if err != nil {
				t.Fatal(err)
			}
			if captured.MaxChars != test.want {
				t.Errorf("max_chars = %d, want %d", captured.MaxChars, test.want)
			}
		})
	}
}

func TestWebFetchArgumentErrors(t *testing.T) {
	called := false
	fetch := func(context.Context, WebFetchInput) (WebFetchResult, error) {
		called = true
		return WebFetchResult{}, nil
	}
	for _, test := range []struct {
		name  string
		input WebFetchInput
		want  string
	}{
		{"empty url", WebFetchInput{}, "web_fetch needs a url"},
		{"not http", WebFetchInput{URL: "ftp://example.test/page"}, "web_fetch reads only http:// and https:// URLs, not ftp://example.test/page"},
		{"invalid url", WebFetchInput{URL: "https://[::1"}, "web_fetch reads only http:// and https:// URLs, not an invalid URL"},
		{"negative offset", WebFetchInput{URL: "https://example.test", Offset: -1}, "offset can't be negative"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, _, err := runWebFetch(context.Background(), fetch, test.input)
			if err == nil || err.Error() != test.want {
				t.Errorf("error = %v, want %q", err, test.want)
			}
		})
	}
	if called {
		t.Error("fetch ran for an invalid argument")
	}
}

func TestModuleToolMatrix(t *testing.T) {
	for mask := 0; mask < 8; mask++ {
		state := ModuleState{Vision: mask&1 != 0, Image: mask&2 != 0, WebSearch: mask&4 != 0}
		session := connectTestClient(t, New(Options{Modules: state}))
		list, err := session.ListTools(context.Background(), &mcp.ListToolsParams{})
		if err != nil {
			t.Fatal(err)
		}
		want := 0
		for _, module := range []Module{ModuleVision, ModuleImage, ModuleWebSearch} {
			if state.Enabled(module) {
				want += len(moduleTools[module])
			}
		}
		if len(list.Tools) != want {
			t.Errorf("state %+v has %d tools, want %d", state, len(list.Tools), want)
		}
	}
}

func TestAgentHasNoModuleManagementTools(t *testing.T) {
	server := New(Options{Modules: ModuleState{Vision: true, Image: true, WebSearch: true}})
	session := connectTestClient(t, server)
	list, err := session.ListTools(context.Background(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		if strings.HasPrefix(tool.Name, "satchel_") {
			t.Errorf("agent can see management tool %q", tool.Name)
		}
	}
	for _, name := range []string{"satchel_list_modules", "satchel_set_module"} {
		result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: map[string]any{}})
		if err == nil && !result.IsError {
			t.Errorf("removed management tool %q executed", name)
		}
	}
}

func TestCompletedGenerationText(t *testing.T) {
	image := completedGenerationText(GenerationResult{
		Kind: "image", Files: []string{"/tmp/a.png"}, Model: "gpt-image-1",
		Pixels: []string{"1024x1024"}, Tier: "2K", RevisedPrompt: "a red cat",
		NotSaved: []string{"disk full"}, Text: "I drew it.",
	})
	wantImage := "Generated with gpt-image-1, saved to:\n- /tmp/a.png\n" +
		"The image is 1024x1024 pixels, under the 2K asked: the model drew at the largest size it gives.\n" +
		"Not saved: disk full\nThe model drew from this prompt: a red cat\nThe model said: I drew it.\n"
	if image != wantImage {
		t.Errorf("image text = %q, want %q", image, wantImage)
	}

	video := completedGenerationText(GenerationResult{
		Kind: "video", Files: []string{"/tmp/a.mp4"}, Model: "seedance", Seconds: 6,
	})
	wantVideo := "Generated a 6-second video with seedance, saved to:\n- /tmp/a.mp4\n"
	if video != wantVideo {
		t.Errorf("video text = %q, want %q", video, wantVideo)
	}
	noSeconds := completedGenerationText(GenerationResult{Kind: "video", Files: []string{"/tmp/b.mp4"}, Model: "seedance"})
	if want := "Generated a video with seedance, saved to:\n- /tmp/b.mp4\n"; noSeconds != want {
		t.Errorf("video without seconds = %q, want %q", noSeconds, want)
	}

	pending := stillGoingText(generationMeta{Kind: "video", OutputDir: "/tmp/out", Started: time.Now()}, "job-1")
	for _, want := range []string{
		"The video is still being made", "s so far", "configured output directory /tmp/out",
		`call generation_result with id "job-1"`,
	} {
		if !strings.Contains(pending, want) {
			t.Errorf("pending text %q does not contain %q", pending, want)
		}
	}
}

func TestPixelsSaid(t *testing.T) {
	if got := PixelsSaid([]string{"1536x1024"}, "2K"); got != "The image is 1536x1024 pixels (2K asked).\n" {
		t.Errorf("one size = %q", got)
	}
	if got := PixelsSaid([]string{"1024x1024", ""}, "1K"); got != "The image is 1024x1024 pixels (1K asked).\n" {
		t.Errorf("one known size with an empty entry = %q", got)
	}
	if got := PixelsSaid([]string{"1024x1024", "1536x1024"}, "1K"); got != "The images are 1024x1024, 1536x1024 pixels (1K asked).\n" {
		t.Errorf("two sizes = %q", got)
	}
	if got := PixelsSaid(nil, "1K"); got != "" {
		t.Errorf("no sizes = %q", got)
	}
}

func TestGenerationProgressNotifications(t *testing.T) {
	for _, tool := range []string{"generate_image", "generate_video"} {
		t.Run(tool, func(t *testing.T) {
			release := make(chan struct{})
			var mu sync.Mutex
			var notes []*mcp.ProgressNotificationParams
			options := Options{Modules: ModuleState{Image: true}, GenerationWait: 80 * time.Millisecond, GenerationProgress: 10 * time.Millisecond}
			if tool == "generate_image" {
				options.Generate = func(context.Context, GenerateInput) (GenerationResult, error) {
					<-release
					return GenerationResult{Files: []string{"/tmp/progress.png"}}, nil
				}
			} else {
				options.GenerateVideo = func(context.Context, VideoInput) (GenerationResult, error) {
					<-release
					return GenerationResult{Kind: "video", Files: []string{"/tmp/progress.mp4"}}, nil
				}
			}
			server := New(options)
			session := connectTestClientWithOptions(t, server, &mcp.ClientOptions{
				ProgressNotificationHandler: func(_ context.Context, req *mcp.ProgressNotificationClientRequest) {
					mu.Lock()
					note := *req.Params
					notes = append(notes, &note)
					mu.Unlock()
				},
			})
			result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
				Name: tool, Arguments: map[string]any{"prompt": "progress"},
				Meta: mcp.Meta{"progressToken": "progress-1"},
			})
			if err != nil || result.IsError {
				t.Fatalf("CallTool = %+v, %v", result, err)
			}
			structured, ok := result.StructuredContent.(map[string]any)
			if !ok || structured["status"] != "pending" {
				t.Fatalf("structured result = %#v", result.StructuredContent)
			}
			id, _ := structured["id"].(string)
			if id == "" {
				t.Fatal("pending result has no id")
			}
			mu.Lock()
			got := append([]*mcp.ProgressNotificationParams(nil), notes...)
			mu.Unlock()
			if len(got) < 2 {
				t.Fatalf("got %d progress notifications, want at least 2", len(got))
			}
			last := -1.0
			for _, note := range got {
				if note.ProgressToken != "progress-1" {
					t.Errorf("progress token = %#v", note.ProgressToken)
				}
				if note.Message != "still being made ("+id+")" {
					t.Errorf("message = %q", note.Message)
				}
				if note.Progress <= last {
					t.Errorf("progress did not increase: %v after %v", note.Progress, last)
				}
				last = note.Progress
			}
			close(release)
		})
	}
}

func TestGenerationProgressWithoutToken(t *testing.T) {
	release := make(chan struct{})
	var count atomic.Int32
	server := New(Options{Modules: ModuleState{Image: true}, Generate: func(context.Context, GenerateInput) (GenerationResult, error) {
		<-release
		return GenerationResult{}, nil
	}, GenerationWait: 60 * time.Millisecond, GenerationProgress: 5 * time.Millisecond})
	session := connectTestClientWithOptions(t, server, &mcp.ClientOptions{
		ProgressNotificationHandler: func(context.Context, *mcp.ProgressNotificationClientRequest) {
			count.Add(1)
		},
	})
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "generate_image", Arguments: map[string]any{"prompt": "no token"}})
	if err != nil || result.IsError {
		t.Fatalf("CallTool = %+v, %v", result, err)
	}
	close(release)
	if got := count.Load(); got != 0 {
		t.Fatalf("got %d progress notifications without a token", got)
	}
}

func TestGenerationResultProgressNotifications(t *testing.T) {
	release := make(chan struct{})
	server := New(Options{Modules: ModuleState{Image: true}, Generate: func(context.Context, GenerateInput) (GenerationResult, error) {
		<-release
		return GenerationResult{Files: []string{"/tmp/result.png"}}, nil
	}, GenerationWait: 60 * time.Millisecond, GenerationProgress: 5 * time.Millisecond})
	var mu sync.Mutex
	var notes []*mcp.ProgressNotificationParams
	session := connectTestClientWithOptions(t, server, &mcp.ClientOptions{
		ProgressNotificationHandler: func(_ context.Context, req *mcp.ProgressNotificationClientRequest) {
			mu.Lock()
			note := *req.Params
			notes = append(notes, &note)
			mu.Unlock()
		},
	})
	first, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "generate_image", Arguments: map[string]any{"prompt": "result"}})
	if err != nil || first.IsError {
		t.Fatalf("first CallTool = %+v, %v", first, err)
	}
	structured, ok := first.StructuredContent.(map[string]any)
	if !ok || structured["status"] != "pending" {
		t.Fatalf("structured result = %#v", first.StructuredContent)
	}
	id, _ := structured["id"].(string)
	if id == "" {
		t.Fatal("pending result has no id")
	}
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name: "generation_result", Arguments: map[string]any{"id": id},
		Meta: mcp.Meta{"progressToken": "result-token"},
	})
	if err != nil || result.IsError {
		t.Fatalf("generation_result = %+v, %v", result, err)
	}
	mu.Lock()
	got := append([]*mcp.ProgressNotificationParams(nil), notes...)
	mu.Unlock()
	if len(got) < 2 {
		t.Fatalf("got %d progress notifications, want at least 2", len(got))
	}
	for _, note := range got {
		if note.ProgressToken != "result-token" || note.Message != "still being made ("+id+")" {
			t.Errorf("notification = %+v", note)
		}
	}
	close(release)
}

func connectTestClient(t *testing.T, server *Server) *mcp.ClientSession {
	t.Helper()
	return connectTestClientWithOptions(t, server, nil)
}

func connectTestClientWithOptions(t *testing.T, server *Server, clientOptions *mcp.ClientOptions) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	serveDone := make(chan error, 1)
	go func() { serveDone <- server.Serve(ctx, serverTransport) }()
	client := mcp.NewClient(&mcp.Implementation{Name: "satchel-test", Version: "0"}, clientOptions)
	session, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = session.Close()
		cancel()
		select {
		case <-serveDone:
		case <-time.After(time.Second):
			t.Error("MCP server did not stop")
		}
	})
	return session
}

func resultText(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	var b strings.Builder
	for _, content := range result.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			b.WriteString(text.Text)
		}
	}
	return b.String()
}
