---
kind: issue
title: "Vision 请求形状与超时"
type: feature
created: 2026-12-01
---

# Vision 请求形状与超时

## 目标与范围

让 analyze_image 发给模型的请求形状与 Magpie 一致，并把等待预算从 55 秒放宽到 Magpie 的 3 分钟单次、10 分钟整次。

- 无 prompt：system 消息为 visionSystem，user 文本为 “Describe this image.”。
- 有 prompt：system 消息为 visionAskSystem，user 文本为 prompt。
- 四种协议都发 system，且 text 在 image 前。
- OpenAI chat/responses 与 Gemini 发 4096 输出上限；Anthropic 保持 4096。
- 单次 HTTP 请求 3 分钟，整次 analyze_image 10 分钟。
- Satchel 没有 effort 配置，本 Issue 不新增 effort 参数，也不发 reasoning_effort。

Magpie 原文（internal/gateway/vision.go:60-68，基线未改）：

> You describe images for an AI model that cannot see them. It will answer the user from your description alone, so leave nothing out that it may need.
> - Transcribe all text exactly as written, keeping its layout: code, terminal output, error messages, logs, UI labels, menus, file names, numbers.
> - For a screenshot of an app or page: which app or page it is, its layout, and the state of what is on it (selected, disabled, checked, highlighted, error states).
> - For a chart or table: its kind, axes and labels, and every value you can read.
> - For a diagram: its elements and how they are connected.
> - For a photo or drawing: what it shows, with the details that matter.
> Describe only what is there. Don't guess at what can't be read, say it can't be read. Don't answer questions or give advice. No preamble.

Magpie 原文（internal/gateway/vision_mcp.go:39-45，基线未改）：

> You look at an image for an AI agent that cannot see it, and answer what it asks about the image from what the image shows.
> - Transcribe text exactly as written wherever the answer needs it: code, terminal output, error messages, UI labels, numbers.
> - Say so when what is asked can't be read or isn't in the image; don't guess.
> No preamble.

## 实现要点

- internal/vision/protocols.go：
  - buildChatRequest：messages 顺序为 system、user；user content 顺序为 text、image_url；带 max_tokens 4096。
  - buildResponsesRequest：用 instructions 承载 system（或等价 system 消息）；input 顺序为 input_text、input_image；带 max_output_tokens 4096。
  - buildAnthropicRequest：顶层 system；content 顺序改为 text、image；max_tokens 保持 4096。
  - buildGeminiRequest：systemInstruction；parts 顺序改为 text、inlineData；generationConfig.maxOutputTokens 4096。
- internal/vision/vision.go：删除 requestTimeout = 55s；单次请求 3 分钟，入口用 10 分钟 context。http.go 与 input.go 的 55 秒引用一并清理。
- 无 prompt 的判断仍以 prompt 是否为空为准；不要再把 defaultQuestion 塞进 user 来模拟默认问题。
- system 提示词逐字复制 Magpie，并在文件头注释记录 upstream 路径与基线 commit 4534561f6bb8f8353a67801fbe864a6502517022。

## 质量与验证

- httptest 捕获四种协议的请求体，断言 system 角色或字段、消息顺序、text/image 顺序、4096 上限。
- 无 prompt 与有 prompt 两组用例，断言分别使用 visionSystem 与 visionAskSystem，且 user 文本正确。
- 用延迟超过 55 秒、低于 3 分钟的假 provider 证明旧超时已移除；用超过 10 分钟的假 provider 证明整次调用会结束。
- 全量 go test ./...、go vet，相关包 go test -race。
- 不跑真实凭据；真实 provider 只在用户要求时单独声明。

## 执行记录

实现（2026-12-01）：

- internal/vision/vision.go：新增逐字复制自 Magpie 的 visionSystem、visionAskSystem；无 prompt 时 system=visionSystem、user=“Describe this image.”，有 prompt 时 system=visionAskSystem、user=prompt。
- internal/vision/protocols.go：四种协议均先 text 后 image；chat 增加 system 消息与 max_tokens=4096；responses 增加 instructions 与 max_output_tokens=4096；anthropic 增加顶层 system；gemini 增加 systemInstruction 与 generationConfig.maxOutputTokens=4096。
- internal/vision/vision.go：单次请求 3 分钟、整次调用 10 分钟；删除 55 秒常量。为便于测试，两个时长是包级变量。
- 测试：TestProtocolGolden 覆盖四种协议的有/无 prompt 形状；TestVisionTimeouts 用短时长证明单次与整次预算都会生效。

审查修复后验证（2026-12-02）：

- `gofmt -l .` 无输出。
- `go test ./... -count=1` 通过。
- `go vet ./...` 通过。
- `go test -race ./... -count=1` 通过。
- 未调用真实 provider；Issue 保持 -o-，未关闭。

## 关闭结论

未关闭。
