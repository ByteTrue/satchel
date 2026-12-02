---
kind: issue
title: "Image provider 协议与分辨率"
type: feature
created: 2026-12-01
---

# Image provider 协议与分辨率

## 目标与范围

让 Satchel 的五个图片 API 在 payload 与分辨率语义上与 Magpie 对齐，并修掉会改变输出内容或产生水印的差异。

- Ark 图片：watermark:false、response_format:"b64_json"、不发 n、每张一次请求。
- DashScope：size 用 WIDTHxHEIGHT，分隔符为 x；parameters 带 watermark:false；n 仅在大于 1 时发送。
- OpenRouter：input_references 每项带 type:"image_url" 与 image_url.url；size 转 aspect_ratio；有 tier 时带 resolution（Magpie 源码是顶层 resolution，不是 image_config.image_size）。
- Gemini：有 tier 时发 imageConfig.imageSize；收集非 thought 文本并作为模型文本返回。
- quality/background：按 provider 能力传递；不支持的 provider 省略，不再一律报错。
- resolution：按 Magpie 的 ImageTier、AskedTier、drawTiered 语义落到各 provider；vendor 400 时去掉 tier 重试一次；显式 WIDTHxHEIGHT 优先。
- 图片绘制任务上限 15 分钟。

## 分辨率语义

- auto 表示不指定 tier，由模型决定。
- 1K/2K/4K 表示长边 1024/2048/4096，保持 size 的比例；size 是 WIDTHxHEIGHT 时以显式像素为准，tier 只作为提示。
- size 为空或比例时，若 resolution=auto，使用配置中的分辨率；配置也为空则 auto。
- 非法 resolution 返回 Magpie 文案： “resolution is 1K, 2K or 4K (or auto for the model's own), not %q”。
- 各 provider 落点参考 Magpie internal/gateway/draw_tier.go 与 draw_*.go：
  - Gemini：imageConfig.imageSize。
  - OpenRouter：顶层 resolution，配 aspect_ratio。
  - Ark Seedream：tier 或该比例在该 tier 的 WIDTHxHEIGHT。
  - OpenAI GPT Image 2+：WIDTHxHEIGHT，限制在 3840px 边与 8,294,400 像素内。
  - 老 GPT Image/DALL·E、DashScope 若不支持 tier，按 Magpie 的行为省略或使用显式像素，不伪造支持。
- vendor 返回 400 且错误与 tier 相关时，去掉 tier 重试一次；重试仍失败则返回原错误。

## 实现要点

- internal/imagegen/imagegen.go：删除“非 OpenAI 带 quality/background 直接报错”；改成按 provider 能力表传递或省略。
- internal/imagegen/providers.go：按上面的 Ark、DashScope、OpenRouter 字段修正。
- internal/imagegen/gemini.go：读 imageConfig.imageSize；解析 candidates 中的非 thought 文本，放入 GenerationResult.Text。
- Ark 多图：n>1 时循环请求，每张一次，合并结果与部分失败；不要在一次请求里发 n。
- 15 分钟上限放在绘制任务层，provider 单次请求仍可更短；超时错误要能说明是绘制上限。
- 所有新字段复制 Magpie 的命名与大小写；在文件头记录 upstream 路径与基线 commit。

## 质量与验证

- 每个 provider 一个 httptest，断言方法、路径、header、JSON 字段：Ark 的 watermark/response_format/无 n、DashScope 的 size/watermark/n、OpenRouter 的 type/aspect_ratio/image_size、Gemini 的 imageSize 与文本。
- resolution 表驱动：auto、1K、2K、4K、非法值、WIDTHxHEIGHT 与比例组合；断言最终 payload。
- 400 去 tier 重试：第一次 400、第二次 200，断言只重试一次且 tier 被移除。
- quality/background 在支持与不支持 provider 上的行为；不得再出现 blanket error。
- 全量 go test ./...、go vet；真实 provider 只声明实际跑过的。

## 执行记录

已实现（基于 Magpie commit 74563e10410e4e3fe3a90cad4f06fc2f5ea38707）：

- 新增 internal/imagegen/tier.go：ImageTier/AskedTier、tierPixels、aspectOf、imageSizeOf、Seedream 档位表与 seedreamSize、OpenAI images size。显式 WIDTHxHEIGHT 会清掉 tier；size 写 4K 时当 tier；size 为空/比例时用配置默认。
- internal/imagegen/imagegen.go：Request 增加未导出的 tier，Generate 先校验 resolution；删除非 OpenAI 的 quality/background 直接报错；绘制上限改为 15 分钟；HTTP 非 2xx 保留状态码，tier 遇 400/422 去掉 tier 重试一次（失败返回原错误）；Image 增加 Text；超时错误统一为 "image generation took longer than 15 minutes"。
- 审查修复：CLI 已用 ImageTier 解析 auto 与默认值，Generate 信任解析后的 Resolution，不再从 Size 二次推导；因此 resolution=auto、size=4K 不会返回 4K tier。tierRefused 保持 Magpie 实际的 400/422 策略（Issue 原文写“仅 400 且与 tier 相关”，以 Magpie 基线行为为准）。
- OpenAI：size 走 openAIImagesSize，JSON 与 multipart 都带 complexity；GPT Image 2+ 按 3840 边/8,294,400 像素限制，DALL·E 与 gpt-image-1 保留显式 size。
- Ark：watermark:false、response_format:"b64_json"、不发 n；按 N 并发请求，每请求一张，合并可用结果，全部失败才返回首个错误；Seedream 用 seedreamSize。
- DashScope：size 转 WIDTH*HEIGHT，比例报 Magpie 原文；parameters 恒带 watermark:false，n 仅 >1，size 为空不发。
- OpenRouter：input_references 带 type:"image_url"；像素/比例转 aspect_ratio，tier 用顶层 resolution；quality/background 透传。Issue 原文写的 image_config.image_size 与 Magpie 源码不符，按源码实现并在此记录。
- Gemini：有 tier（或由像素 size 推导）且模型接受时发 imageConfig.imageSize；收集非 thought 文本放入 Image.Text；imageConfig 同时保留 aspectRatio。
- internal/cli/mcp.go：先用 ImageTier(input.Resolution, input.Size, route.Resolution) 定 tier，再传给 imagegen；GenerationResult.Tier 用解析后的值，Text 用首个非空模型文本。

验证：gofmt；测试覆盖 DashScope/Ark/OpenRouter/Gemini 的 payload、Ark 每图一请求、DashScope 单图不发 n、OpenRouter 的 type/aspect_ratio/resolution 与 quality/background、Gemini imageSize 与文本、resolution 表、auto+size=4K 不带 tier、400/422 只重试一次、15 分钟超时文案。未调用真实 provider。审查修复后 `go test ./... -count=1`、`go vet ./...`、`go test -race ./... -count=1` 全部通过；Issue 保持 -o-，未关闭。

## 关闭结论

未关闭。
