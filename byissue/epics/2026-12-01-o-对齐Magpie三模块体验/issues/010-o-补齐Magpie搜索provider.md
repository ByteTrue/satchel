---
kind: issue
title: "补齐 Magpie 搜索 provider"
type: feature
created: 2026-12-01
---

# 补齐 Magpie 搜索 provider

## 目标与范围

在 Satchel 现有 tavily/brave/exa/firecrawl/searxng 之外，补齐 Magpie 的 you、deepseek、volcengine、wsa、tinyfish；保留 Satchel 已有的 exa-free/bing/bocha/jina。

- you：base https://ydc-index.io，key 可选。有 key 时 POST /v1/search，body {query,count}；无 key 且自定义 base 时 GET /v1/agents/search；默认无 key GET https://api.you.com/v1/agents/search?query=&count=。有 key 时 header X-API-Key；User-Agent 为 SearchAgent + “ youdotcom-integration/yetone-magpie”。
- deepseek：base https://api.deepseek.com，POST /v1/tools/search，body {query: firstRunes(query,128), count:n}；不发 need_content；读 results[] 的 summary/snippet/date。
- volcengine：base https://open.feedcoopapi.com，POST /search_api/web_search，body {Query: firstRunes(query,100), SearchType:"web", Count:n, Filter:{NeedUrl:true}}；读 Result.WebResults[] 的 Title/Url/Summary/Snippet/PublishTime；Summary 空则 Snippet；PublishTime 以 1970-01-01 开头视为空；错误在 ResponseMetadata.Error，HTTP 可能 200：10401/10403/10409→403，10406/10408/10410/10412→402，700429→429。
- wsa：base https://api.wsa.cloud.tencent.com，POST /SearchPro，body {Query, Cnt: wsaCntFor(n)}；wsaCntFor(n)=min(max((n+9)/10*10,10),50)；响应 Response.Pages 为字符串数组，每个再解 JSON {Title,URL,Date,Passage,Content}；Passage 为空或等于标题时用 Content；错误在 Response.Error，HTTP 200：AuthFailure/UnauthorizedOperation/ResourceNotFound→403，ResourceUnavailable/LimitExceeded/ResourceInsufficient→402，RequestLimitExceeded→429。
- tinyfish：base https://api.search.tinyfish.ai，GET /?query=；无 count，按 n 截断约 10 条；header X-API-Key；读 results[] 的 snippet/date。
- 公共：Accept application/json；User-Agent SearchAgent；响应读取上限 4 MiB；重定向同 scheme+host 最多 10 次；错误中的 key 替换为掩码；401/402/403/429 按 key 拒绝类型处理。
- Satchel 已有 provider 行为不变；不实现 Magpie 的 mix 合并模式，保留按序回退。

## 实现要点

- internal/config/config.go:572 supportedWebProvider 增加五个名字；默认 base 表、setup 选项、config show 同步。
- internal/cli/setup.go：you 允许空 key，并明确提示无 key 走 free search；其他四个要求 key。
- internal/websearch/websearch.go：新增五个 case；每个 provider 独立函数，便于 httptest。
- query 截断按 rune 计，不按 byte；截断发生在发送前，日志与错误不包含完整 query。
- 错误映射到 Satchel 现有的 401/402/403/429 语义；HTTP 200 错误体也要识别。
- 响应字段缺失时用空字符串，不 panic；日期解析失败视为空。
- 所有 base URL 允许配置覆盖；自定义 base 仍走同一请求形状，you 的无 key 分支按 Magpie 区分。

## 质量与验证

- 每个 provider 一个 httptest：断言 method、path、query、headers、body 字段。
- you 三路：有 key POST；无 key 自定义 base GET；无 key 默认 base GET。
- deepseek 128 rune 截断；volcengine 100 rune 截断与 Summary/Snippet 回退；wsa Cnt 表驱动（1→10、10→10、11→20、50→50、100→50 按公式）与 Pages 嵌套 JSON；tinyfish 截断到 n。
- 错误体：volcengine 五个 code、wsa 五类 error、通用 401/402/403/429；断言状态码与脱敏。
- 全量 go test ./...、go vet；默认测试不访问真实 provider。

## 执行记录

已实现（2026-12-01）：

- internal/websearch/websearch.go：新增 you/deepseek/volcengine/wsa/tinyfish 到 defaultBaseURLs 与请求分支；you 支持有 key POST /v1/search、无 key 自定义 base GET /v1/agents/search、无 key 默认 GET https://api.you.com/v1/agents/search；无 key 允许列表加入 you；Provider 增加 baseConfigured，避免把默认 base 误判为自定义；deepseek 与 volcengine 的 query 按 rune 截断；公共请求保持 Accept application/json、4 MiB 响应上限、同 scheme+host 最多 10 次重定向与 key 脱敏。
- internal/websearch/magpie.go：wsaCntFor、firstRunes、readYouHits、readVolcHits、readWSAHits、volcSearchError、wsaSearchError。readHits 在通用 JSON 解码前分流 you/volcengine/wsa，因为 You 的 results 是对象而非数组。
- 错误映射：volcengine 10401/10403/10409→403、10406/10408/10410/10412→402、700429→429，其余 502；wsa AuthFailure/UnauthorizedOperation/ResourceNotFound→403、ResourceUnavailable/LimitExceeded/ResourceInsufficient→402、RequestLimitExceeded→429，其余 502；HTTP 200 的错误体同样识别。
- internal/config/config.go supportedWebProvider 增加五个名字；internal/cli/setup.go 增加五个默认 base 与选项，you 可空 key，deepseek/volcengine/wsa/tinyfish 在 setup 中要求 key；searxng 保持可空 key。
- internal/cli/web.go 无需改动；SearchWithOptions 的 count/scope 与 provider 链自然覆盖新 provider。

测试：

- internal/websearch/magpie_test.go：TestYouProviderContract（有 key POST、无 key 自定义 base、无 key 默认 base 的 URL/UA/无凭据）、TestDeepSeekContract（128 rune、Bearer、summary/date）、TestVolcengineContract（100 rune、SearchType/Count/Filter、Summary→Snippet、1970 日期清空）、TestWSAProviderContract（Cnt、嵌套 Pages、坏 JSON 跳过、Passage==Title 用 Content）、TestWsaCount、TestTinyFishContract（GET、无 count、X-API-Key、截断到 n）、TestMagpieProviderErrors（volc 4 码、wsa 4 码；直接调 ask 断言 searchRefusal.status，因为 Search 的脱敏 defer 会把错误转为普通 errors.New）、TestSearchDefaultsForNewProviders。
- internal/config/web_test.go 与 internal/cli/setup_test.go 的 provider 列表扩到 14 个；you 走空 key + free search。
- 验证通过：go test ./internal/websearch ./internal/config ./internal/cli -count=1；go test ./... -count=1；go vet ./...。

偏差：

- User-Agent 使用 Satchel 自己的 satchel-search/1，you 追加 youdotcom-integration/yetone-magpie；没有照抄 Magpie 的 magpie-search/1，避免冒充其他客户端。请求形状与凭据行为与 Magpie 一致。
- 没有实现 Magpie 的 mix 合并模式，保留 Satchel 按序回退。

## 关闭结论

未关闭。
