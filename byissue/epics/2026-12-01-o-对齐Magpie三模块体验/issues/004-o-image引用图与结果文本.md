---
kind: issue
title: "Image 引用图与结果文本"
type: feature
created: 2026-12-01
---

# Image 引用图与结果文本

## 目标与范围

对齐引用图输入形态、成功结果文本、20 秒 pending 文本，以及 generation_result 的输出。

- reference_images 接受 http(s)、data:、file://、~/、相对 MCP 进程 cwd 的路径；图片与视频共用同一套解析。
- 图片成功文本按 Magpie：模型名、保存路径、像素、模型改写后的 prompt、模型文本、未保存项。
- 视频成功文本按 Magpie：时长、模型、保存路径。
- 20 秒未完成返回纯文本，含已用时、默认输出目录、任务 id、不要重复生成的提示；结构化字段继续保留，供程序读取。
- generation_result 返回与首次完成相同的文本，并继续支持 pending。

## 成功文本参考

Magpie 图片（internal/imagemcp/imagemcp.go:624-636）：

    Generated with <model>, saved to:
    - <path>
    <pixels line>
    Not saved: <reason>
    The model drew from this prompt: <revised prompt>
    The model said: <text>

像素行用 Magpie 的 PixelsSaid 语义：写出实际像素，并在请求过 tier/比例时说明对应关系。没有 Not saved、revised prompt、模型文本时省略对应行。

Magpie 视频（internal/imagemcp/imagemcp.go:1094）：

    Generated a <n>-second video with <model>, saved to:
    - <path>

seconds 为空时省略 “<n>-second ”。

Magpie pending（internal/imagemcp/imagemcp.go:232-238）：

    The <image|video> is still being made (<n> s so far; it can take a few minutes). It goes on without this call and will be saved in the project (<folder>/ unless path said where). Don't ask for it again: call generation_result with id "<id>" to wait for it and get its path.

Satchel 不把文件写到项目目录，因此把 “the project (<folder>/ unless path said where)” 改为 “the configured output directory <dir> unless path said where”。其余措辞保持一致。

## 实现要点

- 新增一个引用图解析器，供 internal/imagegen 与 internal/video 共用：返回字节、MIME、来源描述；data URL 解码后作为上传字节；file:// 与 ~/ 先转本地路径；相对路径按 cwd 转绝对。
- 保留现有大小上限与永不覆盖；data URL 解码后仍受引用图大小预算约束。
- provider 需要 URL 的场景，把 data URL 原样传入或转 data URL；需要 multipart 的场景用解码字节。
- 成功结果由 imagegen/video 返回结构化 GenerationResult 后，由 mcpserver 渲染文本；文本与结构化字段同时存在。
- pending 文本由 generation manager 生成，使用配置中的默认输出目录；不要让 agent 误以为文件在项目里。
- generation_result 对图片与视频使用同一套渲染函数。

## 质量与验证

- 引用图表驱动：http(s)、data:image/png、data:image/jpeg、file://、~/、相对路径、非法 data URL、超限文件。
- 图片成功文本：多文件、部分失败、revised prompt、模型文本、无文本；断言路径与像素行。
- 视频成功文本：有/无 seconds；断言模型与路径。
- pending 文本：20 秒边界、默认目录、id、path 指定目录；断言“不要重复生成”。
- 全量 go test ./...、go vet；真实 provider 只声明实际跑过的。

## 执行记录

已实现（2026-12-01）：

- 新增 internal/localfile：`Resolve(value string) (string, error)` 统一处理 `file://`、`~`/`~/` 与相对 cwd 路径；file:// 的非空 host/userinfo 被拒绝，避免 Windows UNC/SMB 认证面；空路径报 "local path is empty"。imagegen、video 与 cli 的引用图/首帧解析均改用它。
- internal/imagegen/loadReferences 现接受本地路径（绝对/相对/~/file://）、HTTP(S) 与 base64 data URL。data URL 新增 `dataURLReference`：要求 `;base64` 后缀与 `image/` 声明，解码后受引用图大小上限约束，并按字节嗅探 PNG/JPEG/GIF/WebP；非法 base64、非图片 MIME、坏字节分别报错。原有 HTTP(S) 下载器与 SSRF 防护保持不变。
- internal/video/loadReference 同样接受 file://、~/ 与相对路径；未知 scheme 仍报原错误，data: 与 HTTP(S) 分支不变。imagegen 与 video 的本地引用图在 open 前先 stat，FIFO/非普通文件立即拒绝，不能卡住生成 goroutine。
- internal/cli/resolveMediaPaths 改为 localfile.Resolve，空值、http(s)、data: 原样保留；用于图片引用图、视频首帧与视频引用图。
- GenerationResult 扩展为 Kind/Text/Files/Model/Pixels/Tier/RevisedPrompt/NotSaved/Seconds；mcpserver 新增导出 `PixelsOf(data []byte) string` 与 `PixelsSaid(sizes []string, tier string) string`，逐字复刻 Magpie draw_tier 的像素行语义（WebP 因不引入新依赖暂不解析）。
- 完成文本由 mcpserver 渲染：图片 `Generated with <model>, saved to:` + 路径 + 像素行 + 各 `Not saved:` + revised prompt + `The model said:`；视频 `Generated a <n>-second video with <model>, saved to:`，Seconds 为 0 时省略时长；Kind 为空时保留旧文本以兼容既有调用。
- pending 文本改为 Magpie stillGoing 措辞，并把 project 改为 “the configured output directory <dir>”；generation manager 的 job 记录 Kind/OutputDir/Started，首次 pending 与 generation_result pending 共用同一渲染。结构化 {status,id} 保留。
- internal/cli 的 RunMCP 解析图片与视频默认输出目录传入 Options；generateImage 返回像素、tier、首个 revised prompt 与部分保存失败原因；generateVideo 返回模型与 seconds。cli 不再把 revised prompt 拼进 Text。

测试：

- internal/localfile：绝对、相对、~/、file://、空路径；file://localhost/其他 host/userinfo 被拒绝。
- internal/imagegen：本地四种引用图形态、非法 data URL；原相对路径拒绝改为“文件不存在”。
- internal/video：file://、~/、相对引用图；缺失相对路径报 stat 错误；FIFO 不被 open 阻塞。
- internal/mcpserver：图片/视频成功文本逐字断言（含/不含 seconds）、像素行、Not saved、revised、model said、pending 文案；generation manager 测试适配新的 job 元数据。
- 通过：`go test ./internal/localfile ./internal/imagegen ./internal/video ./internal/mcpserver ./internal/cli`。

审查修复后验证（2026-12-02）：`gofmt -l .` 无输出；`go test ./... -count=1`、`go vet ./...`、`go test -race ./... -count=1` 全部通过。真实 provider 未运行；Issue 保持 -o-，未关闭。

## 关闭结论

未关闭。
