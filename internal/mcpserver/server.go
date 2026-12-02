package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type Module string

const (
	ModuleVision    Module = "vision"
	ModuleImage     Module = "image"
	ModuleWebSearch Module = "web-search"
)

var moduleTools = map[Module][]string{
	ModuleVision:    {"analyze_image"},
	ModuleImage:     {"generate_image", "generate_video", "generation_result"},
	ModuleWebSearch: {"web_search", "web_fetch"},
}

var (
	analyzeImageSchema     = json.RawMessage(`{"type":"object","properties":{"image":{"type":"string","description":"The image: an absolute path to an image file on this computer (PNG, JPEG, GIF or WebP), an http(s) URL, or a data URL (data:image/png;base64,...)."},"prompt":{"type":"string","description":"What to find out about the image. Without it the image is described in full: its text transcribed, its layout, charts and diagrams."}},"required":["image"]}`)
	generateImageSchema    = json.RawMessage(`{"type":"object","properties":{"prompt":{"type":"string","description":"What to draw, or how to change the reference images."},"size":{"type":"string","description":"WIDTHxHEIGHT (1024x1024, 1536x1024, 1024x1536) or an aspect ratio (16:9). Default: the model's."},"n":{"type":["integer","number","string"],"description":"How many images (default 1)."},"reference_images":{"type":"array","items":{"type":"string"},"description":"Images to edit or draw from: local paths or public HTTP(S) URLs."},"quality":{"type":"string","enum":["low","medium","high","xhigh","max","auto"],"description":"low, medium, high, xhigh, max or auto, for models that take it (xhigh and max: GPT Image 2.5 and later)."},"complexity":{"type":"string","enum":["low","medium","high"],"description":"low, medium or high: how much detail GPT Image 2.6 and later put in (default high)."},"background":{"type":"string","description":"transparent, opaque or auto, for models that take it."},"resolution":{"type":"string","enum":["1K","2K","4K","auto"],"description":"How large to draw: 1K, 2K or 4K on the long side, with size's aspect ratio, for models that take it; auto for the model's own. Default: the user's setting."},"path":{"type":"string","description":"Where to save: a file or folder, relative to the MCP process's working directory or absolute; never overwritten."}},"required":["prompt"]}`)
	generateVideoSchema    = json.RawMessage(`{"type":"object","properties":{"prompt":{"type":"string","description":"What happens in the video: the subject, its motion, the camera."},"seconds":{"type":["integer","number","string"],"description":"Length in whole seconds (1-15). Default: the model's (about 8)."},"size":{"type":"string","description":"An aspect ratio (16:9, 9:16, 1:1, 4:3, 3:4, 3:2, 2:3) or WIDTHxHEIGHT (1280x720; its shorter side picks 480p, 720p or 1080p). Default: the model's."},"image":{"type":"string","description":"An image to animate, the video's first frame: a local path or public HTTP(S) URL."},"reference_images":{"type":"array","items":{"type":"string"},"description":"Images the video's subjects are drawn from: local paths or public HTTP(S) URLs."},"path":{"type":"string","description":"Where to save the MP4: a file or folder, relative to the MCP process's working directory or absolute; never overwritten."}},"required":["prompt"]}`)
	generationResultSchema = json.RawMessage(`{"type":"object","properties":{"id":{"type":"string","description":"The id generate_image or generate_video answered with."}},"required":["id"]}`)
	webSearchSchema        = json.RawMessage(`{"type":"object","properties":{"query":{"type":"string","description":"What to search for"},"count":{"type":["integer","number","string"],"description":"How many results to return, 1 to 20 (6 when not given)"},"allowed_domains":{"type":"array","items":{"type":"string"},"description":"Only return pages from these sites, e.g. [\"docs.python.org\"]"},"blocked_domains":{"type":"array","items":{"type":"string"},"description":"Leave out pages from these sites"},"recency_days":{"type":"integer","minimum":0,"description":"Only pages from the last this many days"},"images":{"type":"boolean","description":"Search for images instead of pages"},"search_context_size":{"type":"string","enum":["low","medium","high"],"description":"How much of each page to return"}},"required":["query"]}`)
	webFetchSchema         = json.RawMessage(`{"type":"object","properties":{"url":{"type":"string","description":"The page's http:// or https:// URL"},"max_chars":{"type":"integer","description":"At most this many characters (default 20000, at most 100000)"},"offset":{"type":"integer","description":"The character to start from, to read on in a long page (default 0)"}},"required":["url"]}`)
)

type ModuleState struct {
	Vision    bool `json:"vision"`
	Image     bool `json:"image"`
	WebSearch bool `json:"web-search"`
}

func (s ModuleState) Enabled(module Module) bool {
	switch module {
	case ModuleVision:
		return s.Vision
	case ModuleImage:
		return s.Image
	case ModuleWebSearch:
		return s.WebSearch
	default:
		return false
	}
}

type AnalyzeImageInput struct {
	Image  string `json:"image" jsonschema:"The image: an absolute path to an image file on this computer (PNG, JPEG, GIF or WebP), an http(s) URL, or a data URL (data:image/png;base64,...)."`
	Prompt string `json:"prompt,omitempty" jsonschema:"What to find out about the image. Without it the image is described in full: its text transcribed, its layout, charts and diagrams."`
}

type AnalyzeImageResult struct {
	Text string
}

type AnalyzeImageFunc func(context.Context, AnalyzeImageInput) (AnalyzeImageResult, error)

// ImageCount decodes generate_image's n as Magpie does: a JSON number or a
// numeric string, clamped to 1..4 by startGeneration.
type ImageCount int

func (count *ImageCount) UnmarshalJSON(data []byte) error {
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	switch number := value.(type) {
	case float64:
		switch {
		case number >= 4:
			*count = 4
		case number <= 1:
			*count = 1
		default:
			*count = ImageCount(number)
		}
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(number), 64)
		if err != nil {
			return nil
		}
		switch {
		case parsed >= 4:
			*count = 4
		case parsed <= 1:
			*count = 1
		default:
			*count = ImageCount(parsed)
		}
	}
	return nil
}

// VideoSeconds decodes generate_video's seconds as Magpie does: a whole
// number, a whole-number float or a numeric string. A malformed value is
// kept as Err so the tool can answer with Magpie's exact message.
type VideoSeconds struct {
	Value int
	Set   bool
	Err   error
}

func (seconds *VideoSeconds) UnmarshalJSON(data []byte) error {
	*seconds = VideoSeconds{}
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	switch number := value.(type) {
	case nil:
		return nil
	case float64:
		seconds.Set = true
		if number < 1 || number > 15 || number != math.Trunc(number) {
			seconds.Err = fmt.Errorf("seconds is a whole number from 1 to 15, not %v", number)
			return nil
		}
		seconds.Value = int(number)
	case string:
		trimmed := strings.TrimSpace(number)
		if trimmed == "" {
			return nil
		}
		seconds.Set = true
		parsed, err := strconv.Atoi(trimmed)
		if err != nil || parsed < 1 || parsed > 15 {
			seconds.Err = fmt.Errorf("seconds is a whole number from 1 to 15, not %q", number)
			return nil
		}
		seconds.Value = parsed
	default:
		seconds.Set = true
		seconds.Err = fmt.Errorf("seconds is a whole number from 1 to 15, not %v", number)
	}
	return nil
}

// SearchCount decodes web_search's count as Magpie does: a number, or a
// number written as a string. Missing or unparseable means the default 6;
// values are held to 1..20.
type SearchCount int

func (count *SearchCount) UnmarshalJSON(data []byte) error {
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	number, ok := numericArgument(value)
	if !ok {
		*count = 6
		return nil
	}
	if number < 1 {
		number = 1
	}
	if number > 20 {
		number = 20
	}
	*count = SearchCount(int(number))
	return nil
}

// SearchDays decodes web_search's recency_days: a positive number of days,
// held to 0..3650. Missing or malformed means no recency limit.
type SearchDays int

func (days *SearchDays) UnmarshalJSON(data []byte) error {
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	number, ok := numericArgument(value)
	if !ok || number < 1 {
		*days = 0
		return nil
	}
	if number > 3650 {
		number = 3650
	}
	*days = SearchDays(int(number))
	return nil
}

func numericArgument(value any) (float64, bool) {
	var number float64
	switch typed := value.(type) {
	case float64:
		number = typed
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		if err != nil {
			return 0, false
		}
		number = parsed
	default:
		return 0, false
	}
	if math.IsNaN(number) || math.IsInf(number, 0) {
		return 0, false
	}
	return math.Max(math.Min(number, 1e6), -1e6), true
}

type GenerateInput struct {
	Prompt          string     `json:"prompt" jsonschema:"What to draw, or how to change the reference images."`
	Size            string     `json:"size,omitempty" jsonschema:"WIDTHxHEIGHT (1024x1024, 1536x1024, 1024x1536) or an aspect ratio (16:9). Default: the model's."`
	N               ImageCount `json:"n,omitempty" jsonschema:"How many images (default 1)."`
	ReferenceImages []string   `json:"reference_images,omitempty" jsonschema:"Images to edit or draw from: local paths or public HTTP(S) URLs."`
	Quality         string     `json:"quality,omitempty" jsonschema:"low, medium, high, xhigh, max or auto, for models that take it (xhigh and max: GPT Image 2.5 and later)."`
	Complexity      string     `json:"complexity,omitempty" jsonschema:"low, medium or high: how much detail GPT Image 2.6 and later put in (default high)."`
	Background      string     `json:"background,omitempty" jsonschema:"transparent, opaque or auto, for models that take it."`
	Resolution      string     `json:"resolution,omitempty" jsonschema:"How large to draw: 1K, 2K or 4K on the long side, with size's aspect ratio, for models that take it; auto for the model's own. Default: the user's setting."`
	Path            string     `json:"path,omitempty" jsonschema:"Where to save: a file or folder, relative to the MCP process's working directory or absolute; never overwritten."`
}

type VideoInput struct {
	Prompt          string       `json:"prompt" jsonschema:"What happens in the video: the subject, its motion, the camera."`
	Seconds         VideoSeconds `json:"seconds,omitempty" jsonschema:"Length in whole seconds (1-15). Default: the model's (about 8)."`
	Size            string       `json:"size,omitempty" jsonschema:"An aspect ratio (16:9, 9:16, 1:1, 4:3, 3:4, 3:2, 2:3) or WIDTHxHEIGHT (1280x720; its shorter side picks 480p, 720p or 1080p). Default: the model's."`
	Image           string       `json:"image,omitempty" jsonschema:"An image to animate, the video's first frame: a local path or public HTTP(S) URL."`
	ReferenceImages []string     `json:"reference_images,omitempty" jsonschema:"Images the video's subjects are drawn from: local paths or public HTTP(S) URLs."`
	Path            string       `json:"path,omitempty" jsonschema:"Where to save the MP4: a file or folder, relative to the MCP process's working directory or absolute; never overwritten."`
}

type GenerationResult struct {
	Kind          string
	Text          string
	Files         []string
	Model         string
	Pixels        []string
	Tier          string
	RevisedPrompt string
	NotSaved      []string
	Seconds       int
}

type GenerateFunc func(context.Context, GenerateInput) (GenerationResult, error)
type GenerateVideoFunc func(context.Context, VideoInput) (GenerationResult, error)

type WebSearchInput struct {
	Query             string      `json:"query" jsonschema:"What to search for"`
	Count             SearchCount `json:"count,omitempty" jsonschema:"How many results to return, 1 to 20 (6 when not given)"`
	AllowedDomains    []string    `json:"allowed_domains,omitempty" jsonschema:"Only return pages from these sites, e.g. [\"docs.python.org\"]"`
	BlockedDomains    []string    `json:"blocked_domains,omitempty" jsonschema:"Leave out pages from these sites"`
	RecencyDays       SearchDays  `json:"recency_days,omitempty" jsonschema:"Only pages from the last this many days"`
	Images            bool        `json:"images,omitempty" jsonschema:"Search for images instead of pages"`
	SearchContextSize string      `json:"search_context_size,omitempty" jsonschema:"How much of each page to return"`
}

type WebSearchResult struct {
	Text       string
	Provider   string
	Unverified bool
	Attempts   []string
}

type WebSearchFunc func(context.Context, WebSearchInput) (WebSearchResult, error)

type WebFetchInput struct {
	URL      string `json:"url" jsonschema:"The page's http:// or https:// URL"`
	Offset   int    `json:"offset,omitempty" jsonschema:"The character to start from, to read on in a long page (default 0)"`
	MaxChars int    `json:"max_chars,omitempty" jsonschema:"At most this many characters (default 20000, at most 100000)"`
}

type WebFetchResult struct {
	Text       string
	URL        string
	Title      string
	NextOffset int
}

type WebFetchFunc func(context.Context, WebFetchInput) (WebFetchResult, error)

type Options struct {
	Modules            ModuleState
	AnalyzeImage       AnalyzeImageFunc
	Generate           GenerateFunc
	GenerateVideo      GenerateVideoFunc
	WebSearch          WebSearchFunc
	WebFetch           WebFetchFunc
	GenerationWait     time.Duration
	GenerationProgress time.Duration
	ImageOutputDir     string
	VideoOutputDir     string
}

type Server struct {
	options Options
	mcp     *mcp.Server
	jobs    *generationManager
}

func New(options Options) *Server {
	if options.GenerationWait <= 0 {
		options.GenerationWait = 20 * time.Second
	}
	return &Server{options: options}
}

func (s *Server) Serve(ctx context.Context, transport mcp.Transport) error {
	jobs := newGenerationManager(ctx, s.options.GenerationWait)
	if s.options.GenerationProgress > 0 {
		jobs.progressEvery = s.options.GenerationProgress
	}
	defer jobs.Close()
	var instructions []string
	if s.options.Modules.Vision {
		instructions = append(instructions, "analyze_image looks at an image with the configured vision model and answers in text: for a model or agent that can't see images, or to read a screenshot, chart or diagram.")
	}
	if s.options.Modules.WebSearch {
		instructions = append(instructions, "web_search searches the web with the search APIs configured in Satchel (run satchel setup to choose them). web_fetch reads a page it found, by its URL.")
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "satchel", Version: "0.1.0-dev"}, &mcp.ServerOptions{HasTools: true, Instructions: strings.Join(instructions, "\n")})
	s.mcp = server
	s.jobs = jobs
	for _, module := range []Module{ModuleVision, ModuleImage, ModuleWebSearch} {
		if s.options.Modules.Enabled(module) {
			s.registerModule(module)
		}
	}
	return server.Run(ctx, transport)
}

func (s *Server) enabled(module Module) bool {
	return s.options.Modules.Enabled(module)
}

func (s *Server) registerModule(module Module) {
	switch module {
	case ModuleVision:
		mcp.AddTool(s.mcp, &mcp.Tool{
			Name:        "analyze_image",
			Title:       "Analyze image",
			Description: "Looks at an image and answers in text: what the prompt asks of it, or, with no prompt, a full description with all its text transcribed. Use it to read screenshots, error dialogs, charts, diagrams and photos when you can't see images yourself.",
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPointer(false)},
			InputSchema: analyzeImageSchema,
		}, func(ctx context.Context, _ *mcp.CallToolRequest, input AnalyzeImageInput) (*mcp.CallToolResult, analyzeImageToolOutput, error) {
			if !s.enabled(ModuleVision) {
				return nil, analyzeImageToolOutput{}, errors.New("vision module is disabled; run satchel modules vision on and restart the MCP process")
			}
			return runAnalyzeImage(ctx, s.options.AnalyzeImage, input)
		})
	case ModuleImage:
		mcp.AddTool(s.mcp, &mcp.Tool{
			Name:  "generate_image",
			Title: "Generate image",
			Description: "Generate an image from a text prompt, or edit/combine images given as reference_images, with the image model configured in Satchel. " +
				"Saves the images to the configured output folder without overwriting. When it is not ready within about 20 seconds, the answer is an id to wait on with generation_result instead. " +
				"Write a detailed prompt: subject, style, composition, colours, any text to render exactly.",
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: boolPointer(false), OpenWorldHint: boolPointer(true)},
			InputSchema: generateImageSchema,
		}, func(ctx context.Context, req *mcp.CallToolRequest, input GenerateInput) (*mcp.CallToolResult, generationToolOutput, error) {
			if !s.enabled(ModuleImage) {
				return nil, generationToolOutput{}, errors.New("image module is disabled")
			}
			return s.startGeneration(ctx, req, input)
		})
		mcp.AddTool(s.mcp, &mcp.Tool{
			Name:  "generate_video",
			Title: "Generate video",
			Description: "Generate a short video from a text prompt, optionally starting from an image to animate, with the video model configured in Satchel. " +
				"It takes from ten seconds to a few minutes; the answer is the saved mp4 path, or, when it is not ready within about 20 seconds, an id to wait on with generation_result. " +
				"Describe the subject, the motion and the camera: what moves, how, and what the shot is.",
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: boolPointer(false), OpenWorldHint: boolPointer(true)},
			InputSchema: generateVideoSchema,
		}, func(ctx context.Context, req *mcp.CallToolRequest, input VideoInput) (*mcp.CallToolResult, generationToolOutput, error) {
			if !s.enabled(ModuleImage) {
				return nil, generationToolOutput{}, errors.New("image module is disabled")
			}
			return s.startVideo(ctx, req, input)
		})
		mcp.AddTool(s.mcp, &mcp.Tool{
			Name:  "generation_result",
			Title: "Generation result",
			Description: "Wait for an image or video that generate_image or generate_video said is still being made, by the id it gave, and get it. " +
				"It answers within about 20 seconds: if it is still not ready, call this again with the same id (don't generate it again).",
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPointer(false)},
			InputSchema: generationResultSchema,
		}, func(ctx context.Context, req *mcp.CallToolRequest, input generationResultInput) (*mcp.CallToolResult, generationToolOutput, error) {
			if !s.enabled(ModuleImage) {
				return nil, generationToolOutput{}, errors.New("image module is disabled")
			}
			return s.waitGeneration(ctx, req, input)
		})
	case ModuleWebSearch:
		mcp.AddTool(s.mcp, &mcp.Tool{
			Name:        "web_search",
			Title:       "Web search",
			Description: "Search the web for current information: news, releases, documentation, prices, anything after your training or that you are unsure of. Returns what the pages found say, with their URLs. Cite the URLs you use.",
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPointer(true)},
			InputSchema: webSearchSchema,
		}, func(ctx context.Context, _ *mcp.CallToolRequest, input WebSearchInput) (*mcp.CallToolResult, webSearchToolOutput, error) {
			if !s.enabled(ModuleWebSearch) {
				return nil, webSearchToolOutput{}, errors.New("web-search module is disabled")
			}
			return runWebSearch(ctx, s.options.WebSearch, input)
		})
		mcp.AddTool(s.mcp, &mcp.Tool{
			Name:        "web_fetch",
			Title:       "Web fetch",
			Description: "Fetch a web page by its http(s) URL and return its text (an HTML page as Markdown, with its links). A long page comes in parts: the answer says the offset to read on from.",
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: boolPointer(true)},
			InputSchema: webFetchSchema,
		}, func(ctx context.Context, _ *mcp.CallToolRequest, input WebFetchInput) (*mcp.CallToolResult, webFetchToolOutput, error) {
			if !s.enabled(ModuleWebSearch) {
				return nil, webFetchToolOutput{}, errors.New("web-search module is disabled")
			}
			return runWebFetch(ctx, s.options.WebFetch, input)
		})
	}
}

type analyzeImageToolOutput struct {
	Text string `json:"text"`
}

type generationResultInput struct {
	ID string `json:"id" jsonschema:"The id returned by generate_image or generate_video"`
}

type generationToolOutput struct {
	Status string   `json:"status"`
	ID     string   `json:"id,omitempty"`
	Text   string   `json:"text,omitempty"`
	Files  []string `json:"files,omitempty"`
}

type webSearchToolOutput struct {
	Text       string   `json:"text"`
	Provider   string   `json:"provider,omitempty"`
	Unverified bool     `json:"unverified,omitempty"`
	Attempts   []string `json:"attempts,omitempty"`
}

type webFetchToolOutput struct {
	Text       string `json:"text"`
	URL        string `json:"url,omitempty"`
	Title      string `json:"title,omitempty"`
	NextOffset int    `json:"next_offset,omitempty"`
}

func boolPointer(value bool) *bool { return &value }

func runAnalyzeImage(ctx context.Context, analyze AnalyzeImageFunc, input AnalyzeImageInput) (*mcp.CallToolResult, analyzeImageToolOutput, error) {
	if analyze == nil {
		return nil, analyzeImageToolOutput{}, errors.New("vision is not configured; run satchel setup")
	}
	input.Image = strings.TrimSpace(input.Image)
	if input.Image == "" {
		return nil, analyzeImageToolOutput{}, errors.New("analyze_image needs an image: a file path, an http(s) URL or a data URL")
	}
	result, err := analyze(ctx, input)
	if err != nil {
		return nil, analyzeImageToolOutput{}, err
	}
	if strings.TrimSpace(result.Text) == "" {
		return nil, analyzeImageToolOutput{}, errors.New("vision model returned no text")
	}
	out := analyzeImageToolOutput{Text: result.Text}
	return textResult(result.Text), out, nil
}

func (s *Server) startGeneration(ctx context.Context, req *mcp.CallToolRequest, input GenerateInput) (*mcp.CallToolResult, generationToolOutput, error) {
	if s.options.Generate == nil {
		return nil, generationToolOutput{}, errors.New("image generation is not configured; run satchel setup")
	}
	input.Prompt = strings.TrimSpace(input.Prompt)
	if input.Prompt == "" {
		return nil, generationToolOutput{}, errors.New("generate_image needs a prompt")
	}
	if input.N < 1 {
		input.N = 1
	}
	if input.N > 4 {
		input.N = 4
	}
	if s.jobs == nil {
		return nil, generationToolOutput{}, errors.New("generation service is not running")
	}
	return startMediaGeneration(ctx, s.jobs, "image", s.options.ImageOutputDir, func(ctx context.Context) (GenerationResult, error) {
		return s.options.Generate(ctx, input)
	}, progressNotifier(req))
}

func (s *Server) startVideo(ctx context.Context, req *mcp.CallToolRequest, input VideoInput) (*mcp.CallToolResult, generationToolOutput, error) {
	if s.options.GenerateVideo == nil {
		return nil, generationToolOutput{}, errors.New("video generation is not configured; run satchel setup")
	}
	input.Prompt = strings.TrimSpace(input.Prompt)
	if input.Prompt == "" {
		return nil, generationToolOutput{}, errors.New("generate_video needs a prompt")
	}
	if input.Seconds.Err != nil {
		return nil, generationToolOutput{}, input.Seconds.Err
	}
	if input.Seconds.Value < 0 || input.Seconds.Value > 15 {
		return nil, generationToolOutput{}, fmt.Errorf("seconds is a whole number from 1 to 15, not %d", input.Seconds.Value)
	}
	if s.jobs == nil {
		return nil, generationToolOutput{}, errors.New("generation service is not running")
	}
	return startMediaGeneration(ctx, s.jobs, "video", s.options.VideoOutputDir, func(ctx context.Context) (GenerationResult, error) {
		return s.options.GenerateVideo(ctx, input)
	}, progressNotifier(req))
}

func progressNotifier(req *mcp.CallToolRequest) generationProgress {
	if req == nil || req.Params == nil || req.Session == nil {
		return nil
	}
	token := req.Params.GetProgressToken()
	if token == nil {
		return nil
	}
	return func(ctx context.Context, id string, elapsed time.Duration) {
		err := req.Session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{
			ProgressToken: token,
			Progress:      elapsed.Seconds(),
			Message:       "still being made (" + id + ")",
		})
		if err != nil {
			log.Printf("satchel: progress notification failed: %v", err)
		}
	}
}

func startMediaGeneration(ctx context.Context, jobs *generationManager, kind, outputDir string, run generationRun, notify generationProgress) (*mcp.CallToolResult, generationToolOutput, error) {
	start, err := jobs.Start(ctx, kind, outputDir, run, notify)
	if err != nil {
		return nil, generationToolOutput{}, err
	}
	if start.Pending {
		out := generationToolOutput{Status: "pending", ID: start.ID}
		return textResult(stillGoingText(start.Meta, start.ID)), out, nil
	}
	out := generationToolOutput{Status: "completed", Text: start.Result.Text, Files: start.Result.Files}
	return textResult(completedGenerationText(start.Result)), out, nil
}

// stillGoingText follows Magpie internal/imagemcp/imagemcp.go (stillGoing)
// at commit 74563e10410e4e3fe3a90cad4f06fc2f5ea38707, replacing the project
// folder with Satchel's configured output directory.
func stillGoingText(meta generationMeta, id string) string {
	what := "image"
	if meta.Kind == "video" {
		what = "video"
	}
	where := "the configured output directory"
	if meta.OutputDir != "" {
		where += " " + meta.OutputDir
	}
	elapsed := int(time.Since(meta.Started) / time.Second)
	return fmt.Sprintf("The %s is still being made (%d s so far; it can take a few minutes). It goes on without this call and will be saved in %s unless path said where. Don't ask for it again: call generation_result with id %q to wait for it and get its path.\n", what, elapsed, where, id)
}

func (s *Server) waitGeneration(ctx context.Context, req *mcp.CallToolRequest, input generationResultInput) (*mcp.CallToolResult, generationToolOutput, error) {
	if strings.TrimSpace(input.ID) == "" {
		return nil, generationToolOutput{}, errors.New("generation_result needs an id")
	}
	if s.jobs == nil {
		return nil, generationToolOutput{}, errors.New("generation service is not running")
	}
	result, meta, pending, err := s.jobs.Wait(ctx, input.ID, progressNotifier(req))
	if err != nil {
		return nil, generationToolOutput{}, err
	}
	if pending {
		out := generationToolOutput{Status: "pending", ID: input.ID}
		return textResult(stillGoingText(meta, input.ID)), out, nil
	}
	out := generationToolOutput{Status: "completed", ID: input.ID, Text: result.Text, Files: result.Files}
	return textResult(completedGenerationText(result)), out, nil
}

func runWebSearch(ctx context.Context, search WebSearchFunc, input WebSearchInput) (*mcp.CallToolResult, webSearchToolOutput, error) {
	if search == nil {
		return nil, webSearchToolOutput{}, errors.New("web search is not configured; run satchel setup")
	}
	input.Query = strings.TrimSpace(input.Query)
	if input.Query == "" {
		return nil, webSearchToolOutput{}, errors.New("web_search needs a non-empty query")
	}
	if input.Count == 0 {
		input.Count = 6
	}
	if input.Count < 1 {
		input.Count = 1
	}
	if input.Count > 20 {
		input.Count = 20
	}
	if input.RecencyDays < 0 {
		input.RecencyDays = 0
	}
	if input.RecencyDays > 3650 {
		input.RecencyDays = 3650
	}
	switch contextSize := strings.ToLower(strings.TrimSpace(input.SearchContextSize)); contextSize {
	case "low", "medium", "high":
		input.SearchContextSize = contextSize
	default:
		input.SearchContextSize = ""
	}
	result, err := search(ctx, input)
	if err != nil {
		return nil, webSearchToolOutput{}, err
	}
	out := webSearchToolOutput{Text: result.Text, Provider: result.Provider, Unverified: result.Unverified, Attempts: result.Attempts}
	return textResult(result.Text), out, nil
}

func runWebFetch(ctx context.Context, fetch WebFetchFunc, input WebFetchInput) (*mcp.CallToolResult, webFetchToolOutput, error) {
	if fetch == nil {
		return nil, webFetchToolOutput{}, errors.New("web fetch is not configured; run satchel setup")
	}
	input.URL = strings.TrimSpace(input.URL)
	if input.URL == "" {
		return nil, webFetchToolOutput{}, errors.New("web_fetch needs a url")
	}
	parsed, err := url.Parse(input.URL)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		if err != nil {
			return nil, webFetchToolOutput{}, errors.New("web_fetch reads only http:// and https:// URLs, not an invalid URL")
		}
		return nil, webFetchToolOutput{}, fmt.Errorf("web_fetch reads only http:// and https:// URLs, not %s", input.URL)
	}
	if input.Offset < 0 {
		return nil, webFetchToolOutput{}, errors.New("offset can't be negative")
	}
	if input.MaxChars <= 0 {
		input.MaxChars = 20_000
	}
	input.MaxChars = min(input.MaxChars, 100_000)
	result, err := fetch(ctx, input)
	if err != nil {
		return nil, webFetchToolOutput{}, err
	}
	out := webFetchToolOutput{Text: result.Text, URL: result.URL, Title: result.Title, NextOffset: result.NextOffset}
	return textResult(result.Text), out, nil
}

func completedGenerationText(result GenerationResult) string {
	switch result.Kind {
	case "image":
		return completedImageText(result)
	case "video":
		return completedVideoText(result)
	default:
		return legacyCompletedText(result)
	}
}

// completedImageText follows Magpie internal/imagemcp/imagemcp.go at commit
// 74563e10410e4e3fe3a90cad4f06fc2f5ea38707.
func completedImageText(result GenerationResult) string {
	var b strings.Builder
	if len(result.Files) == 0 {
		b.WriteString("Generation completed without a saved file.")
	} else {
		fmt.Fprintf(&b, "Generated with %s, saved to:\n", result.Model)
		for _, path := range result.Files {
			fmt.Fprintf(&b, "- %s\n", path)
		}
		b.WriteString(PixelsSaid(result.Pixels, result.Tier))
	}
	for _, reason := range result.NotSaved {
		fmt.Fprintf(&b, "Not saved: %s\n", reason)
	}
	if result.RevisedPrompt != "" {
		fmt.Fprintf(&b, "The model drew from this prompt: %s\n", result.RevisedPrompt)
	}
	if text := strings.TrimSpace(result.Text); text != "" {
		fmt.Fprintf(&b, "The model said: %s\n", text)
	}
	return b.String()
}

// completedVideoText follows Magpie internal/imagemcp/imagemcp.go at commit
// 74563e10410e4e3fe3a90cad4f06fc2f5ea38707.
func completedVideoText(result GenerationResult) string {
	if len(result.Files) == 0 {
		return "Generation completed without a saved file."
	}
	length := ""
	if result.Seconds > 0 {
		length = strconv.Itoa(result.Seconds) + "-second "
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Generated a %svideo with %s, saved to:\n", length, result.Model)
	for _, path := range result.Files {
		fmt.Fprintf(&b, "- %s\n", path)
	}
	if text := strings.TrimSpace(result.Text); text != "" {
		fmt.Fprintf(&b, "The model said: %s\n", text)
	}
	return b.String()
}

func legacyCompletedText(result GenerationResult) string {
	var b strings.Builder
	if strings.TrimSpace(result.Text) != "" {
		b.WriteString(strings.TrimSpace(result.Text))
		b.WriteString("\n\n")
	}
	if len(result.Files) == 0 {
		b.WriteString("Generation completed without a saved file.")
		return b.String()
	}
	b.WriteString("Generated ")
	b.WriteString(strconv.Itoa(len(result.Files)))
	b.WriteString(" file(s):")
	for _, path := range result.Files {
		b.WriteString("\n- ")
		b.WriteString(path)
	}
	return b.String()
}

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}
