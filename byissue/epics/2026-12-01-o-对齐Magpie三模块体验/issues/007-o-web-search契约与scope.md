---
kind: issue
title: "Web Search 契约与 scope"
type: feature
created: 2026-12-01
---

# Web Search 契约与 scope

## 目标与范围

补齐 web_search 的 count 与 scope 参数，并把结果文本改成 Magpie 的 pagesSaid 形状。

- schema 增加 count（integer 1..20，默认 6）与 allowed_domains、blocked_domains、recency_days、images、search_context_size。
- count 兼容数字字符串与浮点：缺失或无法解析用 6，0 夹到 1，50 夹到 20，9.7 取 9。
- allowed_domains 与 blocked_domains 按 Magpie 的 siteOf/sitesOf 规范化：去 scheme、去 www.、取 host、去路径、拒绝含空白的值、最多 20 个。
- 规范化后的 allowed 以 “(site:a OR site:b)” 附加到查询末尾；blocked 逐个附加 “ -site:d”。
- recency_days 接受 1..3650，超出夹取；images 接受布尔；search_context_size 接受 low/medium/high。当前所有 Satchel provider 都按 Magpie 的“非 ChatGPT 后端忽略”语义不发送这三项，但 schema 与校验必须存在。
- 文本去掉 Search provider、Age、Provider attempts、Trust 行，只保留 Magpie pagesSaid 的序号、标题、URL、正文。
- exa-free 的 unverified 只保留在结构化字段与 setup 警示文本中；web_search 文本不再出现 UNVERIFIED。Project Spec 的措辞由 012 更新。
- 删除从未赋值的 total_chars 结构化字段；诊断信息如 provider attempts 只保留在结构化字段。
- 补 title、annotations、query 与各参数 description、initialize instructions。

## Magpie 参考

- scope 结构：internal/gateway/searchopts.go:11-22。
- siteOf/sitesOf：searchopts.go:30-56；query 改写：searchScoped，searchopts.go:64-84；scope 解析与夹取：searchopts.go:104-125。
- schema 文案：searchopts.go:127-133。
- 结果文本：internal/gateway/search_api.go:366-385，格式为 “%d. %s — %s\n” + 可选正文 + 空行，最后 TrimSpace。
- count 解析与默认值：internal/gateway/search_mcp.go:69-89；测试 internal/gateway/search_count_test.go:71-106（absent→6、12→12、50→20、0→1、“8”→8、9.7→9、“many”→6）。

## 实现要点

- internal/mcpserver/server.go：web_search schema 增加上述字段；count 不设 maximum，handler 夹取，避免 go-sdk 先拒。
- internal/cli/web.go：把 count 传进 websearch.Search；默认 6。
- internal/websearch：新增 SearchRequest 或参数结构，携带 count 与 scope；各 provider 只接收改写后的 query 和 count。
- 改写查询时保留原查询；不要对 blocked 做去重以外的排序，保持用户输入顺序。
- 文本渲染改为 pagesSaid 形状；标题为空时仍按 Magpie 输出空标题位，不自行补 “Untitled”。
- 结构化输出保留 URL、标题、正文、provider 诊断等字段，但不再承诺 total_chars。
- title 与 annotations 从 Magpie search_mcp.go:225-237 复制；search 与 fetch 的 instructions 合并为 Satchel 的 initialize instructions，提到 setup 路径。

## 质量与验证

- tools/list 快照：count、五个 scope 参数、enum、minimum、description、required。
- count 表驱动覆盖上述七个用例；断言最终传给 provider 的 count。
- domain 规范化：https://www.Example.com/path、example.com/、带空格、超过 20 个；断言 site: 查询。
- recency_days=0、1、3650、9999；images true/false；search_context_size 三值与非法值。
- 文本断言：单条、多条、空正文、无标题；确认没有 Search provider、Age、Provider attempts、Trust、total_chars。
- exa-free 结构化 unverified 存在，文本不存在。
- 全量 go test ./...、go vet；provider 请求全部 httptest。

## 执行记录

已实现 web_search 的 Magpie 契约与 scope。

- internal/mcpserver/server.go
  - 新增 `SearchCount` 与 `SearchDays` 的 JSON 解码：`SearchCount` 接受数字/数字字符串/浮点，无法解析为 6，<1 夹到 1，>20 夹到 20；`SearchDays` 无法解析或 <1 为 0，>3650 夹到 3650。`numericArgument` 复用给两者，拒绝 NaN/Inf。
  - `WebSearchInput` 增加 count、allowed_domains、blocked_domains、recency_days、images、search_context_size；`WebSearchResult` 与 `webSearchToolOutput` 增加 attempts；删除 `webFetchToolOutput`/`WebFetchResult` 的 total_chars。
  - web_search schema 增加 count 与五个 scope 参数。count 的 type 是 `["integer","number","string"]` 且不设 minimum/maximum：go-sdk 在 handler 前按 InputSchema 校验，若保留 integer/1..20，字符串、浮点和越界值会在到达 Magpie 式夹取前被拒；handler 仍夹取。recency_days 设 minimum 0、不设 maximum；search_context_size enum 为 low/medium/high。
  - handler 将缺失 count 补 6，夹取 count/recency，规范化 search_context_size；scope 原样交给 CLI 层。
  - web_search 增加 title “Web search”、Magpie 描述与 annotations {readOnlyHint:true, openWorldHint:true}；initialize instructions 在 vision 之外追加 web_search/web_fetch 文案，多个模块用换行连接。
- internal/websearch/websearch.go
  - 新增 `Scope`、`SearchOptions` 与 `SearchWithOptions`；旧 `Search` 委托给它，保持兼容。
  - `scopeQuery` 复刻 Magpie searchScoped：allowed 生成 `(site:a OR site:b)`，blocked 逐个生成 ` -site:d`。
  - `siteOf`/`normalizeSites` 复刻 Magpie：去 scheme 取 Host、去 `www.`、去路径、拒绝含空白/引号、最多 20 个。recency/images/context_size 不进入 provider 请求，与 Satchel 现有非 ChatGPT 后端语义一致。
- internal/cli/web.go
  - webSearch 调 `SearchWithOptions`，传 count 与 Scope，并把 attempts 放进结构化结果。
  - formatSearchResult 改为 pagesSaid 形状：`%d. %s — %s\n` + 可选正文 + 空行，最后 TrimSpace；删除 Search provider、Trust、Age、Provider attempts 行。exa-free 的 unverified 只在结构化字段保留，文本不再出现 UNVERIFIED。

测试：
- internal/websearch：新增 `TestSearchWithOptionsScope`（URL/空格/非法域名规范化，allowed/blocked 查询改写，count=9，recency/images/context 不进入请求体）与 `TestSearchScopeKeepsAtMostTwentySites`。
- internal/mcpserver：`TestMagpieToolSchemas` 增加 web_search title/description/annotations、6 个参数、count 无边界、recency minimum 0、context enum、组合 instructions 断言；新增 `TestWebSearchArgumentNormalization`（absent/12/50/0/"8"/9.7/"many"、recency 0/1/9999、scope）与 `TestWebSearchContextSizeNormalization`（大小写/空白/非法值，直接调用 handler）。
- internal/cli：`TestWebSearchAdapter` 断言 provider 收到 count=9 与 site: 查询，文本无 provider/attempts/trust 装饰；新增 `TestFormatSearchResultUsesPagesSaid`（多条、空正文、无标题、忽略 Age/Attempts/Unverified）；exa-free 端到端测试改为断言文本无 UNVERIFIED、结构化 unverified 仍为 true。

审查修复后验证（2026-12-02）：`gofmt -l .` 无输出；`go test ./... -count=1`、`go vet ./...`、`go test -race ./... -count=1` 均通过。未调用真实 provider；Issue 保持 -o-，未关闭。

## 关闭结论

未关闭。
