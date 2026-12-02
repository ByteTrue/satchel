# Third-Party Notices

## Magpie

Selected provider protocol, image handling, text formatting, and network-safety code is copied or adapted from Magpie:

- Upstream: https://github.com/yetone/magpie
- Initial extraction baseline: `4534561f6bb8f8353a67801fbe864a6502517022`
- 2026-12-01 alignment baseline: `74563e10410e4e3fe3a90cad4f06fc2f5ea38707`
- License: MIT
- Copyright: Copyright (c) 2026 yetone

Upstream files whose code, prompts, tool metadata, or visible text are represented:

- Vision: `internal/gateway/vision.go`, `internal/gateway/vision_mcp.go`, `internal/gateway/chat.go`, `internal/gateway/responses.go`, `internal/gateway/anthropic.go`, `internal/gateway/gemini.go`, `internal/provider/gemini_api.go`.
- Image and video: `internal/gateway/image_mcp.go`, `internal/gateway/draw.go`, `internal/gateway/draw_tier.go`, `internal/gateway/draw_volcengine.go`, `internal/gateway/draw_dashscope.go`, `internal/gateway/video.go`, `internal/imagemcp/imagemcp.go`.
- Web search and fetch: `internal/gateway/search_api.go`, `internal/gateway/search_mcp.go`, `internal/gateway/searchopts.go`, `internal/gateway/search_fetch.go`, `internal/provider/search_api.go`.
- Network safety: `internal/gateway/image_fetch_guard.go`, `internal/netguard/netguard.go`.

The 2026-12-01 alignment baseline added or updated, among other things, the two vision system prompts, image resolution/complexity metadata and tier mapping, Ark/DashScope/OpenRouter/Gemini payload fields, image/video result and pending text, video busy backoff and resumability, web search count/scope and `pagesSaid` text, the You/DeepSeek/Volcengine/WSA/TinyFish search protocols, fake-IP proxy handling, and MCP progress notifications. Local adaptations live in `internal/vision`, `internal/imagegen`, `internal/video`, `internal/websearch`, `internal/webfetch`, `internal/netguard`, `internal/localfile`, `internal/mcpserver`, and the corresponding `internal/cli` adapters.

Copied source files identify their upstream paths. Modifications replace Magpie's gateway/provider registry with Satchel's narrow configuration and HTTP boundaries.

The following license must accompany copied or substantially adapted portions:

```text
MIT License

Copyright (c) 2026 yetone

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

Go module dependencies retain their own licenses. Release packaging must include the notices required by the final dependency set; this file currently records source reuse, not a completed release bill of materials.
