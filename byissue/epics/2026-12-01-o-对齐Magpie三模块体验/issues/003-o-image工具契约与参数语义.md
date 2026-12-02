---
kind: issue
title: "Image 工具契约与参数语义"
type: feature
created: 2026-12-01
---

# Image 工具契约与参数语义

## 目标与范围

补齐 generate_image 的 schema 与参数语义，使 agent 能表达 Magpie 支持的尺寸、分辨率、细节度和质量，并不再被 schema 提前拒绝 n 的越界值。

- generate_image 增加 resolution（1K/2K/4K/auto）与 complexity（low/medium/high）。
- quality 取值增加 xhigh、max。
- 补全 generate_image、generate_video、generation_result 的 title、annotations、description 与所有参数 description。
- n 接受数字与数字字符串，静默夹到 1..4；seconds 接受整数、整值浮点与数字字符串（如 6、6.0、“6”），非整数或小于 1 按 Magpie 原文报错，不静默夹取；schema 保留 1..15。
- 配置增加可选的图片分辨率设置，默认 auto；resolution 参数优先于配置，显式 WIDTHxHEIGHT 优先于 tier。
- 本 Issue 只做契约与规范化；provider payload 与 tier 落点由 005 负责，引用图与结果文本由 004 负责。

Magpie 参数描述（internal/gateway/image_mcp.go:82-113）：

- prompt: “What to draw, or how to change the reference images.”
- size: “WIDTHxHEIGHT (1024x1024, 1536x1024, 1024x1536) or an aspect ratio (16:9). Default: the model's.”
- n: “How many images (default 1).”
- reference_images: “Images to edit or draw from: <images>.”
- quality: “low, medium, high, xhigh, max or auto, for models that take it (xhigh and max: GPT Image 2.5 and later).”
- complexity: “low, medium or high: how much detail GPT Image 2.6 and later put in (default high).”
- background: “transparent, opaque or auto, for models that take it.”
- resolution: “How large to draw: 1K, 2K or 4K on the long side, with size's aspect ratio, for models that take it; auto for the model's own. Default: the user's setting.”

视频描述：

- prompt: “What happens in the video: the subject, its motion, the camera.”
- seconds: “Length in whole seconds (1-15). Default: the model's (about 8).”
- size: “An aspect ratio (16:9, 9:16, 1:1, 4:3, 3:4, 3:2, 2:3) or WIDTHxHEIGHT (1280x720; its shorter side picks 480p, 720p or 1080p). Default: the model's.”
- image: 首帧。
- reference_images: 主体参考。
- generation_result 的 id: “The id generate_image or generate_video answered with.”

## 实现要点

- internal/config/config.go：ImageDefault 增加 Resolution string，json 名为 resolution,omitempty；空值视为 auto。校验只接受 1K/2K/4K/auto（大小写按 Magpie 处理），错误信息指向配置字段。
- internal/cli/setup.go 至少显示默认 auto；是否新增交互问题由实现者选择，但不能阻塞已有配置。
- internal/mcpserver/server.go：
  - schema 增加 resolution enum 与 complexity enum；quality enum 增加 xhigh/max。
  - n 不设 maximum/minimum，避免 go-sdk 先拒；seconds 保留 minimum 1、maximum 15（与 Magpie schema 一致），handler 仍做灵活解析与 Magpie 同文案的错误。
  - 补 Title、Annotations：只读工具 readOnlyHint:true；generate_* openWorldHint:true。
- 解析 n/seconds 时接受 json.Number、float64 与字符串；n 非数字/越界夹取；seconds 非整数、<1 或 >15 返回 “seconds is a whole number from 1 to 15, not …”，缺失或空字符串用模型默认。
- resolution 规范化与 ImageTier 的完整语义放在 005；本 Issue 只保证配置与 schema 能送到下游。

## 质量与验证

- tools/list 快照：三个工具的 title、description、annotations、参数名、类型、enum、required、description。
- n=0、5、100、字符串 “8”、浮点 3.7 的行为；seconds=0、20、6.0、“6”、6.5 的行为（20/6.5 报错，6.0/“6” 为 6）。
- resolution=1K/2K/4K/auto/非法值；quality=xhigh/max；complexity 三值。
- 配置加载旧文件（无 resolution）仍成功；新字段非法时 fail closed 且错误脱敏。
- 全量 go test ./...、go vet。

## 执行记录

已实现。

- internal/mcpserver/server.go：generate_image 增加 resolution/complexity，quality 增加 xhigh/max；三个工具补 Title、Annotations、Description，全部参数补 description。generate_* 为 readOnlyHint:false、destructiveHint:false、openWorldHint:true；generation_result 为 readOnlyHint:true、openWorldHint:false。
- n 引入 ImageCount 自定义 UnmarshalJSON：接受 JSON 数字与数字字符串，缺失/0/负数归一为 1，超过 4 夹到 4，小数向零取整；不再由 handler 报错。schema 的 n 与 seconds 改为 type ["integer","number","string"] 且去掉 minimum/maximum。
- seconds 引入 VideoSeconds 自定义 UnmarshalJSON：缺失/空字符串视为未设置；整数、整值浮点、数字字符串可用；非整数、小于 1、大于 15 报 “seconds is a whole number from 1 to 15, not …”，不夹取。schema 原计划保留 1..15，但 go-sdk 在进入 handler 前按 InputSchema 校验，会返回 “validating /properties/seconds: type/minimum …” 而不是 Magpie 文案，因此放宽 schema，由 handler 保证精确语义。
- internal/config/config.go：ImageDefault/ResolvedImage 增加 Resolution；空值视为 auto；仅接受 1K/2K/4K/auto（大小写不敏感），非法值 fail closed 并脱敏。internal/cli/setup.go 增加 Image resolution 交互，默认 auto。
- internal/imagegen/imagegen.go 的 Request 增加 Resolution/Complexity，供 005 落地；internal/cli/mcp.go 传入两者。
- 测试：internal/mcpserver/server_test.go 覆盖 tools/list 元数据与描述、n 的 absent/0/-2/5/100/“8”/3.7、seconds 的 absent/6/6.0/“6”/0/20/6.5/“6.5”；internal/config/config_test.go 覆盖旧配置无 resolution、2k 接受、8K 拒绝；internal/cli/setup_test.go 输入序列加入 2K。
- 审查修复后验证（2026-12-02）：`gofmt -l .` 无输出；`go test ./... -count=1`、`go vet ./...`、`go test -race ./... -count=1` 全部通过。
- seconds 的 schema 仍放宽类型与边界，由 handler 提供 Magpie 的灵活解析与原文案；这是对“schema 保留 1..15”的有意偏离，原因如上。
- Issue 保持 -o-，未关闭。

## 关闭结论

未关闭。
