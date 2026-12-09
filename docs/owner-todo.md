# Owner 待办账本（M-700）

一个 chat 一本账本：智能体把要 Owner 拍板的事写成结构化的卡（要定什么、为什么、选项和后果、推荐、批准不包括什么、作用范围、关联 issue），Owner 在 chat 输入框上方的待办条里点选项、再确认一次就算定了。决定以 Owner 的身份写进 chat，叫醒智能体；智能体处理完调 `multica todo ack`。

开关 `owner_todo_v1`（`FF_OWNER_TODO_V1`），默认关闭，并且只在 `router_chat` 打开时生效。关闭时接口返回 404、前端不显示待办条、回合说明里没有待办这一行，和之前完全一样。开关打开后，只有试点的 chat 有账本：`MULTICA_OWNER_TODO_CHATS` 是逗号分隔的 chat UUID。试点挑的是一个 Super Agent chat，不是一个智能体，也不看 Router 订阅：同一个智能体的其他 chat 都不在试点里，订阅单独改绑到别的 chat 也不会把试点带走。试点归属和账本一起迁移：名单里的 chat 第一次迭代时，迭代事务在新表 `router_owner_todo_pilot` 里记一行「名单里的这个 chat，试点现在在哪个 chat」，指向新 chat；之后每次迭代都把这一行改到新的 chat。迁移不看开关：开关临时关闭期间发生的迭代照样把账本和试点一起搬走，重新打开后新 chat 直接能看到、能确认（迭代时读名单不看开关，已经迁移过的试点不看名单）。一个试点只有一个持有者：chat 在试点里，当且仅当它是某条记录当前指向的 chat、并且记录的源 chat 还在名单里，或者它在名单里、但从没迭代过。所以迭代后把旧 chat 从归档里恢复，旧 chat 不在试点里，它的智能体不能再建卡，也不会出现第二本账本；恢复的旧 chat 再迭代也拿不回试点。从名单里删掉一个 chat，它的试点（不管现在在哪个 chat）随之结束。删掉再把同一个 chat 加回名单，试点回到它当前的后继 chat（那一行还在），不会回到这个 chat 本身；要让这个 chat 重新开始一本账本，先在 `router_owner_todo_pilot` 里删掉 `pilot_chat_session_id` 等于它的那一行。不设、为空或全是无效 UUID 时没有任何 chat 有账本。

## 数据

新表 `router_owner_todo` 和 `router_owner_todo_pilot`（迁移 9031，索引 9032；down 时 DROP，不改现有表）。每行属于写它的那个 chat（`chat_session_id`），`agent_id`、`owner_user_id` 是写入时 chat 的智能体和创建人。

状态：`open` →（Owner 点选）`decided` →（智能体确认）`acked`；或 `open` →（智能体撤回）`withdrawn`。`revision` 是智能体改卡的次数，改选项、后果、作用范围都会加一。

## 归属和 chat 迭代

归属键是 chat，不是 `(owner, agent)`：同一个智能体挂着的多个 Super Agent chat 各有一本，互不混。

chat 因上下文超限迭代成新 chat 时（`docs/chat-iterate.md`），迭代事务锁住旧 chat 后把整本账本改到新 chat：未结的、已决定还没确认的都在新 chat 里，新 chat 的智能体能读、能确认。旧 chat 上还开着的卡再点选会被拒绝（这张卡已不在这个 chat 里）。写入时持有 chat 的 `FOR SHARE` 锁：迭代开始前已经在写的会先提交、跟着搬走；迭代之后再往旧 chat 写，看到 chat 已归档，被拒绝。迭代失败回滚时账本不动。

## 归档的 chat

手动归档的 chat 不再接受决定：账本还在，待办条照常列出它的卡，但只读，不给选项按钮，并提示已归档；接口返回的 `chat_active=false`。前端收到这个 chat 的 `chat:session_updated`（带 `status`，即归档或恢复）时重新读账本。服务端同样拒绝：点选在一个事务里先对 chat 行加 `FOR SHARE` 锁并要求它是 `active`，再做条件更新；条件更新没命中时先结束事务（释放锁和连接），再查原因返回 409，所以连接池很小或被并发的点选占满时也不会卡住。归档（`UPDATE chat_session`）和迭代（`FOR UPDATE`）都要等这把锁：点选先拿到锁，就先落定、之后再归档；归档先开始，点选等它提交后看到 `archived`，返回 409，卡仍是未结。恢复归档后可以继续点选。

## 接口

都在 `/api/router` 下。

Owner（chat 的创建人，不能是智能体运行）：

- `GET /chats/{chatId}/todos?all=true`：`{enabled, chat_active, todos}`。chat 不在试点里时 `enabled=false`；chat 已归档时 `chat_active=false`。
- `POST /chats/{chatId}/todos/{todoId}/decide`，`{option_key, revision}`：一条条件更新（`status='open' AND revision=$rev`，在这个 chat、属于这个 Owner、选项存在），并发双击只有一次成功，另一次 409；旧版本 409；chat 已归档 409；别的 chat 或别人的卡 404。成功后以 Owner 身份往这个 chat 发一条「Decided in the to-do book: …」消息，走和 Owner 打字同样的路径（同样的权限检查，排队或叫醒智能体）。决定先提交、消息后发：消息发不出去（智能体已归档、没有权限、入队失败）时决定仍然保留，响应里 `wake` 是 `skipped` 或 `failed`，智能体下一轮从回合说明里看到有新决定。

智能体（只能在正在运行的 chat 回合里，作用于这个回合所在的 chat）：

- `GET /todos`、`GET /todos/{id}`、`POST /todos`、`PATCH /todos/{id}`（可带 `revision` 校验）、`POST /todos/{id}/withdraw`、`POST /todos/{id}/ack`。对应 CLI `multica todo list|get|add|update|withdraw|ack`。别的 chat 的卡 404；智能体不能点选。

每次写入都向 chat 创建人发 realtime 事件 `chat:owner_todo`（只带 id），前端收到后重新读账本。

## 回合说明

账本开着的 chat，每一轮的说明末尾多一行「## Owner to-dos」：这个 chat 有几件未结、几件 Owner 新做的决定，以及用 `multica todo list` / `multica todo ack` 处理。所以即使叫醒消息没发出去，智能体下一轮也会读到决定。怎么写卡、怎么读决定写在 `multica router guide` 的「Owner 待办账本」一节。

## 部署顺序

先跑迁移 9031、9032，再换新的服务端。chat 迭代不看开关，每次都会搬账本和试点归属（多两条通常不命中任何行的 SQL）；如果新服务端先于迁移上线，或者迁移回滚了但服务端没回滚，所有 chat 的迭代都会因为表不存在而失败，开关关着也一样。

## 不做（第一步）

通知改造、每日摘要、角标、手机端、智能体代 Owner 点选、PR 和部署批准进账本、服务端写 issue 评论、改「需要你处理」等旧规则和 `QuietReplyMarker`。决定的唯一记录仍是 issue 正文的「## 已定决定」，由智能体按现有规则写。删除 chat 时不清理它的账本行（没人能再读到它们）。

## 验证

CI 里的测试：`server/internal/agentrouter/owner_todo_db_test.go`（生命周期、旧版本被拒、并发点选只落一次、跨 chat / 跨智能体 / 跨 Owner 被拒、搬迁、归档 chat 拒写和拒绝点选、点选与归档并发、单连接的连接池里拒绝照样返回、试点按 chat 判定且不受订阅改绑影响、试点只有一个持有者并沿迭代迁移（含名单读不到时的迭代、恢复的旧 chat 再迭代））、`server/internal/chatiterate/owner_todo_db_test.go`（迭代后未结和已决定未确认的都在新 chat、新 chat 能确认和点选、旧 chat 的卡被拒、连续迭代、迭代失败不动、订阅先改绑到别的 chat 后再迭代、开关关闭期间再迭代，账本和试点都在最新的 chat 里，能确认、能点选；恢复的旧 chat 不在试点里；同一智能体的其他 chat 及其迭代仍在试点外）、`server/internal/handler/agent_router_owner_todo_test.go`（开关、试点只有选中的 chat（订阅改绑后也是）、开关关闭期间迭代后重新打开账本仍在新 chat 且旧 chat 恢复后不能再写、归档 chat 只读并拒绝点选、接口权限、点选写入 Owner 消息、叫醒跳过时决定仍在并能确认（前端对 `wake=skipped` 给出警告）、回合说明）、`server/internal/featureflags/owner_todo_fork_test.go`、`server/cmd/multica/cmd_todo_fork_test.go`、`server/internal/migrations/router_tables_migration_test.go`（迁移往返）、`packages/core/router/owner-todo.test.tsx`、`packages/views/router/owner-todo-bar.test.tsx`。

端到端（真实 chat 里点选、叫醒、迭代后在新 chat 看到待办条）要部署并打开开关后观察。
