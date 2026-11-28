# chatgpt2api 加固版（v2）改动说明

基线：`preauthn1/chatgpt2api` 2.1.0（ghcr `:latest`，公开源码基线）
本目录 `.` 为本地加固分支，镜像标签 `chatgpt2api:latest`。

对应 `AUDIT.md` 的缺陷编号逐条修复：

| 编号 | 修复内容 | 代码位置 |
|---|---|---|
| H1 | 文本请求改为**原子抢占**：新增 `accounts.text_inflight` 列 + `AcquireTextAccount`（`UPDATE ... WHERE text_inflight < N`），释放时 `ReleaseTextAccount`；抢占时即写 `last_used_at`。并发不再集中到同一个号 | `internal/repository/account.go`、`internal/service/account.go`、`internal/service/ai.go` |
| H2 | 配置 `account.remove_conversation_after_result: true`（默认仍 false，本机部署已开）；成功调用后立即删除上游会话 | 配置 + 既有 `DeleteConversation` 路径 |
| H3 | 缓存 key 加入 **tenant（密钥 ID）与 `n`**，跨密钥不再共享响应；命中缓存时把 `usage.prompt_tokens_details.cached_tokens` 如实置为 prompt_tokens；本机配置保持缓存关闭 | `internal/service/ai.go`、`internal/handler/ai.go` |
| H4 | 对外图片 URL 不再拼请求 Host：启动时用 `image.storage.public_base_url` 注入（本机 `https://api.example.com`），未配置才退回 Host | `internal/handler/public.go`、`internal/handler/image.go` |
| H5 | 生图默认 `response_format=url`（可配置 `image.default_response_format`）；内联 `b64_json` 超过 `image.max_inline_mb`（默认 8MB）时自动改回 url | `internal/handler/ai.go` |
| M1 | `n` 真正生效：`n>1` 时多次取上游并合并 choices（上限 4）；`stream && n>1` 明确 400 而不是静默只给 1 条 | `internal/handler/ai.go` |
| M2 | 无可服务账号返回 **400**（新增 `service.ErrModelUnavailable` + `writeChatError`），其余上游故障仍 502 | `internal/service/account.go`、`internal/handler/ai.go` |
| M3 | 文本调用成功/失败都写回：`success`/`fail` 计数、`quota`/`remaining` 递减、额度耗尽置 `限流`；`text_inflight` 进入 `/api/accounts/summary` | `internal/repository/account.go` |
| M4 | `NoRoute` 不再给 `/api/*`、`/v1/*` 回 SPA HTML，统一 404 JSON | `main.go` |
| M5 | `/v1/models` 过滤上游内部模型（`reserved`/`_gate_`/`alpha_model`/`internal`） | `internal/service/catalog.go` |
| M6 | 新增按密钥每分钟固定窗口限流（`server.rate_limit_per_minute`，默认 120，超限 429 + `Retry-After`） | `internal/handler/middleware.go`、`main.go` |
| L1 | CORS 改成白名单回显（`server.cors_origins`），不再无条件 `*` + `Allow-Headers: *` | 同上 |
| L2 | 默认不把用户 prompt 写入日志表；排障时开 `log.store_request_text`，并按 `request_text_max_chars` 截断 | `internal/service/log.go` |
| L3 | `/images/*`、`/image-thumbnails/*` 支持 HMAC 签名（`image.sign_secret`）：签名含路径与 6 小时过期，未签名/过期 403 | `internal/handler/public.go`、`internal/handler/image.go` |

附带：进程启动时清零 `text_inflight` 残留（此前只有 image 侧清零）。

## 新增配置项

```yaml
account:
  text_concurrency: 2            # 单账号并发文本请求上限
  remove_conversation_after_result: true
server:
  rate_limit_per_minute: 240     # 0 = 关闭
  cors_origins: ["https://api.example.com"]
log:
  store_request_text: false
  request_text_max_chars: 500
image:
  default_response_format: url   # url | b64_json
  max_inline_mb: 8               # 超过则强制 url
  sign_secret: "…"               # 非空则图片链接必须带签名
```

## 构建

```bash
cd .
docker build -t chatgpt2api:latest .
```

## 已知保留项（未改）

- `/v1/responses` 的 `image_generation_call` 仍返回 `result` 内联 base64（该协议字段语义如此）。
- 上游 SSE 中途 `stream error` 后仍只能整条失败（已经流式输出，无法安全重试）。
- 未做多实例共享限流（单实例内存窗口）。

## 自检阶段补的两个（回归时发现）

| 问题 | 触发方式 | 修复 |
|---|---|---|
| 客户端断流后 `text_inflight` 永久不减（该账号永久少一个并发位） | 流式请求中途断开，`ReleaseText` 用已取消的请求 ctx 写库失败 | `ReleaseText` 改用 `context.WithoutCancel(ctx)` |
| 进程被 kill / 异常退出残留占用 | 重启才清零 | 调度器每轮把 `last_used_at` 超 10 分钟仍 `text_inflight>0` 的行清零（`ClearStaleTextInflight`） |

另：`/api/accounts` 响应新增 `text_inflight` 字段，便于观察占用。

## 工具调用（function calling）专项修复

实测发现四类问题（原版 2.1.0）：

| 现象 | 复现 | 根因 |
|---|---|---|
| `tool_choice=required` / 指定函数时模型直接正常作答，不调用 | 6 次里约 2–3 次违约 | 工具说明只写在 system 里，网页端模型经常忽略 |
| 流式 `delta.tool_calls` 拼不出完整调用 | `stream=true` + tools | 同上，模型不产 XML 就没有可解析内容 |
| 多轮回灌 502 `only string or list message content is supported` | assistant.tool_calls(content=null) + role=tool 回灌 | `convertMessage` 不接受 nil content，也不认识 `role=tool` |
| Anthropic `tool_choice={"type":"any"}` 不保证 `tool_use` | `/v1/messages` + tools | 同第 1 条 |

修复：

1. `protocol.ToolChoiceRequired()` 统一判定 required/any/tool/指定 function；
   required 时把"只输出 `<tool_calls>` 块"的硬性要求贴到**最后一条 user 消息**上。
2. `AIHandler.textWithTools()`：required 但首轮没解析到工具调用时，追加严格 system 指令重试
   最多 2 次；chat 非流式、流式工具分支、`/v1/messages` 三处都走它。
3. `convertMessage`：`role=tool` → 并入 user 文本 `Tool result (name): {...}`；
   assistant 空 content + tool_calls → 渲染成 `<tool_calls>…</tool_calls>` XML（修 502）。
4. 顺手两个质量修复：ChatGPT 网页端小组件 DSL（`<box>/<row>/<text>/<AsyncImage>` 等）压平成
   可读文本（`protocol.CleanWidgetText` / 流式 `WidgetStream`）；上游中途重写时按公共前缀裁剪，
   不再把整段正文重复拼一遍。

回归：`./tooltest.py` 6/6 PASS（required、指定函数、多轮回灌、流式、Anthropic、经 new-api）。
