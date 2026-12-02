# Magpie 三模块漂移审计（2026-12-01）

已由 Epic `2026-12-01-o-对齐Magpie三模块体验` 跟踪；本 Note 保留审计时的原始判断与证据，不随实现回写。

结论先行：Satchel 与 Magpie 的体验差距，大部分不是 Magpie 这半年改出来的，而是 Satchel 当初只抄了骨架、没抄 Magpie 的参数语义与用户可见文本；Magpie 基线后新增的用户可见能力集中在少数几处（image 的 resolution/complexity、web 的 count/scope、视频的 busy 退避与 resume、vision stdio 的相对路径）。另有一类差异是 Satchel 主动更严格（绝对路径、data URL 校验、自行下载 URL、独占创建），它们不是缺陷，但会改变 agent 的调用成功率，需要逐项决定保留还是放宽。

- Satchel：/Users/zijie/workspace/satchel @ 5fad7c6（审计时工作树未改动）
- Magpie：/Users/zijie/workspace/reference/magpie @ 74563e10410e4e3fe3a90cad4f06fc2f5ea38707（v0.1.5281，2026-12-01）
- Magpie 抄写基线：4534561f6bb8f8353a67801fbe864a6502517022；全仓 8,623 文件、+1,202,033/-38,915 行，所以按契约与行为审，不按文件 diff。

## 0. 对照的是哪个 Magpie 面

| 能力 | Magpie 的 stdio 面 | 实际 schema/行为来源 |
|---|---|---|
| vision | `magpie mcp vision` | `internal/browsermcp` 透明转发到 gateway HTTP MCP，schema/文案以 `internal/gateway/vision_mcp.go` 为准；stdio 只把 analyze_image 的相对路径按 agent cwd 补成绝对（`browsermcp.go:226-250`） |
| web | `magpie mcp search` | 同上，以 `internal/gateway/search_mcp.go`、`search_fetch.go` 为准 |
| image | `magpie mcp image` | `internal/imagemcp/imagemcp.go`，复用 `gateway.ImageToolProps/VideoToolProps/ResultToolProps` 并加 `path`；20 秒未完成返回 id |

Satchel 是单一 `satchel mcp` stdio。对照时以 Magpie 的 stdio 面为准，而不是 gateway 的 HTTP MCP：例如 image 的 20 秒 pending 文案、项目目录与 `path` 语义都来自 imagemcp。

## 1. 建议的优先级

判断标准：在 agent 用同一句话调用时，用户看到的结果是否不同；以及这个差异是否需要动协议/安全边界。P0 是“同一调用、结果明显不同”，P1 是“agent 看不懂或读不懂结果”，P2 是环境与边角。

### P0：先对齐这些，否则“体验一致”不成立

| 项 | Magpie | Satchel | 影响 |
|---|---|---|---|
| vision 的 system 提示 | 恒为 system+user 两条：`visionSystem`（`internal/gateway/vision.go:60-68`）或 `visionAskSystem`（`vision_mcp.go:41-45`） | 四种协议都只有单条 user；无 prompt 时把 `defaultQuestion` 塞进 user（`internal/vision/protocols.go:50,75,101,128`；`vision.go:33-38`） | 同一张图的描述风格、OCR 完整度、是否“No preamble”都不同；这是 vision 最大的行为差 |
| vision 超时 | 单次 3 分钟、总等 10 分钟；stdio 客户端 5 分钟（`vision.go:44-49`、`browsermcp.go:157-166`） | 硬 55 秒（`internal/vision/vision.go:30`，另有 `vision.go:116`、`http.go:34`、`input.go:156`） | 慢模型/大图在 Satchel 直接超时，Magpie 能等完 |
| generate_image 缺 resolution | enum 1K/2K/4K/auto，按 size 的比例取长边，默认用户设置（`internal/gateway/image_mcp.go:94-95`） | 无（`internal/mcpserver/server.go:30`） | 无法要求 2K/4K；Seedream/Gemini/GPT Image 2 的档位不可达。Magpie 基线后新增（f6a538ece） |
| generate_image 缺 complexity | low/medium/high，GPT Image 2.6+，默认 high（`image_mcp.go:90-91`） | 无（`server.go:30`） | 无法控制细节度。Magpie 基线后新增（e0a7664b5） |
| 引用图只收 http(s)/绝对路径 | http(s)/data:/file:///相对项目路径/~/（`internal/imagemcp/imagemcp.go:736-760`） | 只收 http(s) 与绝对路径，否则报 "reference image %q must be an absolute local path or HTTP(S) URL"（`internal/imagegen/imagegen.go:139-151`）；视频侧却支持 data:（`internal/video/download.go:49-104`） | agent 把内联图/项目相对路径给 generate_image 会失败；同一进程里图片和视频规则不一致 |
| web_search 只有 query | count（1..20，默认 6，兼容数字字符串）与五个 scope 参数（`internal/gateway/search_mcp.go:59-64,69-89`；`searchopts.go:95-133`） | 只有 query，条数硬编码 6（`internal/mcpserver/server.go:33`；`internal/cli/web.go:27`） | 无法控制条数，也无法限定站点/时效/图片；Magpie 基线后新增（5666cb049 等） |
| Ark 图片被打水印 | 固定 `watermark:false`、`response_format:"b64_json"`、不发 n、每张一次请求（`internal/gateway/draw_volcengine.go:99-160`） | 无 watermark、发 n、无 response_format（`internal/imagegen/providers.go:122-146`） | 用户拿到带“AI 生成”水印的图；n 的语义依赖 vendor。非新增，基线就是这样 |
| 视频 429/503 直接失败 | 视为 busy，按 Retry-After 指数退避，再继续轮询（`imagemcp.go:1005-1060`；轮询 5s，`:76-78`） | 非 200 直接失败；ctx 10 分钟到期即终态（`internal/video/video.go:143-180`、`protocol.go:167-221`） | 高峰期视频失败率明显更高。Magpie 基线后新增（c93b241c9） |
| 视频超时不可恢复 | 错误带 id，可再 generation_result；`video_` id 可 resume 远端任务（`imagemcp.go:398-407,1025-1100`） | 无 resume；超时只能重新生成（`internal/cli/video.go:46`） | 长任务一旦超时就要重付费。resume 也是新增 |

### P1：agent 能不能看懂、用户能不能读懂

这些改动便宜、风险低，但直接决定 agent 的调用形态是否与 Magpie 分叉。

| 项 | 差距 |
|---|---|
| 工具元数据 | Satchel 的六个工具都没有 `title`、`annotations`；Magpie：vision `{readOnlyHint:true, openWorldHint:false}` + title "Analyze image"（`vision_mcp.go:80-82`），web 两个 `{readOnlyHint:true, openWorldHint:true}` + title "Web search"/"Web fetch"（`search_mcp.go:229-237`、`search_fetch.go:49-58`） |
| 参数说明 | Satchel 的 image 三个 schema 只有类型与 1..4/1..15 边界（`server.go:30-32`）；Magpie 每个参数都有语义说明：size 的两种写法、seconds 默认约 8、reference_images 的 URL/data:/路径规则、path 目录/文件与 n>1 编号（`image_mcp.go:82-113`；`imagemcp.go:86-113`） |
| 工具描述 | Satchel 的 generate_image 只说“slow 时返回 id”（`server.go:178-208`）；Magpie 还说了默认存到项目 `generated-images/`、参考图可用于 code/docs、prompt 要写细节（`imagemcp.go:105-112`） |
| initialize instructions | Magpie vision/web 都有；Satchel 无 |
| 成功文本 | Magpie 图片："Generated with <model>, saved to:" + 路径 + 像素行 + "Not saved:" + "The model drew from this prompt:" + "The model said:"（`imagemcp.go:624-636`）；Satchel 只有 "Generated N file(s): - path"（`server.go:395-413`）。视频 Magpie 有 "Generated a <n>-second video with <model>..."；Satchel 视频完全没有文本（`internal/cli/video.go:47-76`） |
| 20 秒 pending 文本 | Magpie 纯文本含已用时、默认目录、id、"Don't ask for it again"（`imagemcp.go:232-238,421`）；Satchel 结构化 {status,id,text,files} + 一句 "Generation is still running. Call generation_result with id ..."（`server.go:322-334`），丢掉了目录与“别重复生成”的强提示 |
| web_fetch 文案 | Magpie："(the page has no text)"、"(the page has %d characters, none from offset %d)"、"[%d more characters: call web_fetch with offset=%d to read on]"（`search_fetch.go:110-119`）；Satchel 一律 "(no page text at this offset)" / "[More text available: ...]"（`internal/cli/web.go:101-110`） |
| web_search 答案形状 | Satchel 额外注入 "Search provider:"、每条 "Age:"、"Provider attempts:"，exa-free 时还有 "Trust: UNVERIFIED ..."（`internal/cli/web.go:34-70`）；Magpie pagesSaid 只有 "1. Title — URL + 正文"（`internal/gateway/search_api.go:368-380`，基线即如此） |
| 错误文案 | 空 image：Magpie "analyze_image needs an image: a file path, an http(s) URL or a data URL"（`vision_mcp.go:113`）vs Satchel "analyze_image needs an image"；模块关闭只提示 "vision module is disabled"，不提 `satchel modules` |

### P2：边角与协议细节

- `max_chars` 越界：Magpie 静默夹到 100000（`search_fetch.go:78-82`）；Satchel 报错 "web_fetch max_chars must be between 1 and 100000"（`server.go:383-385`），而 `internal/webfetch/webfetch.go:58-60` 内部又夹取，两层不一致。
- 5 MiB 正文：Magpie 静默截断仍可分段（`search_fetch.go:160`）；Satchel 报错 "response body exceeds the 5 MiB limit"（`webfetch.go:150-155`，测试 `webfetch_test.go:180` 钉死）。
- 重定向：Magpie 10 次（`search_fetch.go:143`），Satchel 5 次（`webfetch.go:26,75-76`）。
- fake-IP/TUN：Magpie 基线后加了本机/显式代理按域名 CONNECT（`internal/gateway/image_fetch_guard.go:241-247`）+ `netguard.FakePaired`；Satchel 无条件要求所有解析地址公网（`internal/webfetch/guard.go:60-89,129`），Clash/mihomo fake-IP 下 web_fetch 全被 "refusing a private, loopback, ... address" 拒。这是国内用户最容易踩的环境坑。
- `n` 越界：Magpie 静默夹到 4（`imagemcp.go:500`）；Satchel 报错（`server.go:293`），且 go-sdk 会先按 schema `maximum:4` 拒（go-sdk v1.8.0 `mcp/tool.go:129`）。
- `seconds`：Magpie 接受 6.0 与 "6"（`wholeSeconds`）；Satchel 结构体 int。
- provider 请求体：DashScope 的 size 必须 WIDTHxHEIGHT、"x"→"*"、`parameters{watermark:false}`、n 仅 >1 才带（`draw_dashscope.go:61-110`）vs Satchel 原样 size、总带 n、无 watermark（`providers.go:28-55`）；OpenRouter 的 `input_references` 缺 `"type":"image_url"`、size 未转 aspect_ratio（`draw.go:1960-2015` vs `providers.go:173-196`）；Gemini 不发 `imageConfig.imageSize` 且丢弃模型文本（`draw.go:2538-2576,2360-2369` vs `internal/imagegen/gemini.go:27-46,107-150`）。
- Ark 视频 size：Magpie 认 `4k`/`2160p` 档、ratio 含 21:9（`internal/gateway/video.go:639-690`，新增 b2034c1bc）；Satchel 只按短边 480p/720p/1080p，无 21:9（`internal/video/protocol.go:291-330`）。
- 进度通知：Magpie 有 progressToken 时每 5s 发 `notifications/progress`（`imagemcp.go:210-228`，基线已有）；Satchel 无。
- 任务表：Satchel 32-hex id、并发上限 8、结果 1h 过期（`internal/mcpserver/generation.go:13-14,59,107,126-137`）；Magpie `image-<pid>-N`/`video-<pid>-N`（`imagemcp.go:177-180`），无并发上限，进程内存活期可查。
- 视频落盘：Satchel 开始前 O_EXCL 预创建空 mp4（`internal/video/video.go:63-100`，实际 `:97`），Magpie 完成后写（`imagemcp.go:1025-1100`）——生成期间目录里出现 0 字节文件，崩溃会残留。独占创建本身是 AGENTS.md 要求，但“预创建最终文件名”不是。
- 图片请求超时：Satchel 5 分钟（`internal/imagegen/imagegen.go` 的 `requestTimeout`） vs Magpie 单次绘制上限 15 分钟（`image_mcp.go:127-131`）；两者层级不完全可比，严重度可能被高估。

## 2. 明确不跟的差异（C 类）

| 项 | 为什么不跟 |
|---|---|
| `model` 参数（Magpie 动态 enum，`image_mcp_models.go`；`imagemcp.go:1149-1194`） | AGENTS.md：agent 参数不得选 provider/model 或覆盖凭据 |
| MCP roots / hub / `_meta` 项目目录（`imagemcp.go:647-680`） | Satchel 只做单进程 stdio，不做 hub；默认目录是配置里的绝对路径（spec 要求） |
| HTTP MCP 的文件端点（`image_mcp.go:127-131,724`） | Satchel 只做 stdio |
| gateway/账号/订阅体系 | 明确不做 |
| exa-free 默认启用并标 UNVERIFIED（`internal/websearch/websearch.go:56-59`） | Satchel 自己的取舍；Magpie 直接报“去设置里加搜索 API”（`search_mcp.go:296,313`） |
| 独占创建（Satchel `internal/mcpserver/files.go:117-144`） | Satchel 更强，spec 要求；只需修“预创建最终文件名”的副作用 |
| 取消远端任务（Satchel `video.go:143-180` best-effort DELETE） | Satchel 增强，避免浪费额度 |
| 默认落盘目录 | Satchel 是 `$HOME/generated-images`/`generated-videos`（`internal/cli/setup.go:169-191,240-259`）；Magpie 是项目下。要跟就得改 spec 的“配置目录必须绝对”与 hub/roots 假设 |
| outputSchema/structuredContent | Satchel 经 go-sdk 自动声明并返回结构化结果（`server.go:178-210,241-246`）；Magpie 只回 content。这是 Satchel 的超集，保留；但要注意它把“pending 文本”变成了第二个契约 |
| data URL/魔数的严格校验（`internal/vision/input.go:118-146`） | 安全增强；但它同时拒掉 SVG/AVIF/BMP，是否放宽要单独决定 |

## 3. 需要用户拍板的事

1. **范围**：只做 P0（同一调用结果一致），还是 P0+P1（含元数据与文本）？P2 是否单独排？
2. **安全 vs 体验**：vision/image 的相对路径、`~`、`file://`、`data:` 是否按 Magpie 放宽？放宽后仍保留大小上限与魔数校验，还是完全透传？web 的 5 MiB 是否改为截断？fake-IP 代理是否放行（需要 netguard 设计，不能简单“允许私网”）？
3. **provider 集合**：Magpie 有 you/deepseek/tinyfish/volcengine/wsa/mix，Satchel 有 exa-free/bing/searxng/bocha/tavily/exa/brave/jina/firecrawl。要补哪些？还是维持现状，只保证同一 provider 的行为一致？
4. **web_search 的 scope**：只做 allowed/blocked（用 `site:` 改写查询，Magpie 对非原生 searcher 就是这样），还是连 recency/images/context_size 一起做（需要各 provider 能力矩阵）？
5. **默认目录**：维持配置绝对目录（改 spec 才能跟 Magpie 的项目目录），还是增加“未配置时用 cwd”的退路？

## 4. 建议的落地切分

一个 Epic（“对齐 Magpie 三模块体验 2026-12”）+ 三个 workstream，按模块拆 Issue，避免三个模块各改一遍配置/服务装配：

- **Vision（小，先做）**：system 提示（两种）→ 超时 3 分钟 → 相对路径/`~`/`file://` → title/annotations/instructions/错误文案 → 全协议 max_tokens 4096。改动集中在 `internal/vision/protocols.go`、`vision.go`、`input.go`、`mcpserver/server.go`，能最快验证“体验一致”的成色。
- **Image（大）**：schema 与描述（resolution/complexity/description/title/annotations）→ 引用图（data:/相对路径/`file://`/`~`）→ n 夹取 → 成功/pending 文本 → Ark/DashScope/OpenRouter/Gemini 请求体 → 视频 busy 退避 + resume + 5s 轮询 → 预创建空文件改临时名。resolution 需要 provider 尺寸表，复杂度最高，单独一个 Issue。
- **Web（中）**：count → scope（先 allowed/blocked）→ max_chars 夹取 → 5 MiB 截断 + 重定向 10 → 标题/annotations/描述/文案 → fake-IP 代理。scope 与代理各是一个独立 Issue。

验收方式：对每个 Issue 用同一组 MCP 调用在 Magpie 与 Satchel 上各跑一次，比对 `tools/list` 的 schema（title/description/annotations/参数说明）与 `tools/call` 的文本；不引入 Magpie 依赖，不复制 gateway。

## 5. 未验证/存疑

1. Satchel `n=5` 的实际报错文本：go-sdk 在 handler 前按 schema 校验（`mcp/tool.go:129`），大概率是 invalid params，而不是 `server.go:293` 的 "generate_image n must be between 1 and 4"；未用真实客户端抓包。
2. Satchel 是否真的声明 outputSchema：AddTool 用带类型的输出，go-sdk 会推导；未抓 `tools/list` 原始 JSON 对比。
3. Gemini 文本差异的基线归属：基线 `drawGemini` 是否已收集 text 未从 `git show 4534561` 直接确认；当前 Magpie 明确收集，Satchel 明确丢弃。
4. Magpie stdio job 表是否真的永不淘汰：代码里只看到失败 video_ 重建与进程退出，未发现 TTL 清理；若另有清理路径则“进程内永久”不成立。
5. Ark 视频 `4k` 档的用户可见性：需要模型支持 4k；Satchel 未识别时会落到 1080p，是否静默降级未验证。
6. Magpie 的 3 分钟/10 分钟等待是否会被 stdio 客户端 5 分钟截断，取决于客户端；Satchel 55 秒是服务端硬超时，两者不可直接换算。

## 6. 审计方法与证据

- 对照面：两边 `tools/list` 的 schema + `tools/call` 的文本/错误/落盘行为；Magpie 以 stdio 面（browsermcp → gateway、imagemcp）为准。
- 每个结论都在两边当前 HEAD 上用 `grep/sed` 核对过；Magpie 侧另用 `git log -S`/`git diff 4534561..HEAD -- <file>` 判断是否基线后新增，标注在各项括号里。
- 没有跑真实 MCP 会话，没有测客户端超时/进度通知/并发；三份逐行的原始报告在 `/tmp/magpie-drift/{vision,image,web}.md`（临时文件，本 Note 是持久记录）。
- 本轮未改任何代码。
