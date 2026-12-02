---
kind: issue
title: "Video 任务生命周期与尺寸"
type: feature
created: 2026-12-01
---

# Video 任务生命周期与尺寸

## 目标与范围

对齐视频任务的 busy 退避、轮询、超时后可继续查询、落盘时机，以及 Ark 的 4k/2160p 与 21:9。

- 429/503 视为 vendor busy：按 Retry-After 与指数退避等待，不直接失败。
- 轮询间隔 5 秒；单次生成最多等 10 分钟，工具超时 11 分钟。
- 10 分钟未完成时，错误必须带任务 id，并说明可以再次调用 generation_result 继续等待；任务在进程内继续，不因一次工具调用超时而取消远端任务。
- 不预创建空 mp4；只在下载完成后以独占创建写入，失败不留下 0 字节文件。
- Ark 视频 size 接受 4k/2160p，比例包含 21:9；WIDTHxHEIGHT 按短边或 Magpie 的最近档位映射。
- 完成结果在进程内保留，供 generation_result 查询；用条目上限防止无界增长。

## Magpie 参考

- 轮询：internal/imagemcp/imagemcp.go:76-78，videoPollEvery=5s，videoWait=10m。
- busy：internal/imagemcp/imagemcp.go:1005-1060。grown = 5s << min(times-1,5)；wait = min(grown, max(1m, 5s))；Retry-After 为正数时 wait = max(wait, min(n 秒, 10m))。
- 超时错误： “the video (<id>) wasn't ready after 10m0s; call generation_result with id "<id>" later to wait for it again”。
- 尺寸：internal/gateway/video.go:642-690，arkVideoRatios 含 21:9，tier 含 480p/720p/1080p/4k，2160p 等价 4k。

## 实现要点

- internal/video/protocol.go：把非 200 的 429/503 解析为 busy，读取 Retry-After；其他状态仍按错误处理。
- 轮询循环从 3 秒改 5 秒；busy 计数在成功轮询后归零。
- 任务模型区分“工具等待超时”和“远端任务失败”：前者保留任务与远端 id，generation_result 继续轮询；后者标记失败。
- 10 分钟是单次等待预算，不是远端任务取消信号；进程关闭时才取消。
- internal/video/video.go：删除开始前的 O_EXCL 预创建；下载完成后写临时文件，再以 O_EXCL 改名/创建，确保不覆盖、不残留空文件。
- Ark size 映射补 4k/2160p 与 21:9；WIDTHxHEIGHT 按 Magpie 的最近档位规则，不按短边粗略归到 1080p。
- generation manager：完成结果保留到进程退出，最多保留 1024 条元数据；超过时淘汰最旧，并让 generation_result 返回明确过期错误。保留 maxActiveGenerations=8。

## 质量与验证

- 假 provider：第一次 429 带 Retry-After，第二次 200；断言等待与成功。
- 连续 503 的指数退避上限 1 分钟；断言不立即失败。
- 10 分钟超时用可注入时钟或短预算测试；断言错误带 id，随后 generation_result 能继续并成功。
- 生成期间检查输出目录无 0 字节 mp4；失败与取消后也无残留。
- size 表驱动：16:9、21:9、4k、2160p、3840x2160、1280x720；断言 Ark payload。
- 全量 go test ./...、go vet；真实视频 provider 只声明实际跑过的。

## 执行记录

已实现并验证目标包：

- internal/video/protocol.go：非 2xx 响应改为 typed upstreamStatusError，保留状态码与 Retry-After；429/503 由任务循环识别为 busy。轮询从 3 秒改 5 秒。
- internal/video/video.go：新增 Task/Start/Wait/Cancel 与 PendingError。Wait 的 10 分钟预算不是取消信号，超时返回带远端 id 的 PendingError；失败/取消仍按原语义处理。busy 退避为 grown = 5s << min(times-1,5)、wait = min(grown, max(1m,5s))，Retry-After 为正整数时取较长等待并封顶 10 分钟；成功轮询后 busy 计数归零。
- 落盘改为先在目标目录写临时文件，成功后用 os.Link 原子独占创建目标；生成期间没有空 mp4，下载失败或取消不残留临时文件，已存在的目标不会被覆盖。
- Ark 尺寸按 Magpie internal/gateway/video.go:642-690 重做：支持 480p/720p/1080p/4k，2160p 等同 4k，比例含 21:9；WIDTHxHEIGHT 按面积最近档位和最近比例映射。
- internal/mcpserver/generation.go：完成结果保留在进程内，最多 1024 条，超限按 finishedAt 淘汰最旧；仍保留 maxActiveGenerations=8。新增 ResumableGenerationError，manager 在工具等待超时后保留任务与 Resume；generation_result 第一次拿到带 id 的超时错误，下一次调用继续等待并可取回结果。
- internal/cli/video.go：generateVideo 改为 video.Start + waitVideoTask，每次等待 10 分钟；超时转换为 mcpserver.ResumableGenerationError，任务不因一次工具调用结束而取消远端任务。EEXIST 时重新选择下一个编号。无默认输出目录时不再伪造 cwd/generated-videos；未提供 path 时由 GenerationTarget 返回配置错误。
- 审查修复：下载阶段的超时也经 waitError 转为可续等错误；os.Link 失败且非 EEXIST 时用 O_EXCL 复制兜底；本地引用图先 stat 再 open，FIFO 不阻塞。resumable finish 会释放 active 槽，generation_result 恢复前检查 8 个并发上限；resumable 任务同样记录 finishedAt 并参与 1024 条上限淘汰，避免远程任务被放弃后无限占内存。
- internal/cli/video_retry_test.go：改为真实 provider 流程，预置 hero.mp4 后生成 hero-2.mp4，并断言 hero.mp4 内容未变。

测试：
- internal/video/task_test.go：429（Retry-After: 2）后 503、再成功，断言等待序列 [2s,20ms]；30ms 等待预算超时返回 PendingError 且目录为空，随后同一任务继续并写出 mp4；下载 502 后目录为空；目标已存在时返回 os.ErrExist 且不轮询 provider。
- internal/video/size_test.go：16:9、21:9、4k、2160p、3840x2160、1280x720、1470x630、864x480，以及空/auto 与非法输入。
- internal/mcpserver/generation_test.go：ResumableGenerationError 首次暴露后下一次 Wait 启动 Resume 并完成；resumable 完成会释放 active 槽，恢复受 8 个并发上限约束；cancel 与 finish 不会双重递减；1025 条完成结果只保留 1024 条并淘汰最旧；被放弃的 resumable 任务也参与淘汰。
- internal/video/task_test.go：下载阶段 30ms 预算超时不落盘、返回 PendingError，随后同一任务可继续并写出 mp4。
- internal/video/fifo_unix_test.go 与 internal/imagegen/fifo_unix_test.go：FIFO 引用图在 2 秒内被拒绝，不阻塞。
- 审查修复后验证（2026-12-02）：`gofmt -l .` 无输出；`go test ./... -count=1`、`go vet ./...`、`go test -race ./... -count=1` 全部通过。Issue 保持 -o-，未关闭。

## 关闭结论

未关闭。
