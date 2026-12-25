# Super Agent（技术名 router）：事件捕获（S1）、派发与出口（S2）、chat 载体（v6 切片 1）、暂扣影子模式（v6 切片 2）、收件箱自动归档（S3a）、收件箱规则分流（S3b，影子）

本文件属于 `mouse9527/multica` fork（S1 是 M-85，S2 是 M-86，设计见 M-45 v5）。Super Agent（技术名 router，代码、CLI、接口、表名、开关都沿用 router）让一个智能体订阅一个范围（一棵 issue 树或一个项目），把范围内的事件写进持久的事件队列（S1）；再把攒下的事件合成一批，在锚点 issue 上给这个智能体起一次运行，并给它一个通知 Owner 的出口（S2，见后文「派发（S2）」）。v6 切片 1（M-96）让订阅可以绑定一个 chat 会话：批次写进这个会话，Super Agent 在会话里回话（见后文「chat 载体（v6 切片 1）」）。v6 切片 2（M-97）加上暂扣的影子模式：只记录「本来会扣」的收件箱条目，不真的扣（见后文「暂扣影子模式（v6 切片 2）」）。M-105 让 Owner 在页面上自己设置 Super Agent（见后文「页面设置（M-105）」）。Super Agent 只分派不干活（M-112，见后文「Super Agent 的边界」）。M-111 去掉了按每小时运行次数的自动暂停（`max_runs_per_hour` 只作提醒阈值），并把派发的系统通知直接写进 Super Agent chat、收件箱兜底（见后文「暂停（不静默）」和「出口：owner_notice」）。M-118（收件箱 S3a，设计见 M-117）在「等 Owner」的事结束后自动归档 Owner 的收件箱条目，并对账（见后文「收件箱自动归档（S3a）」）。M-133（收件箱 S3b）在影子行上记录规则判定，并按规则统计误扣率（见后文「收件箱规则分流（S3b，影子）」）。

## 开关

- `router_v1`，默认关闭。用 `FF_ROUTER_V1=true` 打开（或 `MULTICA_FEATURE_FLAGS_FILE` 里的规则）。
- 关闭时：`/api/router/*` 返回 404，`events.Bus` 监听器和对账任务都不注册，行为与上游一致。开关在启动时读一次，改了要重启服务。
- `router_dispatch`（S2），默认关闭，`FF_ROUTER_DISPATCH=true` 打开，**只在 `router_v1` 也打开时生效**。关闭时不注册派发任务，`/api/router/subscriptions/{id}/state` 和 `/api/router/notices` 返回 404，行为与 S1 一致。订阅的修改（`PATCH`）、审计记录和运行列表只要 `router_v1`。
- `router_chat`（v6 切片 1），默认关闭，`FF_ROUTER_CHAT=true` 打开，**只在 `router_dispatch` 也打开时生效**。注意两个读取时点不同：派发任务在**启动时**读一次（决定绑定了 chat 的订阅是否走 chat），`PATCH` 接口在**每次请求时**读（决定是否接受 `anchor_chat_session_id`）。所以不重启就在线打开开关的话，绑定能立刻存下来，但派发要等重启后才会写进会话。关闭时：`PATCH` 里的 `anchor_chat_session_id` 返回 400；已有的绑定保留但不用，所有订阅照旧走锚点运行，行为与 S2 一致。
- `router_hold_shadow`（v6 切片 2），默认关闭，`FF_ROUTER_HOLD_SHADOW=true` 打开，**只在 `router_chat` 也打开时生效**，启动时读一次。关闭时不注册收件箱拦截器，收件箱写入与上游完全一致；批次里也没有「Hold preview」一节。
- `router_inbox_resolve`（S3a，M-118），默认关闭，`FF_ROUTER_INBOX_RESOLVE=true` 打开，**只在 `router_v1` 也打开时生效**，启动时读一次。另外只在工作区设置里有 `router_inbox_resolve`（指定了 Owner）的工作区生效。任一缺失时不注册监听器和对账任务、不归档任何条目，行为与上游一致。开关常量放在 `internal/agentrouter/inbox_resolve.go`，没有改 `featureflags/keys.go`。
- `router_inbox_rules`（S3b，M-133），默认关闭，`FF_ROUTER_INBOX_RULES=true` 打开，**只在影子钩子注册时生效**（`router_hold_shadow` 及它依赖的开关都打开），启动时读一次。另外只在工作区设置里有 `router_inbox_rules`（规则清单）的工作区生效。任一缺失时影子行照旧写、不带判定，收件箱写入与关闭时完全一样。开关常量放在 `internal/agentrouter/inbox_rules.go`，没有改 `featureflags/keys.go`。
- `router_chat_quiet`（M-210），默认关闭，`FF_ROUTER_CHAT_QUIET=true` 打开，**只在 `router_chat` 也打开时生效**，启动时读一次。打开后批次轮次可以「静默结束」：回复留在 chat 里，但不弹 chat 回复通知（见后文「通知与显示」）。关闭时批次说明和通知都与上游一致。开关常量放在 `internal/agentrouter/chat_quiet.go`，没有改 `featureflags/keys.go`。
- `router_batch_slim`（M-240），默认关闭，`FF_ROUTER_BATCH_SLIM=true` 打开，**只在 `router_chat` 也打开时生效**，启动时读一次。打开后 chat 批次不再重复每一轮「## Super Agent」说明里已有的四段规则（见后文「使用说明随 CLI 发布」里的「每次回复的格式」一条）；锚点运行不受影响。关闭时批次说明逐字不变。开关常量放在 `internal/agentrouter/chat_slim.go`，没有改 `featureflags/keys.go`。
- `router_batch_delta`（M-1113），默认关闭，`FF_ROUTER_BATCH_DELTA=true` 打开，**只在 `router_chat` 也打开时生效**，每次领取时读。打开后，续接同一个 provider 会话的批次轮次不再重复会话里已有的内容，见后文「续接会话的批次只带变化（M-1113）」。关闭时交给智能体的批次与之前逐字一致。开关常量在 `internal/agentrouter/batch_delta.go`，没有改 `featureflags/keys.go`。
- `router_chat_working`（M-356），默认关闭，`FF_ROUTER_CHAT_WORKING=true` 打开，**只在 `router_chat` 也生效时生效**，每次请求时读。打开后 Super Agent chat 的头部多一个「正在工作」入口，chat 列表里 Super Agent chat 的条目也显示谁在干活（M-363）（见后文「chat 里的工作状态（M-356）」）。关闭时 `/api/router/chats/{id}/working`、`/scope-issues` 和 `/api/router/chats/working`、`/api/router/chats/scope-issues` 返回 404，头部和列表都不渲染、不发请求，与上游一致。
- `MULTICA_ROUTER_RECONCILE_INTERVAL`：对账周期（Go duration，如 `5m`），默认 5 分钟，最小 30 秒。

## 数据（迁移 9004–9007，只新增表）

| 表 | 用途 |
|---|---|
| `router_subscription` | 一个智能体订阅一个范围。`(agent_id, scope_type, scope_id)` 唯一。S2 用到的列（`anchor_issue_id`、合批参数、`state`）S1 只存默认值 |
| `router_event` | 事件队列。`(agent_id, event_key)` 唯一，监听器和对账都按它幂等写入；`source` 为 `bus`（监听器写的）或 `reconcile`（对账补的） |
| `router_issue_seen` | 每个订阅对每个 issue 最后见到的状态和处理人，对账按它做水平比较 |
| `router_reconcile_cursor` | 每个工作区每类边事件（新 issue、评论、最终失败）对账读到了哪里：（时间, 行 id, 订阅）键集 |

`router_subscription.reconciled_through` 是该工作区最近一次**完整跑完**的对账的上界。

S2 的迁移 9008–9013 只新增 3 张表（`router_subscription` 上 S2 用的列 9004 已经建好，不需要改表）：

| 表 | 用途 |
|---|---|
| `router_dispatch` | 每次锚点运行一行：哪个订阅、哪个任务、带了几个事件；运行（连同系统重试）结束后记 `outcome` |
| `router_subscription_change` | 订阅的审计记录：谁改的（`actor`）、凭谁的权限（`authorized_by_user_id`）、经哪个智能体的哪次运行代办（`via_agent_id`、`via_task_id`）；订阅删掉后保留 |
| `owner_notice` | 「通知 Owner」：收件人、标题、正文、关联 issue、紧急程度、`dedupe_key`（同一发送者、同一收件人内唯一）、各渠道投递结果 `channel_states` |

回滚：按 9013→9004 的顺序执行 down（只回滚 S2 就到 9008 为止），表连同数据一起删除；上游表不受影响。

9004 的建表语句放在 `DO` 块里用 `EXECUTE` 执行：sqlc 把迁移目录当 schema 读，直接写的 `CREATE TABLE` 会让 `make sqlc` 往共享的 `pkg/db/generated/models.go` 加 Super Agent 的结构体，而对 sqlc 看不见的表写 `ALTER TABLE` 会让生成直接失败。Super Agent 只用手写 SQL，不需要这些结构体。**以后的 Super Agent 迁移（包括 S2）也要把建表、改表放进 `DO` 块**；`CREATE INDEX CONCURRENTLY` 不能放进 `DO` 块，sqlc 也不读索引语句，照常单独成文件。`TestRouterTablesStayInvisibleToSqlc` 检查所有 `*_router_*.up.sql`。

## 捕获什么

| 事件 | 来源 | `event_key` |
|---|---|---|
| `issue_created` | 范围内新建的 issue（含新子 issue） | `issue:{id}:created` |
| `status_changed` | 状态与 `router_issue_seen` 不同 | `issue:{id}:status_changed:{updated_at}` |
| `assignee_changed` | 处理人与 `router_issue_seen` 不同 | `issue:{id}:assignee_changed:{updated_at}` |
| `comment_created` | 新评论 | `comment:{id}` |
| `task_failed` | 运行最终失败（还要自动重试的失败不算） | `task:{id}:failed` |

- **范围**：`issue_tree` 是根 issue 及其后代（最多 32 层），`project` 是项目里的 issue（按 issue 自己的 `project_id`）。
- **最窄范围**：同一个智能体的多条订阅都覆盖某个 issue 时，事件只记到最窄的那条：离 issue 更近的树根优先，任何树优先于项目，同级取创建最早的。不同智能体各记各的。
- **self**：事件的 actor 是订阅的智能体，**并且**动作来自这个 Super Agent 自己的运行时，`self=true`（S2 不会因为它派发运行）。自己的运行只有两种：订阅绑定的 chat 里的轮次（批次轮次和 Owner 发起的轮次都算），以及派发为这条订阅启动的运行（含系统重试）。判定在 `run_origin.go` 的 `ownRunSQL`（M-193、M-233）。除此之外的动作都按别人的事件处理，能触发批次：
  - 同一个智能体在 issue 任务（包括锚点 issue 上的普通任务）、别的 chat 里做的事；
  - 服务端以这个智能体名义写的 issue 和评论，例如进化的分析、精简检查、提案 issue，提案上的补充证据和变差提示评论，自动化（autopilot）以智能体名义建的 issue；
  - 找不到发起运行的动作：记录里没有运行，或者运行不是这个智能体的。M-193 时这类按「自己」处理，**M-233 去掉了这个保守默认**（Owner 2026-11-24）。
- **怎么认出 Super Agent 自己的写入**：Super Agent 轮次通过 API 做的写入都会记下运行。评论记 `comment.source_task_id`（来自服务端可信的 `X-Task-ID`）；建 issue 记 `origin_type=agent_create` 加 `origin_id`；改状态、改处理人的 Bus 事件带 `ActorTaskID`（`UpdateIssue`、批量更新）；运行失败本身就是运行。快捷动作（quick action）由智能体执行时，评论现在也记 `source_task_id`（M-233 补上）。建 wakeup、订阅变更、通知都不是事件，不参与判定。对账补到的状态和处理人变化不知道 actor，`self=false`（与以前相同）。
- **防自循环刹车（M-233，`self_loop.go`）**：如果某条写入路径以后丢了运行 id，Super Agent 会被自己叫醒。兜底规则：一条订阅**最近连续 5 次**运行都是只由它的智能体自己的事件启动的（批次里每个非 self 事件的 actor 都是这个智能体），而最近一次运行不到 15 分钟，那么下一批同样只有智能体事件的批次先不派发，事件留在待处理里。15 分钟后派发；期间任何别人的事件到来，批次立即派发，并带上积压的事件。刹车生效时给 Owner 发一条普通通知「Super Agent may be waking itself」，每条订阅每小时最多一条。什么都不丢，也不暂停订阅。代价：Super Agent 把活交给同一个智能体做时，执行者的进展也是「只有智能体」的批次，连续 5 批之后最多每 15 分钟进一次 chat。
- **状态和处理人的 actor**：只有当事件负载里的 issue（状态、处理人、`updated_at`）就是记录变化时数据库里的状态，才记上事件的 actor；否则（这次变化之后又被别人改了）actor 留空。负载时间只精确到秒，同一秒内两次写入、字段又相同的，记到先处理的那个事件上。
- 事件 `payload` 只放引用和变化的字段，不放评论正文。回合失败或被取消、事件被退回队列时，结算往每条退回的事件的 `payload` 里写 `returned_by_task_id`（那次失败的运行 id，M-671，见「到点就发」），之后一直留着；`multica router events` 会原样显示它。

## 两条路径

1. **监听器**（`events.Bus`，同步、进程内）：只在该工作区有启用的订阅时工作。订阅在进程内缓存 30 秒，本进程改订阅时立即失效；缓存过期时只有一个发布者去重新加载，其他发布者照用旧缓存、不等待；加载失败按 1 秒起、翻倍、最多 30 秒退避。每个事件（含可能的缓存加载）共用一个 500ms 的超时，做一次祖先链查询和一个短事务；失败只记日志（日志带进程内累计的 `failures_total`），不影响原请求。
2. **对账**（DB 调度器，全局一个租约）：每个周期对每个有启用订阅的工作区（每个工作区单独 1 分钟预算），
   - 先比较 issue 当前的状态、处理人和 `router_issue_seen`，补出差异（逐个 issue 提交）；
   - 再按（时间, 行 id, 订阅）顺序分批（每批 500 行）补新 issue、评论、最终失败的运行，从 `router_reconcile_cursor` 记的位置往后读，**每批提交后游标就前进**，所以预算用完被打断的一轮也保留已做的部分，下一轮接着做；不早于订阅开始捕获的时间；按 `event_key` 去重；
   - 三类都追上之后，再把最近 10 分钟重读一遍，补晚提交的行（只补、不动游标）；
   - 跳过最近 30 秒内的变化，避免和还在写的监听器抢。
   - 全部做完才更新 `reconciled_through`。

**并发**：同一个（订阅, issue）的监听器和对账都先锁住 `router_issue_seen` 那一行，再在同一事务里读 issue 当前状态来比较。所以它们按加锁顺序、对着最新已提交的状态比较，拿着旧快照的一方不会把 seen 改回去，也不会写出方向相反的事件。

对账补进来的每一行都是一次 **`capture_miss`**：监听器漏掉、对账补上的事件数。

已知局限：

- 状态在一个对账周期内 A→B→A 翻回去，对账只看到当前状态，这次抖动会丢（设计上接受）。
- 多副本部署时，新订阅在其他副本最多 30 秒看不见，这段时间的事件由对账补，也会计入 `capture_miss`。
- 订阅开始后才创建、又在一个对账周期内被移进范围的 issue，监听器只把它当作移入（不记事件），对账会补一条 `issue_created`，同样计入 `capture_miss`。
- 写事件时会确认订阅仍是启用的，所以拿着暂停或删除前缓存的监听器不会再写进来；但暂停或删除恰好在这次写入的事务进行中提交时，仍可能留下一条，它照样能按订阅 id 查到，删工作区时清掉。
- 如果一个工作区每 10 分钟里的新行多到一轮预算重读不完，回看阶段总被打断，`reconciled_through` 就不前进（前进阶段不受影响）。`reconciled_through` 停在过去，就说明对账没跑完。

## 订阅与暂停

- 新建订阅时，把范围内每个 issue 的当前状态记为基线，所以已有的状态不会被当成漏掉的变化。
- 暂停：停止捕获，清掉这条订阅的基线；已经暂停的订阅再暂停不改原来的原因。恢复：从恢复那一刻重新捕获并重建基线，暂停期间的变化不补、也不算 `capture_miss`。
- 权限（S2 起）：
  - **成员**：能管理该智能体（智能体所有者或工作区所有者、管理员）就能给它建订阅；修改、暂停、恢复、删除：创建它的成员、被订阅智能体的所有者、工作区所有者或管理员。
  - **智能体订阅自己**：照旧允许，不需要成员授权。
  - **智能体代建、代改**（给别的智能体）：只看这次运行的发起人（任务的 `originator_user_id`），不看提示词。运行必须还没结束，发起人必须是工作区成员，并且按上面成员的规则有权操作目标智能体或订阅。没有人类发起人的运行（autopilot 的规则所有者、owner_fallback 归责）没有这个权限。代建的订阅记为该成员创建（`created_by_type=member`、`owner_user_id` 也是该成员），代办的智能体和运行记在 `via_agent_id`、`via_task_id`。
  - 每次创建、修改、暂停、恢复、删除和自动暂停都写一条 `router_subscription_change`，`multica router changes <id>` 可查（派发自动解除旧的 `rate` 暂停记为 `resume`、`actor_type=system`）。
  - 读取对工作区成员开放，私有项目里的 issue 按现有的可见性规则过滤。

## API 与 CLI

| CLI | API |
|---|---|
| `multica router subscribe --agent <名或ID> (--issue <键> \| --project <ID>) [--events a,b]` | `POST /api/router/subscriptions` |
| `multica router list [--agent]` | `GET /api/router/subscriptions` |
| `multica router get <id>` | `GET /api/router/subscriptions/{id}`（含 `event_count`、`capture_miss`、`reconciled_through`） |
| `multica router pause\|resume <id>` | `POST /api/router/subscriptions/{id}/pause\|resume` |
| `multica router delete <id>` | `DELETE /api/router/subscriptions/{id}` |
| `multica router events [--subscription] [--since 2h\|RFC3339] [--state pending\|consumed] [--source bus\|reconcile]` | `GET /api/router/events` |
| `multica router scope <id> [--all]` | `GET /api/router/subscriptions/{id}/scope` |
| `multica router covering <issue>` | `GET /api/router/issues/{id}/covering`（M-194） |
| `multica router update <id> [--anchor] [--events] [--debounce] [--max-wait] [--max-runs-per-hour]` | `PATCH /api/router/subscriptions/{id}` |
| `multica router changes <id>` | `GET /api/router/subscriptions/{id}/changes` |
| `multica router release --chat <current\|会话> [--keep]` | 多次 `DELETE`，或 `pause` 后 `PATCH anchor_chat_session_id=none` |
| （`--anchor-chat current`、`--chat current` 的解析） | `GET /api/router/chats/current` |
| （页面：Super Agent chat 的「正在工作」面板，M-356） | `GET /api/router/chats/{id}/working`、`GET /api/router/chats/{id}/scope-issues` |
| （页面：chat 列表的工作状态，M-363） | `GET /api/router/chats/working`、`GET /api/router/chats/scope-issues` |
| （页面：Super Agent chat 的待发事件和「立即发送」，M-659） | `GET /api/router/chats/{id}/pending`、`POST /api/router/chats/{id}/pending/send` |
| `multica router runs [--subscription]` | `GET /api/router/dispatches` |
| `multica router state get <id>` | `GET /api/router/subscriptions/{id}/state` |
| `multica router state set <id> --expect-revision N (--state \| --state-file \| --state-stdin \| --clear)` | `PUT /api/router/subscriptions/{id}/state` |
| `multica notify owner --title … [--body…] [--ref <issue>]… [--urgency normal\|high] [--dedupe-key] [--subscription]` | `POST /api/router/notices` |
| `multica notify list [--subscription]` | `GET /api/router/notices` |

`subscribe` 也接受 `--anchor`、`--debounce`、`--max-wait`、`--max-runs-per-hour`。`POST /api/router/subscriptions` 还接受 `anchor_chat_session_id`，建订阅时直接绑定 chat（M-105，需要 `router_chat`）。

订阅 ID 可以用前缀。智能体在运行里调用 `subscribe` 时可以省略 `--agent`，默认订阅自己。

## 怎么看 capture_miss

- `multica router get <id>` 或 `multica router list` 的 `CAPTURE MISS` 列：这条订阅累计的对账补录数；`RECONCILED THROUGH` 列：它覆盖到什么时候。
- `multica router events --source reconcile`：逐条看补了哪些。
- 对账任务每次运行把本次补录数写进 `sys_cron_executions`（`job_name='router_reconcile'` 的 `result`），补到时也打一行 `router: reconcile added events the listener missed` 日志。

**只有对账确实跑完了，`capture_miss` 才能当覆盖证据**：先看 `reconciled_through` 是否接近现在（落后不超过一两个对账周期）。它停在过去或是 `never`，说明对账没跑完，这时 `capture_miss` 为 0 不说明任何问题；去看 `router: reconcile did not finish` 日志和 `sys_cron_executions` 里 `router_reconcile` 的失败记录。

`reconciled_through` 正常前进、`capture_miss` 持续为 0，说明 Bus 覆盖了这几类写入路径，可以考虑放宽对账周期；持续非 0，按 `kind` 找没有发布 Bus 事件的写入路径。

## 派发（S2）

### 合批

- 派发任务每 15 秒跑一次（DB 调度器，全局一个租约；并发跑也安全）。
- 订阅下**别人造成的**（非 `self`）未消费事件满足任一条件就派发：最后一个事件之后 `debounce_seconds`（默认 10，最小 10；M-692 之前是 60，那时建的订阅保留原值）内没有新事件；或最早的那个已经等了 `max_wait_seconds`（默认 600）。
- 批次投进 chat 时（`router_chat` 打开），批次一到期就投，不等下一次派发任务，见下面「到点就发」。
- 一批最多 200 个事件，按捕获顺序；自己的事件（`self`）不会触发派发，但会跟着下一批一起被标为已消费，不写进提示词。
- 没有锚点的订阅只捕获、不派发：`issue_tree` 默认锚点是树根；`project` 订阅要用 `--anchor` 指定（S1 建的项目订阅没有锚点，所以打开 `router_dispatch` 后也不会派发，直到设置锚点）。

### 到点就发（M-671）

派发任务由 DB 调度器按自己的 tick 跑，批次到期后还要等下一次 tick，所以从最后一个事件到投进 chat 要等防抖时间再加最多一个 tick。现在批次到期就投：延迟就是防抖时间本身（或 `max_wait_seconds`）。防抖时间、`max_wait_seconds`、批次正文和「上一批回合没结束就不投新批次」都不变；派发任务照常跑，作为兜底。只在 `router_chat` 打开时生效（和 chat 的待发提示条同一个开关），不另设开关。

- **定时器**（`agentrouter/due_timer.go`，进程内）：订阅的待发内容一变（事件被捕获、批次投出、回合结算、调度自动暂停或解除暂停，也就是推 `chat:router_pending` 的那些时机），就按这条订阅的到期时间（`min(最后一个事件 + debounce_seconds, 第一个事件 + max_wait_seconds)`）重新定一个定时器；同一个 chat 上的其他订阅一起重定（一个回合结束可能同时放行它们）。防抖期间来了新事件，定时器就顺延到新的到期时间。没有待发、订阅暂停或停用时取消定时器。到期时间用数据库时钟算出剩余秒数，再加 20 毫秒余量。每次重新安排先取一个递增序号再查库，同一条订阅只接受比上次已生效的更新的安排：查得早、生效得晚的旧结果（比如批次投出后读到空队列，这时新事件刚挂好定时器）不会取消或改回新的定时器。每次变化都在提交之后才重新安排，所以序号最新的那次读到的就是最新状态。
- **到点投递**走派发任务同一个 `dispatchOne`，多带一个条件：拿到订阅和 chat 的咨询锁、订阅行锁并读出批次之后，按派发任务同一条规则，对**这一批实际要投的事件**判断是否到期（这些事件里最后一个已过 `debounce_seconds`，或第一个已等满 `max_wait_seconds`），没到期就不投（例如别的副本上的旧定时器在新事件之后触发），按新的到期时间再定一次。判断用的就是要投的那批事件：捕获不锁订阅，新事件可以在任何更早的检查和读批次之间提交，如果先查到期再读批次，就会把刚提交的新事件提前带出去。被 200 条上限截断的批次按它自己带的事件判断。所以不会提前投出半批；和派发任务、「立即发送」同时触发时，靠同样的锁和「只消费未消费的事件」只投一次。
- **到期时投不出去**（上一批回合还开着、智能体这时不能接、锁被别的派发拿着、自循环刹车）：这次不投，定时器也不再重试，留给回合结算或下一次派发任务。回合正常结束的结算会再次触发这条订阅的定时器，批次立刻投出。
- **失败回合的重投节奏不变**：回合失败或被取消时，结算把这一批的事件退回队列，定时器从不重投这些退回的事件；否则一个每次都很快失败的批次，会在每次结算后立刻再投，形成紧密循环。归属按事件实际所在的批次记，不靠时间戳推断：结算退回事件时，在每条事件的 `payload` 里写入 `returned_by_task_id`（失败的那次运行），挂定时器和投递时复核到期都不计带这个标记的事件（`notReturnedSQL`）。所以投递事务开始后、读批次前才入队、被这一批一起投出的事件，失败后同样算退回的事件；单有退回的事件不挂定时器；Super Agent 自己的、本来只搭车的事件也不会让它们被重投；退回的旧事件早已等满 `max_wait_seconds`，也不能让新事件跳过防抖。普通新事件到期时，连同退回的事件一起投出；没有新事件时，由派发任务按原规则重投。不需要迁移。
- **回合一结束就结算**：服务端收到 `task:completed`、`task:failed`（`retry_pending` 为真的不算，那次运行还没结束）、`task:cancelled` 时，如果这个工作区有没结算的派发，就立刻结算一次（和派发任务的结算是同一段代码，条件更新，重复跑也只结算一次），不再等下一次 tick；结算触发定时器，被挡住的批次随即投出。
- **兜底**：定时器只在进程内，重启就丢；事件被别的副本捕获时，定时器在那个副本上。丢了的、没定上的，由派发任务在下一次 tick 补投。
- 测试：`due_timer_db_test.go`：到期就投、不等 tick（`TestABatchGoesOutWhenDue`）；防抖期间来新事件会顺延、旧定时器不会投出半批、`max_wait` 照常生效（`TestALaterEventMovesTheDueTime`）；定时器、派发任务、立即发送同时触发只投一次（`TestATimerTheSchedulerAndARequestSendOnce`）；回合没结束不投、结束后不等 tick 就投（`TestADueBatchWaitsForTheOpenTurn`）；定时器丢了由派发任务补投（`TestADispatchPassSendsWhatALostTimerMissed`）；投递读批次前提交的新事件不会被提前带出（`TestAnEventDuringTheTimersDispatchIsNotSentEarly`）；旧的安排不会取消新的定时器（`TestAnOlderScheduleDoesNotCancelANewerTimer`）；失败回合退回的事件不被定时器重投，只有搭车的自己的事件时不挂定时器，普通新事件照样等满自己的防抖再连同它们投出，派发任务照常重投（`TestAFailedTurnIsRetriedAtThePassesPace`）。投递读批次前入队、被这一批投出的评论，失败后在没有新事件时不会在 tick 前重投（`TestAnEventTakenIntoAFailedBatchIsNotResentEarly`）。

### 锚点运行

- 走与「提及一个智能体」相同的入队路径（`service.EnqueueRouterRun`），所以归责、私有项目、triage 守卫和 `(issue, agent)` 唯一索引都照旧；没有成员是这次运行的发起人。daemon 不用改：批次写进任务的 `handoff_note`，渲染进提示词。
- 提示词里有：本批事件（时间、issue、类型、变化、谁做的）、范围内未关闭的 issue（最多 40 条，按最近更新）、订阅的 `state` 和 revision，以及继续查询、写 state、通知 Owner 的命令。
- **按 Super Agent 串行**（见下面「并行与串行」）：同一条订阅同时只有一个运行；同一个智能体的不同订阅可以并行。
- 这个智能体在锚点 issue 上已有排队的运行，或锚点 issue 在 triage 中：本轮不派发，下一轮再试。所以同一个智能体的两条订阅用同一个锚点 issue 时，实际上还是排队；要并行就各用各的锚点 issue。

### 并行与串行（M-104）

Owner 2026-11-16 定：Super Agent 是实例（像 issue），智能体只是执行模板。同一个智能体可以配多个 Super Agent（多条订阅、多个 chat），不同 Super Agent 并行，取代 S2 的「按智能体加锁、同一智能体同时只有一个在途运行」。

**串行单位是 Super Agent 实例**：

| 订阅 | Super Agent 实例 | 派发时拿的锁（事务级 advisory，拿不到就跳过这一轮） | 有在途运行就不派发 |
|---|---|---|---|
| 没绑 chat（锚点运行），或 `router_chat` 关闭 | 订阅 | `router:sub:<订阅>` | 这条订阅有没结算的派发 |
| 绑了 chat（`router_chat` 打开） | chat 会话 | `router:sub:<订阅>` 加 `router:chat:<会话>` | 这条订阅有没结算的派发，或这个会话里有任何订阅没结算的批次轮次 |

- 多条订阅绑同一个 chat 时按会话串行：它们共享会话上下文，一个会话同时只有一个批次轮次。
- 订阅之前有一个没结算的锚点运行、后来绑了 chat：等那个运行结算后才往 chat 写批次。
- 绑定是在订阅的行锁下读的；改绑定（`router update --anchor-chat`）也先锁这一行，所以派发事务里读到的绑定在提交前不会变。
- 不同 Super Agent 不互相等待。并发上限交给认领：智能体的 `max_concurrent_tasks`、runtime 的上限（`agent_runtime.max_concurrent_tasks`），以及上游认领本来就有的「同一 issue 同一智能体」「同一 chat 会话」串行。超过上限时，任务在队列里等，批次已经交给这个任务（事件 `consumed_task_id` 指向它），不会丢；它最终失败或被取消时，结算照旧把事件退回队列。
- 不需要迁移：会话串行靠 `router_dispatch.task_id` 关联到任务的 `chat_session_id` 判断。

**原来按智能体加锁保护的东西，现在怎么保证**：

- **事件消费**：事件按订阅存。派发在订阅行锁下读批次，写 `consumed_task_id` 时还带 `consumed_task_id IS NULL`，同一事件不会进两批。
- **`state`**：按订阅存、带 revision。同一订阅串行，所以同一时间只有一个运行读写它；不同订阅的 state 互不相干。写入照旧要带 revision，冲突返回 409。
- **结算与退回**：按派发行处理，只退回这个任务消费的事件（`consumed_task_id = 任务`），不涉及别的订阅。
- **每小时提醒阈值**：按订阅计数（`router_dispatch.subscription_id`），在订阅行锁下数，和派发写入在同一事务；提醒按「订阅、小时」去重，只提醒，不拦派发。
- **暂停**：按订阅（`UPDATE … WHERE paused_reason IS NULL`），通知按「订阅、原因、小时」去重。
- **chat 会话**：会话锁加「会话内没有在途批次」保证一个会话同时只有一个批次轮次；上游认领也按会话串行；Owner 的发言优先级仍高于批次。
- **多副本、滚动升级**：订阅行锁 `FOR UPDATE` 始终在，旧版本（拿智能体锁）和新版本同时派发同一订阅时也由它串行，后到的看到在途派发就跳过。

### 运行结束

- 每轮先结算：沿 `retry_of_task_id` 跟踪系统重试，整条链都结束才结算。有一次 `completed` 就记 `completed`；否则记 `failed`，把这批事件的 `consumed_task_id` 清空，**重新排队**，下一批再带上（至少一次投递；Super Agent 的动作要能重复执行，这是对提示词的要求）。运行行被删掉的也按失败处理。

### 暂停（不静默）

Super Agent 只要范围里有事件就一直派发，直到 Owner 主动暂停或解除（2026-11-17 Owner 决定，M-111）。派发只在以下情况把订阅的 `paused_reason` 设为 `agent_unavailable`，**捕获继续**，只停派发，并给 Owner 发一条紧急通知（每个订阅、原因、小时只发一条），正文写明原因、积压的事件条数和恢复命令：

- 智能体被归档、没有 runtime，锚点 issue 被删，或入队被拒（私有项目无权限、工作区归责 fail-closed）；
- 绑定的 chat 不可用（见「chat 不可用时」）。

`multica router resume <id>` 清掉原因，暂停期间攒下的事件作为一批派发。手动 `pause` 仍是 S1 的含义（停止捕获）。通知的收件人是订阅的 `owner_user_id`，没有时是智能体所有者。绑定了可用 chat 的订阅，通知直接写进这个 chat（见「出口：owner_notice」的 chat 适配器），收件箱只做兜底。

**运行次数不再导致暂停**。`max_runs_per_hour` 现在是提醒阈值（默认 20，范围 1–60）：派发写入后数最近一小时的派发次数（含这一次），超过阈值就给 Owner 发一条普通通知「Super Agent busy」，说明次数、阈值和可选的处理办法（看 `router runs`、调高阈值、或手动暂停），**派发照常继续**。每个订阅每个整点小时最多一条（`dedupe_key = router_busy:<订阅>:<小时>`）。防循环靠原有机制：自己的动作不触发批次、同一个 Super Agent 串行、合批的静默期和最长等待。

兼容：字段、9004 的 CHECK（仍允许 `rate`）和数据库默认值都不改，没有迁移。新订阅的默认值从 6 改为 20（服务端 `DefaultMaxRunsPerHour` 和前端 `ROUTER_BATCHING`；数据库列默认值 6 只在绕过服务端直接插行时生效）。已有订阅保留原值，含义变为提醒阈值。旧版本留下的 `rate` 暂停，新版本每轮派发会自动解除（`paused_reason` 清空，`router changes` 里记一条 `resume`、`actor_type=system`、`detail.reason=rate`），积压的事件作为一批派发；滚动升级期间旧副本若又按 `rate` 暂停，下一轮也会被解除。

### state

`router_subscription.state`，文本，最多 8KB（超出返回 413），带 `state_revision`。写入必须带上读到的 revision，不一致返回 409，由调用方重读、合并再写。只有被订阅的智能体本身和工作区所有者、管理员能写；工作区成员能读。各 issue 正文的「已定决定」仍是唯一事实，`state` 只是 Super Agent 自己的索引。

## Super Agent 的边界

Super Agent 只做分派、跟踪、转告，不自己干活。实质性工作交给 worker，通过 issue 交付。

- **Super Agent 可以做的**：为了分派和转告而读状态，包括读 issue、评论、运行状态、订阅状态，查 PR 或 Actions 运行的状态；以及 issue 和项目操作：创建、指派、改状态、评论里 @ 处理人、更新 Super Agent `state`。
- **Super Agent 不做、要交出去的**：查询或分析业务数据（数据库、日志、指标）、调研、诊断根因、写方案或文档、改代码或配置，以及任何以「结果本身」为交付物的工作。
- **怎么交**：
  - 较小的事：开本地 Multica issue，指派给合适的 worker，在 chat 里告诉 Owner 开了哪个、交给了谁。
  - 值得仓库跟踪的事（会产生 PR 的代码改动、需要公开留档的设计结论）：开本地 issue，并同步开 GitHub issue，按 skill `github-evidence` 在本地 issue 的 metadata 里关联 `gh_issue`。
  - 运维、环境、凭据类：只开本地 issue，不上 GitHub。
- **Owner 在 Super Agent chat 里直接提问时**，规则相同：一句话就能答、而且答案就是现有状态的，直接答；需要动手查或分析的，开 issue 交出去，在 chat 里回一句「已交给 X：M-N」。

这些只是指令，运行时不限制 Super Agent 能用的工具。批次消息里有同样内容的简短版本（`server/internal/agentrouter/dispatch.go` 的 `routerBoundary`），两边要一起改。

## 出口：owner_notice

- `multica notify owner` 写一行 `owner_notice`，再交给各渠道适配器；Super Agent 只调用这一个原语，不知道渠道。
- 收件人：带 `--subscription` 时是该订阅的 `owner_user_id`（没有时是智能体所有者），智能体只能用自己的订阅；不带时，智能体通知自己的所有者，成员通知自己。
- `--dedupe-key` 只在同一发送者（成员、智能体或系统）发给同一收件人的通知之间去重：重复发送返回第一条（HTTP 200，`created=false`），不会再投递。别人用同一个键发的通知互不影响，也读不到。智能体每小时最多发 30 条（429）。
- **适配器**（`agentrouter.Adapter`）：按顺序投递。投递前先把该渠道记为 `unknown` 再发送，发完写 `sent`、`failed` 或 `skipped`；**`unknown` 不自动重试**（发送不幂等）。派发在事务里写的系统通知（暂停、运行过多），提交后立即投递；进程在这之间退出的，下一轮派发补投：只补投 15 分钟内、还没有任何渠道发出（`sent`）的通知；已经有渠道发出的通知，之后新增或新开的渠道不会再投一次。派发用的通知器在 `router_chat` 打开时依次是 chat、收件箱；`multica notify owner` 走的通知器只有收件箱。
- **兜底适配器**（`FallbackAdapter`）：前面已有渠道 `sent` 时，它不再投递，记为 `skipped`（`sent through another channel`）。收件箱是兜底适配器。
- **chat 适配器**（M-111，`chat_notice.go`）：只投派发自己的系统通知（`sender_type=system` 且有 `source_subscription_id`），智能体发的通知记 `skipped`。订阅绑定的 chat 要能用：`active`、智能体相同、创建者就是通知的收件人且仍是工作区成员，否则记 `skipped`，由收件箱兜底。投递是 `service.PostRouterChatNotice`：在会话锁下写一条普通 assistant 消息（`message_kind=message`，没有任务，与 Mika 开场白同一写法），正文以「[Super Agent 系统通知 · 非 Super Agent 回复]」开头，接标题和正文；提交后广播 `chat:message`（带消息 id），并发 `chat:reply_notification`（只发给会话创建者在该工作区的连接），所以 Owner 收到与 Super Agent 回复相同的系统通知，会话也算未读。智能体不会把这条消息当作输入。
- **收件箱适配器**：写一条 `type=router_notice` 的收件箱条目，`severity` 为 `action_required`（`--urgency high`）或 `info`，issue 是第一个 `--ref`；走现有的收件箱资格检查（私有项目不可见的成员会得到 `skipped`）。这个类型不在通知分组里，不会被静音或专注模式过滤。前端把它当未知类型：列表和详情显示标题和正文，详情头部没有类型名称（本切片不改前端）。IM 适配器只留接口。

## chat 载体（v6 切片 1）

设计见 M-95「已定决定」2026-11-16。订阅绑定一个 chat 会话后（`router_chat` 打开时），派发不再在锚点 issue 上起运行，而是把批次写进这个会话、由一个 chat 任务读它。Owner 在同一个会话里和 Super Agent 说话，Super Agent 也在这里回话。合批、每小时提醒阈值、暂停、`state`、结算与重派都和锚点运行一样；串行单位是会话（见「并行与串行」）。

### 绑定

- 迁移 9014 新增 `router_chat_anchor(subscription_id, workspace_id, chat_session_id, …)`，不改 `router_subscription`、`router_dispatch`。订阅的 JSON 多一个 `anchor_chat_session_id`。
- `multica router update <id> --anchor-chat <session-uuid>`（API：`PATCH /api/router/subscriptions/{id}`，`anchor_chat_session_id`）。服务端校验：会话在本工作区、没有归档；会话的智能体就是订阅的智能体；会话的创建者就是订阅的 Owner（`owner_user_id`，没有时是智能体所有者）；订阅仍有锚点 issue（派发记录照旧写它，锚点 issue 继续当看板）。
- `--anchor-chat none` 解除绑定，回到锚点运行。绑定、解绑都记在审计里（`detail.anchor_chat_session_id`）。

### 批次怎么进会话

- `service.EnqueueRouterChatRun`（`server/internal/service/router_chat_run.go`）在一个事务里做和成员发消息相同的事：锁会话 → 建 chat 任务 → 任务拥有自己的输入 → 写一条 `role=user`、`message_kind=router_batch` 的消息。daemon 不用改：认领时这条消息就是本轮的输入。
- 批次正文第一行是「[Super Agent 事件批次 · 非 Owner 发言]」，因为认领时多条输入直接拼接、不带作者；正文告诉 Super Agent：有话要 Owner 知道或决定才回文字，否则不输出文字。
- 批次任务优先级 1，Owner 的 chat 是 2：排队中的 Owner 发言先被认领；正在跑的批次不会被打断。批次任务没有发起人（`originator_user_id` 为空，Super Agent 在其中没有任何成员的授权），归责照旧回落到智能体所有者，`initiator_user_id` 是会话创建者。
- **私有项目围栏与锚点运行一致**（MUL-8472）：批次里有 issue 标题和评论内容，所以写入之前先对锚点 issue 做 `guardRunProjectAccess`。这里要求两个人都能看到这个项目：一是会话创建者（批次写进的是他的会话），二是智能体所有者（在他的 runtime 上执行）。任一方看不到，就返回 `ErrProjectAccessDenied`，映射为 `ErrRunRefused`：派发暂停（`agent_unavailable`），并通知 Owner（会话可用，所以写进会话，见「暂停（不静默）」），批次消息和任务都不写。
- 和锚点运行的一个差别：锚点 issue 进入 triage 时，锚点运行会一直等待；chat 载体不受影响，因为 chat 模式下锚点 issue 只是派发记录和看板，不是运行的位置。
- 派发记录（`router_dispatch`）照旧写锚点 issue，`task_id` 是 chat 任务。
- **批次轮次不做系统自动重试**（任务的 `max_attempts` 设为 1）。上游会把 chat 重试的优先级提到至少 3，那样重试中的批次会排到 Owner 排队的发言前面。批次轮次失败或被取消时，会话里照上游规则留一条失败消息（不弹通知）；派发结算为 `failed`，把事件退回队列，下一轮作为新批次（优先级 1）重新写进会话，所以整条链都排在 Owner 之后，事件也不会丢。

### 通知与显示

- 批次轮次没有文字输出时，上游照常写一条 `no_response`，它不弹通知；有文字输出就是一条普通回复，走 chat 回复通知（#10424），这就是 Super Agent 找 Owner 的方式。
- 静默结束（M-210，开关 `router_chat_quiet`）：开关没开时，批次说明让 Super Agent 没事可报就不写回复；但运行环境发现轮次没有可见回复时常会要求补一句，补上的这句是普通回复，照样弹通知，所以批次轮次实际上几乎总有文字、每一轮都弹通知。开关打开后，批次说明告诉 Super Agent：这一批没有需要 Owner 新决定或新操作的事时，回复第一行只写 `[无需你处理]`；这条回复末尾照样列全部未结事项，静默只表示不弹通知（M-206，Owner 2026-11-23 选 A，以 M-162 为准）。服务端在 `broadcastChatDone` 挂通知前问 fork 的钩子（`service.SetChatReplyAlertGate`，判定在 `agentrouter/chat_quiet.go`）：这一轮的输入只有批次消息、没有 Owner 的消息，并且回复第一行是这个标记（允许外面包一层 `**`），或整条回复以运行环境的报错 `API Error:` 开头，就不挂通知。消息本身、`chat:done`、未读都照旧，Owner 打开 chat 能看到。Owner 发起的轮次、带 Owner 消息的轮次、不带标记的批次回复照常通知；查询出错时也照常通知。批次轮次失败（任务 `failed`）本来就只留失败消息、不弹通知，不受影响。
- 会话列表的预览不显示批次消息和批次轮次的 `no_response`，未读数也不算后者（`chat.sql` 两个列表查询）。
- 前端：批次消息显示为折叠的卡片（标题是正文前两行），批次轮次的 `no_response` 不显示：按输入归属识别，即 `no_response` 的任务就是写这条批次的任务（批次轮次没有系统重试，回复总是带着这个任务 ID）（`packages/views/chat/components/router-batch.tsx`）。批次写入时广播的 `chat:message` 不带 `message_id`，客户端只刷新、不先插一条不带类型的用户气泡。
- 消息类型 `router_batch` 的挂法（M-141）：常量在 fork 文件 `pkg/protocol/router_fork.go`；接口经上游 `normalizeMessageKind` 的 `default` 分支调用 `forkChatMessageKind`（`handler/agent_router_chat_kind.go`）原样透出；前端只在 `ChatMessageSchema` 的枚举里登记，判断用 `isRouterBatch`（`router-batch.tsx`），上游的 `ChatMessageKind` 类型不列这个值。这样上游再加 chat 消息类型时，只有那一行枚举可能冲突。

### chat 不可用时

会话被归档、删除，转给了别的智能体，或会话创建者已不是工作区成员：每轮派发都会检查已绑定会话的订阅，发现了就把订阅的派发暂停（`agent_unavailable`，捕获继续），并用 `owner_notice` 走收件箱通知 Owner（chat 适配器发现会话不可用，记 `skipped`，由收件箱兜底），正文写明原因和恢复办法（重新绑定或 `--anchor-chat none`，再 `resume`）。入队时才发现会话已归档（竞态）也同样暂停。

这类暂停沿用 `agent_unavailable`（9004 的 CHECK 只允许 `rate`、`manual`、`agent_unavailable`，本切片不改表），所以 `multica router list` 和按原因统计的告警分不出「智能体不可用」「项目权限拒绝」和「chat 不可用」。具体原因看 `router changes` 里 `auto_pause` 记录的 `detail.why`，或收件箱通知的正文。

## 暂扣影子模式（v6 切片 2）

设计见 M-95「已定决定」2026-11-16（D1–D4）和研析 07:47 修订稿第 2 节。暂扣的目标是：Owner 收件箱里落在 Super Agent 范围内的条目，先过 Super Agent，再决定进不进收件箱。本切片只做**影子模式**：判定照做、记录照写，条目照常写进收件箱，收件箱的行为不变。真扣是切片 3。

### 钩子

- 上游只改一处：`inbox` 包的 `createIfEligible` 在写入前调用 `intercept`（fork 新文件 `server/internal/inbox/intercept.go`）。上游自 `cd969f848`（M-131 同步）起所有收件箱写入都经 `inbox.Deliver` 走到 `createIfEligible`；Router 通知用 fork 在 `intercept.go` 里导出的 `CreateAndAnnounce`，同样经过它，并像 `Deliver` 一样按返回行广播 `inbox:new`，或在条目并入该 issue 的稍后提醒（snooze）时广播 `inbox:snoozed`。注册方式是 `inbox.SetInterceptor(i, budget)`；没有注册时直接写入，与上游一致。
- **fail-open**：拦截函数返回错误、panic，或超过预算（`DefaultHoldBudget`，250 毫秒），都照常写入。只有在预算内干净地返回 `hold=true` 才会不写（切片 3 才会用到；影子模式永远返回 `false`）。
- 拦截函数在**独立的 goroutine** 里跑，写入方最多等预算这么久，拦截函数不响应 context（例如卡在不受 context 控制的调用里）也一样；超时后才返回的结果一律作废。同时在跑的调用最多 `inbox.InterceptorSlots`（64）个，超时未返回的调用继续占着名额；名额用完时后续写入直接跳过拦截，不等待。这两种情况分别计入 `hook.abandoned`、`hook.saturated`（见「观测」），日志第一次和之后每 100 次各打一条。
- 注册了拦截器时，没有 id 的条目在钩子里先生成 id（UUIDv7），拦截器和写入看到的是同一个 id。现有 12 个调用点都已自带 id。

### 判定（D4）

同时满足才算「本来会扣」：

- 收件人是成员，条目有 `issue_id`；
- 收件人是某个订阅的 Owner，这个订阅启用、未暂停，并绑定了一个 `active`、智能体相同的 chat 会话；
- issue 在这个订阅的范围内（祖先链加项目）。收件人有多个这样的订阅时取最窄的那个（与 `pickNarrowest` 同一规则，跨智能体比较）；
- 不在不扣名单里：`router_notice`（Super Agent 自己的通知，含暂停、故障通知）、连接应用的四类条目（`app_action_requested`、`app_action_reminder`、`app_connect_requested`、`app_action_result`）、`autopilot_paused`、`autopilot_quota_exceeded`、`quick_create_failed`、`quick_create_unconfirmed`；
- 条目不是 Super Agent 自己的动作。和事件的 self 规则相同：actor 是订阅的智能体，并且条目来自它自己运行写的评论（`details.comment_id` 指向的评论的 `source_task_id` 是 Super Agent 自己的运行），才不扣。没有评论的条目（状态变更、指派等）找不到运行，M-233 起按别人的动作处理，会被记为暂扣，在下一批里列出（影子模式，不影响收件箱）。这也包括 Super Agent 在自己 chat 里改状态带来的条目。改成真正暂扣之前，要给收件箱条目记下运行（例如 actor 的任务 id），否则 Owner 会收到 Super Agent 自己操作的通知；或者明确接受这点噪声。

订阅集合按 30 秒缓存（与捕获相同），订阅变更会让本进程的缓存立刻失效；派发自动暂停不改代数，最多 30 秒后生效。判定只对「收件人有绑定 chat 的订阅」的条目查库（一条递归查询取祖先链和项目），其他条目只读内存。

### 记录

- 迁移 9015 新增 `router_hold`（9016、9017 两个并发索引）。影子模式写 `mode='shadow'`、`status='shadow'` 的行：订阅、智能体、收件人、条目 id、issue、类型、标题、actor、完整的写入内容（`item`，切片 3 放行时原样写入用）、判定耗时（`decide_micros`）。切片 3 要用的列（`deadline_at`、`decided_*`、`dispatch_task_id` 等）已经建好，切片 3 不需要改表。
- 记录**走连接池，不进写入方的事务**：写入方的事务里失败一条语句会中止整个事务，违反 fail-open。代价是写入方的事务回滚时，影子行还在；`in_inbox`（关联 `inbox_item`）区分这种情况，以及收件人不合资格没写进去的情况。
- `inbox_item_id` 唯一，同一条目重复写只记一次。影子行保留 30 天，派发任务每小时清理一次。

### 批次里的清单

`router_chat` 下的批次多一节「Hold preview (shadow mode, nothing to do)」：自上一批以来本来会扣的条目（最多 30 条、3KB），写明它们已经照常进了收件箱，Super Agent 不需要处理。列过的行记下批次任务（`dispatch_task_id`），批次失败时清空，下一批再列。影子行不单独触发批次，跟着下一批走。

### 观测

- `multica router holds [--subscription <id>] [--limit N]`（API：`GET /api/router/holds`，需要 `router_dispatch`）：成员看到发给自己的条目，智能体看到自己订阅的条目。
- `multica router holds --stats`：回答这个请求的服务进程自启动以来的拦截统计——调用次数、本来会扣的次数、错误、超时、panic、issue 不可见（写入方事务里的新 issue）、订阅重载失败、平均与最大耗时、耗时分桶（≤1ms、≤5ms、≤20ms、≤100ms、>100ms），以及钩子层面的 `hook.abandoned`（写入没等到答复就照常写了）和 `hook.saturated`（名额用完、没有调用拦截函数）。统计在内存里，重启清零，多副本时每个进程各算各的；持久的数据是 `router_hold` 的行和其中的 `decide_micros`。
- 拦截失败时日志打一次，之后每 100 次打一次（`router hold: interceptor failed; the inbox write went ahead`）。

### 调用点核对（切片 3 前提）

> 下表是 M-131 同步前（上游 `5b8a15082`）的核对。上游 `cd969f848` 起这些调用点改走 `inbox.Deliver`，切片 3 动手前要按新代码重新核对。

`CreateIfEligible` 共 12 个调用点。影子模式下钩子永远不扣，所以都不受影响；下表看的是切片 3 真扣时（返回 `inserted=false`）是否安全：

| 调用点 | 条目 | `inserted=false` 时 | 切片 3 |
|---|---|---|---|
| `cmd/server/notification_listeners.go` `createMemberInboxItem`（issue 订阅者，经 `notifyIssueSubscribers`） | 订阅者通知 | 不发 `inbox:new`；**但返回 false 会让该成员不进 `notified`**，于是父 issue 订阅者、项目订阅者两轮又各写一次同一事件 | **不安全**：同一事件会被暂扣 2–3 次。切片 3 要把「被扣」当作已通知（例如钩子返回单独的信号，或这一处把扣下也计入 `notified`） |
| 同文件 `notifyDirect` | 直接通知（指派等） | 不发 `inbox:new`，直接返回 | 安全 |
| 同文件 `notifyMentionedMembers` | 提及 | 跳过这个人 | 安全 |
| `cmd/server/autopilot_failure_monitor.go` | `autopilot_paused` | 跳过 | 不扣（不扣名单，且没有 issue） |
| `internal/connectedapps/requests.go` | 连接应用请求、结果 | 不发 `inbox:new` | 不扣（不扣名单） |
| `internal/service/issue_wakeup_system.go` | `children_done` | 在写入方事务里；`inserted=false` 时活动记录写成 `outcome=none`（而不是 `notified`） | **审计失真**：被扣的会记成「没人通知」。切片 3 要让这一处知道是被扣（记 `held`），否则活动记录误导 |
| `internal/service/autopilot.go` | `issue_subscribed` | 跳过 | 安全 |
| `internal/service/task.go`（委派失败恢复耗尽） | `task_failed`（`action_required`） | 在写入方事务里；只是不发 `inbox:new` | 安全；但切片 3 若在事务里写暂扣行，要用保存点或照影子模式走连接池 |
| `internal/service/task.go` `quick_create_done` | 快速创建完成 | 跳过 | 安全 |
| `internal/service/task.go` `writeQuickCreateOutcomeInbox` | 快速创建失败/未确认 | 跳过 | 不扣（不扣名单，且没有 issue） |
| `internal/service/autopilot_quota_notifications.go` | `autopilot_quota_exceeded` | 跳过 | 不扣（不扣名单，且没有 issue） |
| `internal/agentrouter/notice.go` `InboxAdapter` | `router_notice` | 会把投递记成 `skipped` | 不扣（不扣名单） |

同步前全仓库写 `inbox_item` 只有 `CreateIfEligible` 这一条路（同步后是 `createIfEligible`）（`CreateInboxItem` 没有其他调用方，也没有手写 `INSERT INTO inbox_item`），所以钩子覆盖了全部收件箱写入。

## 已知局限（v6 切片 2）

- 统计只在进程内存里（见「观测」）；要跨重启、跨副本的数字，用 `router_hold` 的行。
- 写入方事务里新建的 issue，判定时还看不到（记 `issue_missing`，不记影子行）。现在的调用点都是在提交之后写收件箱，所以实际不会出现；切片 3 若要覆盖，判定要进写入方事务。
- 订阅被派发自动暂停（`agent_unavailable`）后，最多 30 秒内仍可能记影子行。
- 「Hold preview」只出现在 chat 批次里；没有绑定 chat 的订阅不判定、不记录。

## 页面设置（M-105）

Owner 不用 CLI，在页面上（或在 chat 里对智能体下指令，见下文「在 chat 里用指令设置」）把自己的一个 chat 设为 Super Agent、选范围、暂停和恢复、解除，并在设置页看到自己的全部 Super Agent。**Super Agent 是一个 chat 会话加上绑定到它的订阅**，智能体就是这个 chat 的智能体；服务端只认订阅，前端按 `anchor_chat_session_id` 把订阅归成 Super Agent。

### 入口与开关

- 只在 `router_chat` 真正生效（`router_v1`、`router_dispatch`、`router_chat` 都打开）时显示。服务端把这个组合结果作为前端开关 `router_chat` 发到 `/api/config`；关闭时页面上没有任何 Super Agent 入口，chat 头部和设置页与上游一致。
- chat 头部 ⋯ 菜单：「设为 Super Agent」（还不是 Super Agent）或「Super Agent 设置」（已是 Super Agent）。只出现在自己创建的 chat 上；归档的 chat 不能新设为 Super Agent，但已有的 Super Agent 仍能暂停、解除。
- 设置页「个人」组下的「Super Agent」：列出自己的全部 Super Agent（chat 名、智能体、范围、状态、最近一次运行），点一行进入对应的 chat。下面一节列出自己的、没有绑定任何 chat 的订阅（「自己的」= `owner_user_id` 是自己，没有 owner 的按智能体所有者算），可以二次确认后删除。「自己的」= 绑定的 chat 在自己的 chat 列表里（服务端要求 chat 创建者就是订阅的 Owner，所以这就是向自己汇报的那些 Super Agent）。

### 设为 Super Agent

- 范围可以加多个：项目（`project`），或一棵任务树（选根任务，`issue_tree`）。项目列表和任务搜索沿用现有接口，看不到的私有项目不会出现。
- 事件类型默认全选；合批参数（攒批时间、最长等待、每小时运行提醒阈值）默认 10 / 600 / 20，前端按服务端同样的范围校验。
- 每个范围一条订阅，**创建时直接绑定这个 chat**：`POST /api/router/subscriptions` 新增 `anchor_chat_session_id`（需要 `router_chat`），绑定和建订阅在同一个事务里，校验与 `PATCH` 相同（会话在本工作区、未归档、智能体相同、创建者是订阅 Owner）。所以订阅不会有「已建好、还没绑定」而去起锚点运行的窗口；绑定校验失败时什么都不建。
- **锚点 issue**：任务树用树根。项目范围没有自己的 issue，而派发记录和私有项目围栏都按锚点 issue 走，所以页面会在**该项目里**新建一个看板任务「Super Agent 看板 · <chat 名>」作为锚点，并在 Super Agent 设置里显示「看板 ACME-12」的链接。每个项目各建一个（围栏检查的是锚点所在项目）。订阅创建失败时，刚建的看板任务会被删掉。没有为「不要锚点」改后端：那要改 `router_dispatch` 等表，属于迁移。

### Super Agent 设置

- 状态：运行中，或已暂停并列出原因（手动暂停 / 智能体、对话或项目不可用；旧版本留下的「达到每小时运行上限」会被派发自动解除）；自动暂停（`agent_unavailable`）时再显示服务端审计里记的具体原因（`router changes` 里 `auto_pause` 的 `detail.why`）。每个范围也单独标出暂停原因。
- 健康：最近一次运行（时间、结果、事件数；按订阅各查最新一条，不受工作区里其他 Super Agent 运行多少影响）、对账推进到（各订阅 `reconciled_through` 里最早的那个）、漏捕获（`capture_miss` 合计）。
- 修改事件类型、合批参数时写到这个 Super Agent 的每一条订阅；可以继续加范围，或移除某个范围（删除那条订阅；最后一个范围要用「解除 Super Agent」）。
- 只写改过的项（M-692）：保存时只把改动过的字段（和对话框打开时的值比，保存过的字段改为和保存的值比；所以打开期间别处改了的值不会被写回，同一个对话框里也能接着再改再存）`PATCH` 给值不同的订阅，没改的字段（比如只改攒批时间时的最长等待、每小时提醒阈值、事件类型）各订阅保留自己的值。各订阅某个合批参数不一致时，那一格留空、显示「多个值」，留空保存不改；填一个值保存后统一成这个值。校验按每条订阅当前的值加上这次改动算：攒批时间不能小于 10 秒，也不能大于任何一条订阅的最长等待，不合法就提示并禁用保存。在设置页新加的范围用第一个范围的设置加上这次的改动。
- **同一智能体同一范围只能有一条订阅**（`(agent_id, scope_type, scope_id)` 唯一）。所以加范围时：这个智能体已有一条**未绑定**的同范围订阅（例如解除时选了「保留」），页面直接接回它——先绑到这个 chat 并写入表单的设置，再恢复，不新建、也不再建看板；已经在**别的 chat 的 Super Agent** 里的范围不出现在选择器里，万一撞上（数据过期）就提示先去那边解除或移除。
- 暂停 / 恢复：暂停是手动暂停（停捕获）；恢复同时清掉自动暂停。
- 解除 Super Agent（二次确认）：二选一，「删除它的订阅」，或「保留订阅并暂停」（先暂停、再解绑，所以中间不会退回锚点运行）。保留的订阅出现在设置页「Super Agent」的「不在 Super Agent 里的订阅」一节，可以在那里删除；把任一 chat 设为 Super Agent 并选同样的范围，就会按上一条接回。
- 「经 Super Agent 处理的条目」：给切片 2、3 的暂扣层留的位置，现在只有一句说明。
- 实时刷新（M-147）：经 API 或 CLI 建、改、暂停、恢复、删除订阅后，服务端向工作区广播 `router:subscription_changed`（载荷只有 `subscription_id`、`action`），网页收到后让 Super Agent 的查询失效重拉，已经打开的设置对话框、列表和聊天标记不用刷新页面就能看到变化；打开设置对话框或列表时也总会重新读一次订阅列表，不用缓存里旧的那份。派发进度和自动暂停没有实时事件，打开时仍每 30 秒刷新一次。

### 在 chat 里用指令设置

Owner 也可以在 chat 里直接跟这个 chat 的智能体说「把这个 chat 设为 Super Agent，订阅 X」「暂停这个 Super Agent」「再加一个范围」。智能体用 CLI 完成，和页面改的是同一份数据。

- **当前 chat**：`GET /api/router/chats/current` 返回调用方这次 chat 运行所在的会话（id、标题、智能体、创建者）。只认智能体自己的、还没结束的、带 `chat_session_id` 的运行；成员请求、issue 上的运行、已结束的运行都返回 400，`router_chat` 关闭时也是 400。CLI 的 `current` 就是用它解析的。
- **授权沿用 S2 的代建规则**：智能体绑定 chat 时（`POST` 带 `anchor_chat_session_id`，或 `PATCH` 绑到某个 chat），这次运行的成员发起人必须就是这个 chat 的创建者，否则 403；建订阅时发起人还要能管理这个智能体。即使智能体订阅的是自己，也按「为发起人代建」记：`created_by_type=member`、`owner_user_id` 是发起人，智能体和运行记在 `via_agent_id`、`via_task_id`。Super Agent 批次轮次没有发起人，不能新建或改绑 Super Agent；别人发起的运行也不能替 Owner 建 Super Agent。暂停、恢复、删除仍按原来的规则（智能体可以改自己的订阅）。
- `GET /api/router/subscriptions?chat_session_id=<id>`：只列绑定到这个 chat 的订阅，即一个 Super Agent。
- CLI：
  - `multica router subscribe (--issue | --project) --anchor-chat current|<会话>`：建订阅时直接绑定；`--project` 不带 `--anchor` 时自动在该项目里建看板任务「Super Agent 看板 · <chat 名>」作锚点，订阅被拒时删掉它。
  - `router get|pause|resume|delete|update --chat current|<会话>`：作用于这个 Super Agent 的每一条订阅（`get` 列出它们）。
  - `router update <订阅> --anchor-chat current`：把订阅绑到当前 chat。
  - `router release --chat current|<会话> [--keep]`：解除 Super Agent；默认删除订阅，`--keep` 先暂停再解绑。
- 给智能体的说明：`multica router guide`（口令对应的命令、哪些请求没歧义就直接做、哪些要先确认、失败时怎么告诉 Owner、Super Agent 的边界），见下一节。

### 使用说明随 CLI 发布（M-150）

Super Agent 的使用说明不再作为 skill 维护（手工导入的 skill 不跟随发版，各工作区要逐个导入、挂载、更新），改成跟着 multica 一起发布：

- **唯一来源**：`server/cmd/multica/router_guide.md`，编进 CLI，`multica router guide` 原样输出。改了这个文件、发新版 CLI，每个工作区读到的就是新内容，版本和它描述的命令一致。原来的 `docs/router-setup-skill/` 已删除。
- **怎么找到它**：`multica --help` 把 `router` 列为 Super Agent 命令（M-148）；`multica router --help` 的 EXAMPLES 第一条就是 `multica router guide`，写明设置、修改、解除 Super Agent 之前和作为 Super Agent 运行时先读它。
- **Mika 的设置入口（M-150，M-250 移到 chat 层）**：`router_v1` 打开时，Mika 在**没有绑定订阅的 chat** 里的每一轮，智能体说明末尾加一小段「## Super Agent」，只有一句话：Owner 要把 chat 设为 Super Agent、改范围或设置、暂停、恢复、解除，或问它的情况时，先跑 `multica router guide`。这段属于 chat 层（`TaskService.SuperAgentSetupPointer`，由 `withSuperAgentChatLayer` 加），Mika 的 issue 任务不再带它（M-250 之前它插在 Mika 的系统部分和工作区备注之间，所有任务都带）。已绑定订阅的 chat 改由下面「每一轮」的 Super Agent 说明指向 guide，不重复加。整份说明不进提示词，平常的运行不多花 token。`router_v1` 关闭时这段不出现。智能体设置页只读展示的系统提示词里不显示这一段。
- **Super Agent 批次**：每个批次里的边界说明（M-112）末尾加一句，指向 `multica router guide`。批次只在 Router 开关打开时存在。
- **Super Agent chat 的每一轮（M-175）**：`router_chat` 生效时，领任务发现这一轮所在的 chat 绑定了订阅（Owner 直接发消息的那一轮也算），就在智能体说明末尾加一段「## Super Agent」（M-206、M-208 之后约 3KB，不只一句话）：这个 chat 是 Super Agent、它的每个范围（任务树编号或项目名、订阅 ID、是否在运行），以及「订阅」只指这些范围：自己新建的 issue 只有挂在订阅的任务树下或建在订阅的项目里才在范围内，要用 `router scope` 核对；issue 订阅者（含建 issue 时自动成为的 `creator`）和 chat wakeup 都不是订阅；不在范围就照实说，问 Owner 要不要加，同意后才 `router subscribe --issue <id> --anchor-chat current`。批次的边界说明里也有同一段。没有绑定订阅的 chat、issue 上的运行、`router_chat` 关闭时都不加，与上游一致；读订阅失败时也不加，照常领任务。逻辑在 `server/internal/agentrouter/chat_turn.go` 和 `server/internal/handler/agent_router_chat_turn.go`（`withSuperAgentChatLayer`），`daemon.go` 只加一行调用。`multica router guide` 对应一节「自己新建的 issue 在不在范围里」，`issue subscriber list|add --help` 也写明 `creator` 订阅不是 Super Agent 的范围。
- **每次回复的格式（M-206）**：汇报格式随产品下发，不靠工作区说明或智能体自己的记忆。`multica router guide` 一节「每次回复的格式」：每次回复末尾单独一节「需要你处理」（用 Owner 的语言写标题，编号，未结的每次都列，没有就写「目前没有」）；这一节只列 Owner 现在就能做或现在就要决定的事（M-288）：要等别的智能体或流程先做完才轮到 Owner 的后续步骤（例如打完 tag 后再批 release）到那一步再列，通知（我会做什么、安排了什么、谁在跑、什么时候再看）写在正文，不进这一节，「未结事项」也只指前一类；事件批次里没有新东西要告诉 Owner 就不让 Owner 收到通知（开了 `router_chat_quiet` 时用 `[无需你处理]` 静默结束，没开时不写回复），不为重列旧事项通知 Owner，但只要写了回复（包括静默回复）就列全部未结事项；跟 Owner 的语言走；时间写成 Owner 所在时区，不原样贴 UTC，不知道时区就写明时区；修复已合并未部署时写「已合并，未上线，线上仍会出现」，并把是否部署列为待处理，不知道是否部署时写「已合并，未确认是否已上线」；转述前先读 issue 的最新状态和评论。简短版（`dispatch.go` 的 `routerReplyFormat`）同时进批次的边界说明和上面 Owner 每一轮的「## Super Agent」段，后者也补上了「请 Owner 决定的事」的简短版。两条注入路径的门控不同：每一轮的那段只在 `router_chat` 生效、且这一轮的 chat 绑定了订阅时加（同上）；批次的边界说明在每个批次里都有，只要批次存在（Router 开关打开），包括没有绑定 chat、走 `multica notify owner` 的锚点运行，所以 guide 这一节也管 `notify owner` 的正文；这句只加在锚点运行的批次开头（`buildNote` 的非 chat 分支），共享的规则常量里不提 `notify owner`，因为 chat 轮次要在 chat 里回复，说明里出现这个命令会诱导它另发通知（`chat_db_test.go` 断言 chat 批次说明不含它）。chat 里的批次轮次两边都带，「订阅」含义、wakeup 分工、Owner 决定、回复格式这四段（约 2.8KB）会出现两遍，而批次消息会一直留在 chat 历史里，每来一批上下文就多一份。开关 `router_batch_slim`（M-240，调研见 M-234）打开后，chat 批次不再带这四段（`routerBoundary` 拆成 `routerBoundaryCore` 加四段，chat 批次只用前者，见 `chat_slim.go`），只保留批次开头说明、静默回复规则（`chatBatchReplyRule`）、边界正文（每一轮的说明里没有这段，所以不去掉），再加一行「这四类规则在本 chat 的 Super Agent 说明和 `multica router guide` 里，本批同样适用」。规则没有丢：批次轮次也是 chat 轮次，认领时同样经过 `withSuperAgentChatLayer`，而批次进 chat 本身就要求 `router_chat` 打开、订阅绑定了这个 chat，所以这一轮的 instructions 里一定有这四段（`handler/agent_router_batch_slim_test.go` 认领真实批次轮次验证）。唯一的例外是认领时读每一轮说明失败（只记日志、照常认领），这一轮就看不到这四段，和 Owner 发起的轮次同样处理。锚点运行没有每一轮的说明，批次里照旧带全部规则。开关关闭时批次说明与之前逐字一致。工作区自己的流程（决定卡、风险分档、状态名、智能体名）不写进去，留在工作区说明。
- **范围内 issue 的 chat wakeup（M-208）**：「chat wakeup 和事件批次的分工」一节补两条：对范围内的 issue 建了 wakeup（例如限流失败后定时重试），在回复里说清是哪一类提醒、为什么批次覆盖不了（「定时重试，不是事件重复」），因为 Owner 会在 chat 里同时看到这个 wakeup 和批次汇报；wakeup 触发的那一轮先读 issue 当前状态和最新评论再汇报，批次报过的不再整段重复。简短版在 `routerWakeupSplit`，原来只进批次，现在也进 Owner 每一轮的「## Super Agent」段：wakeup 起的轮次是 chat 轮次，只能从这一段拿到规则。
- **选项用字母标注（M-686）**：`multica router guide` 的「请 Owner 决定的事」要求「需要你处理」里每个选项以「A：」「B：」开头，仍写全「做什么 → 会怎样」，推荐写成「推荐 A：理由」，问能不能关闭 issue 的事项也给「A：关闭 / B：先不关」；只写字母不写内容仍是反例。新增一小节「Owner 回「1A」时怎么对应」：按 Owner 看到的最近一次「需要你处理」的编号和字母找到选项照做，选项写清的动作选了就算确认，对不上先问，没回的下次照样列。列表每次重新编号，Owner 读旧列表时批次可能已发来新列表，所以以这条「1A」之前的那一次 Owner 发言为分界（不是「1A」本身），那次发言前的最后一份和之后到「1A」之前的每一份都算候选；同一个编号和字母在这些列表里指的不是同一个选项、或者批准范围变了时，什么都不执行，先请 Owner 说明是哪一个（附反例和正例）。执行后回复带上事项标题，例如「按 1A（标题）」。同一条规则也写进服务端注入的文本：批次的长版 `routerOwnerDecisions`（`dispatch.go`）和每一轮的短版 `turnOwnerDecisions`（`chat_turn.go`），新会话不读 guide 也照做；只改字符串，不改逻辑，短版仍不超过长版的三分之二（`TestChatTurnNoteIsShort`），`handler` 的认领测试确认 Owner 发起的真实轮次带上这条规则。
- **「需要你处理」每次回复从 1 开始编号（M-696）**：有的 Super Agent 把「需要你处理」的序号接着上一条回复往下排（11、12、13……），Owner 照眼前这条回复回「1A」对不上。原因是 M-686 只要求核对「1A」在最近几份列表里指同一件事，没写每次从 1 开始，有的智能体为避开跨列表冲突就沿用了累加编号。现在 `multica router guide` 的「每次回复的格式」第 1 条写明：序号只在这一条回复里算，每次从 1 开始，上次没回的事项也从 1 重新排；附反例（接着上一条排到 11、12）和正例（同样两件事写成 1、2）。「Owner 回「1A」时怎么对应」开头加一条：「1A」先按你最新一条回复的列表理解，再照原规则核对更早的列表，同一编号在这些列表里指的不是同一件事（或批准范围变了）仍然什么都不执行、先问。服务端注入的文本同步：批次的长版 `routerReplyFormat` / `routerOwnerDecisions`（`dispatch.go`）和每一轮的短版 `turnReplyFormat` / `turnOwnerDecisions`（`chat_turn.go`）都写了「numbered from 1 in every reply, never continuing an earlier list's numbers」和「read against the list in your latest reply」。只改字符串，不改逻辑、开关和现有订阅；短版仍不超过长版的三分之二。例如上一条回复列了 1 到 3，Owner 回了 1A，这次剩下的两件加一件新事写成 1、2、3，不写成 2、3、4，也不写成 4、5、6。
- **没歧义的设置请求直接执行（M-866）**：Owner 在 chat 里说「把这个 chat 设为 Super Agent，订阅 X」，原来 guide 要求先复述、等 Owner 回「好」再执行，Owner 已经说清的事又被问一遍。现在 `multica router guide` 的「确认方式」分两类：Owner 本人在这个 chat 里直接提出（不是事件批次、wakeup 或别的任务转述）、目标是 `current`、项目或任务树能唯一对上、`router subscribe` 没因为和别的智能体的 Super Agent 重叠被拒绝时，新建、加范围、改 Owner 说清了数值的设置都直接执行，Owner 没提的设置用默认值，做完汇报范围、看板任务和用了哪些默认值；名字对上多个或一个都对不上、重叠要 `--allow-overlap`、解除或删除订阅、排除或加回任务树、Owner 没明说的设置、「每小时最多 N 次」这类有两种理解的说法，仍先问（有待办账本的 chat 写成待办）。口令表的「先做」一列随之改写，「确认方式」的例子改成直接执行后汇报（附反例「可以吗？」）。「自己新建的 issue 在不在范围里」第 4 步不变，只补一句为什么仍要先问：那是智能体提议的改范围，不是 Owner 直接提的。服务端权限不变（仍只认这个 chat 的创建者发起的运行），攒批三参数的默认值不变，服务端注入的提示词不变。
  - **项目订阅先查重叠再建看板**：直接执行以后，「有没有重叠」是靠执行 `router subscribe` 才知道的；而订阅项目时 CLI 原来先建看板任务、再由服务端查重叠，被拒后才删看板，删除失败还不报。现在 `POST /api/router/subscriptions` 多了 `check_only`：所有校验（权限、chat 绑定、范围、重叠）照常执行，通过时回 200 `{"check_only": true, "overlaps": [...]}`，不建订阅；有重叠照样回 409。CLI 订阅项目并绑定 chat、又没有给 `--anchor` 时，先发一次 `check_only`（不带看板），有重叠就在建看板之前停下；通过后才建看板、正式订阅。比 `check_only` 旧的服务端会忽略这个字段，又因为请求里没有看板而回 400（绑定 chat 的订阅需要锚点），CLI 只认这一种回答（400，错误里写着绑定 chat 的订阅缺锚点），照旧流程继续，由服务端在正式订阅时检查；其他拒绝（例如 `router_chat` 没开时的 400、权限 403）在建看板之前就原样返回。正式订阅失败后删看板如果出错，CLI 在 stderr 报出来，不再静默。任务树订阅不建看板，流程不变。
  - **之前保留的订阅不直接接回**：订阅报 409「already subscribes to this scope」、找到的是 `release --keep` 留下的订阅时，原来 guide 让智能体复述后就接回并恢复；接回会沿用旧的设置和排除，保留期间别的智能体也可能已经接手这些 issue，而恢复不会再检查重叠。现在这算有歧义：先读出它的设置和排除问 Owner（有账本写成待办）；Owner 选接回时只接回、保持暂停，不 `router resume`，汇报里写明已接回、仍暂停、恢复要另做。恢复前怎么完整核对重叠（暂停的订阅 `router scope` 列不出范围）另开任务处理，不在这里做。
- **每一轮的 Super Agent 说明用短版（M-423）**：上面几条规则原来以简短版（`routerSubscribedMeans`、`routerWakeupSplit`、`routerOwnerDecisions`、`routerReplyFormat`）原样进每一轮的「## Super Agent」段，约 3.6KB。这一段在每一轮的 instructions 里，长期运行的 Super Agent chat 每开一个新会话都要付一遍。现在每一轮的说明改用 `chat_turn.go` 里的短版（`turnSubscribedMeans`、`turnWakeupSplit`、`turnOwnerDecisions`、`turnReplyFormat`），只删重复和举例，规则本身都在：「订阅」只指范围、范围外先问 Owner；范围内的 issue 不建 chat wakeup；决定要能独立成立；回复末尾的「需要你处理」只列 Owner 现在能做的事、每次列全、没有写「目前没有」；没事可报的批次不弹通知（`[无需你处理]`），静默回复也列全部未结事项；时区、已合并不等于已修好、转述前读最新状态。末尾一句把原因和例子指向 `multica router guide` 的对应各节。一个订阅时这一段从 3,605 字符降到 2,124 字符。批次说明（包括锚点运行和 `router_batch_slim` 关闭时的 chat 批次）仍用原来的长版，不变。
- **续接会话的批次只带变化（M-1113，开关 `router_batch_delta`）**：批次写进 chat 时始终是全文。领取时如果这一轮续接 provider 会话，服务端读回这个会话已经读过的批次，另外生成一份短版放进 `chat_resume_message`，全文仍在 `chat_message`。待办件数（M-1112）在这之后加，两份的最前面都有。
  - **短版**：固定规则换成几句提醒（不是 Owner 写的、`[无需你处理]` 约定、待办进账本、规则在哪里）；未关 issue 只列和本订阅上一批相比有变化的（只有「多久前更新」不同不算）和不再列出的；`state` 版本没变时只留版本号和读写命令，版本变了（不管谁改的）就带全文。事件照旧全部列出。
  - **什么算已经读过**：从最近一次运行往回看，每一次都要在同一个会话里正常完成，并且 daemon 没有报告压缩过上下文（完成回调的 `context_compaction` 不是 `compacted`）。遇到失败、取消、别的会话或压缩过的运行就停，更早的批次都不算。省不省略只看会话读没读过，不比字节数，很短的 `state` 也不重复。换了新 chat、没有会话可续接、读取出错时也带全文。
  - **没报告压缩时**：按没压缩过处理，照样给短版（Owner 2026-12-25）。旧 daemon 都不报告；新 daemon 只有 claude、codex、zcode 会报告。代价：上下文如果真被压缩过，智能体可能漏看之前的 `state`；短版仍写着版本号和重读命令。
  - **续接失败**：daemon 改开新会话时用 `chat_message` 全文。codex 和 hermes 例外：它们的适配器会自己改开新线程，旧 daemon 这时发出去的是短版。所以领取这两种运行时（含同协议的内置运行时）的 daemon 必须带能力 `fresh-thread-whole-input-v1`，服务端才给短版，否则一直给全文。
  - **要不要升级 daemon**：claude 等其他运行时不用，上线服务端并打开开关就生效；codex、hermes 要升级后才有短版。升级还会带来压缩报告，压缩之后的下一批恢复全文。
  - **剩下的缺口**：压缩如果恰好发生在正要读短版的这一轮里，短版已经发出。短版写明了用 `multica router state get` 重读，daemon 报告了压缩的话，下一批恢复全文。

### 提示词分层：Super Agent 的内容只来自 chat 层（M-250）

原则（Owner 2026-11-24）：智能体本身只代表它的能力定位；chat 只是用某个智能体来对答；Super Agent 是把某个 chat 设成 Super Agent。所以和 Super Agent 有关的内容**不进智能体自己的提示词**，只由 chat 和 Super Agent 这一层提供；反过来，智能体自己的任务规则也不该挡住 Super Agent 的职责。

领任务时 `daemon.go` 按下面的顺序组装智能体说明，第 1 层属于智能体，第 2 层属于 chat：

1. **智能体自己的提示词**：内置智能体是随二进制发布的系统部分加工作区备注（Mika 用 `ComposeMikaInstructions`，进化用 `ComposeForkSystemInstructions`）；用户自建智能体是它自己的 instructions。这一层不出现任何 Super Agent 内容（`builtin_agents_super_agent_test.go` 断言 Mika 和进化的提示词里没有 `Super Agent`、`multica router`）。
2. **chat 层**（`withSuperAgentChatLayer`，只对 chat 轮次）：
   - 这一轮的 chat 绑定了订阅（`router_chat` 打开）：末尾加每一轮的 Super Agent 说明（见上）。批次轮次和 Owner 发起的轮次都是这样。有待办账本的 chat 再加一节固定的「## Owner to-dos」，件数在本轮消息最前面，不在说明里（M-1112，见 [owner-todo.md](owner-todo.md)「回合说明」）。同时，登记了「Super Agent 轮次只带身份」的内置智能体，第 1 层换成它的**身份**加工作区备注，任务规则不带（见下）。
   - 其他 chat：Mika 加设置入口（见上）；其他智能体不变。
3. issue 任务（包括进化的分析运行和 Mika 的 issue 任务）不经过 chat 层，提示词与改动前一致。

**每轮会变的内容不进 chat 层（M-1112）**：说明一变，Claude Code 就把整份 `CLAUDE.md` 重新发进对话。chat 层里剩下的很少变：范围列表（增删订阅、项目改名）、每个范围的运行状态（手动暂停和恢复、智能体或 chat 不可用时自动暂停）、账本规则和 MCP 登录两个开关、智能体自己的提示词。这些变了就该让智能体重新读到，所以留在说明里。以后要加随轮次变化的内容，照 `forkOwnerTodoCounts` 放到本轮消息前面。

**身份和任务规则怎么分**：内置提示词 `INSTRUCTIONS.md` 的第一个 `## ` 标题之前的引言就是身份（「你是谁、负责什么」），标题之后是任务规则。Super Agent 轮次只带引言，靠文件自身的结构切，不再为每个智能体另写一份「Super Agent 用的身份」。哪些智能体这样做登记在 `service.superAgentIdentityOnly`（`builtin_agents_super_agent.go`）：

- **进化**：登记。它的任务规则「分析 issue 之外不主动读评论和 issue」「只按成员直接给的内容做」「改进以外的事指回默认智能体」会挡住 Super Agent 读批次、转告、收尾。Super Agent 轮次里它是「引言 + 工作区备注 + Super Agent 说明」，内置技能 `multica-evolution` 照常加载。工作区备注换成一个不提「上面的护栏」的小节标题，因为护栏不在。
- **Mika**：不登记。它的工作模型（把要动手的事开 issue 交出去、风险操作先确认）与 Super Agent 职责一致，Super Agent 轮次保留整份提示词。
- **用户自建智能体**：instructions 是一整块，系统分不出身份和规则，不改；需要时由 Owner 自己维护。

比较过的两种做法：逐个登记一段手写的「Super Agent 身份」（M-249 的建议），每加一个内置智能体都要多写一份、两份身份可能不一致；对所有内置智能体都只带引言，会改变 Mika 现有 Super Agent chat 的行为。现在的做法取两者之间：身份直接取自提示词本身，不用另写；是否只带身份按智能体登记，一行。新增内置智能体时，保持「引言是身份、规则放在 `## ` 小节里」的结构即可。

没覆盖的：没有绑定 chat、走锚点 issue 的派发运行（`EnqueueRouterRun`）是 issue 任务，批次说明在交接说明里，智能体自己的提示词照旧整份带上。

上线步骤（运维或 Owner 执行；本任务不改线上数据）：

1. 发布包含 M-150 的服务端和 CLI，确认 `router_v1` 已打开、Mika 所在机器的 CLI 已更新（`multica router guide` 能输出说明）。
2. 在 Mika 的 chat 里说一句「这个 chat 现在是 Super Agent 吗」，确认它先跑了 `multica router guide`，再按说明执行。
3. 每个手工导入过 `router-setup` skill 的工作区：先把它从 Mika（以及其他挂了它的智能体）上解除，再删除这个工作区 skill。`multica skill list` 找到名为 `router-setup` 的那条；`multica agent skills list <智能体>` 看挂载，用 `multica agent skills set` 去掉它、保留其他 skill，或在智能体设置页取消勾选；再 `multica skill delete <id>`。
4. 再开一次 Mika 的任务，确认 skill 里已经没有 `router-setup`。

先发布再删除：反过来会有一段时间 Mika 既没有 skill、CLI 里也还没有说明。两者并存的几分钟里内容相同，不冲突。

### 代码位置

- 前端：`packages/core/router/`（API、zod 校验、查询与变更、分组）；`packages/views/router/`（对话框、范围选择、列表页、两个挂载钩子）；文案在 `packages/views/locales/*/router.json`。
- 上游触点：`packages/core/package.json` 导出 `./router`（API 调用用上游 `cd969f848` 起提供的 `ApiClient.request`，原先 fork 加在 `client.ts` 的 `forkRequest` 已在 M-131 同步时去掉），`chat-session-header.tsx` 加一个挂载钩子，设置页在 `use-settings-tabs.ts` 登记标签、在 `settings-page.tsx` 渲染内容，8 个语言入口和 `resources-types.ts` 登记 `router` 命名空间，`featureflags/keys.go` 公开 `router_chat`；`packages/core/realtime/use-realtime-sync.ts` 的前缀刷新表加一项 `router`（M-147）。见 [github-issues-upstream-changes.md](github-issues-upstream-changes.md)。

## chat 里的工作状态（M-356）

Super Agent chat 的头部，在 Super Agent 标记旁边多一个入口：显示这个 chat 的范围里有几个 issue 正有智能体在干活，点开是一个浮层，逐条列出 issue（编号、标题、当前列），每条下面是正在跑的智能体和已经跑了多久，点一条跳到 issue。没有时入口显示为灰色，浮层里写「当前没有智能体在这些范围的 issue 上工作」。开关是 `router_chat_working`（见「开关」）。

**范围**：绑定到这个 chat 的全部订阅（项目订阅和 issue 树订阅，暂停的也算：面板看的是谁在干活，不是批次往哪里送）覆盖的 issue，多个订阅覆盖同一个 issue 只算一次。issue 树的展开方式与 `router scope` 相同（最多 32 层）。只有 chat 的创建人能读（别人的 chat 与不存在的 chat 一样返回 404）；创建人看不到的私有项目里的 issue 不返回、也不计入范围。

**「在工作」**：issue 上有 `dispatched`（daemon 已领取）或 `running` 的运行。`queued` 不算，因为还没有智能体在上面；`waiting_local_directory` 也不算。一个 issue 上有多个运行时都列出来；运行时长从 `started_at` 算起，还没开始的从 `dispatched_at` 算起。

**接口**：

- `GET /api/router/chats/{id}/working`：`{chat_session_id, issues: [{issue_id, identifier, title, status, runs: [{task_id, agent_id, agent_name, status, started_at}]}]}`，按开始时间排序，跑得最久的在前。
- `GET /api/router/chats/{id}/scope-issues`：`{chat_session_id, issue_ids}`，范围里全部 issue 的 id，前端用它挑出和这个 chat 有关的事件。

**实时性**：面板不轮询。每次打开 chat（面板挂载）都重读两个接口，不用缓存里的旧数据，因为面板没挂载时没有人在听事件；之后靠工作区 WebSocket 已有的事件更新（`packages/core/router/working.ts`）：

| 事件 | 条件 | 动作 |
|---|---|---|
| `task:dispatch`、`task:running` | `issue_id` 在范围里 | 重读 `working`（150ms 内到达的多个事件合成一次请求） |
| `task:completed`、`task:failed`、`task:cancelled`、`task:waiting_local_directory` | `issue_id` 在列表或范围里（范围还没读到时一律算） | 本地删掉这个运行，issue 没有运行了就移出列表；没有进行中的读取时不发请求 |
| `issue:updated` | issue 在列表或范围里 | 本地改编号、标题、列 |
| `issue:updated`（`parent_changed` / `project_changed`）、`issue:created` | issue 本身、新父 issue 在范围里，或新项目是这个 chat 的项目范围 | 重读 `scope-issues`；范围有变化时再重读 `working` |
| `issue:deleted` | issue 在列表或范围里 | 本地移出 |
| `router:subscription_changed` | 任意 | 与其他 router 查询一起重读 |
| 重连 | — | 两个接口都重读，之后继续按事件增量更新 |

本地修改时如果 `working` 正有一次读取在路上（例如运行开始触发的那次），这次读取可能在事件之前就被服务器回答了，落地后会把旧状态写回；所以先取消它，再改缓存，再重读一次。

延迟：结束、失败、取消、换列在事件到达时立即反映（本地改缓存，不等请求）；开始要多一次请求，约 150ms 合并窗口加一次查询的往返。换处理人时，上游会取消旧运行、起新运行，面板随这两个运行事件更新。时长在前端每秒本地计算一次，只在浮层打开时计时，不为刷新时长请求后端。

代码：`server/internal/agentrouter/chat_working.go`、`server/internal/handler/agent_router_chat_working.go` 及测试；`packages/core/router/working.ts` 及测试；`packages/views/router/router-chat-working.tsx` 及测试。上游文件只多了 `featureflags/keys.go` 的一行（发布前端开关）；入口挂在 fork 的 `use-router-chat-menu.tsx` 里，`chat-session-header.tsx` 没有改。

### chat 列表里的工作状态（M-363）

chat 列表里，Super Agent chat 的条目在 Super Agent 标记旁边显示：活动图标、正在干活的智能体头像（最多 3 个，多出的显示 +N）和 issue 数，与头部入口同一套视觉、更紧凑；悬停显示与头部入口相同的说明。没有智能体在干活时不显示，普通 chat 不显示。范围、「在工作」的定义和权限与头部面板相同（同一段 SQL：`chatScopeCTE` 接受一组 chat）。

**接口**（只读，覆盖调用者创建的全部 Super Agent chat，即绑定了订阅的 chat）：

- `GET /api/router/chats/working`：`{chats: [{chat_session_id, issues: [...]}]}`，每个 chat 的 `issues` 与 `GET /api/router/chats/{id}/working` 相同；没有 issue 在干活的 chat 不出现。
- `GET /api/router/chats/scope-issues`：`{issue_ids}`，这些 chat 范围里全部 issue 的 id（去重），前端用它挑出和列表有关的事件。

**实时性**：整个列表只读这两个接口各一次、只听一次事件（`RouterChatListWorkingSync`，由 `chat-thread-list.tsx` 渲染一次；chat 页侧栏和列表空间的 chat peek 同时可见时，只有先挂载的那一份在听，它卸载后另一份接手，M-366），规则与上表相同（`useRouterChatsWorking`，和头部面板共用 `working.ts` 里同一个事件处理），只是按全部 chat 的范围并集判断，本地修改作用在每个 chat 的列表上。每个条目只从缓存读自己的 chat（`useRouterChatWorkingInList`），不发请求、不轮询。成员没有 Super Agent chat 时两个接口都不读。本地修改不改变的 chat 和 issue 保留原引用，没有变化时整个列表保持不变，条目不会因此重渲染（M-366）。

**动效**（M-366，按 `packages/ui/docs/motion.md`）：运行开始、结束时指示的宽度展开、收起（进入 150ms、退出 100ms），智能体或数量变化时缓到新宽度，数字用 `NumberFlow`，标题随之平移而不是跳动。第一次读到的状态直接显示，不做动画；减少动效时一帧内到位。

代码：上面两个文件里的 `ChatsWorking`、`ChatsScopeIssueIDs`、`CreatorChatIDs`、`ListRouterChatsWorking`、`ListRouterChatsScopeIssues`，测试在 `agent_router_chats_working_test.go`；`packages/core/router/working.ts`（测试 `chats-working.test.tsx`）；`packages/views/router/router-chat-list-working.tsx` 及测试。上游文件 `chat-thread-list.tsx` 多一个 import 和两处 `<RouterChatListWorkingSync />`；条目上的指示挂在 fork 的 `router-chat-marker.tsx` 里。

### chat 里的待发事件和立即发送（M-659）

事件先攒批：最后一个事件之后 `debounce_seconds`（或第一个事件之后 `max_wait_seconds`）批次到期，到期就投（M-671，见上文「到点就发」）。这段时间 chat 里什么都不显示。现在 Super Agent chat 的输入框上方多一条提示：「3 条事件等待送达 · 约 25 秒后发给 Super Agent」，旁边是「立即发送」；点提示展开每条待发事件（任务号 · 谁 · 做了什么）。没有待发事件时不显示。web、桌面和手机端都有。开关跟着 `router_chat`（`router_v1`、`router_dispatch`、`router_chat` 都开时生效），不另设开关；关闭时两个接口返回 404，web 不渲染也不发请求，手机端把 404 当作没有待发。不改防抖时间、调度间隔和批次正文。

**接口**（只有 chat 的创建者能用，别人和未知 chat 返回 404；「立即发送」只接受人类请求，智能体令牌返回 403）：

- `GET /api/router/chats/{id}/pending`：`{chat_session_id, count, events: [{id, subscription_id, kind, issue_id, issue_identifier, issue_title, actor_type, actor_id, actor_name, from_status, to_status, to_assignee_type, to_assignee_id, to_assignee_name, occurred_at}], due_at, estimated_at, blocked, dispatch_interval_seconds}`。只算会投进这个 chat 的事件：绑定在这个 chat、启用、没暂停、有锚点 issue 的订阅，chat 仍是活跃的、仍属于订阅的智能体；不含 Super Agent 自己的事件（`is_self`，批次里本来也不显示）；调用者看不到的私有项目里的事件不列也不计。`events` 只列最早的 50 条，`count` 是全部。`due_at` 是最早到期的批次的到期时间（看不到的事件也计入，和调度一样）；`estimated_at` 是预计投出的时间：还没到期时就是 `due_at`（到点就发，M-671），已经过了 `due_at` 还没投出（定时器丢了，或者回合挡着）时是 `due_at` 再加一个调度间隔（由派发任务补投）；`blocked` 表示这个 chat 上一批的回合还没结束，下一批要等它。列表、到期时间和 `blocked` 出自同一条 SQL，是同一时刻的快照：有事件就一定有 `due_at`。
- `POST /api/router/chats/{id}/pending/send`：`{dispatched, pending}`。先结算已结束的回合，再对每条有待发事件的订阅走调度同一个 `dispatchOne`，所以批次内容、格式、锁和结算都和自动投递一样。同一批只投一次：调度和手动同时触发时，各自要拿订阅和 chat 的咨询锁、只消费还没被消费的事件，拿不到锁或事件已被消费的一方什么都不发（`dispatched: 0`）；上一批回合还开着时也不发，`pending.blocked` 为 true，页面提示「Super Agent 还在处理上一批」。拿到订阅的行锁后会再核对它仍绑在这个 chat 上：列出之后被解绑或改绑到别的 chat 的订阅不发（不会变成锚点运行，也不会替这个 chat 的请求投进别的 chat），留给调度。本进程没有向 chat 投递的调度器时返回 503。

**一次派发只写一个批次**：chat 回合（任务和批次消息）写在调度事务的 savepoint 里（`TaskService.EnqueueRouterChatRunInTx`），和 `router_dispatch` 记录、事件的 `consumed_task_id` 同一次提交：提交前失败（请求被取消、提交失败）时回合和消费一起回滚，chat 里不留批次，事件留在队列里，下次只投一次。通知 daemon 和 chat 客户端的推送放在提交之后。调度和「立即发送」都走这条路径。锚点运行仍由上游的入队自己提交，见下面「已知局限（S2）」。

**「之后不会重复投递」的范围**：立即发送的批次就是普通批次。它的回合正常结束后，调度和再次点「立即发送」都不会再投这批事件；回合失败或被取消时，和自动投递的批次一样（见上文「批次轮次不做系统自动重试」），结算把事件退回队列，作为新批次再投，chat 里会留一条失败消息和一条新的批次消息；新回合还失败或被取消，就再退回、再投，直到有一个回合正常结束。「之后不会重复投递」只指回合正常结束的情况（Owner 2026-12-08 选定）。这是所有批次共用的失败恢复，用来保证事件不丢，立即发送不另设规则。测试：`TestSendChatNowSendsTheBatchOnce`（回合完成后不再投）、`TestABatchSentNowGoesBackToTheQueueWhileItsTurnsFail`（连续两个回合失败或取消，每次都作为新批次重投；回合完成后不再投）。

**实时性**：不轮询。事件被捕获（监听器或 reconcile 补上的）、批次投出、回合结算、订阅被调度自动暂停或解除暂停，以及订阅被手动暂停、恢复、删除、改设置、绑定或改绑 chat（改绑时旧 chat 和新 chat 都推；删除推给删除时实际解除绑定的 chat，在订阅行锁内取得，和并发的改绑不会错开）、chat 迭代把订阅搬到新 chat 时，服务端向这个 chat 的创建者推 `chat:router_pending`（只带 `chat_session_id`，按 `chat:` 前缀只发给创建者），前端收到就重读；重连时重读。重读前先取消还没返回的那次读取，再重新读，免得推送前发出的首次读取把旧结果写进缓存。唯一的定时器：到了 `estimated_at` 之后 5 秒再读一次（防止投出时的推送丢了），同一个预计时间不会再设第二次。倒计时在前端每秒本地算。

代码：`server/internal/agentrouter/chat_pending.go`、`server/internal/handler/agent_router_chat_pending.go` 及测试；`packages/core/router/pending.ts`、`pending-helpers.ts` 及测试；`packages/views/router/router-chat-pending.tsx` 及测试；手机端 `apps/mobile/data/queries/router-pending.ts`、`apps/mobile/components/chat/router-pending-bar.tsx`。上游文件里的钩子见 `docs/fork-upstream-sync.md`「Super Agent chat 的待发事件（M-659）」。

## 覆盖、建 issue 时的范围检查与重叠提醒（M-194）

同一个智能体的订阅重叠时，事件只进最窄的那条（见上文）；不同智能体的订阅覆盖同一个 issue 时，各自都会收到。下面三处都按这条规则回答，逻辑在 `server/internal/agentrouter/covering.go`，HTTP 在 `server/internal/handler/agent_router_covering.go`，CLI 在 `server/cmd/multica/cmd_router_covering.go`。不新增表，也不改表。

- **谁覆盖一个 issue**：`GET /api/router/issues/{id}/covering`（`multica router covering <issue>`）列出范围包含这个 issue 的每条订阅（暂停的也列）：智能体、范围类型和名字、是否绑定 chat、是否暂停、`effective`（是否真正收这个 issue 的事件），以及被同一智能体更窄的订阅取代时的 `superseded_by`。chat 只对它的创建者显示 id 和标题（智能体调用时按这次运行的发起人判断），别人只看到 `chat_bound`；调用者看不到的私有项目里的范围不显示名字。issue 详情页「详情」区加一行「Super Agent」显示同一份信息（`packages/views/router/issue-super-agents.tsx`），没有覆盖时显示「无」；`router_chat` 关闭时这一行不出现，也不发请求。
- **Super Agent chat 里建 issue**：`router_chat` 生效、请求来自智能体的 chat 运行（`X-Task-ID` 指向这个智能体的 chat 任务）、这个 chat 绑定了订阅时，`POST /api/issues` 的响应多一个 `super_agent_scope`：`in_scope`、收这个 issue 事件的订阅、它绑定在别的 chat 时的 `other_chat_session_id`，以及不在范围时的 `hint`（不在任何范围，或被这个智能体的另一个 chat 接走）。CLI 的 `issue create` 把 `hint` 以「Super Agent:」开头打印到 stderr。不自动加入范围：加不加仍由 Owner 决定（Owner 2026-11-23 选定 1A）。其他请求（成员、issue 上的运行、普通 chat、开关关闭）和读失败时都没有这个字段，与上游一致。上游触点：`issue.go` 的 `CreateIssueResponse` 加一个字段、`CreateIssue` 的写响应处加一次调用，`cmd_issue.go` 加一行打印。
- **订阅重叠**：`POST /api/router/subscriptions` 发现新范围里的 issue 已经有**其他智能体**的运行中订阅在收事件（或同一个项目已被其他智能体订阅）时，返回 409，`code` 为 `router_scope_overlap`，`overlaps` 列出每条重叠的订阅、重叠的 issue 数和最多 10 个调用者看得到的编号（未关闭的在前）。请求带 `allow_overlap: true`（CLI `--allow-overlap`）才建立。同一智能体的重叠不拒绝。Super Agent 设置对话框收到这个 409 时不弹错误，而是在范围下方列出重叠的 Super Agent，并保留这些范围；再点一次「设为 Super Agent」或「保存」就带上 `allow_overlap` 添加。检查只发生在新建订阅时：恢复暂停的订阅（例如 A 暂停期间 B 订阅了同一批 issue，A 再恢复）、设置页接管保留的订阅，以及之后 issue 换了项目或父任务，都不会再检查，仍可能出现重叠，用 `covering` 或详情页那一行查看。

## 排除任务树与 Super Agent 之间的重叠（M-802）

不同智能体的 Super Agent（绑定了对话、正在派发的订阅）覆盖同一个 issue 时，平台**不替它们选**：两边照常都收，批次里只标出有重叠、还有谁在收，**不给该谁退出的建议**。各方按 `multica router guide` 里同一条规则自己判断：对这个 issue 范围最窄的一方保留，更宽的退出，一样宽时后创建的一方退出；退出会让某个子任务没有 Super Agent 接收时不退出。按规则该退出的一方只从自己的订阅里排除；平台不替任何一方排除，也没有跨 Super Agent 的请求。没绑定对话的普通订阅不是 Super Agent，暂停派发的 Super Agent 不收批次，都不参与重叠（不收提示，也不让别人收到提示）。同一个智能体多条订阅之间「只进最窄的那条」的规则不变，也不算重叠。攒批时间、最长等待和提醒阈值都不变。

- **数据**：迁移 9036 只新增一张表 `router_subscription_exclusion`（主键 `(subscription_id, issue_id)`，另存 `workspace_id`、`reason`、`created_by_type`/`created_by_id`、`created_at`；无外键，down 时 DROP）。一行表示这条订阅的范围去掉这个 issue 和它的全部子孙（沿 `parent_issue_id` 往下，最多 32 层）。删订阅、删工作区时一起删。审计记在 `router_subscription_change`，动作是 `update`，`detail` 里只有 `exclude_issue_id` / `include_issue_id`（不存编号和理由：读审计的人不一定看得到这个 issue；理由跟着排除记录走）。不改那张表的动作清单。
- **范围怎么算**：捕获（`scopeRank`，`scopeSub.Excluded`）、对账和派发（`membersCTE` 里的 `excluded`）、暂扣影子、chat 工作状态（`chatScopeCTE`）、`router scope`、`covering` 和建 issue 时的范围检查，都按「项目或任务树减去排除的树」算。排除只影响这一条订阅：别的智能体照常收；同一个智能体还有更宽的订阅覆盖它时，按最窄规则改由那一条收。
- **排除时**：这条订阅在这棵树上已捕获、还没发出的事件一起删掉，`router_issue_seen` 同步（`syncSeen`）。之后还会冒出来的事件也不发：派发前（`dispatchOne`）和失败批次退回事件时（`settleOne`）都按当前的排除再删一次（`dropExcludedEvents`），所以「批次正在跑时排除、随后批次失败」不会把排除的树重发，旧缓存的副本多捕获的一条也不会发出。撤销排除后从当时的状态重新建基线，排除期间的变化不补报。任务树订阅可以排除自己的树根（整棵树留给别的 Super Agent，撤销后恢复）；不能排除不在范围里的 issue。
- **API**（都在 `router_v1` 下；成员的权限同改订阅 `canChangeRouterSubscription`：建它的成员、智能体所有者、工作区管理员；智能体只能改自己的订阅，即使这轮运行的发起人有权改别的智能体的订阅也返回 403，见 `canChangeRouterExclusions`）：`GET /api/router/subscriptions/{id}/exclusions`（看不到的私有项目里的 issue 不显示编号、标题和理由）、`POST /api/router/subscriptions/{id}/exclusions`（`{issue, reason}`，新建 201，已排除过 200）、`DELETE /api/router/subscriptions/{id}/exclusions/{issue}`（编号或 UUID；issue 已删时用 UUID）。改动发 `router:subscription_changed`。
- **CLI**：`multica router exclude add|list|remove`，可以给订阅 id，也可以 `--chat current`（`add` 只作用于这个 chat 里覆盖该 issue、还没排除它的订阅）。智能体只能改自己的订阅，改别的智能体的订阅返回 403。
- **批次里的重叠提示**：只有绑定对话的批次才查。派发时对批次里每个 issue 查其他智能体的、正在派发的 Super Agent 是否也在收（`loadBatchOverlaps`，同样按 `membersCTE`；「正在派发」与 `dueSubscriptions`、`chatPendingSubs` 一致：启用、未暂停、有锚点 issue、绑定的对话处于活跃状态且属于这个智能体），有就在批次里加一段「Overlap with other Super Agents」：说明平台不选边、由各方按 guide 的规则自己判断，给出只作用于自己订阅的 `exclude add` 命令格式，逐行列出 issue、对方智能体、订阅 id、范围和 chat。批次不判断哪一方该退出，也不核对退出后的覆盖；这些由 Super Agent 按 guide 用 `router covering`、`router scope`、`router list` 自己查。一边排除后，两边批次都不再标。
- **可见性**：批次按本订阅所有者能看到的范围写。对方范围的名字（任务树根的编号、项目标题）落在所有者看不到的私有项目里时只写范围类型；chat 标题只在对方 chat 的创建者就是本订阅的所有者时显示。判断规则同 `projectaccess`（私有项目只对项目成员可见，guest 只看到自己是成员的项目）。排除列表里，issue 已删除、看不出可见性时，编号、标题和理由都不显示。
- **暂扣预览**：开启 `router_hold_shadow` 时，批次的「Hold preview」按当前排除过滤，排除之前暂扣的、在排除树上的条目不再列出。
- **新建订阅时的提示**：仍是 409 `router_scope_overlap`；带 `allow_overlap` 建成时，响应里多一个 `overlaps` 列表，CLI 在 stderr 打印重叠的 Super Agent 和排除命令。
- **covering**：每条多了 `overlap`（这条是正在派发的 Super Agent 且在收，同时还有别的智能体的、正在派发的 Super Agent 在收）、`excluded_issue_id` / `excluded_issue`（这条订阅因为排除了哪棵树而不收）。CLI 的 DELIVERS 显示 `yes (overlap)`、`no (excluded M-12)`。issue 详情页「Super Agent」一行：重叠的标「有重叠」，排除的显示「已排除（M-12）」，自己的 Super Agent 名字点开就是那个 chat。
- **页面**：Super Agent 设置对话框多一节「排除的任务树」，列出每条订阅的排除记录（可撤销），输入任务编号点「排除」，作用于这个 chat 里覆盖该任务的订阅。
- **使用说明**：`multica router guide` 新增「多个 Super Agent 的范围重叠」：批次只提示有重叠；规则（范围最窄的一方保留、更宽的一方退出，一样宽时后创建的一方退出；退出会让子任务没人接时不退出）以及怎么用 `router covering`、`router scope`、`router list` 查出判断所需的信息；轮到自己就排除自己的订阅、轮到对方就照常处理、不改对方的订阅，最后在对话里交代一行；这件事不用先等 Owner 确认。
- **功能开关**：全部在 `router_v1`（批次提示随派发、页面随 `router_chat`）之下，开关关闭时与之前一致；没有排除记录时范围计算的结果不变。

## 聊天列表的 Super Agent 标记（M-108）

在聊天列表和会话头部一眼看出哪个会话是 Super Agent。开关与入口同上（只在 `router_chat` 生效时显示；关闭时不发请求，列表和头部与上游一致）。

- **图标**：雷达（`Radar`，外圈加内圈和一道扫描线），意思是「它在替我盯着」。比较过卫星天线、信号塔：前者小尺寸下像一只碗，后者细节太多、14px 时糊成一团；雷达是圆形轮廓，和头像、未读角标放在一起也容易分辨。
- **状态**：所有范围都在运行时用品牌色；任一范围暂停（`paused_reason` 非空，或手动暂停）时变灰，右下角加一个小的暂停标记。
- **悬停提示**（也是无障碍名称）：`Super Agent · 范围：multica 项目 · 运行中`；多个范围用「、」列出，部分暂停时在暂停的范围后标「（已暂停）」，状态写成「已暂停（原因）」。看不到的范围（私有项目、已删除）写「不可用」，不显示名字。
- **位置**：列表行在标题前（和置顶图标同一处，行悬停时右侧的置顶 / 归档按钮不会盖住它）；会话头部在标题后，是一个按钮，点开 Super Agent 设置（M-105 的对话框）。手机宽度下没有悬停，点头部的标记即可看到状态。
- **数据**：`GET /api/router/chats` 一次返回调用成员自己的 chat 里全部 Super Agent 的摘要（会话 id、去重后的暂停原因、每个范围的类型、名字、标识、是否可见、暂停原因），列表只发这一个请求，不按会话逐个查。名字在服务端解析：项目标题，或任务树根的标识和标题；范围落在调用者看不到的私有项目里时 `visible=false`，名字和标识留空。`router_chat` 关闭时返回 404。没有改上游的聊天列表接口：会话缓存会被实时事件整条替换，摘要放在里面会随更新丢失，所以单独一个查询，挂在 `routerKeys` 下，Super Agent 设置里的修改会让它一起刷新，另外每 30 秒轮询一次。
- 代码：`packages/views/router/router-chat-marker.tsx`；`packages/core/router/`（`listRouterChats`、`routerChatsOptions`）；`server/internal/agentrouter/chat_summary.go`、`server/internal/handler/agent_router_chat_list.go`。上游触点：`chat-thread-list.tsx`、`chat-session-header.tsx` 各一处挂载，`drawings.mjs` 加 `Radar` 并重新生成图标。

## 已知局限（v6 切片 1）

- 会话创建者离开工作区时，Owner 就是这个人，收件箱不再收他的通知：通知记为 `skipped`，订阅仍然暂停，用 `multica router list` 可以看到。
- Owner 在界面上取消一个排队中的批次轮次时，上游会把这条输入当成被撤回的草稿放回输入框；事件仍会退回队列重派。
- 移动端没有改：批次消息在移动端显示成一条普通的用户气泡（`message_kind` 未知时退化为 `message`），每个静默的批次轮次还会成对显示一条「本轮无文字回复」的 `no_response` 占位（移动端照常渲染它）。网页端没有这些噪音；移动端是否做同样的隐藏，留给后续切片决定。
- 批次轮次因基础设施原因失败（runtime 离线、超时等）时不会原地重试，而是作为新批次重派，所以会话里会留一条失败消息和一条新的批次消息；重派计入每小时运行次数，一直失败会超过提醒阈值，Owner 每小时收到一次「Super Agent busy」提醒，派发不停。

## 已知局限（并行，M-104）

- （M-193 起已不成立）原来 `self` 按智能体判定，同一个智能体的 Super Agent 1 在 Super Agent 2 的范围里做的事，对 Super Agent 2 也算 `self`。现在按运行判定（见「捕获什么」的 self）：Super Agent 1 的 chat 轮次不是 Super Agent 2 的运行，会触发 Super Agent 2 的批次。范围通常不交叉（事件只投最窄订阅，Owner 已认可）。
- 同一个智能体的两条锚点订阅共用一个锚点 issue 时，受上游「同一 issue 同一智能体」唯一索引和认领串行限制，仍然排队。

## 已知局限（页面设置，M-105）

- 只做了网页端（含手机浏览器的窄屏布局）。原生移动 App（`apps/mobile`）没有 Super Agent 设置入口。
- 看板任务是普通任务，会出现在项目看板里；解除 Super Agent 或删除范围时不会自动删它。
- 页面上改设置是逐条订阅提交的，不是一个事务：中途失败时，已提交的那几条保留新值，刷新后能看到实际状态。

## 已知局限（S2）

- 锚点运行：入队成功但随后的提交失败（极少见）时，这批事件仍是未消费，之后会再派发一次。chat 批次自 M-659 起和消费同一次提交，不再有这种情况（回合失败后的重投照旧，见上文）。
- 已消费的事件不清理（设计里的 14 天清理没做，免得改变 `capture_miss` 的计数口径）；事件多了再加。
- 锚点 issue 被删、入队被拒都归到 `agent_unavailable`（9004 的 CHECK 只允许 `rate`、`manual`、`agent_unavailable`，S2 不改表）；通知正文写了具体原因。

## 部署清单（S2）

1. 备份数据库，在真实数据副本上演练迁移 9008–9013（up、down、再 up）。
2. **把本机 daemon 给智能体用的 CLI 更新到 fork 最新 `main`**：现在的版本没有 `router`、`notify` 子命令，智能体在运行里调用 `multica router state …`、`multica notify owner` 会失败。
3. 部署后先保持 `router_dispatch` 关闭，确认迁移和 S1 捕获正常；再打开 `FF_ROUTER_DISPATCH=true`（需要重启）。
4. 打开前用 `multica router list` 检查现有订阅：`issue_tree` 订阅默认有锚点，打开后就会开始派发；只想继续观察的，先 `router update` 调大参数或暂停。
5. 打开后用 `multica router runs`、`multica notify list` 和 `sys_cron_executions`（`job_name='router_dispatch'`）观察。

## 部署清单（v6 切片 1）

1. 备份数据库，在真实数据副本上演练迁移 9014（up、down、再 up）。
2. 更新 daemon 用的 CLI（`router update --anchor-chat`）。
3. 部署后先保持 `router_chat` 关闭，确认行为不变；再打开 `FF_ROUTER_CHAT=true`（需要重启）。
4. Owner 在界面里和 Super Agent 智能体建一个会话，用 `multica router update <id> --anchor-chat <session>` 绑定；在范围内改状态、发评论，确认批次进会话、Super Agent 回话或保持安静。

## 部署清单（v6 切片 2）

1. 备份数据库，在真实数据副本上演练迁移 9015–9017（up、down、再 up）。
2. 更新 daemon 用的 CLI（`router holds`）。
3. 部署后先保持 `router_hold_shadow` 关闭，确认行为不变；再打开 `FF_ROUTER_HOLD_SHADOW=true`（需要重启，且 `router_chat` 已打开）。
4. 在范围内 @Owner、改状态，确认收件箱照常收到；`multica router holds` 能看到对应的影子行，下一批 chat 批次里有「Hold preview」。
5. 观察几天：`multica router holds --stats` 的耗时分桶和错误、超时计数；在副本上压测写入延迟的结论一起交给切片 3。

## 收件箱自动归档（S3a）

M-118，设计见 M-117（Owner 2026-11-17 选 D1–D4 全 A）。目标是收件箱「不多」的第一步：等 Owner 的事结束了，Owner 在那个 issue 上的条目自动归档。**不拦截、不延迟、不补写任何收件箱条目，没有迁移**；上游文件只加了几处薄钩子（`cmd/server/activity_listeners.go`、`internal/handler/issue.go`，见下文「交接与批量更新的记录」）；代码在 `internal/agentrouter/inbox_resolve.go`，API 在 `internal/handler/agent_router_inbox.go`，CLI 在 `cmd/multica/cmd_router_inbox.go`。

### 配置

工作区设置键 `router_inbox_resolve`（与 `system_wakeup_child_done` 一样放在 `workspace.settings`）：

```json
{"router_inbox_resolve": {"owner_user_id": "<成员 user id>", "waiting_statuses": ["started_2"]}}
```

- 用 `multica router inbox-resolve set --waiting-status started_2 [--owner <user id>]` 设置（默认 Owner 是自己；只有工作区 owner/admin 能改；状态要在工作区状态目录里存在），`--off` 删除。
- 没有这个键、或者没有 Owner，这个工作区就是关闭的。只在 mouse 工作区设置；BIPO 不设（M-117 D4）。

### 「等 Owner」是什么

一个 issue 在下面任一情况下算「等 Owner」：

1. 状态是配置的等待状态之一（mouse 工作区是 `started_2`「待你决定」）；
2. 指派给 Owner 且没关闭（状态不属于 done / closed 类）；
3. 没关闭，且最近一个任务失败（`agent_task_queue` 里该 issue 最新一行是 `failed`）。

### 两条路径

- **监听器**（`issue:updated`，在上游的通知监听器之后运行）：负载显示 issue 可能结束了等待——离开等待状态（`prev_status` 在列表里、新状态不在）、指派给 Owner 时改了状态（例如关闭）、或者不再指派给 Owner——时，按数据库里的当前状态再判断一次；不再等 Owner 就用上游的 `ArchiveInboxByIssue` 归档 Owner 在这个 issue 上的全部未归档条目，并发 `inbox:batch-archived`（`reason=router_inbox_resolve`）让客户端刷新。仍在等（例如离开了 `started_2` 但还指派给 Owner）就不动。出错或超时（500ms）只记日志和计数，issue 状态的修改早已提交，不受影响。
- **对账**（调度任务 `router_inbox_resolve`，周期同 `MULTICA_ROUTER_RECONCILE_INTERVAL`，默认 5 分钟）：归档「多余」的条目——Owner 的未归档条目，issue 现在不等 Owner，但在这条条目写入之后（含 10 秒余量，覆盖同一次改动发出的通知）曾经等过。判断用 `activity_log`：条目之后的每一行状态变化（`status_changed`，工作流交接也写这一行；标记、取消重复时上游用 `duplicate_marked` / `duplicate_unmarked` 代替状态行）和指派变化（`assignee_changed`；交接只写状态行，新指派人在 `handoff_to_*` 里），还原这一行**之前**的状态和指派人：状态取之前最后一行的 `to`，没有就取这一行起第一行状态行的 `from`，再没有就是当前状态；指派人同理，取之前最后一行指派的对象，没有就取这一行起第一行 `assignee_changed` 的 `from_*`，都没有就是当前指派人。若之前没有指派记录，就看这一行起第一行指派记录：指派行优先读 `router_from_*`，交接行读 `handoff_from_*`（见下文「交接与批量更新的记录」）；开关打开之前写下的交接行没有这两个字段，这时以 Owner 在交接前收到的 `issue_assigned` 条目为证据（说明 issue 创建时就指派给了 Owner）。任一行之前处于等待状态，或指派给 Owner 且未关闭，就算「之后等过」。30 秒内的变化留给监听器。归档语句带 `archived = false` 条件，多副本或与监听器同时跑也只归档、计数一次。issue 已经不等之后才写进来的条目（例如之后的新 @）不动。
- **缺失只计数**：「等 Owner」的 issue 上没有 Owner 的未归档条目，按原因（`waiting_status` / `assigned` / `failed`）计数，不写入。

### 观测

- `multica router inbox-resolve [--output json]`（API：`GET /api/router/inbox-resolve`，需要 `router_v1`）：
  - `config`：工作区设置；
  - `survey`：现在的实时计数——`excess`（下一轮对账会归档的）、`outside_wait`（在不等 Owner 的 issue 上、但不是「离开等待之前写入」的条目，S3a 不动，是后续切片要分流的噪音）、`missing`（按原因）；
  - `stats`：回答请求的服务进程自启动以来的计数——按原因的归档行数（`left_status`、`unassigned`、`reconcile`）、监听到的离开次数、离开后仍在等的次数、失败次数、对账轮数和这个进程最近一轮的结果。统计在内存里，重启清零，多副本各算各的；每一轮对账的结果也存在调度器的执行记录里（`sys_cron_executions`，`job_name='router_inbox_resolve'`）。
- `stats.archived.reconcile` 就是监听器漏掉、由对账补上的归档数。

### 交接与批量更新的记录

对账要知道「这次变化之前谁是指派人」，有两处上游记录没写：

- 工作流交接只写一条 `status_changed` 行（新指派人在 `handoff_to_*`），不写 `assignee_changed`，所以不记原指派人。Owner 自己建、自己指派的 issue 没有 `issue_assigned` 条目，订阅原因也是 `creator`，活动记录里看不出交接前是 Owner。
- 批量更新（`POST /api/issues/batch-update`）的 `issue:updated` 负载里没有 `prev_assignee_*`，它写出的指派行没有 `from_*`，交接行也拿不到原指派人。

所以加了三处薄钩子，都只在 `router_inbox_resolve` 打开（收件箱自动归档已注册）时起作用，关闭时负载和活动行与上游完全一样：

- `internal/handler/issue.go` 批量更新发布前调用 `agentrouter.AnnotateBatchUpdate`，在负载里加 fork 自己的 `router_prev_assignee_type` / `router_prev_assignee_id`。不用上游的 `prev_assignee_*`：上游的通知监听器读它们，加了会给原成员指派人多发「取消指派」通知。监听器在负载没有 `prev_assignee_*` 时读这两个键。
- `cmd/server/activity_listeners.go` 写交接行时调用 `agentrouter.AnnotateHandoffActivity`，加 `handoff_from_type` / `handoff_from_id`；写指派行时调用 `agentrouter.AnnotateAssigneeActivity`，加 `router_from_type` / `router_from_id`（`from_*` 是时间线显示用的，保持上游的样子）。原指派人取自 `prev_assignee_*`，没有就取 fork 的两个键；没有指派人时写空字符串；负载两种都没有（说不清原指派人）时**什么都不写**，对账对这样的行保留原来的兜底判断。

前端只读 `handoff_to_*`、`handoff_note`、`handoff_run` 和指派行的 `from_*` / `to_*`，新字段不显示。

## 收件箱规则分流（S3b，影子）

M-133，设计见 M-117 的 S3b（Owner 2026-11-18 放行，只做 mouse 工作区）。在切片 2 的影子钩子里加一层规则分类：影子钩子每记录一条「本来会扣」的条目，就按工作区的规则清单判一次，判定写进这条影子行。**不扣、不延迟、不改写任何收件箱条目，没有迁移，上游文件改动 0**；代码在 `internal/agentrouter/inbox_rules.go`（钩子接在 `hold.go`），API 在 `internal/handler/agent_router_rules.go`，CLI 在 `cmd/multica/cmd_router_rules.go`。

### 判定

三种：`handle`（规则处理，S3c 真扣时不进收件箱）、`owner`（交给 Owner）、`gray`（灰区，留给以后的 Router 判断，S3d）。

- 规则按顺序匹配，第一条命中的决定。每条规则可以限定 `types`（条目类型）、`severities`、`to_statuses`（只用于 `status_changed`，比的是 details 里的 `to`）；不写的维度匹配任何值。
- **灰区类型固定**：`mentioned`、`task_failed`、`agent_blocked`（M-117 D1）永远判 `gray`，只有 `gray` 规则能点名它们，用来给它们起规则名；没有 `gray` 规则点名时规则名是 `gray_default`。
- 反过来，`gray` 规则也**只能**点名这三种灰区类型，并且必须写明 `types`（M-142）。否则把 `handle` 误写成 `gray`，难判的条目会从 `handle` 的样本里挪到 `gray`，误扣率会偏好看。
- 没有任何规则命中：判 `owner`，规则名 `unmatched`。清单漏了的类型只会多放行，不会算成规则处理。
- `handle` 规则必须写明 `types`，不能当通配。
- 每条判定都带规则名，写在影子行的 `decision_note`，格式 `rule:<判定>:<规则名>`（例如 `rule:handle:status_progress`），同时写 `decided_at`。`status` / `mode` 仍是 `shadow`，批次里的清单、30 天清理都照旧。
- 分类失败（读设置出错、`status_changed` 的 details 读不出 `to`、panic）只记日志（第一次和每 100 次）和计数，影子行照写、不带判定；收件箱写入本来就不等这一步，不受影响。

### 配置

工作区设置键 `router_inbox_rules`：

```json
{"router_inbox_rules": {"rules": [
  {"name": "enter_waiting_status", "types": ["status_changed"], "to_statuses": ["started_2"], "verdict": "owner"},
  {"name": "comment", "types": ["new_comment"], "verdict": "handle"}
]}}
```

- `multica router inbox-rules set --defaults --waiting-status started_2`：写入默认清单（M-117 Q1 的规则）；之后可以导出 `--output json` 的 `config` 修改，再用 `--file rules.json`（`{"rules": [...]}`）写回；`--off` 删除。只有工作区 owner/admin 能改，`to_statuses` 里的状态要在工作区状态目录里存在。
- 默认清单（按顺序）：`mention`（`mentioned` → gray）、`failure`（`task_failed`、`agent_blocked` → gray）、`enter_waiting_status`（进入等待状态的 `status_changed` → owner）、`action_required`（`severity=action_required` → owner，例如指派给 Owner）、`status_progress`（其余 `status_changed` → handle）、`field_update`（优先级、开始/截止日期 → handle）、`assignment_churn`（`assignee_changed`、`unassigned` → handle）、`subscribed`（`issue_subscribed` → handle）、`comment`（`new_comment` → handle；评论里 @ 了 Owner 时另有一条 `mentioned`，由 `mention` 判）。
- 设置改了，本进程立即生效；其他副本最多 30 秒。
- 存进设置的清单如果不合法（绕过 API 写入，或按旧的、更宽的校验写入，比如 M-142 之前点名了非灰区类型的 `gray` 规则），这个工作区就不再分类。这种情况不是静默的（M-142）：`multica router inbox-rules` 会显示「invalid」和原因（API 字段 `config_error`）；每条没分类的条目计入 `config_invalid`（第一次和每 100 次记一条 warn）。用 `set` 重新写入一次就恢复。
- 只在 mouse 工作区设置；BIPO 不设。

### 「Owner 事后有动作」的口径（M-117 未知项 ④）

条目到达后，在窗口（默认 24 小时）结束前、且在同一 issue 上给 Owner 的下一条收件箱条目到达前（取先到的），Owner 在这个 issue 上：

- 发了评论（`comment`，作者是 Owner 本人）；或
- 改了这个 issue（`activity_log` 里 Owner 本人为 actor 的任何一行：状态、指派、优先级、日期等）。

不算：读了、归档了条目（M-82 里 Owner 已读 100%，归档是清理）；Owner 在 chat 里回复、由别人写回 issue 的（M-82：40 次交还里 39 次走 chat）。「下一条条目」的截止让一次动作只算给它之前最近的那一条，避免把对「待你决定」的回复算到前面的状态变化上。条目的观察期结束才计入样本：满了窗口，**或者同一 issue 的下一条条目已经到了**（M-142，观察期已被截断，不再等满窗口）；观察期内的计为 pending；从没进收件箱的不计。

### 报告

`multica router inbox-rules report [--since 168h] [--window 24h] [--output json]`（API：`GET /api/router/inbox-rules/report`，需要 `router_dispatch`）：

- 每条规则一行：判定、规则名、样本数、其中有动作的数、比例、pending；
- 按判定汇总：`handle` 一行的比例就是**误扣率**（判成规则处理、Owner 事后仍有动作的比例），`owner` / `gray` 的比例作对照；
- `unclassified`（期间没有判定的影子行，例如开关打开前、分类失败）和 `not_delivered`；
- 输出里写明「有动作」的口径。

成员看到发给自己的条目，智能体看到自己订阅的条目（与 `router holds` 相同）。`--window` 1 到 168 小时，`--since` 不小于窗口、不超过 30 天（影子行的保留期）。`multica router holds` 多了 `VERDICT` 列；`multica router inbox-rules` 显示规则清单和回答请求的进程自启动以来的判定计数、失败数、`config_invalid`（`router holds --stats` 的 `rules` 字段同样有）。

## 已知局限（S3b）

- 只判影子钩子会记录的条目：Owner 拥有、绑定了 chat 的订阅范围内的条目（mouse 是 multica 项目）。范围外的条目不判，S3c 真扣也只扣这些。
- 误扣率只看 Owner 本人的动作：Owner 在 chat 里回、由智能体改状态的，不算 Owner 有动作，误扣率会被低估。读报告时要和 `owner` 判定的比例对照，也可以结合 chat 记录抽查。
- 「有动作」只看同一个 issue；Owner 对父 issue 的动作不算到子 issue 的条目上。

## 部署清单（S3b）

1. 没有迁移。更新 daemon 用的 CLI（`router inbox-rules`）。
2. 部署后先保持 `router_inbox_rules` 关闭，确认行为不变。
3. 在 mouse 工作区执行 `multica router inbox-rules set --defaults --waiting-status started_2`（Owner 本人或 admin）；关闭开关时这一步不改变任何行为。
4. 打开 `FF_ROUTER_INBOX_RULES=true`（需要重启，`router_hold_shadow` 已打开）。`multica router holds` 的新条目应带 `VERDICT`，`multica router inbox-rules` 的失败数和 `invalid stored rules` 都为 0，规则清单不显示 invalid。
5. 攒够样本后用 `multica router inbox-rules report` 给 Owner 报误扣率；达到 Owner 定的阈值才开 S3c。

## 已知局限（S3a）

- 对账靠 `activity_log` 还原历史状态。打开开关**之前**写下的交接行没有 `handoff_from_*`、批量指派行没有 `router_from_*`（会被读成「原来没人指派」），其中 Owner 自建自指派、第一次指派变化就是交接的情况还原不出来；issue 创建时就在等待状态、之后第一次状态变化就是标记重复（`duplicate_marked` 不记原状态）也还原不出来。这些条目会留在 `outside_wait`。开关打开之后监听器在场，它们漏掉时才需要对账。
- 「最近一个任务失败」只用来保留条目（仍在等），不用来判断「之后等过」；Owner 没订阅的 issue 会计入 `missing.failed`。
- `stats` 是进程内计数；要看所有副本的历史，查调度器执行记录。

## 部署清单（S3a）

1. 没有迁移。更新 daemon 用的 CLI（`router inbox-resolve`）。
2. 部署后先保持 `router_inbox_resolve` 关闭，确认行为不变。
3. 用 `multica router inbox-resolve set --waiting-status started_2` 在 mouse 工作区设置 Owner（Owner 本人或 admin 执行）；关闭开关时这一步不改变任何行为。
4. 打开 `FF_ROUTER_INBOX_RESOLVE=true`（需要重启，`router_v1` 已打开）。先看 `multica router inbox-resolve` 的 `survey.excess`，第一轮对账会把存量的多余条目一次归档。
5. 验证：把一个「待你决定」的 issue 移走，Owner 在它上面的条目立即归档；仍在「待你决定」的 issue 的条目不动。
