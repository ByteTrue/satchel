---
kind: issue
title: "Web Fetch 截断与文案"
type: feature
created: 2026-12-01
---

# Web Fetch 截断与文案

## 目标与范围

让 web_fetch 在参数夹取、正文截断、重定向和文本格式上与 Magpie 一致。

- max_chars <=0 使用默认 20000；大于 100000 静默夹到 100000；不再报 “must be between 1 and 100000”。
- 响应正文最多读 5 MiB；超过时静默截断并继续抽取文本，不返回 “response body exceeds the 5 MiB limit”。
- 重定向上限从 5 改为 10；仍保留 SSRF、scheme、凭据和超时保护。
- 补 title、annotations、url/max_chars/offset 的 description。
- 空 URL、非 http(s)、负 offset 的错误文案与 Magpie 对齐。
- 空页、offset 越界、续读提示逐字对齐。

## Magpie 文案

- 空 URL： “web_fetch needs a url”
- 非 http(s)： “web_fetch reads only http:// and https:// URLs, not <raw>”
- 负 offset： “offset can't be negative”
- 空页： “(the page has no text)”
- 越界： “(the page has %d characters, none from offset %d)”
- 续读： “[%d more characters: call web_fetch with offset=%d to read on]”
- 结果头： “URL: <final>\n” + 可选 “Title: <title>\n” + 空行 + 正文。

## 实现要点

- internal/mcpserver/server.go：max_chars 解析后夹取，不返回范围错误；offset 为负仍报错；schema 的 maximum 只作文档，不能先于 handler 拒绝。
- internal/webfetch/webfetch.go：读取上限 5 MiB；达到上限时保留已读字节并继续解析，不返回错误。HTML 被截断时尽力抽取可见文本。
- maxRedirects 改为 10；每次重定向仍重新做 SSRF 校验。
- 空页与越界文案按 Magpie 的 fetchPart 实现；offset 以 rune 计，不以 byte 计。
- 结果头使用最终 URL 与页面 title；title 为空时省略 Title 行。
- 保留现有 30 秒超时、响应大小、凭据剥离与签名 URL 处理；本 Issue 只改截断与文案。

## 质量与验证

- max_chars：缺失、0、-1、20000、100000、100001；断言最终 limit 与无错误。
- 5 MiB 边界：刚好 5 MiB、5 MiB+1、HTML 截断；断言返回文本而非错误。
- 重定向 10 次成功、11 次失败；每次跳转都经过 SSRF 检查。
- 空页、offset=0、offset=len、offset>len、多字节字符 offset；逐字断言文案。
- 非 http(s)、空 URL、负 offset 的错误文案。
- 全量 go test ./...、go vet。

## 执行记录

已实现（2026-12-01）：

- internal/webfetch/webfetch.go：`maxRedirects` 改为 10；`Result` 增加仅供 CLI 使用的 `TotalChars` 字段（不序列化）；空 URL、负 offset 文案改为 Magpie 原文；先 `url.Parse` 校验 scheme/host，语法错误返回不泄漏原文的 “not an invalid URL”，非 http(s) 回显输入；正文用 `io.LimitReader(resp.Body, maxBodyBytes)` 读取，删除超过 5 MiB 的报错；按 rune 计算 `TotalChars`，供 CLI 生成越界与续读文案。
- internal/cli/web.go：`formatFetchResult(result, offset)` 输出 `URL:`、可选 `Title:`、空行、正文；空页 `(the page has no text)`；越界 `(the page has %d characters, none from offset %d)`；续读 `[%d more characters: call web_fetch with offset=%d to read on]`，余量为 `TotalChars-NextOffset`。
- internal/mcpserver/server.go：补 web_fetch title “Web fetch”、Magpie 描述、annotations `{readOnlyHint:true, openWorldHint:true}`、url/max_chars/offset 参数描述；handler 空 URL、非 http(s)、语法错误、负 offset 文案对齐；`max_chars` <=0 默认 20000、>100000 静默夹到 100000，不再返回范围错误。
- 保留 30 秒超时、SSRF/DNS 重校验、凭据拒绝、签名 URL 下载保护；未改 5 MiB 常量本身。

测试与验证：

- internal/webfetch/webfetch_test.go：删除旧的 5 MiB 报错期望；新增 `TestFetchBodyTruncatesAtLimit`（恰好 5 MiB 与 +1 均成功且 TotalChars=5 MiB）、`TestFetchTruncatedHTMLStillYieldsText`、`TestFetchRedirectLimit`（10 次成功、11 次失败）、`TestFetchArgumentErrors`（三条逐字文案）。
- internal/cli/web_test.go：新增 `TestFormatFetchResult`，覆盖空页、offset=len、offset>len、Title、正文、多字节续读。
- internal/mcpserver/server_test.go：TestMagpieToolSchemas 增加 web_fetch 元数据与参数描述断言；新增 `TestWebFetchArgumentNormalization`（缺失/0/-5/20000/100000/100001 的最终 limit）与 `TestWebFetchArgumentErrors`（空 URL、非 http(s)、非法 URL、负 offset）。
- 通过：`go test ./internal/webfetch ./internal/mcpserver ./internal/cli`、`go test ./...`、`go vet ./...`。
- 审查修复后 `go test -race ./... -count=1` 通过；Issue 保持 `-o-`，未关闭。

## 关闭结论

未关闭。
