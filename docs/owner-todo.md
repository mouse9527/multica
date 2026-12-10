# Owner 待办账本（M-700、M-714、M-733）

一个 chat 一本账本：智能体把要 Owner 拍板的事写成结构化的卡（要定什么、为什么、选项和后果、推荐、批准不包括什么、作用范围、关联 issue），Owner 在 chat 输入框上方的待办条里点选项、再确认一次就算定了。决定以 Owner 的身份写进 chat，叫醒智能体；智能体处理完调 `multica todo ack`。

开关 `owner_todo_v1`（`FF_OWNER_TODO_V1`），默认关闭，并且只在 `router_chat` 打开时生效。关闭时接口返回 404、前端不显示待办条、回合说明里没有待办这一行，和之前完全一样。开关打开后，只有试点的 chat 有账本：`MULTICA_OWNER_TODO_CHATS` 是逗号分隔的 chat UUID。试点挑的是一个 Super Agent chat，不是一个智能体，也不看 Router 订阅：同一个智能体的其他 chat 都不在试点里，订阅单独改绑到别的 chat 也不会把试点带走。试点归属和账本一起迁移：名单里的 chat 第一次迭代时，迭代事务在新表 `router_owner_todo_pilot` 里记一行「名单里的这个 chat，试点现在在哪个 chat」，指向新 chat；之后每次迭代都把这一行改到新的 chat。迁移不看开关：开关临时关闭期间发生的迭代照样把账本和试点一起搬走，重新打开后新 chat 直接能看到、能确认（迭代时读名单不看开关，已经迁移过的试点不看名单）。一个试点只有一个持有者：chat 在试点里，当且仅当它是某条记录当前指向的 chat、并且记录的源 chat 还在名单里，或者它在名单里、但从没迭代过。所以迭代后把旧 chat 从归档里恢复，旧 chat 不在试点里，它的智能体不能再建卡，也不会出现第二本账本；恢复的旧 chat 再迭代也拿不回试点。从名单里删掉一个 chat，它的试点（不管现在在哪个 chat）随之结束。删掉再把同一个 chat 加回名单，试点回到它当前的后继 chat（那一行还在），不会回到这个 chat 本身；要让这个 chat 重新开始一本账本，先在 `router_owner_todo_pilot` 里删掉 `pilot_chat_session_id` 等于它的那一行。不设、为空或全是无效 UUID 时没有任何 chat 有账本。

## 全部 Super Agent chat（M-714）

开关 `owner_todo_all`（`FF_OWNER_TODO_ALL`），默认关闭，只在 `owner_todo_v1` 打开时生效。打开后，账本不再只给试点名单里的 chat：**每个绑定了 Router 订阅的 chat**（Super Agent chat）都有账本，chat 迭代时订阅绑定和账本一起搬到新 chat，所以新 chat 也有；最后一个订阅解绑后，账本里还有未结或已决定未确认的卡时，这个 chat 仍然有账本，决定不会被搁在一个看不见的 chat 里。试点名单照样生效（两者取并集）。

`owner_todo_all` 打开时，有账本的 chat（试点 chat 也算）换一套规则（`agentrouter.ChatHasOwnerTodoRules`；规则文本是 `turnOwnerDecisionsBook`、`turnReplyFormatBook` 和批次里的 `chatBatchReplyRuleBook`、`chatBatchBoundaryBook`）：

- 要 Owner 决定、批准或回答的事一律写成卡，包括批准合并、批准部署；不要只在回复里问。
- 回复末尾不写「需要你处理」，也不编号列出未结事项；不再有「1A」对照历次列表的核对。
- 安静批次（`[无需你处理]`）看这一批有没有新写、改动或撤回卡、有没有 Owner 新做的决定要处理，不再要求静默回复也列出全部未结事项。
- chat 迭代的交接（`chatiterate.BuildHandoff`）不再要求新 chat 第一条回复列「需要你处理」，而是先 `multica todo list` 核对，把材料里还没有卡的事补成卡。

其余 chat 照旧拿原来的规则，逐字不变。账本可用和账本规则分开判定：`owner_todo_all` 关闭时，试点 chat 仍有账本，但规则、待办条和接口都和 M-700 一样：回复末尾照旧列「需要你处理」，回合说明的待办一行不提代记，待办条在没有未结和待确认的卡时隐藏、不显示编号，`todo record` 返回 404。回滚：关掉 `owner_todo_all`（或 `owner_todo_v1`）并重启服务端，所有 chat 回到原来的规则和显示，试点 chat 回到 M-700 的样子；账本里的卡保留，重新打开后照样在。`multica router guide` 两套规则都写着：开头「有待办账本的 chat」一节说明怎么看出这一轮在账本规则下（Super Agent 说明里有「This chat has the owner's to-do book」），只有「## Owner to-dos」一节的是试点 chat，照旧规则做。

待办条：账本列表接口多一个 `book_rules`，在账本规则下为 true。这时待办条一直显示（没有未结的卡时是「待办 0 件」，展开写「目前没有要你决定的事」），因为回复末尾不再列未结事项；每张未结的卡显示自己的编号。

### 卡的编号

每张卡有一个编号（API 的 `number`，`multica todo list` 表格的 NO 一列，待办条上的「3.」）。写卡时分配，存在 `router_owner_todo_detail.number`：取这个 chat 里现有卡的最大编号加一，分配时持有按 chat 加的事务级 advisory lock（`pg_advisory_xact_lock`），一直持有到提交。所以同时写的两张卡不会拿到同一个号，卡在待办条上出现以后号也不会再变。迁移 9033 给已有的卡按写入先后补了编号。卡不会被删除，迭代搬账本时编号跟着卡走，所以编号一直不变，也不会让给别的卡：第 2 张卡关了，下一张是第 3 张；Owner 对着没刷新的待办条打「2A」，指的仍是那张已经关掉的第 2 张卡，代记会被拒绝，不会落到别的卡上。迁移之后、新服务端上线之前由旧服务端写的卡没有编号，待办条上不显示号，也不能按编号代记，只能点选。

### 审批卡

卡可以是合并审批或部署审批：`multica todo add --kind merge --issue M-12 --head <SHA>`，部署用 `--kind deploy --issue M-12 --head <SHA>`。两种审批卡都必须带 issue 和 HEAD，改卡时去掉任何一样也会被拒绝，所以每个批准都对应一个能对着卡核对的提交；HEAD 是 7–40 位十六进制，存成小写。改 HEAD 用 `multica todo update --head`，版本加一，Owner 在旧版本上的选择被拒绝。待办条在卡上标出「合并审批」「部署审批」，确认框里重复 HEAD。审批卡不能靠打字代记，Owner 打字选审批时要在输入框上方确认（见下文「打字选审批卡和改过的卡」）。决定被处理时，智能体按现行规则把它写进 issue 正文的「## 已定决定」（写法见 guide），再 `multica todo ack`；服务端不写 issue。

### 代记 Owner 打字的选择

Owner 在 chat 里打字回复一个普通卡的选择时，智能体用 `multica todo record <id> --option B --revision <它读到的版本>` 记到卡上（`POST /api/router/todos/{id}/record`，只能从这个 chat 的运行里调用，只在账本规则下可用）。智能体不再转述 Owner 的原话，服务端自己读 Owner 的消息。合并审批、部署审批和写出后改过的卡不走代记，见下文「打字选审批卡和改过的卡」。

**Owner 写这条消息时看到的是什么**：网页和桌面端的 chat 输入框跟着这个 chat 的草稿走。草稿从空变成有字（Owner 开始写）时，从缓存取下待办条此刻的未结卡（id、版本、选项键）；点发送时再取一次。两次都在、版本和选项都没变的卡记为「确认过」（`confirmed`）。写的过程中改了版本、新出现或者关掉的卡也报上去，但不算确认过；改了版本的卡报的是开始写时的版本。

**报告只属于这一次发送**：发送前，客户端生成一个新的 `submission_id`，把报告、要发的原文和这个 id 一起交给 `POST /api/router/chats/{chatId}/todos/view`，存进新表 `router_owner_todo_view`；等服务端确认（最多等 3 秒）后，用同一个 id 发消息。上游的发送接口在写消息的同一个事务里，把这个 id 和消息 id 存进 `chat_submission_receipt`，服务端代记时就从消息的回执找到它的报告。所以消息的回合能被领取时报告已经提交，而且报告只属于用这个 id 发出的那一条消息：
- 发送失败时报告留着，但没有消息用这个 id，谁也用不上；
- 重试是新的一次发送，用新的 id 和新的报告；
- 别的标签页发同样的原文，用的是它自己的 id 和报告，没有报告就没有；
- 报告失败或超时就不带 id 照常发送，这条消息不能代记。

服务端还要求报告的原文和消息一致、写在消息之前、属于同一个 chat。

这个接口只有 chat 的创建人能调，智能体运行调用返回 403，只在账本规则下可用。同一个 `submission_id` 以第一份报告为准。不属于这个 chat 的卡会被丢掉，编号以服务端存的为准；超过 200 个字的消息不可能只是选择，不保存。报告保留 7 天，写新报告时顺带清掉更早的。

以下情况不报告，这条消息也就不能代记：开始写之前草稿里已经有字（刷新页面后恢复的草稿、换过 chat 再回来）；开始写时待办条还没读到；手机端等没有待办条的客户端。

**只认整条消息都是选择**（`parseOwnerChoices`）：
- 编号加选项：「3B」「#3 B」「3. B」「3：B」「3 选 B」，大小写不限；多张卡用空格或逗号隔开，如「3B 5A」。
- 报告里只有一张未结的卡时，可以只写选项：「B」「选 B」。
- 前面可以有「好的」「那就」「确认」「ok」等，后面可以有「吧」和标点。
- 除此以外多一个字都不算，比如「别执行 3A」「3B，但先等复审」「部署那张选 B」；点到报告里没有的卡、同一张卡点了两个选项、一个写法能对上两个选项，也都不算。

**怎么找 Owner 的回答**：服务端在一个事务里锁住 chat 和这张卡，从这张卡写出之后 Owner 最新的消息（`role='user'`、`message_kind='message'`）往前看：
- 待办条点选写进 chat 的「Decided in the to-do book: …」消息跳过；
- 只给别的卡做选择的消息跳过；
- 第一条剩下的消息必须是有报告、只是选择、并且包含这张卡的消息，否则拒绝。所以 Owner 后来改口或者又说了别的，都以最后一条为准，不会代记。

找到回答后还要满足六条：卡是普通卡（不是合并审批或部署审批）；卡还开着，智能体给的版本、选项都对；**这张卡在报告里是确认过的**（Owner 写这条消息的过程中卡一直在待办条上，没变过）；**报告里这张卡的版本等于卡现在的版本**；回答选的正是智能体给的选项；**卡写出后没改过（版本是 1）**，所以 Owner 不管什么时候读的，读到的都是这个版本。对着旧版本写「3A」、发送前卡改了版本，会被拒绝；对着旧版本打完发出、之后卡才改的，报告里是旧版本，也会被拒绝。

不满足时返回 400（选项不存在）或 409：
- 审批卡：「a merge or deploy approval is decided only by the owner …」；
- 写出后改过的卡：「this card changed after it was written, so the owner may have read another version of it …」；
- 版本不对：「the to-do changed …」；
- 找不到回答：「no message the owner wrote …」；
- 最后一条不是只选这个选项、发消息时没有报告，或者这张卡在报告里没有确认过：「does not choose exactly this option」「the card changed or appeared on their to-do bar while they were writing …」等。

这些情况下卡保持开着，等 Owner 在待办条里点选，智能体不执行。成功后 `decided_by` 是 Owner，`decided_via` 是 `agent`，Owner 那条消息的原文、消息 id 和记录它的运行存进 `router_owner_todo_detail`；待办条在这条决定后面标「按你的消息代记："…"」。代记不往 chat 里发消息（智能体已经在处理这句话的回合里）。

### 打字选审批卡和改过的卡

合并审批和部署审批只由 Owner 自己定，智能体不能代记（服务端对审批卡的 `todo record` 一律返回 409）。写出后被智能体改过的普通卡（版本大于 1）也一样：Owner 可能读的是旧版本，比如卡在待办条折叠时改了，后果从「下周发通知」变成「今天发通知」，Owner 照旧版本打「3B」；客户端没办法确认 Owner 读过新版本，所以这类卡也由 Owner 对着当前版本确认（服务端同样返回 409）。Owner 在输入框里打的草稿只是选择、并且点到了这类未结的卡（同样按上面的 `parseOwnerChoices` 读，比如「1A」「好的，1A 吧」）时：

- 待办条上方弹出确认框，不管待办条展开还是折叠、卡有多长、HEAD 在不在可视区域里，都逐张列出这张卡的编号、类型、关联 issue、标题、**版本**、**HEAD**、作用范围、所选选项和它的后果、批准不包括什么；改过的普通卡另外提示「这张卡写出后改过，请核对这个版本再确认」；
- 这条草稿不会作为消息发出去：点发送时提示「这张卡的选择不能只靠打字发送，请在输入框上方确认」，草稿保留；
- Owner 点「确认」才算定：走和待办条点选同一个接口，带上确认框里显示的版本。确认按钮绑定它显示的那个版本：确认框显示期间卡改了版本，确认框换成新版本和新 HEAD 的新控件，并提示「这张卡刚改过，请核对后再确认」，在旧版本上按下、新版本出现后才松开的那次点击作废，新版本要重新点确认；点确认时服务端的版本已经变了，就拒绝（409），提示这件待办已经改过，确认框重新展示当前的卡；
- 确认成功后和点选一样，以 Owner 的身份写进「Decided in the to-do book: …」并叫醒智能体；草稿里没有别的选择、点确认之后没有再改过、也没有附件时清空草稿（和普通发送一样，确认请求返回前新写的正文或新选的文件都保留）；还选了普通卡时草稿留着，Owner 发出后普通卡照常代记。

草稿里同时点了已经确认过的审批卡和还没确认的（「1A 2B」，1 已确认），确认框继续列出还开着的那张。没改过的普通卡不弹确认框，照常代记。

## 对话红标（M-733）

账本规则下（`owner_todo_all` 打开），对话的红标跟着未结的卡走：

- 对话列表接口（`GET /api/chat/sessions`）给每个有未结卡的对话多带一个 `owner_todo_open`，值是 `status='open'` 的卡数。已决定、等智能体 `todo ack` 的卡不算，确认过的、撤回的也不算。没有未结卡的对话不带这个字段。已归档的对话也带，前端在对话归档期间不算它（归档的对话不能做决定）；`owner_todo_all` 关闭时所有对话都不带，响应和上游一样。这个数由列表接口的薄钩子 `hydrateChatSessionOwnerTodos`（`server/internal/handler/chat_owner_todo_badge_fork.go`）一次查出（`agentrouter.OpenOwnerTodoCounts`），查询失败时不带字段，记一条日志，红标退回未读规则，不让整个列表失败。
- 网页和桌面端（`packages/core/chat/owner-todo-badge.ts`）：`owner_todo_open` 大于 0 时，红标的数字就是未结卡数，正在看的对话也照样显示；打开对话、读完消息照常标已读，但红标不消失。为 0 或没有这个字段时，恢复原来的未读规则（正在看的对话不显示，其他对话显示未读回复数）。用到的地方：Chat 页左侧对话列表的红色数字、侧边栏 Chat 图标和桌面端 Dock 的总数（`countChatBadges`）、悬浮按钮的提示、悬浮窗标题旁的「其他对话有新消息」。悬浮窗的会话下拉、底部对话条的标签和「更多」菜单、对话条的历史列表这些紧凑的地方，另外显示一个红色卡数（`OwnerTodoCount`），和转圈、完成、未读圆点并列：智能体正在跑这一轮时卡数也不消失；悬浮窗会话下拉里卡数放在行操作之外，鼠标移上去或键盘选中这一行、换成行操作按钮时也不消失；有卡数时会话下拉不再显示未读圆点。有未结卡的对话也会出现在底部对话条上。读屏文字是「待办 N 件」。
- 实时更新：服务端每次写卡、改卡、选定、撤回、确认都发 `chat:owner_todo`，前端收到后重新读对话列表，所以选定或撤回后数字马上减一，不用刷新。在待办条上点选成功后也会重新读一次（WebSocket 断开时兜底）。在别的标签页或设备上恢复归档时，`chat:session_updated` 只把缓存里这一行改回 active，卡数本来就在这一行上，马上显示；不重新读列表，所以还没回放恢复操作的只读副本不会把这一行改回归档。
- 手机端不变：它的列表和总数仍按未读消息算，等手机端有待办条时再跟进。

## 数据

新表 `router_owner_todo` 和 `router_owner_todo_pilot`（迁移 9031，索引 9032；down 时 DROP，不改现有表）。M-714 在迁移 9033 里加两张新表（down 时都 DROP），不改 9031 的表：`router_owner_todo_detail` 一行对应一张卡（`todo_id`），存编号 `number`、审批卡的 `kind`（`merge`、`deploy`，其余是 `decision`）和 `head_sha`，以及代记的决定的 `owner_words`、`owner_message_id` 和 `recorded_by_task`；`router_owner_todo_view` 一行是发送前的一份报告，以这次发送的 `submission_id` 为主键，存这个 chat、要发的原文（`content`）和 Owner 写这条消息时待办条上的卡（`cards`，JSONB，每张卡带 `confirmed`）。迁移里给已有的卡补编号，往新表插行，不动旧表。API 里的卡多了 `number`（见「卡的编号」）、`kind`、`head`、`decided_via`（`owner` / `agent`，未决定时为空）和 `owner_words`，Owner 的列表多了 `book_rules`。每行属于写它的那个 chat（`chat_session_id`），`agent_id`、`owner_user_id` 是写入时 chat 的智能体和创建人。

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
- `POST /chats/{chatId}/todos/view`，`{submission_id, content, cards: [{id, revision, keys, confirmed}]}`（M-714，只在账本规则下）：网页和桌面端发一条消息之前，报告 Owner 写这条消息时待办条上的卡、要发的原文和这次发送的 `submission_id`，成功 204。见上文「代记 Owner 打字的选择」。
- `POST /chats/{chatId}/todos/{todoId}/decide`，`{option_key, revision}`：一条条件更新（`status='open' AND revision=$rev`，在这个 chat、属于这个 Owner、选项存在），并发双击只有一次成功，另一次 409；旧版本 409；chat 已归档 409；别的 chat 或别人的卡 404。成功后以 Owner 身份往这个 chat 发一条「Decided in the to-do book: …」消息，走和 Owner 打字同样的路径（同样的权限检查，排队或叫醒智能体）。决定先提交、消息后发：消息发不出去（智能体已归档、没有权限、入队失败）时决定仍然保留，响应里 `wake` 是 `skipped` 或 `failed`，智能体下一轮从回合说明里看到有新决定。

智能体（只能在正在运行的 chat 回合里，作用于这个回合所在的 chat）：

- `GET /todos`、`GET /todos/{id}`、`POST /todos`、`PATCH /todos/{id}`（可带 `revision` 校验）、`POST /todos/{id}/withdraw`、`POST /todos/{id}/ack`。对应 CLI `multica todo list|get|add|update|withdraw|ack`。别的 chat 的卡 404；智能体不能点选。
- `POST /todos/{id}/record`，`{option_key, revision}`（M-714，只在账本规则下）：代记 Owner 打字对普通卡的选择，对应 `multica todo record`；合并审批和部署审批一律 409，由 Owner 在输入框上方确认。

每次写入都向 chat 创建人发 realtime 事件 `chat:owner_todo`（只带 id），前端收到后重新读账本。

## 回合说明

账本开着的 chat，每一轮的说明末尾多一行「## Owner to-dos」：这个 chat 有几件未结、几件 Owner 新做的决定，以及用 `multica todo list` / `multica todo ack` 处理。所以即使叫醒消息没发出去，智能体下一轮也会读到决定。怎么写卡、怎么读决定写在 `multica router guide` 的「Owner 待办账本」一节。

## 部署顺序

M-714：先跑迁移 9033，再换新的服务端（读卡的查询会读 `router_owner_todo_detail`，表不在时所有账本接口都会失败，开关关着也一样）；网页和桌面端跟服务端一起换（发消息前报告待办条，没有报告的消息不能代记；打字选审批卡或改过的卡时弹出确认框）；再发布带 `multica todo record`、`--kind`/`--head` 和新 guide 的 CLI，升级各台机器的 daemon；最后设 `FF_OWNER_TODO_ALL=true` 并重启服务端。回滚：先关 `FF_OWNER_TODO_ALL`；回滚服务端前不要回滚迁移 9033。

M-700：先跑迁移 9031、9032，再换新的服务端。chat 迭代不看开关，每次都会搬账本和试点归属（多两条通常不命中任何行的 SQL）；如果新服务端先于迁移上线，或者迁移回滚了但服务端没回滚，所有 chat 的迭代都会因为表不存在而失败，开关关着也一样。

## 不做

通知改造、每日摘要、手机端的角标和待办条、服务端写 issue 评论或「已定决定」、改 Super Agent 以外的智能体说明。M-700 第一步列的「智能体代 Owner 点选」「PR 和部署批准进账本」「改『需要你处理』等旧规则」已在 M-714 做了（代记只记 Owner 说出口的选择，见上）；`QuietReplyMarker` 本身不变，只改了有账本时什么算安静。决定的唯一记录仍是 issue 正文的「## 已定决定」，由智能体按现有规则写。删除 chat 时不清理它的账本行（没人能再读到它们）。

## 验证

CI 里的测试：`server/internal/agentrouter/owner_todo_db_test.go`（生命周期、旧版本被拒、并发点选只落一次、跨 chat / 跨智能体 / 跨 Owner 被拒、搬迁、归档 chat 拒写和拒绝点选、点选与归档并发、单连接的连接池里拒绝照样返回、试点按 chat 判定且不受订阅改绑影响、试点只有一个持有者并沿迭代迁移（含名单读不到时的迭代、恢复的旧 chat 再迭代））、`server/internal/chatiterate/owner_todo_db_test.go`（迭代后未结和已决定未确认的都在新 chat、新 chat 能确认和点选、旧 chat 的卡被拒、连续迭代、迭代失败不动、订阅先改绑到别的 chat 后再迭代、开关关闭期间再迭代，账本和试点都在最新的 chat 里，能确认、能点选；恢复的旧 chat 不在试点里；同一智能体的其他 chat 及其迭代仍在试点外）、`server/internal/handler/agent_router_owner_todo_test.go`（开关、试点只有选中的 chat（订阅改绑后也是）、开关关闭期间迭代后重新打开账本仍在新 chat 且旧 chat 恢复后不能再写、归档 chat 只读并拒绝点选、接口权限、点选写入 Owner 消息、叫醒跳过时决定仍在并能确认（前端对 `wake=skipped` 给出警告）、回合说明）、`server/internal/featureflags/owner_todo_fork_test.go`、`server/cmd/multica/cmd_todo_fork_test.go`、`server/internal/migrations/router_tables_migration_test.go`（迁移往返）、`packages/core/router/owner-todo.test.tsx`、`packages/views/router/owner-todo-bar.test.tsx`。

M-714：`server/internal/agentrouter/owner_todo_all_db_test.go`（全部 Super Agent chat 有账本、普通 chat 没有、解绑后有未结卡仍保留、账本规则只在 `owner_todo_all` 下、审批卡（合并和部署都要 HEAD）的校验和改 HEAD 加版本、编号写卡时分配、并发写卡不重号、不复用并随迭代搬走、待办条报告的校验和只属于自己那次发送（别的 chat 的卡丢掉、编号用服务端的、长消息不存、同一个 id 以第一份为准；发送失败留下的报告不被同样原文的消息借用，重试和别的标签页各用各的报告，消息之后才到的报告、原文不同的报告、别的 chat 的报告都不算）、代记的各种拒绝（没有回答、没有报告、不只是选择、点了别的卡、改口、报告里没确认过（写的时候卡变了或新出现了卡）、对着旧版本回答、智能体读的旧版本、审批卡（合并和部署，即使报告里确认过）和写出后改过的卡一律拒绝）和成功（「1A 2B」「选 B」，跳过点选消息）、批次按账本规则换规则且试点 chat 在开关关闭时照旧）、`server/internal/agentrouter/owner_todo_rules_test.go`（回合说明和批次的规则文本、没有账本时逐字不变、只是选择的解析）、`server/internal/handler/agent_router_owner_todo_all_test.go`（开关、关掉后试点 chat 回到 M-700（`book_rules` 为 false、不能代记、回合说明照旧）、审批卡（对审批卡代记返回 409）、改过的普通卡代记返回 409、报告和代记接口、走真实发送路径：另一个标签页不带报告发同样的原文不能代记、发送失败后重试的那条在回合领取时报告已就位并代记成功、回合说明）、`server/internal/chatiterate/owner_todo_all_test.go`（交接）、`server/internal/featureflags/owner_todo_fork_test.go`、`server/cmd/multica/cmd_todo_fork_test.go`（`todo record`、编号、guide）、迁移往返测试、`packages/core/router/owner-todo.test.tsx`（确认：写的过程中变了的、新出现的、关掉的、改了选项的卡都不算；和服务端一致的「只是选择」解析表；打字选审批卡：按待办条顺序认出合并和部署审批、带别的话或不在账本规则下不算、只有一张卡时可以只写选项、草稿里另一张已确认后继续列出还开着的；写出后改过的普通卡也要确认；发送时含这类选择的草稿不发出、普通卡照常报告；恢复的草稿和待办条未读到时不报告；发送失败后草稿的起点保留、发出后重来；每次发送一个新 id、报告带 id 和原文、报告失败就不带 id；发送接口带上 `submission_id`）、`packages/views/router/owner-todo-bar.test.tsx`（打字选审批卡：待办条折叠时也弹出确认框并列出版本、HEAD 和所选选项，不点确认什么都不记；待办条展开在一张长卡上、HEAD 不在可视区域里，打字后同样要确认；确认时带上显示的版本并清空草稿；确认框显示期间长卡改了版本，换成新版本和新 HEAD 并提示，确认用新版本；在旧版本上按下、新版本出现后松开的点击不提交，新版本要重新确认；确认请求返回前新写的草稿或新加的上传不清空；服务端以版本已变拒绝时提示并保留草稿；待办条折叠时改过的普通卡打字后弹出确认框、提示改过并列出当前选项和后果，确认用当前版本；草稿还选了普通卡时不清空；普通卡、带别的话、归档 chat 不弹出）。

M-733：`server/internal/handler/chat_owner_todo_badge_fork_test.go`（三张卡时列表带 3；选定一张、撤回一张各减一，已决定未确认的不算；归档的对话仍带卡数；`owner_todo_all` 关闭、没有未结卡时不带字段）、`packages/core/chat/owner-todo-badge.test.ts`（红标数字和圆点、正在看的对话、归档、总数，没有未结卡时和 `countUnreadChatMessages` 一致；字段格式不对时丢掉字段不丢行）、`packages/views/chat/components/chat-thread-list.test.tsx`（正在看的对话仍显示卡数、别的对话显示卡数而不是未读数、没有卡时照旧清掉）、`packages/views/chat/components/chat-bar.test.tsx`（智能体在跑时标签上仍有卡数；只有未结卡的对话也有标签）、`packages/core/realtime/use-realtime-sync-ws-instance.test.tsx`（`chat:owner_todo` 让对话列表重新读取；别的标签页恢复归档后，这一行直接带着卡数显示，不重新读列表）。

端到端（真实 chat 里点选、叫醒、迭代后在新 chat 看到待办条、打字回复后代记）要部署并打开开关后观察。
