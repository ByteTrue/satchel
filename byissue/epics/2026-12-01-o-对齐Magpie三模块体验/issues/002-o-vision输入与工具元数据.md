---
kind: issue
title: "Vision 输入与工具元数据"
type: feature
created: 2026-12-01
---

# Vision 输入与工具元数据

## 目标与范围

对齐 analyze_image 的输入接受范围、tools/list 元数据与可行动错误文案。

- 输入接受：绝对路径、相对 MCP 进程 cwd 的路径、~/、file://、http(s) URL、data URL。
- 相对路径只在 stdio 入口按 cwd 转绝对；协议层始终收到绝对路径或 URL。
- 本地文件上限 20 MiB。
- data URL 按 Magpie 规则：必须以 data:image/ 开头，且前 64 个字符内含 ;base64,；通过后原样透传，不再解 base64、查魔数或重写 MIME。整体仍受 MCP 请求体上限约束。
- http(s) 继续走 Satchel 的下载器与 SSRF、重定向、4 MiB 和超时预算；本 Issue 不改为把 URL 原样交给 provider。
- 补 title “Analyze image”、annotations {readOnlyHint:true, openWorldHint:false}、image 与 prompt 的 description、initialize instructions。
- 空 image 文案改为 “analyze_image needs an image: a file path, an http(s) URL or a data URL”。
- 模块关闭文案改为提示运行 satchel modules vision on 并重启 MCP。

Magpie schema（internal/gateway/vision_mcp.go:49-58）：

- image: “The image: an absolute path to an image file on this computer (PNG, JPEG, GIF or WebP), an http(s) URL, or a data URL (data:image/png;base64,...).”
- prompt: “What to find out about the image. Without it the image is described in full: its text transcribed, its layout, charts and diagrams.”

Magpie 工具描述： “Looks at an image and answers in text: what the prompt asks of it, or, with no prompt, a full description with all its text transcribed. Use it to read screenshots, error dialogs, charts, diagrams and photos when you can't see images yourself.”

Magpie initialize instructions： “analyze_image looks at an image with the model magpie describes images with (Settings → Models → Image recognition) and answers in text: for a model or agent that can't see images, or to read a screenshot, chart or diagram.”

## 实现要点

- internal/vision/input.go：去掉“必须绝对路径”的拒绝；统一解析顺序为 ~/ 展开、file:// 剥前缀、绝对/相对路径、http(s)、data URL。
- 相对路径由 internal/mcpserver 或 stdio 入口按 os.Getwd 转绝对；不要在每个协议构造器里重复解析。
- ~/ 只展开当前用户 home；file:// 只接受本地路径，拒绝 host 或非空 authority。
- data URL 只做前缀检查，保留原始字符串；总大小由 MCP body limit 控制，不再单独 20 MiB 解码预算。
- 本地文件仍检查存在、普通文件、大小 20 MiB；是否保留魔数校验按 Magpie 的 DetectContentType 行为，至少放行 PNG/JPEG/GIF/WebP。
- internal/mcpserver/server.go：注册工具时补 Title、Annotations、Description；initialize 返回 instructions。
- 模块关闭错误： “vision module is disabled; run satchel modules vision on and restart the MCP process”。

## 质量与验证

- 表驱动覆盖：绝对路径、相对路径、~/、file://、http(s)、data:image/png;base64、data:image/jpeg;base64、伪造前缀、非 image data URL、空 image。
- 相对路径用例在不同 cwd 下运行，断言传给协议的是绝对路径。
- tools/list 快照断言 title、annotations、description、参数 description、required。
- 空 image 与模块关闭文案逐字断言。
- 全量 go test ./...、go vet；网络用例全部 httptest，不依赖外网。

## 执行记录

实现（2026-12-01）：

- internal/vision/input.go：接受绝对路径、相对 cwd 路径、~/、file://、http(s)、data URL；本地文件仍限制 20 MiB 并校验 PNG/JPEG/GIF/WebP 魔数。
- data URL 只检查 data:image/ 前缀与首 64 字符内的 ;base64,，保留原始字符串交给 provider，不再解码、嗅探魔数或重写 MIME；总大小由 stdio body limit 控制，不另设 20 MiB 预算。
- 审查修复：本地路径统一经 internal/localfile，file:// 的非空 host/authority 被拒绝，避免 Windows UNC/SMB 认证面。
- internal/mcpserver/server.go：补 Analyze image 标题、工具描述、readOnlyHint=true/openWorldHint=false、image/prompt 参数 description、initialize instructions；空 image 与 disabled 文案改为可行动文本。
- 测试：TestAnalyzeInputForms 断言 data URL 原样透传；TestAnalyzeDataURLPassesThroughUnchanged 覆盖非法 base64 与错误魔数；TestAnalyzeAcceptsRelativeFileAndHomePaths 覆盖相对路径、file://、~/；tools/list 断言 title、annotations、description、参数 description 与 instructions。

审查修复后验证（2026-12-02）：

- `gofmt -l .` 无输出。
- `go test ./... -count=1` 通过。
- `go vet ./...` 通过。
- `go test -race ./... -count=1` 通过。
- 网络用例全部 httptest，未调用真实 provider；Issue 保持 -o-，未关闭。

## 关闭结论

未关闭。
