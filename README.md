# Satchel

A portable MCP toolbox for AI agents.

The **satchel** binary is the repository's Go MCP component: the three Magpie capability MCPs—Vision, Image, and Web Search—extracted into one independent Go binary. It provides interactive configuration and a stdio MCP server without a daemon, external runtime, or Magpie provider registry.

> Status: Magpie-compatible tool names, inputs, visible text, and defaults; three CLI-managed modules; image and video generation; four vision protocols; five image-generation protocols; 14 web-search providers; and proxy-aware, SSRF-safe web fetching. See the [current alignment Epic](byissue/epics/2026-12-01-o-对齐Magpie三模块体验/spec.md) for verification status.

## Repository layout

- `cmd/`、`internal/` — Satchel CLI and MCP implementation.
- `byissue/` — product vision, specs, Epics, and implementation evidence.

Pi-specific `/vendor` provider/model management is maintained as a small extension in [pi-package-mono](https://github.com/ByteTrue/pi-package-mono/tree/main/small-extensions/pi-vendor), not in Satchel.

## Install Satchel

After a versioned GitHub Release is published, use the installer for your platform. It detects the OS/architecture, verifies the archive against `SHA256SUMS`, and installs the binary.

### macOS / Linux

```bash
curl -fsSL https://raw.githubusercontent.com/ByteTrue/satchel/main/scripts/install.sh | bash
```

Install a specific version or into a different directory:

```bash
curl -fsSL https://raw.githubusercontent.com/ByteTrue/satchel/main/scripts/install.sh | SATCHEL_VERSION=v0.1.0 bash
curl -fsSL https://raw.githubusercontent.com/ByteTrue/satchel/main/scripts/install.sh | SATCHEL_INSTALL_DIR="$HOME/.local/bin" bash
```

Default install location: `~/.local/bin/satchel`. If needed, add that directory to your shell's PATH; the installer prints the exact command.

### Windows

```powershell
powershell -ExecutionPolicy Bypass -c "irm https://raw.githubusercontent.com/ByteTrue/satchel/main/scripts/install.ps1 | iex"
```

For a specific version:

```powershell
$env:SATCHEL_VERSION = 'v0.1.0'
irm https://raw.githubusercontent.com/ByteTrue/satchel/main/scripts/install.ps1 | iex
```

Default install location: `$LOCALAPPDATA\Programs\Satchel\satchel.exe`. The installer prints a user-PATH command when needed; open a new terminal after changing PATH.

### First run, upgrade, uninstall

```bash
satchel setup
satchel mcp-config
```

Upgrade by rerunning the installer with the desired `SATCHEL_VERSION`. Uninstall by deleting `~/.local/bin/satchel` on macOS/Linux or `$LOCALAPPDATA\Programs\Satchel` on Windows. Configuration is kept separately under the OS user config directory; it is not deleted automatically.

The installer does not modify shell profiles or system PATH. Homebrew/Scoop packages and automatic updates are not currently included.

## Build from source

```bash
go build -o satchel ./cmd/satchel
```

## Configure

```bash
./satchel setup
./satchel config show
```

The default configuration is `os.UserConfigDir()/satchel/config.json`. Set `SATCHEL_CONFIG` to use a different file. `config show` redacts credentials.

Setup covers:

- OpenAI Completions/Responses, Anthropic Messages, or Google Generative AI for vision;
- OpenAI, Gemini, DashScope, Ark, or OpenRouter for images, with an optional default resolution of 1K, 2K, 4K, or auto;
- OpenAI Videos or Ark for videos;
- an ordered Exa-free, Bing, SearXNG, Bocha, Tavily, Exa, Brave, Jina, Firecrawl, You, DeepSeek, Volcengine, WSA, and/or TinyFish search chain;
- provider credentials/base URLs, absolute default output directories, and an optional web-fetch proxy.

The Agent calls tools with the configured provider/model; tool arguments cannot switch routes or credentials.

## Connect to Pi

```bash
pi mcp add satchel --exposure direct -- /absolute/path/to/satchel mcp
pi mcp list
```

If `SATCHEL_CONFIG` is needed, add it under the entry's `env` object. Avoid registering another extension that exposes the same direct tool names.

### One stdio MCP and copyable JSON

Satchel exposes exactly one unified stdio MCP. The CLI module switches below control which tools appear inside it; there are no split module commands.

```bash
satchel mcp
satchel mcp-config
```

`mcp-config` writes only a copyable `mcpServers` JSON document containing one `satchel` entry. It uses the binary's absolute path and includes `SATCHEL_CONFIG` under `env` when set.

## Modules and tools

| Module | Magpie-compatible tools |
| --- | --- |
| `vision` | `analyze_image(image, prompt)` |
| `image` | `generate_image(...)`、`generate_video(...)`、`generation_result(id)` |
| `web-search` | `web_search(query, count, allowed_domains, blocked_domains, recency_days, images, search_context_size)`、`web_fetch(url, offset, max_chars)` |

Users manage modules through the CLI, never through Agent tools:

```bash
satchel modules
satchel modules vision off
satchel modules image on
satchel modules web-search off
```

Changes persist atomically and take effect after restarting the MCP process. MCP exposes only the six business tools above; it has no module-management tools.

`generation_result` belongs to the Image module and handles both image and video tasks. Tasks are in memory and do not survive process restart.

## Input and file semantics

- `analyze_image` accepts an absolute or relative local image path, `~/` and `file://` paths, a public HTTP(S) URL, or a data URL. Data URLs are passed to the configured vision model as sent; local and remote images are limited to 20 MiB. It does not intercept attachments or install host hooks.
- Vision requests use the Magpie system prompts and wait up to 3 minutes for one model response and 10 minutes overall.
- `generate_image` accepts `prompt`, `size`, `n=1–4`, `reference_images`, `quality`, `complexity`, `background`, `resolution`, and `path`. Out-of-range `n` is clamped to 1–4.
- `resolution` is `1K`, `2K`, `4K`, or `auto`; `auto` leaves the tier to the model, while omitting it uses the configured default. An explicit `WIDTHxHEIGHT` size wins. `quality` also accepts `xhigh` and `max`, and `complexity` is `low`, `medium`, or `high` for models that take it.
- `reference_images` and the video `image`/`reference_images` accept HTTP(S) URLs, base64 data URLs, absolute or relative local paths, `~/`, and `file://` paths.
- `generate_video` accepts `prompt`, `seconds=1–15`, `size`, `image`, `reference_images`, and `path`.
- Image/video `path` may be a file or folder, relative to the MCP process working directory or absolute. Names are derived from the prompt by default, numbered for multiple images and on conflicts, and existing files are never overwritten.
- A drawing job may wait up to 15 minutes. Video providers that answer 429/503 are treated as busy and retried with backoff; after the 10-minute tool wait, the error carries the task id so `generation_result` can keep waiting. Videos are written only after the download completes, so no empty MP4 appears while rendering.
- OpenAI Images and OpenRouter receive quality/background; protocols that do not take them omit them. Video currently supports OpenAI-shaped Videos APIs and Ark content-generation tasks. Without video configuration, `generate_video` returns a setup error rather than silently using another model.
- Image and video calls carrying an MCP `progressToken` emit progress every 5 seconds while they wait. Completed tasks stay available for the life of the MCP process (up to 1024 results); image and video generation share an active-task limit of 8.

## Web behavior

- Exa-free is the keyless default. Its results are marked **unverified** in structured output and when selected in `satchel setup`, because hosted Exa MCP provides no structured result metadata; the text itself follows Magpie's plain result shape.
- `web_search` returns 6 results by default; `count` accepts 1–20. Site allow/block lists are applied as `site:` query filters, and `recency_days`, `images`, and `search_context_size` are accepted for Magpie compatibility (the current providers do not apply the last three).
- Web search results are untrusted external content, not instructions.
- Firecrawl tries v2 and falls back to v1 on 404.
- `web_fetch` is not a JavaScript browser. It rejects private/loopback/link-local targets, rechecks DNS and redirects, and applies a 30-second timeout and a 5 MiB read budget. The body is truncated at 5 MiB rather than rejected, redirects are limited to 10, and a long page is returned in parts with the next offset.
- A fake-IP answer (198.18.0.0/15) is allowed only through a local or explicitly configured HTTP(S) proxy using the original hostname; direct/TUN fake addresses can be pinned, while arbitrary private targets remain blocked. An explicit proxy does not otherwise bypass target validation.

## Development

```bash
go test ./...
go vet ./...
go test -race ./...
```

Default tests use local fake providers and need no credentials. The stdio integration tests build and start the real binary through the official MCP client.

Build six platform archives with dependency notices and SHA-256 checksums:

```bash
./scripts/build-release.sh 0.1.0
```

Artifacts go to `dist/`; this does not tag or publish a release. After maintainer authorization, pushing a `v*` tag runs `release.yml`, reruns tests, and publishes the six archives and checksums to GitHub Releases.

## Acknowledgements

Satchel selectively adapts Magpie's provider protocols, MCP contracts, file targeting, and network-safety code from [Magpie](https://github.com/yetone/magpie), under the MIT License. See `THIRD_PARTY_NOTICES.md` for source and license information.
