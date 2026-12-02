# 从当前 chat 迭代出新 chat（M-353）

chat 每一轮都续接同一个 provider 会话，上下文只增不减。提示缓存一旦失效，每一轮都要重发全部上下文；上下文足够大时，这个请求本身就会超时，于是每一轮都失败，缓存也建不回来。迭代就是在这之前（或者卡住之后）把对话换到一个新 chat：旧 chat 归档为只读历史，新 chat 用同一个智能体、同一个创建人，第一条消息带上最近的对话，挂在旧 chat 上的东西一起迁过去。

开关 `chat_iterate_v1`（`FF_CHAT_ITERATE_V1`），默认关闭。关闭时接口返回 404、前端不显示入口、不做自动判断，行为与上游一致。

## 一次迭代做什么

一个事务里（`chatiterate.Service.Iterate`）：

1. 旧 chat 上 `status = 'active'` 的 `chat_wakeup` 改到新 chat，并更新 `updated_at`（已经做完判断、正要触发的 wakeup 会因为快照不一致跳过这一次，下一轮在新 chat 触发）。
2. 绑定到旧 chat 的 Super Agent 订阅（`router_chat_anchor`）改绑到新 chat，每个订阅记一条 `router_subscription_change`（`detail.reason = "chat_iteration"`）。订阅的状态账本在订阅上，不随 chat 走，自动保留。
3. 锁旧 chat，确认它是 active、不是 IM chat、没有已被领取或运行中的回合（领取时迭代的那一轮除外）；不满足就整体回滚。
4. 建新 chat：同工作区、同智能体、同创建人、同项目上下文，`work_dir` 沿用，标题加续号（「Mika」→「Mika（续 2）」→「Mika（续 3）」），标记为显式创建。
5. 旧 chat 归档，清掉 `session_id`。
6. 旧 chat 留一条 `chat_iteration_notice`，新 chat 写一条 `chat_iteration`（接续上下文）。两条都是没有任务的 assistant 消息，前端显示成折叠卡片。
7. 旧 chat 里还没被领取的回合（`queued`、`deferred`，以及领取时迭代的那一轮）移到新 chat，它们的输入消息也移过去、按原顺序排在接续上下文之后。这样越过阈值之后排队的输入不会再续接旧会话。先用 `FOR UPDATE SKIP LOCKED` 锁住这些回合，**锁之后**再检查有没有已被领取或运行中的回合：锁之前刚被领取并提交的回合会显示为 `dispatched`，领取还没提交的回合因为持有行锁被跳过、显示为没锁到的排队回合，两种都让迭代拒绝；锁之后开始的领取拿不到已锁的回合；新回合入队要锁 chat 行，迭代期间进不来。

IM 绑定、附件、草稿都不动。IM chat（有 `channel_chat_session_binding` 或 `lark_chat_session_binding`）不能迭代，它们用已有的「上下文代」在原 chat 里换会话。

加锁顺序和其它写这些行的路径一致：wakeup 触发先锁 wakeup 行再锁 chat；Router 分发先锁订阅再锁 chat。迭代按 wakeup → 订阅 → chat 的顺序加锁，新 chat 的 id 预先生成，所以 wakeup 和订阅可以在锁 chat 之前就指向它。

## 接续上下文

只从数据库取，不读旧的大会话：

- 来源（旧 chat 标题和 id）、触发原因、迁过来的订阅和 wakeup 数量；
- 最近的对话，从新到旧取，总量约 30KB，单条超过 4000 字节截断（事件批次 1500 字节），失败的回合注明失败原因；
- 最近的对话里，Super Agent 事件批次如果紧接着的回复第一行是 `[无需你处理]`，这个批次和这条回复一起折叠，原位置留一行「（此处折叠 N 条无需处理的事件批次）」，相邻的折叠合成一行（M-423）。一轮处理了几个排队批次时，这几个批次连在一起、后面跟一条回复，一起折叠。Owner 的消息、不带这个标记的回复、失败的回合、还没回复的批次，以及中间隔了别的消息的批次都原样保留。事件批次截到 1500 字节后基本只剩批次开头的固定说明，而静默回复只说明这一批 Owner 不用管，折叠掉不丢未结事项（未结事项另有一节，从数据库取）。折叠在按 30KB 选出最近的对话之后做，所以省下的空间不会被更早的消息补上；已经写入的接续上下文不会被改写。
- Super Agent chat 另外带：订阅范围内「等人处理」的 issue（状态不是 backlog / done / cancelled / in_progress，并且这个状态在 issue 所属项目的工作流里没有交接处理人，最多 20 个），以及不在最近对话里的最近 5 条对 Owner 的回复。

新 chat 的回合在没有可续接的 provider 会话时（第一轮，或者会话续不上了），领取时把这条接续上下文放在本轮输入前面交给智能体。

## 触发

- **手动**：chat 头部 ⋯ 菜单「在新对话中继续」，确认后调用 `POST /api/chat/sessions/{id}/iterate`，成功后打开新 chat。只有 chat 的创建人能做；智能体运行（即使是创建人发起的）调用会被拒绝，所以 Super Agent 不能迭代自己的 chat。
- **自动**：每个 chat 回合结束时（`CompleteTask`、`failTask`）判断：
  - 回合成功，且这一轮估算的上下文超过阈值 → 迭代；
  - 回合因 `agent_error.provider_server_error` 失败，上一轮也是同样的失败，并且这个 chat 最近一次有用量的回合估算上下文超过阈值 → 迭代。
  - 排队的回合随迭代一起移到新 chat；只有别的回合已被领取或正在运行时才不迭代，由下面的领取检查兜底。
- **领取时兜底**：一轮 chat 被领取、准备续接会话时，如果这个 chat 最近一次有用量的回合估算上下文超过阈值，就在领取时迭代，并把这一轮移到新 chat，从新会话开始。迭代不了时（例如还有别的回合在运行），这一轮留在原 chat，但不续接原会话，改为带接续上下文从新会话开始。这一步覆盖回合结束时没能迁走的情况：越过阈值的回合结束时正好被领取的下一轮、上游错误后的重试、开关打开前就已经超阈值的 chat。如果领取的回合所在的 chat 已经被迭代归档（按上面的加锁规则不应发生），这一轮也不续接原会话，改为带接续上下文从新会话开始；手动归档的 chat 不受影响。
  - 迭代后新 chat 发一次和回合完成相同的回复提醒（`chat:reply_notification`），通知 chat 创建人。

阈值（估算的上下文 token 数）：

| chat | 默认 | 环境变量 | 工作区设置（`workspace.settings`） |
|---|---|---|---|
| Super Agent chat（有订阅绑定） | 300000 | `MULTICA_CHAT_ITERATE_SUPER_AGENT_TOKENS` | `chat_iterate_super_agent_tokens` |
| 普通 chat | 400000 | `MULTICA_CHAT_ITERATE_CHAT_TOKENS` | `chat_iterate_chat_tokens` |

生效顺序：工作区设置 > 环境变量 > 默认值，两项各自回落。环境变量由服务端进程读取，对这个服务端上的所有工作区生效；值不是正整数时用默认值。工作区设置由工作区管理员在「设置 → 常规 → 对话结转阈值」里改（`chat_iterate_v1` 打开时才显示），也可以通过 `PATCH /api/workspaces/{id}` 的 `settings` 写入：必须是 100000–800000 之间的整数，否则返回 400 并写明范围；`null` 或删除 key 表示不设置。这个接口会整体替换 `settings`，所以写入时要带上现有的其他 key（设置页先取最新的工作区设置再只改这一个 key）。库里出现不合法的值（类型不对、越界）时按没设置处理并打 warn 日志；原样回传这个旧值不会被拒绝，免得挡住其他设置的保存。工作区设置在每次判断时读取，不缓存，改完从下一次判断（回合结束或领取）起生效，不需要重启。没有设置的工作区行为与之前完全相同。接续消息里写的「超过阈值 N」就是判断时用的值。Super Agent chat 的默认值原先是 150000（M-421 调到 300000）：新 chat 开头的系统提示、工具定义和接续消息就要占几万 token，150000 留给对话的空间不够。

### 上下文怎么估算

`task_usage` 记的是一轮里所有模型请求的合计，每个请求都会重发整个上下文，所以 `input + cache_read + cache_write` 大约是「上下文 × 请求数」。估算值 = 合计 ÷ 这一轮的模型请求数，即这一轮请求的平均上下文。请求数从运行记录（`task_message`）里数：第一个请求，加上每次工具结果（`tool_result`）之后模型再次输出（`text` / `thinking` / `tool_use`）的次数。一次响应里同时要了多个工具，这些工具结果都回来后才有下一次请求，所以只算一次，不会把「一次请求要了 10 个工具」误当成 11 次请求而低估。

平均值不超过这一轮结束时的上下文；下一轮第一个请求至少要重发这么多，所以一轮之内越过阈值的 chat 最晚在下一轮被发现，而工具调用多的短 chat 不会被误判。子智能体的用量和运行记录如果也计在里面，估算会稍有偏差。

## 验证

CI 里的测试：`server/internal/chatiterate/`（阈值、估算、接续上下文的组装；数据库测试覆盖迁移订阅和 wakeup、旧 chat 归档、事务失败时两边都不变、IM chat 和忙的 chat 被拒绝、阈值以下不触发、一次请求要多个工具不低估、连续上游错误触发、排队的回合随迭代移走、两个事务强制交错时刚被领取或正在领取的回合让迭代拒绝、领取时超阈值迭代或从新会话开始、已迭代 chat 里被领取的回合不续接、工作区阈值设置覆盖默认值和环境变量、不合法的设置被忽略）、`server/internal/handler/chat_iterate_settings_fork_test.go`（写入校验与 400、清除、其他 key 保留）、`server/internal/featureflags/chat_iterate_fork_test.go`、`packages/core/chat-iterate/`、`packages/views/chat-iterate/`。

端到端（界面上点按钮、Super Agent 下一批次落进新 chat、长 chat 在阈值处自动换到新 chat）CI 覆盖不到，要部署后观察。
