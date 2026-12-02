---
kind: epic
title: "对齐 Magpie 三模块体验"
created: 2026-12-01
---

# 对齐 Magpie 三模块体验

## 要改变什么

2026-12-01 的漂移审计发现：Satchel 的工具名与主参数已经对齐，但 Vision、Image、Web Search 在 schema、请求形状、超时、输入接受范围、成功与失败文本、provider payload、抓取防护上仍有系统性差异。本 Epic 以 Magpie HEAD 74563e1 的 stdio 面为基准，把“同名工具”推进到“同一句话调用得到同一形状的 schema、同一请求、同一文本、同一文件语义”。

范围是审计 Note 的 P0–P2，加上 Magpie 侧缺失的五个搜索 provider。安全收紧按用户 2026-12-01 的决定放宽：相对路径、~/、file://、引用图 data: URL、web_fetch 截断而非报错、fake-IP 代理。放宽不等于取消 SSRF、重定向、超时、大小和凭据保护；这些继续按 Project Spec 执行。

不引入 Magpie 网关、账号体系或 HTTP MCP；不改变 Satchel 的单二进制、stdio、用户 CLI 管理边界。

## 基准与证据

- Satchel 起点：5fad7c6。
- Magpie：74563e10410e4e3fe3a90cad4f06fc2f5ea38707（v0.1.5281，2026-12-01）。
- 逐项文件与行号、A/B/C/D 分类、未验证项：byissue/notes/magpie-drift-2026-12.md。
- 每个 Issue 的验收都以同一组 tools/list 与 tools/call 对比为准；默认测试不依赖真实凭据或网络。

## 工具面

| 模块 | 工具 | 本次新增或对齐的重点 |
| --- | --- | --- |
| vision | analyze_image | system+user 请求形状、3 分钟单次与 10 分钟总预算、相对路径、~/、file://、data URL、工具元数据 |
| image | generate_image | resolution、complexity、quality xhigh/max、参数说明、引用图 data:/相对路径、n 夹取、成功与 pending 文本 |
| image | generate_video | seconds 数字形态、Ark 4k/2160p 与 21:9、busy 退避、超时后继续查询、完成后落盘 |
| image | generation_result | 可恢复的 video 任务、统一的成功文本、进程内保留策略 |
| web-search | web_search | count 1..20、五个 scope 参数、site: 改写、Magpie 文本形状 |
| web-search | web_fetch | max_chars 夹取、5 MiB 截断、10 次重定向、空页与续读文案、代理感知抓取 |

## 本次范围

### Vision

- 请求恒为 system+user 两条消息。无 prompt 用 visionSystem 与 “Describe this image.”；有 prompt 用 visionAskSystem 与 prompt。text 在 image 前。
- OpenAI chat/responses 与 Gemini 发 4096 输出上限；Anthropic 已有 4096，保留。Satchel 目前没有 effort 设置，不新造 effort 参数。
- 单次请求 3 分钟、整次调用 10 分钟；移除 55 秒硬超时。
- 输入接受绝对路径、相对 MCP 进程 cwd 的路径、~/、file://、http(s) URL、data URL。相对路径只在 stdio 入口按 cwd 转绝对；协议层仍发绝对路径或 URL。
- 本地文件 20 MiB；data URL 按 Magpie 的 data:image/ 与 ;base64, 前缀规则接受，仍受请求体上限约束。http(s) 继续走 Satchel 的下载器、SSRF、重定向和大小预算，不改为原样透传。
- tools/list 补 title、annotations、参数 description；initialize 补 instructions；空 image 与模块关闭文案改为可行动文本。

### Image

- generate_image 增加 resolution（1K/2K/4K/auto）与 complexity（low/medium/high），quality 增加 xhigh/max；补全所有参数 description、title、annotations。
- 配置文件增加可选的图片分辨率设置，默认 auto；resolution 显式参数优先于该设置，显式 WIDTHxHEIGHT 优先于 tier。
- n 与 seconds 接受 Magpie 接受的数字形态；n 静默夹到 1..4；seconds 校验为 1..15 的整数（非整数或越界报 Magpie 同文案），不再用 int 结构体提前拒 6.0/“6”。
- reference_images 接受 http(s)、data:、file://、~/、相对 cwd；图片与视频共用同一套引用图解析。
- 成功文本包含模型名、保存路径、像素、模型改写后的 prompt、模型文本与未保存项；视频包含时长与模型。20 秒未完成时返回纯文本已用时、输出目录、id 与“不要重复生成”，同时保留结构化字段。
- provider payload 对齐：Ark 图片 watermark:false、b64_json、每张一次请求；DashScope WIDTHxHEIGHT、watermark:false、n>1 才带 n；OpenRouter input_references 带 type 与 aspect_ratio；Gemini 发 imageConfig.imageSize 并收集非 thought 文本；quality/background 按 provider 能力传递，不再一律报错。
- resolution 按 Magpie 的 ImageTier、AskedTier、drawTiered 语义映射到 Satchel 的 OpenAI Images、Gemini、DashScope、Ark、OpenRouter；vendor 400 时去掉 tier 重试一次；绘制任务上限 15 分钟。
- 视频：429/503 视为 busy，按 Retry-After 指数退避；轮询 5 秒；超时后任务仍可被 generation_result 查询；不预创建空 mp4；Ark 接受 4k/2160p 与 21:9。

### Web Search

- web_search 增加 count（1..20，默认 6，兼容数字字符串并夹取）与 allowed_domains、blocked_domains、recency_days、images、search_context_size。
- allowed_domains 与 blocked_domains 按 Magpie 的 siteOf/sitesOf 规范化为站点，再以 site: 运算符附加到查询；其余三个 scope 参数接受并校验，但当前所有 Satchel provider 都按 Magpie 的“非 ChatGPT 后端忽略”语义不发送。
- 文本按 Magpie pagesSaid 的形状：序号、标题、URL、正文，不再注入 Search provider、Age、Provider attempts、Trust 行。诊断信息只留在结构化字段。
- exa-free 的 unverified 只在结构化输出与 setup 警示中保留；文本不再加标签。这是对 Project Spec 的修订，见 012。
- web_fetch：max_chars 静默夹到 100000；5 MiB 正文静默截断并可 offset 续读；重定向上限 10；补 title、annotations、参数说明；空页、越界 offset、续读文案逐字对齐 Magpie。
- 代理感知抓取：按 Magpie 的本地或显式代理 CONNECT 与 fake-IP 设计放行，不做“允许私网”的默认放行；保留 SSRF、重定向、超时、大小、凭据泄漏保护。
- 补齐 you、deepseek、volcengine、wsa、tinyfish 五个搜索 provider；you 允许无 key 的 free search；新增 provider 的请求、响应、错误体、计数取整与 key 掩码按 Magpie 的实现对齐。

### 跨模块

- 生成任务在请求带 progressToken 时每 5 秒发 notifications/progress；没有 token 时不发，通知失败不影响任务。
- 更新 README、配置说明、THIRD_PARTY_NOTICES 与 Project Spec；新复制的 Magpie 代码与提示词记录上游路径和基线 commit；默认测试不依赖真实凭据。

## 本次不跟（C 类）

- Agent 通过 model 参数或动态模型列表选择模型或 provider；模型仍由用户配置决定。
- MCP roots、hub、_meta、HTTP MCP 文件端点。
- Magpie 网关、账号、订阅与 provider 插件平台。
- 默认落盘到项目 generated-images/generated-videos；Satchel 继续使用配置中的绝对输出目录，pending 文本显示该目录。
- 移除 outputSchema/structuredContent 超集。
- 独占创建本身保留；只修“开始前预创建空 mp4”。
- 远端视频取消增强、mix 合并搜索模式；保留按序回退。
- 任务 id 形状、并发上限 8；这些不影响正常用户可见体验，继续作为 Satchel 的安全边界。

## 边界修订

以下三条是本次放宽与 Project Spec 的交叉点，按用户 2026-12-01 “全部和 Magpie 一致”的决定执行，并由 012 更新文档：

1. exa-free unverified 从“文本和结构化输出”改为“结构化输出与 setup 警示”。若用户之后要求保留文本标签，007 增加一行短标签，接受与 Magpie 文本不同。
2. fake-IP 不是无条件允许私网。只有“本机或显式配置的代理按域名 CONNECT”这条路径放行；直接连接、远程代理、非 fake-IP 答案仍执行公网校验。
3. 相对路径仍以 MCP 进程 cwd 为基准，不引入 MCP roots 或项目根；这与 Magpie stdio 转发层的相对路径处理一致。

## 质量与验收

- tools/list 快照：工具名、title、description、annotations、参数 description、enum、minimum/maximum、required。
- tools/call 请求体：四种 Vision 协议、五个图片 API、五个新增搜索 provider 都用 httptest 断言方法、路径、header、JSON 字段和重试。
- 文本：成功、pending、空页、越界 offset、续读、模块关闭、错误文案逐项断言；接受“实现细节不同但用户读到同一意思”的等价文案，需在 Issue 注明。
- 文件：引用图各形态、path 文件与目录、n 编号、永不覆盖、视频生成期间不出现 0 字节文件。
- 网络：SSRF、重定向、超时、大小、凭据、fake-IP 代理与私网拒绝都要有回归测试。
- 全量 go test ./...、go vet、go test -race；真实 stdio 冒烟；真实 provider 只声明实际跑过的路线。
- Issue 实现期间保持 -o-；关闭、commit、release、tag 都需要用户明确授权。

## 推进视图

1. [001 Vision 请求形状与超时](issues/001-o-vision请求形状与超时.md)
2. [002 Vision 输入与工具元数据](issues/002-o-vision输入与工具元数据.md)
3. [003 Image 工具契约与参数语义](issues/003-o-image工具契约与参数语义.md)
4. [004 Image 引用图与结果文本](issues/004-o-image引用图与结果文本.md)
5. [005 Image provider 协议与分辨率](issues/005-o-image-provider协议与分辨率.md)
6. [006 Video 任务生命周期与尺寸](issues/006-o-video任务生命周期与尺寸.md)
7. [007 Web Search 契约与 scope](issues/007-o-web-search契约与scope.md)
8. [008 Web Fetch 截断与文案](issues/008-o-web-fetch截断与文案.md)
9. [009 代理感知的抓取防护](issues/009-o-代理感知的抓取防护.md)
10. [010 补齐 Magpie 搜索 provider](issues/010-o-补齐Magpie搜索provider.md)
11. [011 生成进度通知](issues/011-o-生成进度通知.md)
12. [012 文档与来源记录](issues/012-o-文档与来源记录.md)

## 当前验收

截至 2026-12-02，001–012 均已实现、通过 Standards/Spec/Security 子代理审查并完成修复，验证结果写入各自执行记录；所有 Issue 仍保持 `-o-`，等待用户授权后再关闭。本轮验收如下。

### 契约与文本

- tools/list：analyze_image 的 title/description/annotations、三种输入说明与 initialize instructions；generate_image/generate_video/generation_result 的 title/annotations/参数说明；web_search 的 count 与五个 scope 参数；web_fetch 的 title/annotations/三条参数说明。schema 快照在 `internal/mcpserver/server_test.go`。
- 参数规范化：n 缺失→1、0/-2→1、5/100→4、“8”→4、3.7→3；seconds 缺失→模型默认、6/6.0/“6” 接受、0/20/6.5/“6.5” 返回 Magpie 原文；web_search count 缺失→6、0→1、50→20、“8”→8、9.7→9、“many”→6；max_chars ≤0→20000、>100000→100000；offset 与 rune 计数按 Magpie。
- 用户文本：Vision 的 system+user 请求形状、text 在 image 前、默认 “Describe this image.”；图片成功/部分保存/pending、视频成功/pending、空页/越界/续读、模块关闭与参数错误文案均有逐字断言；搜索正文改为 pagesSaid，不再注入 provider/Trust/Age/attempts。

### provider 与网络

- Vision 四种协议的 system、4096 上限、3 分钟单次/10 分钟整体；本地路径、`~/`、`file://`、相对 cwd、http(s) 与 data URL 透传；本地文件 20 MiB。
- Image 五个 API 的请求体：Ark 的 watermark/response_format/b64_json/每张一请求；DashScope 的 WIDTHxHEIGHT/watermark/n>1；OpenRouter 的 input_references type/aspect_ratio/resolution；Gemini 的 imageConfig.imageSize 与非 thought 文本；resolution/quality/complexity 的 tier 解析、显式 WIDTHxHEIGHT 优先、400/422 去 tier 只重试一次。
- Video 的 429/503 busy 退避、5 秒轮询、10 分钟可恢复等待、临时文件完成后独占落盘、Ark 4k/2160p/21:9 与最近档位；完成结果进程内保留 1024 条，并发上限 8。
- Web：14 个 provider 的请求/响应与错误映射（you/deepseek/volcengine/wsa/tinyfish 新增）；allowed/blocked 规范化；5 MiB 静默截断与 10 次重定向；fake-IP 仅本机/显式 HTTP(S) 代理按域名放行，远程代理与任意私网仍拒。
- 生成进度：带 progressToken 时每 5 秒发 `notifications/progress`，progress 为已用秒数，message 为 `still being made (<id>)`；无 token 不发，通知失败只写 stderr。

### 验证

- `go test ./... -count=1`、`go vet ./...`、`go test -race ./... -count=1` 全部通过。
- stdio 冒烟由真实二进制集成测试覆盖：`TestSatchelCLIModulesApplyAfterStdioRestart`、`TestSatchelStdioGenerateImageEndToEnd`、`TestSatchelStdioSlowVideoGenerationResult`、`TestSatchelStdioAnalyzeImageEndToEnd`、`TestSatchelStdioWebToolsEndToEnd`、`TestSatchelStdioDefaultExaFreeSearch`、`TestSatchelStdioOpenRouterGenerateImage`。
- provider 测试全部使用 httptest 假服务；本轮未跑真实第三方 provider，未声明任何真实路线通过。
- 文档核对：README、THIRD_PARTY_NOTICES、Project Spec、审计 Note 与来源注释已更新；旧 55 秒、5 MiB 报错、5 次重定向、total_chars、Trust 行不再出现在文档中。

## 关闭结论

未关闭。实现、审查修复与验证已完成；等待用户明确授权关闭。
