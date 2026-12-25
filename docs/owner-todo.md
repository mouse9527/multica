# Owner 待办账本（M-700、M-714、M-732、M-733、M-741、M-746、M-794、M-795、M-1093、M-1094）

一个 chat 一本账本：智能体把要 Owner 拍板的事写成结构化的卡（要定什么、为什么、选项和后果、推荐、批准不包括什么、作用范围、关联 issue），Owner 在 chat 输入框上方的待办条里点一下选项就定了，10 秒内可以撤销（M-741）。10 秒后决定以 Owner 的身份写进 chat，叫醒智能体；智能体处理完调 `multica todo ack`。

开关 `owner_todo_v1`（`FF_OWNER_TODO_V1`），默认关闭，并且只在 `router_chat` 打开时生效。关闭时接口返回 404、前端不显示待办条、回合说明里没有待办这一行，和之前完全一样。开关打开后，只有试点的 chat 有账本：`MULTICA_OWNER_TODO_CHATS` 是逗号分隔的 chat UUID。试点挑的是一个 Super Agent chat，不是一个智能体，也不看 Router 订阅：同一个智能体的其他 chat 都不在试点里，订阅单独改绑到别的 chat 也不会把试点带走。试点归属和账本一起迁移：名单里的 chat 第一次迭代时，迭代事务在新表 `router_owner_todo_pilot` 里记一行「名单里的这个 chat，试点现在在哪个 chat」，指向新 chat；之后每次迭代都把这一行改到新的 chat。迁移不看开关：开关临时关闭期间发生的迭代照样把账本和试点一起搬走，重新打开后新 chat 直接能看到、能确认（迭代时读名单不看开关，已经迁移过的试点不看名单）。一个试点只有一个持有者：chat 在试点里，当且仅当它是某条记录当前指向的 chat、并且记录的源 chat 还在名单里，或者它在名单里、但从没迭代过。所以迭代后把旧 chat 从归档里恢复，旧 chat 不在试点里，它的智能体不能再建卡，也不会出现第二本账本；恢复的旧 chat 再迭代也拿不回试点。从名单里删掉一个 chat，它的试点（不管现在在哪个 chat）随之结束。删掉再把同一个 chat 加回名单，试点回到它当前的后继 chat（那一行还在），不会回到这个 chat 本身；要让这个 chat 重新开始一本账本，先在 `router_owner_todo_pilot` 里删掉 `pilot_chat_session_id` 等于它的那一行。不设、为空或全是无效 UUID 时没有任何 chat 有账本。

## 全部 Super Agent chat（M-714）

开关 `owner_todo_all`（`FF_OWNER_TODO_ALL`），默认关闭，只在 `owner_todo_v1` 打开时生效。打开后，账本不再只给试点名单里的 chat：**每个绑定了 Router 订阅的 chat**（Super Agent chat）都有账本，chat 迭代时订阅绑定和账本一起搬到新 chat，所以新 chat 也有；最后一个订阅解绑后，账本里还有未结或已决定未确认的卡时，这个 chat 仍然有账本，决定不会被搁在一个看不见的 chat 里。试点名单照样生效（两者取并集）。

`owner_todo_all` 打开时，有账本的 chat（试点 chat 也算）换一套规则（`agentrouter.ChatHasOwnerTodoRules`；规则文本是 `turnOwnerDecisionsBook`、`turnReplyFormatBook` 和批次里的 `chatBatchReplyRuleBook`、`chatBatchBoundaryBook`）：

- 要 Owner 决定、批准或回答的事一律写成卡，包括批准合并、批准部署；不要只在回复里问。
- 回复末尾不写「需要你处理」，也不编号列出未结事项；不再有「1A」对照历次列表的核对。
- 安静批次（`[无需你处理]`）看这一批有没有新写、改动或撤回卡、有没有 Owner 新做的决定要处理，不再要求静默回复也列出全部未结事项。
- chat 迭代的交接（`chatiterate.BuildHandoff`）不再要求新 chat 第一条回复列「需要你处理」，而是先 `multica todo list` 核对，把材料里还没有卡的事补成卡。

其余 chat 照旧拿原来的规则，逐字不变。账本可用和账本规则分开判定：`owner_todo_all` 关闭时，试点 chat 仍有账本，但规则、待办条和接口都和 M-700 一样：回复末尾照旧列「需要你处理」，回合说明的待办一行不提代记，待办条不显示编号，`todo record` 返回 404。回滚：关掉 `owner_todo_all`（或 `owner_todo_v1`）并重启服务端，所有 chat 回到原来的规则和显示，试点 chat 回到 M-700 的样子；账本里的卡保留，重新打开后照样在。`multica router guide` 两套规则都写着：开头「有待办账本的 chat」一节说明怎么看出这一轮在账本规则下（Super Agent 说明里有「This chat has the owner's to-do book」），只有「## Owner to-dos」一节的是试点 chat，照旧规则做。

待办条：账本列表接口多一个 `book_rules`，在账本规则下为 true，这时每张未结的卡显示自己的编号。M-714 起账本规则下的待办条一直显示（没有未结的卡时收成一行「待办 0 件」）；M-741 改为不管哪种 chat，待办为 0 件时整条隐藏（见下）。

### 输入框上方的区域（M-732）

Super Agent chat 和有账本的 chat 里，chat wakeup 的「等待中」提醒条、待办条、待发送事件条和排队消息条放进输入框上方的同一个区域（`RouterChatDock`）：和输入框同一列（`CHAT_GUTTER` + `CHAT_COLUMN`），左右边对齐，从上到下依次排列。区域有三档高度（M-938）：一行、半屏（随内容增高，最多对话面板的一半）、全屏（盖住整个对话），内容超出时在区域内滚动，默认半屏。上游的提醒条和排队条组件不改：区域只通过它们的 `data-slot` 去掉各自的边距、排队条的内缩和压在输入框下面的负边距。其他 chat、以及 `router_chat` 和 `owner_todo_v1` 都关着时，提醒条和排队条照上游原样显示。

换档和恢复（M-952、M-1094）：

- **拖顶部那一行换档**：手指或鼠标按住区域最上面约 48px（通常是「待办 N 条」那一行）上下拖，跟手，松开时停到最近的一档，拖够 56px 至少换一档；不动就是普通点按。键盘弹起时最高到半屏。电脑上还可以按 Esc 退出全屏，读屏和键盘用户有平时看不见的把手和按钮。高度存在这台设备上，所有 chat 共用；手机和平板浏览器里的 Super Agent chat 收成一行时例外，见下。
- **手指只有拖「待办 N 条」那一行才换档**（M-1094，浏览器里的 Super Agent chat）：认的是待办条的标题行本身，不是最上面 48px。上面有「等待中」提醒条时，拖提醒条不换档，拖下面的标题行才换。在列表里往哪边滑、滑多远，高度都不变，包括列表停在最顶时下拉、内容不够长不用滚的时候。标题行随列表滚走后，要收起或退出全屏，先滚回最顶再拖它。两个例外：没有待办条时（只有提醒条、待发送事件或排队消息），由最上面那一行代替，否则退不出全屏；收成一行时，这一行不管显示什么都能往上拖开。
- **收起只算在当前 chat**（M-1094，手机和平板浏览器里的 Super Agent chat）：收成一行只对这个 chat 生效，刷新、切走再回来都保持收起。别的 chat 不跟着收起。这个 chat 正在全屏时直接收起，等于退出全屏，别的 chat 也回到半屏；它不在全屏时收起，不影响别的 chat 的全屏。半屏和全屏仍按设备记，所有 chat 共用。
- **收起后来了新待办，恢复到半屏**（同上）：收起时记下这个 chat 当时的待办 id，之后出现不在记录里的未结待办就恢复，不比时间。开着这个 chat 时立即恢复，页面关着或在别的 chat 时来的，下次打开时恢复。收起时已经在的待办，点选后又撤销，不算新的。账本还没读到时（刚打开页面，或读取失败）收不成一行，最低到半屏：这时「待办 N 条」那一行还没出来，也没法记下当时有哪些待办。手机和平板上，还没确认这个 chat 是不是 Super Agent 时（直接打开链接，账本比 Super Agent 列表先读到）也一样：在列表里下拉不换档，拖那一行最低到半屏，免得把整台设备收成一行；确认是有账本的普通 chat 后，恢复原来的手势。只改高度，正在打的字、焦点和键盘都不动。恢复后处理完那条待办也不会自己缩回去，直到 Owner 再次收起。
- **没在这个 chat 里收起过，但设备上存着「一行」**（M-1094 之前留下的，或在有账本但不是 Super Agent 的 chat 里收起的）：有未结待办就按半屏打开，没有就仍是一行，之后来了未结待办再恢复。
- **不变的地方**：电脑浏览器收起后来了新待办仍保持收起，鼠标仍按最上面 48px 拖，和以前一样；桌面 App，以及有账本但不是 Super Agent 的 chat，手指在列表最顶下拉仍会降一档，收起后也不自动恢复。

待办条只在有未结的卡、或有刚点完还能撤销的卡时显示，并默认展开；两样都没有时整条隐藏，不留占位，已决定、等智能体处理的卡不单独撑住这一条（M-741，Owner 待办卡 25 号）。最后一张卡的撤销窗口结束，待办条随之消失；来了新卡自动出现。Owner 手动收起或展开后保持，直到这些卡有增减（来了新卡会再展开）。字号和对话正文一样（`text-body`），选项、卡标题、撤销和展开按钮的触摸区都不小于 44px（M-741）：

- **只有一张未结的卡**：整张展开。标题（审批卡带「合并审批」「部署审批」标签）下面直接显示为什么要你定、推荐，每个选项是一行宽的按钮，按钮里写着这个选项的后果；推荐里点名的选项（推荐文字以选项键开头，如「A：…」「推荐 B：…」）标「推荐」。关联 issue、作用范围、HEAD、批准不包括什么折成卡片底部一行小字。
- **有多张未结的卡**：一张卡一行，编号、标题，右边是选项按钮（窄屏时换到下一行），下面是补充说明输入框。点标题把这张卡原地展开成上面那样，同一时间只展开一张，展开另一张时前一张收回。区域全屏时每张都整张展开（M-938）。
- **网页上 Super Agent chat 的第一张**（M-1093，电脑和手机浏览器）：有多张未结的卡时，编号 1 的那张永远整张展开，没有收起的箭头；展开其余某一张时它不收回，其余几张之间仍然同一时间只展开一张。它选定或被撤回后，新的编号 1 自动展开；撤销后回到原来的顺序，照新的编号 1 展开。卡在一行和整张之间切换时，没发出的补充说明、输入框的焦点和光标都保留。在这里点选后，撤销按钮会滚动到看得见的位置，不会被下面展开的那张或很长的补充说明挤出视野。归档的 chat 里第一张同样整张展开，只读。桌面端，以及有账本但不是 Super Agent 的 chat，仍然每张一行。
- **点一下就定**：点选项立即提交，不再有确认框，合并、部署审批卡也一样。卡片原地变成「已选 B：<选项> · 撤销 · 8 秒」，倒计时按服务端返回的剩余毫秒数（`undo_left_ms`）从这张卡到达时算起，不看客户端时钟和服务端时钟的差：每个带着卡的响应（列表、点选、撤销）一到，前端就给其中每张卡记下本机时钟上的截止时间（`undo_until`），之后缓存里只改了别的卡（另一张卡点选或撤销的响应），这张卡的截止时间也不变，重新读列表失败时也一样。点撤销会带上这次选择的 `decided_at`，卡回到未结；倒计时结束后缩成下面的一行。撤销被拒（已经交给智能体）时提示「已经交给智能体处理，不能撤销了」。
- 已决定、等智能体处理的卡缩成一行：「<标题> · 已选 A，等 Mika 处理」（M-746 起已决定的卡没有号），代记的另外标出 Owner 的原话。代记的决定没有撤销按钮。

Owner 点选后写进 chat 的「Decided in the to-do book: …」消息改成字段都加引号的格式：`card 3 "<标题>" → option "<键>": "<选项文案>" (to-do <id>, revision <r>). …`，标题、键和文案都是 JSON 字符串，里面有「→」、冒号或引号也不会把字段切错（M-732 审查 R1）；没有编号的卡省掉编号，没有文案的选项省掉 `: "…"`。智能体收到的仍是完整的英文消息（卡、选项、to-do id、版本、`multica todo ack` 命令）；网页和桌面端在对话里把它显示成 Owner 一侧的一行：「在 3 号卡选了 A：批准」，不显示英文指令、to-do id 和命令（`packages/core/router/owner-todo-message.ts` 按服务端 `ownerTodoDecisionMessage` 的格式逐字解析，只认这个格式）。没有编号的卡显示成「在 "<标题>" 上选了 A：批准」。上线前写下的旧格式消息（`<标题> → <键>: <文案>`）标题和文案里都可能有「→」，没法可靠拆开，整段显示成「在待办里选了：<原文>」，不猜键和文案。

M-746：点选消息不再带待办条上的编号，改成 `to-do "<标题>" → option "<键>": "<选项文案>" (to-do <id>, revision <r>). …`。对话里 Owner 一侧显示成「<标题>：选了 A（批准）」，选项没有文案时是「<标题>：选了 A」，不再出现「在 3 号卡选了 A」。网页仍认 M-746 之前写下的 `card 3 "<标题>"` 和 `card "<标题>"` 两种消息，一样按标题显示，不显示编号。智能体读的规则（`multica router guide` 的「有待办账本的 chat」「Owner 待办账本」两节，以及回合说明 `turnReplyFormatBook`）改了用词：对 Owner 统一称「待办」，不称「卡」；提到待办用标题或事项，不用编号；写进「## 已定决定」的决定只说写进了哪个任务，不报第几条。待办条上的编号本身（改成当前待办里的顺序号）等待办条改版合并后另做，本次不动。

### 补充说明和「其他，我自己写」（M-795）

每张卡的选项下面有一个输入框「补充说明（可选）」，选项最后多一个「其他，我自己写」（网页和桌面端；手机浏览器里的网页一样，原生手机 App 还没有待办条）：

- **补充说明**：Owner 写几句再点选项（如「选 A，但周末再做」），这段话随这次选择一起提交（`POST …/decide` 的 `note`）。不写或只写空白时请求里不带 `note`，和以前完全一样。
- **其他，我自己写**：不选任何选项，在同一个输入框里写自己的答案，再点「其他，我自己写」。选项键是 `_owner_own_answer`（`agentrouter.OwnerTodoOtherKey`，17 个字符），答案就是 `note`。选项键从 M-700 起每次写卡、改卡都限 1–16 个字符，所以这个键不会和任何已有或以后的选项重名：智能体写过 `_other`、`other` 这类选项的卡照常是普通选项，不写话也能选（审查 R1）。没写内容时点「其他」不提交，输入框下面提示「先在这里写下你的答案，再选"其他"。」并把光标放进输入框；服务端同样拒绝没有内容的自写答案（400）。
- 最多 2000 个字（`MaxOwnerTodoNoteLen`）。**按原样保存和转发**：开头的缩进、结尾的换行都保留（比如粘贴的一段配置），CLI 和决定消息拿到的就是 Owner 写的原文；只有全是空白时算没写（审查 R1）。
- **撤销**：10 秒撤销规则不变。撤销时这段话和选择一起撤回：服务端在撤销的同一个事务里删掉它，智能体读不到，也不会有决定消息。输入框里的字按卡的版本保存：同一版本撤销后字还在，可以改了再选；智能体改了卡（版本加一）后输入框从空开始，为旧版本写的话不会随新版本的选择发出（审查 R1）。重新点选时以新提交的为准，没写就没有。
- **智能体看到什么**：撤销窗口内照旧是 `settling`，不带选择也不带这段话；窗口过后 `multica todo list` / `get` 的 JSON 里有 `owner_note`，表格多一列 OWNER NOTE，自写答案在 CHOSEN 一列显示成 `other (own answer)`。决定消息里原样带着（JSON 字符串），并写明要原样写进记录的决定：
  - 补充说明：`to-do "<标题>" → option "A": "<选项>", note "<原话>" (to-do <id>, revision <r>). Act on it and keep the owner's note word for word in the decision you record, then run …`
  - 自己写的答案：`to-do "<标题>" → own answer "<原话>" (to-do <id>, revision <r>). Act on what the owner wrote, asking them in the chat first if it is unclear, and keep their answer word for word in the decision you record, then run …`
  - 不写时消息和以前逐字相同。补发扫描照旧按「(to-do <id>, revision 」认消息。
- `multica router guide` 的「Owner 写的话」一条写了怎么处理：按选项执行并照补充说明办，冲突或看不懂先问；自己写的答案不清楚、或超出这条待办要定的事时先在 chat 里问，不猜、不执行、不 ack；写进「## 已定决定」时原样带上 Owner 的话。
- 对话里 Owner 一侧：补充说明显示在「<标题>：选了 A（…）」下面一行「补充：…」；自己写的答案显示成「<标题>：自己写了"…"」。待办条上撤销窗口里的卡、等智能体处理的一行（自己写的答案直接写在这一行里）、更早的记录里都带着这段话。
- 代记（Owner 在 chat 里打字）不变：打字的消息本身就是 Owner 的话（`owner_words`），没有 `owner_note`。

数据：迁移 9034 新增一张表 `router_owner_todo_note`（`todo_id` 主键、`workspace_id`、`note`、`created_at`，down 时 DROP），不改已有的表。一张卡最多一行，只在卡上的当前选择带了话时有：点选时在同一个事务里写入或删掉，撤销时删掉。卡的读取多读这一列（只在卡有 `decided_at` 时读）。chat 迭代按卡 id 跟着走，删工作区时随 `DeleteWorkspaceData` 一起删。

和 M-794（同一个 10 秒周期内的多条决定合成一条消息）改的是同一处（`ownerTodoDecisionMessage` 和 `owner-todo-message.ts`）：合成消息里每条待办按上面的格式带上自己的补充说明或答案，后合并的一方按这里的格式合进去。

### 卡的编号

M-746 起，编号是未结的卡在这个 chat 当前未结卡里的位置（API 的 `number`，`multica todo list` 表格的 NO 一列，待办条上的「2.」）：按写出的先后（`created_at`，同一时刻再按 id）从 1 排起，读的时候算（`ownerTodoColumns` 里的子查询），不存。前面的卡定了、撤回了，后面的往前挪；新写的排在最后；已决定、已确认、已撤回的卡 `number` 为 0，待办条上也不显示号；撤销选择后卡回到未结，位置也回来；chat 迭代时卡的先后不变，位置也不变。待办条按写出的先后排卡（撤销窗口里的卡留在原来的位置），只给未结的卡标号；已决定的卡缩成一行时以标题开头，不再有「3 号」。网页上待办条显示的号和发送时报告的号都由客户端从缓存里的账本算（`ownerTodoPlaces`，规则和服务端相同：未结的卡按写出时刻到微秒、再按 id 排），不用服务端给的 `number`：点选和撤销成功后只替换缓存里的那一张卡，其他卡的服务端号要等重新读账本才更新，直接用会出现重复的号或空号（M-746 审查 R2）。

客户端只在服务端明确声明时才按顺序号显示和上报（M-746 审查 R3）：新服务端读账本的响应带 `place_numbers: true`，表示号是当前位置、代记按客户端报告的号核对。没有这个字段（M-746 之前的服务端：还没上线，或者回滚了），网页和桌面端沿用旧编号：待办条显示、发送前报告的都是服务端给的 `number`（写卡时分配、一直不变的号，0 的不显示），和旧服务端解析「2B」用的号一致（`ownerTodoNumbers`）。Owner 写的过程中服务端换了版本（上线或回滚，连接重建后重新读账本），每张卡的号都会变，这些卡按上一段的规则都不算确认过，代记被拒绝；之后新起的草稿按新的号核对。

报告分两个接口发（M-746 审查 R4）：从 Owner 开始写到发送，只要缓存里出现过一版按顺序号编的账本（发送时那一版也算），报告就发到 `POST /chats/{chatId}/todos/view/places`；否则发到原来的 `/todos/view`。M-746 之前的服务端没有 `/view/places`，会拒绝这份报告，消息照常发出、不带报告，打字选择不代记，智能体请 Owner 在待办条里点选。这样，服务端已经回滚、缓存还没刷新（还写着 `place_numbers`）时发出的顺序号，不会被旧服务端当成旧编号读、记到别的卡上。新服务端两个接口处理方式相同，都按客户端报告的号核对。

位置会变，所以 Owner 打的「2B」按 Owner 写这条消息时看到的待办条对应：网页发送前报告待办条时带上每张卡当时的号（见下面「代记 Owner 打字的选择」），服务端存客户端报告的号，不再换成服务端的号；一张卡从开始写到发送一直在、没变、而且位置也没变，才算确认过。「一直」指 Owner 写的过程中缓存里出现过的每一版账本（`useOwnerTodoSend` 订阅这个 chat 账本的缓存，每次变化都交给 `OwnerTodoDraftTracker.onBar`）：只要有一刻这张卡不在、变了或挪了位置，即使之后又回到原位（前面一张被点选、又被撤销），也不确认，因为 Owner 可能把那一刻排在这个位置的另一张卡的号打了进来（M-746 审查 R2）。写的过程中前面的卡被定了、这张卡挪了位置，就不确认，代记被拒绝，智能体请 Owner 在待办条里点选。智能体从 `multica todo list` 读到的是现在的位置，和 Owner 写的时候可能不同：它按现在的位置找卡、找错了，服务端发现 Owner 那个号对应的不是这张卡，同样拒绝，不会记到别的卡上。

`router_owner_todo_detail.number` 照旧在写卡时按 chat 加锁分配（M-714 起的写入先后编号），不再对外显示，也不参与代记。

### 审批卡

卡可以是合并审批或部署审批：`multica todo add --kind merge --issue M-12 --head <SHA>`，部署用 `--kind deploy --issue M-12 --head <SHA>`。两种审批卡都必须带 issue 和 HEAD，改卡时去掉任何一样也会被拒绝，所以每个批准都对应一个能对着卡核对的提交；HEAD 是 7–40 位十六进制，存成小写。改 HEAD 用 `multica todo update --head`，版本加一，Owner 在旧版本上的选择被拒绝。待办条在卡上标出「合并审批」「部署审批」，卡的详情和确认框里显示 HEAD。审批卡和普通卡一样可以打字代记（M-732，见下文「代记 Owner 打字的选择」），按卡的当前版本和卡上的 HEAD 记。决定被处理时，智能体按现行规则把它写进 issue 正文的「## 已定决定」（写法见 guide），再 `multica todo ack`；服务端不写 issue。

### 代记 Owner 打字的选择

Owner 在 chat 里打字回复一张卡的选择时，智能体用 `multica todo record <id> --option B --revision <它读到的版本>` 记到卡上（`POST /api/router/todos/{id}/record`，只能从这个 chat 的运行里调用，只在账本规则下可用）。智能体不再转述 Owner 的原话，服务端自己读 Owner 的消息。M-732 起所有卡都这样代记，包括合并审批、部署审批和写出后改过的卡，不再在输入框上方弹确认框让 Owner 再点「确认」（取代 M-714 的做法，见下文「打字选审批卡和改过的卡」）。

**Owner 写这条消息时看到的是什么**：网页和桌面端的 chat 输入框跟着这个 chat 的草稿走。Owner 往空的输入框里第一次插入内容（打字、输入法开始组字、粘贴、拖入）时，在插入生效之前从缓存取下待办条此刻的未结卡（id、版本、选项键）；Tab、方向键、空输入框里按回车这类不插入内容的按键不算。每次编辑之后再读一次输入框里的文字。草稿从空变成有字、并且就是 Owner 编辑出来的那段文字（忽略空白和换行）时，才把这一份当作开始写时的待办条；点发送时再取一次。起点取在第一次编辑，而不是草稿写进 chat store 的时候：输入框写 store 有 100ms 防抖、每按一次键重新计时，第一次按键和写进 store 之间换版的卡要算「写的过程中改过」（M-732 审查 R1）。起点绑在编辑出来的文字上：从排队消息点「编辑」放回来的旧正文、语音、插入的提示词直接写进 store，和输入框最后一次编辑后的文字对不上，不会借用之前某次按键的起点（M-732 审查 R2）。两次都在、版本和选项都没变的卡记为「确认过」（`confirmed`）。写的过程中改了版本、新出现或者关掉的卡也报上去，但不算确认过；改了版本的卡报的是开始写时的版本。

**报告只属于这一次发送**：发送前，客户端生成一个新的 `submission_id`，把报告、要发的原文和这个 id 一起交给 `POST /api/router/chats/{chatId}/todos/view`，存进新表 `router_owner_todo_view`；等服务端确认（最多等 3 秒）后，用同一个 id 发消息。上游的发送接口在写消息的同一个事务里，把这个 id 和消息 id 存进 `chat_submission_receipt`，服务端代记时就从消息的回执找到它的报告。所以消息的回合能被领取时报告已经提交，而且报告只属于用这个 id 发出的那一条消息：
- 发送失败时报告留着，但没有消息用这个 id，谁也用不上；
- 重试是新的一次发送，用新的 id 和新的报告；
- 别的标签页发同样的原文，用的是它自己的 id 和报告，没有报告就没有；
- 报告失败或超时就不带 id 照常发送，这条消息不能代记。

服务端还要求报告的原文和消息一致、写在消息之前、属于同一个 chat。

这个接口只有 chat 的创建人能调，智能体运行调用返回 403，只在账本规则下可用。同一个 `submission_id` 以第一份报告为准。不属于这个 chat 的卡会被丢掉，编号以服务端存的为准；超过 200 个字的消息不可能只是选择，不保存。报告保留 7 天，写新报告时顺带清掉更早的。

以下情况不报告，这条消息也就不能代记：草稿不是 Owner 在输入框里编辑出来的（语音、插入的提示词、从排队消息放回来的正文）；草稿里有 Markdown 格式（列表、提及等），和输入框里的文字对不上；开始写之前草稿里已经有字（刷新页面后恢复的草稿、换过 chat 再回来）；开始写时待办条还没读到；手机端等没有待办条的客户端。

**只认整条消息都是选择**（`parseOwnerChoices`）：
- 编号加选项：「3B」「#3 B」「3. B」「3：B」「3 选 B」，大小写不限；多张卡用空格或逗号隔开，如「3B 5A」。编号是报告里这张卡的号，也就是 Owner 写的时候待办条上的位置（M-746）。
- 报告里只有一张未结的卡时，可以只写选项：「B」「选 B」。
- 前面可以有「好的」「那就」「确认」「ok」等，后面可以有「吧」和标点。
- 除此以外多一个字都不算，比如「别执行 3A」「3B，但先等复审」「部署那张选 B」；点到报告里没有的卡、同一张卡点了两个选项、一个写法能对上两个选项，也都不算。

**怎么找 Owner 的回答**：服务端在一个事务里锁住 chat 和这张卡，从这张卡写出之后 Owner 最新的消息（`role='user'`、`message_kind='message'`）往前看：
- 待办条点选写进 chat 的「Decided in the to-do book: …」消息跳过；
- 只给别的卡做选择的消息跳过；
- 第一条剩下的消息必须是有报告、只是选择、并且包含这张卡的消息，否则拒绝。所以 Owner 后来改口或者又说了别的，都以最后一条为准，不会代记。

找到回答后还要满足四条：卡还开着，智能体给的版本、选项都对；**这张卡在报告里是确认过的**（Owner 写这条消息的过程中卡一直在待办条上，没变过）；**报告里这张卡的版本等于卡现在的版本**；回答选的正是智能体给的选项。满足时按卡的当前版本记下（审批卡就是卡上的 HEAD）。对着旧版本写「3A」、发送前卡改了版本，会被拒绝；对着旧版本打完发出、之后卡才改的，报告里是旧版本，也会被拒绝；这两种情况智能体都告诉 Owner 卡改过了，请他在待办条里对当前的卡点选。

不满足时返回 400（选项不存在）或 409：
- 版本不对：「the to-do changed …」；
- 找不到回答：「no message the owner wrote …」；
- 最后一条不是只选这个选项、发消息时没有报告，或者这张卡在报告里没有确认过：「does not choose exactly this option」「the card changed or appeared on their to-do bar while they were writing …」等。

这些情况下卡保持开着，等 Owner 在待办条里点选，智能体不执行。成功后 `decided_by` 是 Owner，`decided_via` 是 `agent`，Owner 那条消息的原文、消息 id 和记录它的运行存进 `router_owner_todo_detail`；待办条在这条决定后面标「按你的消息代记："…"」。代记不往 chat 里发消息（智能体已经在处理这句话的回合里）。

### 打字选审批卡和改过的卡

M-714 里合并审批、部署审批和写出后改过的卡（版本大于 1）不能代记：Owner 打字选这类卡时草稿不发出，输入框上方弹出确认框，Owner 点「确认」才算定。M-732 按 Owner 的决定去掉了这一步：这类卡和其他卡一样由智能体代记，服务端不再对它们返回 409，草稿照常发出，输入框上方不再有确认框。仍然拒绝的是写这条消息的过程中或发出之后卡改过的情况（见上），这时智能体请 Owner 在待办条里对当前的卡点选，而不是弹确认框。

## 对话红标（M-733）

账本规则下（`owner_todo_all` 打开），对话的红标跟着未结的卡走：

- 对话列表接口（`GET /api/chat/sessions`）给每个有未结卡的对话多带一个 `owner_todo_open`，值是 `status='open'` 的卡数。已决定、等智能体 `todo ack` 的卡不算，确认过的、撤回的也不算。没有未结卡的对话不带这个字段。已归档的对话也带，前端在对话归档期间不算它（归档的对话不能做决定）；`owner_todo_all` 关闭时所有对话都不带，响应和上游一样。这个数由列表接口的薄钩子 `hydrateChatSessionOwnerTodos`（`server/internal/handler/chat_owner_todo_badge_fork.go`）一次查出（`agentrouter.OpenOwnerTodoCounts`），查询失败时不带字段，记一条日志，红标退回未读规则，不让整个列表失败。
- 网页和桌面端（`packages/core/chat/owner-todo-badge.ts`）：`owner_todo_open` 大于 0 时，红标的数字就是未结卡数，正在看的对话也照样显示；打开对话、读完消息照常标已读，但红标不消失。为 0 或没有这个字段时，恢复原来的未读规则（正在看的对话不显示，其他对话显示未读回复数）。用到的地方：Chat 页左侧对话列表的红色数字、侧边栏 Chat 图标和桌面端 Dock 的总数（`countChatBadges`）、悬浮按钮的提示、悬浮窗标题旁的「其他对话有新消息」。悬浮窗的会话下拉、底部对话条的标签和「更多」菜单、对话条的历史列表这些紧凑的地方，另外显示一个红色卡数（`OwnerTodoCount`），和转圈、完成、未读圆点并列：智能体正在跑这一轮时卡数也不消失；悬浮窗会话下拉里卡数放在行操作之外，鼠标移上去或键盘选中这一行、换成行操作按钮时也不消失；有卡数时会话下拉不再显示未读圆点。有未结卡的对话也会出现在底部对话条上。读屏文字是「待办 N 件」。
- 实时更新：服务端每次写卡、改卡、选定、撤回、确认都发 `chat:owner_todo`，前端收到后重新读对话列表，所以选定或撤回后数字马上减一，不用刷新。在待办条上点选成功后也会重新读一次（WebSocket 断开时兜底）。在别的标签页或设备上恢复归档时，`chat:session_updated` 只把缓存里这一行改回 active，卡数本来就在这一行上，马上显示；不重新读列表，所以还没回放恢复操作的只读副本不会把这一行改回归档。
- 手机端不变：它的列表和总数仍按未读消息算，等手机端有待办条时再跟进。

## 数据

新表 `router_owner_todo` 和 `router_owner_todo_pilot`（迁移 9031，索引 9032；down 时 DROP，不改现有表）。M-714 在迁移 9033 里加两张新表（down 时都 DROP），不改 9031 的表：`router_owner_todo_detail` 一行对应一张卡（`todo_id`），存编号 `number`、审批卡的 `kind`（`merge`、`deploy`，其余是 `decision`）和 `head_sha`，以及代记的决定的 `owner_words`、`owner_message_id` 和 `recorded_by_task`；`router_owner_todo_view` 一行是发送前的一份报告，以这次发送的 `submission_id` 为主键，存这个 chat、要发的原文（`content`）和 Owner 写这条消息时待办条上的卡（`cards`，JSONB，每张卡带 `confirmed`）。迁移里给已有的卡补编号，往新表插行，不动旧表。M-794 在迁移 9035 里再加一张新表 `router_owner_todo_round`（down 时 DROP），存每张卡最近一次点选所在那一轮的开始时间（见「一起选的待办合成一条消息」）。API 里的卡多了 `number`（见「卡的编号」）、`kind`、`head`、`decided_via`（`owner` / `agent`，未决定时为空）和 `owner_words`，Owner 的列表多了 `book_rules`。每行属于写它的那个 chat（`chat_session_id`），`agent_id`、`owner_user_id` 是写入时 chat 的智能体和创建人。

状态：`open` →（Owner 点选）`decided` →（智能体确认）`acked`；或 `open` →（智能体撤回）`withdrawn`。M-741 起 Owner 点选后 10 秒内可以撤销：`decided` →（Owner 撤销）`open`，清掉选择（`chosen_key`、`chosen_revision`、`decided_by`、`decided_at`），版本不变。`revision` 是智能体改卡的次数，改选项、后果、作用范围都会加一。

## 归属和 chat 迭代

归属键是 chat，不是 `(owner, agent)`：同一个智能体挂着的多个 Super Agent chat 各有一本，互不混。

chat 因上下文超限迭代成新 chat 时（`docs/chat-iterate.md`），迭代事务锁住旧 chat 后把整本账本改到新 chat：未结的、已决定还没确认的都在新 chat 里，新 chat 的智能体能读、能确认。旧 chat 上还开着的卡再点选会被拒绝（这张卡已不在这个 chat 里）。写入时持有 chat 的 `FOR SHARE` 锁：迭代开始前已经在写的会先提交、跟着搬走；迭代之后再往旧 chat 写，看到 chat 已归档，被拒绝。迭代失败回滚时账本不动。

## 归档的 chat

手动归档的 chat 不再接受决定：账本还在，待办条照常列出它的卡，但只读，不给选项按钮，并提示已归档；接口返回的 `chat_active=false`。前端收到这个 chat 的 `chat:session_updated`（带 `status`，即归档或恢复）时重新读账本。服务端同样拒绝：点选在一个事务里先对 chat 行加 `FOR SHARE` 锁并要求它是 `active`，再做条件更新；条件更新没命中时先结束事务（释放锁和连接），再查原因返回 409，所以连接池很小或被并发的点选占满时也不会卡住。归档（`UPDATE chat_session`）和迭代（`FOR UPDATE`）都要等这把锁：点选先拿到锁，就先落定、之后再归档；归档先开始，点选等它提交后看到 `archived`，返回 409，卡仍是未结。恢复归档后可以继续点选。

## 接口

都在 `/api/router` 下。

Owner（chat 的创建人，不能是智能体运行）：

- `GET /chats/{chatId}/todos?all=true`：`{enabled, book_rules, chat_active, place_numbers, todos}`。chat 不在试点里时 `enabled=false`；chat 已归档时 `chat_active=false`；`place_numbers` 在 M-746 起的服务端上总是 `true`，表示未结卡的号是当前位置、代记按报告的号核对（见上文「卡的编号」）。
- `POST /chats/{chatId}/todos/view`，`{submission_id, content, cards: [{id, number, revision, keys, confirmed}]}`（M-714，只在账本规则下；`number` 是 Owner 看到的号，M-746 起由客户端报告，0 到 100，同一份报告里不能重复）；`POST /chats/{chatId}/todos/view/places`（M-746）请求、校验和处理都一样，号按顺序号编的报告发到这里：网页和桌面端发一条消息之前，报告 Owner 写这条消息时待办条上的卡、要发的原文和这次发送的 `submission_id`，成功 204。见上文「代记 Owner 打字的选择」。
- `POST /chats/{chatId}/todos/{todoId}/decide`，`{option_key, revision}`：一条条件更新（`status='open' AND revision=$rev`，在这个 chat、属于这个 Owner、选项存在），并发双击只有一次成功，另一次 409；旧版本 409；chat 已归档 409；别的 chat 或别人的卡 404。决定先提交；撤销窗口（10 秒）结束后，再以 Owner 身份往这个 chat 发一条「Decided in the to-do book: …」消息，走和 Owner 打字同样的路径（同样的权限检查，排队或叫醒智能体）。响应里 `wake` 是 `scheduled`（窗口结束后发）；当下就知道发不出去（智能体已归档、没有权限）时是 `skipped`，读不到智能体时是 `failed`，决定都仍然保留，智能体下一轮从回合说明里看到有新决定。见下文「撤销」。
- `POST /chats/{chatId}/todos/{todoId}/undo`（M-741），`{decided_at}`：撤销 Owner 在卡上的那一次选择，`decided_at` 是 Owner 按撤销时卡上显示的选择时间（缺了或格式不对 400）。只在卡是 `decided`、卡上的选择就是这一次（`decided_at` 相同）、是在卡上点选的（不是代记）、智能体还没 `ack`、而且离点选不到 10 秒时成功，卡回到 `open`，返回 `{todo}`；卡上已经是另一次选择（另一个标签页撤销后又重新点选）409「the to-do changed since you read it」，不动新的选择；其余情况 409（「the choice can no longer be undone: it was already handed to the agent」）；chat 已归档 409；别的 chat 或别人的卡 404；智能体运行调用 403。

智能体（只能在正在运行的 chat 回合里，作用于这个回合所在的 chat）：

- `GET /todos`、`GET /todos/{id}`、`POST /todos`、`PATCH /todos/{id}`（可带 `revision` 校验）、`POST /todos/{id}/withdraw`、`POST /todos/{id}/ack`。对应 CLI `multica todo list|get|add|update|withdraw|ack`。别的 chat 的卡 404；智能体不能点选。Owner 还能撤销的选择，这两个读接口里显示为 `status: "settling"`，不带选择（`chosen_key`、`chosen_revision`、`decided_by`、`decided_at`、`decided_via` 为空），`ack` 返回 409，见下文「撤销」。
- `POST /todos/{id}/record`，`{option_key, revision}`（M-714，只在账本规则下）：代记 Owner 打字对一张卡的选择，对应 `multica todo record`；合并审批、部署审批和改过的卡同样可以代记（M-732）。

每次写入都向 chat 创建人发 realtime 事件 `chat:owner_todo`（只带 id），前端收到后重新读账本。

## 回合说明

账本开着的 chat，每一轮拿到两样东西（M-1112 起分开）：

- **说明末尾的「## Owner to-dos」一节**（`agentrouter.OwnerTodoTurnNote`）：固定的用法，怎么用 `multica todo list` / `multica todo ack` 处理。它不含件数，内容不随账本变化。
- **本轮消息最前面的一行**（`agentrouter.OwnerTodoCountsLine`）：这个 chat 有几件未结、几件 Owner 新做的决定，标明是平台加的、不是 Owner 说的话。还能撤销的选择不算新决定；有这样的卡时多一句「N more choice(s) the owner just made can still be undone … do not act on them yet」。Owner 消息、决定消息、事件批次、chat wakeup 都是领取同一种 chat 轮次，都有这一行。

件数不能写进说明：daemon 把说明写进 `CLAUDE.md`，Claude Code 发现文件变了就把整份重新发进对话，件数每变一次就多占一份说明的上下文。这一行由服务端在领取的最后一步加到领取响应的 `chat_message`（续接重试时还有 `chat_resume_message`）前面（`handler.forkOwnerTodoCounts`），不写进 `chat_message` 表，所以 Owner 的聊天记录里没有它。领取时 chat 正好迭代的，读的是新 chat 的账本。daemon 一直把 `chat_message` 原样放进本轮提示词，不用升级。没有单独的开关：没有账本的 chat（包括关掉 `owner_todo_v1`）说明和消息都不变；要退回旧做法只能退回旧版服务端。

上线后量效果，看 Claude Code 的会话记录和 chat 迭代次数，上线前后各取同样长的一段：每个会话里 `CLAUDE.md` 被重复注入的次数，相邻两版的差异里只改了「## Owner to-dos」的有几次（应为 0），以及每周迭代次数。

所以即使叫醒消息没发出去，智能体下一轮也会读到决定。怎么写卡、怎么读决定写在 `multica router guide` 的「Owner 待办账本」一节。

## 撤销（M-741）

Owner 在卡上点选后 10 秒内可以撤销（`agentrouter.OwnerTodoUndoWindow`，SQL 里是 `interval '10 seconds'`）。没有新表、新列，也没有迁移：窗口由已有的 `decided_at` 和数据库时钟算出。

- **撤销**：一条条件更新，条件写在 `UPDATE` 里：`status='decided'`、`decided_at` 等于请求里的那一次选择、`decided_at > clock_timestamp() - 10s`、卡没有代记的原话（`router_owner_todo_detail.owner_words` 为空）。用 `clock_timestamp()` 而不是事务开始时间，等锁的撤销按它真正执行的时刻判断。绑定 `decided_at` 是为了两个标签页：一页撤销了 A 又改选 B，另一页迟到的「撤销 A」不会撤掉 B。智能体 `ack` 过的卡状态已是 `acked`，不会被撤销。
- **叫醒推迟到窗口结束**：点选的请求里不再发消息，而是在服务端进程里定一个窗口剩余时长的定时器。到时间先做一条什么也不改的条件更新（`SettleOwnerTodoDecision`，`SET status = status`）：卡还是同一次点选（`decided_at` 相同）、已经过了窗口，才命中并发「Decided in the to-do book」消息；撤销了、撤销后又重新点选（新的点选有自己的定时器）、已 `ack`、卡被迭代搬走，都什么也不发；数据库时钟慢于服务端、还在窗口里时，再等剩下的时间。两边都在数据库时钟上判断窗口；这条更新会写出新的行版本，同时在跑的撤销要么先提交（更新不再命中），要么等它提交后按当时的时钟重新判断条件（已过窗口，被拒），所以「撤销成功」和「消息发出」不会同时发生。
- **消息只发一次：先占卡，再发送**（审查 R4）：交出前先在卡上写「占用」（`ClaimOwnerTodoHandOver`）：把这次交出的 `submission_id` 写进 `router_owner_todo_detail.owner_message_id`。这个 id 是由卡 id、卡此刻所在的 chat 和 `decided_at` 算出的 UUIDv5（`agentrouter.OwnerTodoHandOverSubmission`）。写入是一条条件 upsert，只在以下条件都满足时生效：卡在这个 chat 里、还是这次选择（`decided_at` 相同）、`decided`、已过窗口、不是代记，并且这一列为空或者已经是同一个占用。只有占到的交出才发送，并且就用这个占用作为 `submission_id`，走带回执的发送（`SendDirectChatMessageWithSubmission`）。发出后把这一列改成消息 id（`MarkOwnerTodoHandedOver`，只改仍是这个占用的行）。没有放进同一个事务，因为发送的事务在上游的 `TaskService` 里；这里用的是等效的持久去重：
  - 占用写不进去：不发，列仍为空，扫描下一轮再交。
  - 发出后标记写不进去，或者服务端在发送和标记之间停了：列里留着占用。它指明消息发在哪个 chat，扫描只在卡还在这个 chat 时重交，重交用的是同一个 `submission_id`，按回执重放，不会再写消息。卡被迭代到新 chat 后，新 chat 算出的占用对不上，扫描不再列出，也占不到；再删掉旧 chat（消息和回执一起删掉），也不会再发。
  - 服务端在占用和发送之间停了：扫描在同一个 chat 里用同一个占用补发一次，然后写标记。如果补发前 chat 就被迭代了，就不再发（智能体下一轮从回合说明读到这个决定），不冒重复发的风险。
  - 定时器、补发扫描和另一台服务端同时交出同一张卡时，占到的都是同一个占用，发送在锁住 chat 后先查回执，只写一次消息。
- **服务端在窗口内重启**：定时器丢了，由补发扫描接上。每台服务端每 15 秒跑一次 `RunOwnerTodoHandOvers`（`server/cmd/server/main.go` 里一行薄钩子，`owner_todo_v1` 关闭时什么都不做）：找出最近 1 小时内在卡上点选、已过窗口、还没 `ack`、卡所在的 chat 没归档、智能体没归档，而且还没交出过的卡，逐张按上面的流程交出（重新核对窗口和撤销、智能体能否叫醒、chat 是否还有账本）。「交出过」记在卡自己身上，就是上面的占用和标记（`router_owner_todo_detail.owner_message_id`；代记的决定这一列本来就是 Owner 打字的那条消息，并且有 `owner_words`；在卡上点选的决定没有 `owner_words`，所以不影响 `decided_via`）。列为空、或者是这张卡在当前 chat 的占用，才会列出；是别的 chat 的占用或者已经是消息 id，就不列出。这个记录跟着卡走：消息发出后、智能体 `ack` 前 chat 被迭代，卡搬到新 chat，记录也在；Owner 再把旧 chat 删掉（旧消息和发送回执一起删掉），这次选择也不会在新 chat 再发一次。交出过的选择不能再撤销或重选，所以记录一直是这次选择的。扫描还会在这张卡的智能体和 Owner 的所有 chat 里找「Decided in the to-do book … (to-do <id>, revision …」消息，找到就不再发。没有迁移：用的是迁移 9033 已有的列。每轮按 `(decided_at, id)` 每次读 50 张、一页接一页读完，交不出去的卡（智能体不能叫醒、chat 没有账本了）再多也不会挡住排在后面的卡。撤销了的卡已经回到 `open`，不会被补发。所以重启后最多晚 15 秒左右叫醒，不会重复发。超过 1 小时还没交出的（比如智能体一直不能叫醒），只留给回合说明，智能体下一轮照样看到有新决定。
- **智能体在窗口内 `ack`**：被拒绝，409「the owner can still undo this choice for a few seconds」。条件写在 `ack` 的 `UPDATE` 里（`NOT` 上面那个可撤销条件），和撤销一样按数据库时钟判断，所以正在跑的智能体发来迟到的 `ack` 不会提前把选择定死、让 Owner 的撤销被拒、让消息不发。
- **智能体在窗口内读账本**：`GET /todos`、`GET /todos/{id}` 把这张卡显示为 `settling`，不带选择；回合说明不把它算作新决定，并提醒不要处理。所以窗口内即使智能体因为别的事在跑，也拿不到这个选择，`ack` 也会被拒绝（见上）。旧版 CLI 原样显示 `settling` 状态和空的 CHOSEN 一列，不需要升级 CLI。
- **代记（打字选卡）不能撤销**：智能体代记 Owner 打的「3B」时，它所在的这一轮已经读到了 Owner 的消息，服务端拦不住它据此执行；Owner 打字也不是误点。所以代记的决定立即生效：`undo_left_ms` 为 0，撤销返回 409，智能体立即看到 `decided`。
- 卡多了 `undo_left_ms`：读到这张卡时离撤销截止还剩多少毫秒，不能撤销时为 0。

## 一起选的待办合成一条消息（M-794）

Owner 连着在待办条上选了几条待办时，不再一条决定发一条消息、叫醒智能体好几次，而是合成一条消息，智能体只起一轮。

- **一轮**：这个 chat 里没有能撤销的选择时，Owner 选的那条开始一轮；在它选完后 10 秒内又选的待办都加入这一轮。撤销窗口、智能体看到的 `settling`、`ack` 的拒绝、`undo_left_ms`、交出时间，都按这一轮的开始时间加 10 秒算：第 0 秒选了 A、第 9 秒选了 B，B 只能撤销到第 10 秒，第 10 秒两条一起发出（审查 R1 第 1 点）。待办条上的撤销倒计时照旧按服务端给的 `undo_left_ms`，加入的那条显示的是这一轮剩下的秒数。10 秒过后再选的开始下一轮。一轮只有一条时，发送时间、消息和以前完全一样。
- **轮次怎么存**（迁移 9035，审查 R3、Owner 2026-12-11 选 A）：每次点选的 `decided_at` 就是点选的时间（`clock_timestamp()`），和 M-794 以前一样，撤销按它认，撤销后再选（同一个选项也好、别的选项也好、窗口最后一刻也好）一定是新的 `decided_at`。这一轮的开始时间另存在新表 `router_owner_todo_round`：一张卡一行，`decided_at` 是这一行属于的那次点选，`round_at` 是它那一轮的开始时间（`joinOwnerTodoRound`，和点选在同一个事务里写）。行里的 `decided_at` 和卡上的不一样（撤销过、或者旧服务端又选过）就不算数；没有这一行的选择（上线前选的、旧服务端选的）就是只有它一条的一轮，从它的 `decided_at` 开始，撤销窗口和以前完全一样（`ownerTodoRoundOf*`）。一轮就是这个 chat 里开始时间相同的那些选择。
- **撤销**：这一轮里撤销的那条回到未结，不发；其余照发。全部撤销时什么都不发。撤销后在这一轮里又重新选，仍加入这一轮，但 `decided_at` 是新的：另一个标签页迟到的「撤销第一次」带的是第一次的 `decided_at`，被拒绝（409），不会撤掉第二次。撤销接口和客户端都不用改。
- **消息格式**：一条时和以前逐字一样。多条时第一行是 `Decided in the to-do book: N to-dos at once.`，下面每条一行，以 `- ` 开头，后面和单条消息去掉前缀后的写法一样（`to-do "<标题>" → option "<键>": "<选项文案>" (to-do <id>, revision <r>). Act on it, then run \`multica todo ack <id>\`.`），按待办写出的先后排。智能体逐条核对、执行、`ack`。网页和桌面端在对话里显示成 Owner 一侧的一个气泡：「你一次决定了 N 条待办」，下面每条一行「<标题>：选了 A（批准）」（`parseOwnerTodoDecisionsMessage`，只认这个格式：条数对不上、某一行格式不对、同一条出现两次，都不当作决定消息）。手机端没有待办条，原样显示消息文字。
- **怎么做到不重发、不漏发**（`server/internal/agentrouter/owner_todo_round.go`）：
  - 点选和读一轮都在这个 chat 的同一把事务级 advisory lock 下：点选只在这一轮还能撤销时加入，交出只在这一轮的窗口结束后读，所以两个同时的点选不会各开一轮，交出也不会漏掉刚加入的那条。
  - 每条选择的定时器到点后，先照旧确认这条已过窗口（`SettleOwnerTodoDecision`），再读这一轮（`Store.OwnerTodoHandOverRound`：同一个 chat、同一轮，还没交出的），逐条确认、逐条占用（还是每张卡自己的占用，`ClaimOwnerTodoHandOver`），合成一条消息发出，再逐条标记。补发扫描照旧按卡列出、按卡交出，交出时同样只读这张卡那一轮，所以服务端重启后两轮同时到期，也是一轮一条消息（审查 R1 第 2 点）。
  - 消息的 `submission_id` 只由 chat 和这一轮的开始时间算出（`OwnerTodoHandOverRoundSubmission`），和这次交出占到了哪几张卡无关。两路交出都读到 A、B，第一路发出 A+B 后只标记了 A 就停了，第二路占不到 A、只占到 B，用同一个 id 发「只有 B」的正文；发送回执比对正文不同，拒绝（`ErrChatSubmissionConflict`）。这时第二路按这个 id 读出回执里的那条消息（`ownerTodoRoundMessage`，只认这个 chat 里的决定消息），消息里有 B 的「(to-do <id>, revision 」，就把 B 标记成那条消息，不再写消息（审查 R2 第 1 点）。占到的卡有不在那条消息里的，单独再发一条，`submission_id` 由这一轮的 id 和这几张卡算出（`OwnerTodoHandOverRestSubmission`，和卡的先后无关），所以重复的交出仍只写一次；一次交出最多这样再发 3 次，剩下的留给补发扫描。定时器、补发扫描、别的服务端同理。已经发出、还没标记的，消息里有每条的「(to-do <id>, revision 」，扫描和读一轮都不再列出这几条。
- **一张新表、没有新开关**：迁移 9035 只新增 `router_owner_todo_round`（down 时 DROP），不改现有表；和 `owner_todo_v1` 一起生效。工作区删除时一起删（`agentrouter.DeleteWorkspaceData`）。Super Agent 订阅的攒批时间、最长等待、每小时提醒阈值都不变。

## 部署顺序

M-714：先跑迁移 9033，再换新的服务端（读卡的查询会读 `router_owner_todo_detail`，表不在时所有账本接口都会失败，开关关着也一样）；网页和桌面端跟服务端一起换（发消息前报告待办条，没有报告的消息不能代记）；再发布带 `multica todo record`、`--kind`/`--head` 和新 guide 的 CLI，升级各台机器的 daemon；最后设 `FF_OWNER_TODO_ALL=true` 并重启服务端。回滚：先关 `FF_OWNER_TODO_ALL`；回滚服务端前不要回滚迁移 9033。

M-795：有迁移。先跑迁移 9034（新表 `router_owner_todo_note`），再换服务端：读卡的查询会读这张表，表不在时所有账本接口都会失败，开关关着也一样。网页、桌面端和服务端一起换：只换服务端时旧网页没有输入框，行为和以前一样；只换网页时旧服务端忽略 `note`、拒绝自写答案的键（400，提示选择没有保存），所以网页不能先于服务端上线。CLI 随后发布（OWNER NOTE 一列、guide 的「Owner 写的话」）；旧 CLI 的 `--output json` 照样带 `owner_note`，表格没有这一列。回滚：先回滚服务端和网页，再回滚迁移 9034；只回滚服务端时表留着不影响旧服务端。
M-794：先跑迁移 9035（新表 `router_owner_todo_round`），再换服务端：新服务端点选时会写这张表，表不在时点选会失败（开关关着时没有点选）。服务端和网页、桌面端一起换。只换了服务端、旧网页还在时：一起选的几条合成的消息在旧网页上不认，原样显示英文消息；单条照旧。只换了网页时：旧服务端一条一条发，新网页照旧显示；撤销请求不变。上线那一刻还在撤销窗口里的选择没有轮次记录，按自己的 `decided_at` 照旧撤销、照旧单独交出；上线后 10 秒内新选的会加入它那一轮。滚动发布时新旧服务端同时在：旧服务端的点选没有轮次记录，单独交出，不会重发也不会漏发。CLI 随后发布（guide 写着合成消息的格式和逐条 `ack`）；在那之前回合说明里那一句已经提醒智能体一起选的会合成一条消息。回滚：先回滚服务端和网页，再回滚迁移 9035（DROP 新表）；旧服务端不读新表，回滚时还在窗口里、加入过别的轮次的选择按各自的 `decided_at` 再给满 10 秒、逐条交出，不重发；已经写下的合成消息在旧网页上原样显示，不影响智能体读决定。

M-741：没有迁移。服务端和网页、桌面端一起换。只换了服务端、旧网页还在时：旧网页仍弹确认框，确认后的决定照样在 10 秒后才交给智能体，旧网页没有撤销按钮；`wake` 是 `scheduled`，旧网页不提示。只换了网页、旧服务端还在时：选项点一下就提交，旧服务端立即叫醒智能体，响应里没有 `undo_left_ms`，网页不显示撤销按钮。补发扫描只认点选之后没有决定消息的卡；上线前点选、当时已经立即发过消息的卡，扫描不会再发。CLI 不用跟着发：`multica router guide` 的新说明随下一次 CLI 发布生效，在那之前回合说明里那一句已经提醒智能体不要处理 `settling` 的卡。回滚：回滚服务端和网页即可，窗口内的卡回滚后就是普通的已决定卡。

M-746 第 3 点（编号改成位置）：没有迁移。服务端和网页、桌面端一起换。只换服务端、旧网页还在时：旧网页报告里不带号，Owner 打的「2B」都对不上，只有一张未结卡时的「选 B」还能代记，其余要在待办条里点选；旧网页按服务端给的位置显示号，排序按号，撤销窗口里的卡会排到最前。新网页、桌面端连旧服务端时（先换客户端，或者服务端回滚）：响应里没有 `place_numbers`，客户端沿用旧编号显示和报告，和旧服务端解析「2B」用的号一致，前面的卡定了后面的号不变（见上文「卡的编号」）。Owner 写的过程中服务端换了版本，这条消息里的打字选择不代记，要在待办条里点选或重发；服务端回滚后、网页还没重新读账本时发出的按顺序号编的报告，发到旧服务端没有的 `/todos/view/places`，被拒绝，同样不代记（见上文「卡的编号」）。CLI 随后发布（guide、`todo record` 的说明）；旧 CLI 的 NO 一列照服务端给的位置显示。回滚：回滚服务端即可，新网页、桌面端不用回滚，自动回到旧编号；只回滚网页、桌面端也可以。

M-746：没有迁移。服务端和网页、桌面端一起换：只换服务端时，旧网页按上线前的旧格式读新消息，整段显示成「在待办里选了：to-do "<标题>" → option "A": "<文案>"」，不显示编号和英文指令；只换网页时，旧服务端写的 `card 3 "…"` 消息照样按标题显示。CLI 随后发布（guide 的用词）。回滚：回滚服务端和网页即可，已写下的新格式消息在旧网页上照上面整段显示，不影响智能体读决定。

M-732：没有迁移。服务端和网页、桌面端一起换（服务端开始代记审批卡；新网页不再拦下打字选审批卡的草稿）；CLI 随后发布（`multica router guide` 和 `todo record` 的说明改成新规则）。只换了服务端、旧网页还在时，旧网页仍会弹确认框，Owner 点确认照样生效。回滚：回滚服务端和网页即可。

M-700：先跑迁移 9031、9032，再换新的服务端。chat 迭代不看开关，每次都会搬账本和试点归属（多两条通常不命中任何行的 SQL）；如果新服务端先于迁移上线，或者迁移回滚了但服务端没回滚，所有 chat 的迭代都会因为表不存在而失败，开关关着也一样。

## 不做

通知改造、每日摘要、手机端的角标和待办条、服务端写 issue 评论或「已定决定」、改 Super Agent 以外的智能体说明。M-700 第一步列的「智能体代 Owner 点选」「PR 和部署批准进账本」「改『需要你处理』等旧规则」已在 M-714 做了（代记只记 Owner 说出口的选择，见上）；`QuietReplyMarker` 本身不变，只改了有账本时什么算安静。决定的唯一记录仍是 issue 正文的「## 已定决定」，由智能体按现有规则写。删除 chat 时不清理它的账本行（没人能再读到它们）。

## 验证

CI 里的测试：`server/internal/agentrouter/owner_todo_db_test.go`（生命周期、旧版本被拒、并发点选只落一次、跨 chat / 跨智能体 / 跨 Owner 被拒、搬迁、归档 chat 拒写和拒绝点选、点选与归档并发、单连接的连接池里拒绝照样返回、试点按 chat 判定且不受订阅改绑影响、试点只有一个持有者并沿迭代迁移（含名单读不到时的迭代、恢复的旧 chat 再迭代））、`server/internal/chatiterate/owner_todo_db_test.go`（迭代后未结和已决定未确认的都在新 chat、新 chat 能确认和点选、旧 chat 的卡被拒、连续迭代、迭代失败不动、订阅先改绑到别的 chat 后再迭代、开关关闭期间再迭代，账本和试点都在最新的 chat 里，能确认、能点选；恢复的旧 chat 不在试点里；同一智能体的其他 chat 及其迭代仍在试点外）、`server/internal/handler/agent_router_owner_todo_test.go`（开关、试点只有选中的 chat（订阅改绑后也是）、开关关闭期间迭代后重新打开账本仍在新 chat 且旧 chat 恢复后不能再写、归档 chat 只读并拒绝点选、接口权限、点选写入 Owner 消息、叫醒跳过时决定仍在并能确认（前端对 `wake=skipped` 给出警告）、回合说明）、`server/internal/featureflags/owner_todo_fork_test.go`、`server/cmd/multica/cmd_todo_fork_test.go`、`server/internal/migrations/router_tables_migration_test.go`（迁移往返）、`packages/core/router/owner-todo.test.tsx`、`packages/views/router/owner-todo-bar.test.tsx`。

M-714：`server/internal/agentrouter/owner_todo_all_db_test.go`（全部 Super Agent chat 有账本、普通 chat 没有、解绑后有未结卡仍保留、账本规则只在 `owner_todo_all` 下、审批卡（合并和部署都要 HEAD）的校验和改 HEAD 加版本、编号写卡时分配、并发写卡不重号、不复用并随迭代搬走、待办条报告的校验和只属于自己那次发送（别的 chat 的卡丢掉、编号用服务端的、长消息不存、同一个 id 以第一份为准；发送失败留下的报告不被同样原文的消息借用，重试和别的标签页各用各的报告，消息之后才到的报告、原文不同的报告、别的 chat 的报告都不算）、代记的各种拒绝（没有回答、没有报告、不只是选择、点了别的卡、改口、报告里没确认过（写的时候卡变了或新出现了卡）、对着旧版本回答、智能体读的旧版本）和成功（「1A 2B」「选 B」，跳过点选消息）、批次按账本规则换规则且试点 chat 在开关关闭时照旧）、`server/internal/agentrouter/owner_todo_rules_test.go`（回合说明和批次的规则文本、没有账本时逐字不变、只是选择的解析）、`server/internal/handler/agent_router_owner_todo_all_test.go`（开关、关掉后试点 chat 回到 M-700（`book_rules` 为 false、不能代记、回合说明照旧）、审批卡、报告和代记接口、走真实发送路径：另一个标签页不带报告发同样的原文不能代记、发送失败后重试的那条在回合领取时报告已就位并代记成功、回合说明）、`server/internal/chatiterate/owner_todo_all_test.go`（交接）、`server/internal/featureflags/owner_todo_fork_test.go`、`server/cmd/multica/cmd_todo_fork_test.go`（`todo record`、编号、guide）、迁移往返测试、`packages/core/router/owner-todo.test.tsx`（确认：写的过程中变了的、新出现的、关掉的、改了选项的卡都不算；恢复的草稿和待办条未读到时不报告；发送失败后草稿的起点保留、发出后重来；每次发送一个新 id、报告带 id 和原文、报告失败就不带 id；发送接口带上 `submission_id`）。

M-732：`server/internal/agentrouter/owner_todo_all_db_test.go`（打字选合并审批卡按当前版本和 HEAD 代记；写的过程中 HEAD 改过的部署审批卡拒绝、没改过的代记；写出后改过、Owner 开始写之前就改好的普通卡按当前版本代记）、`server/internal/handler/agent_router_owner_todo_all_test.go`（接口上改过的卡和合并审批卡代记成功，「别执行 3A」和写的过程中改过的审批卡 409）、`server/internal/handler/agent_router_owner_todo_test.go`（点选消息带编号，标题、键、文案加引号，含「→」和引号时字段不错位）、`server/internal/agentrouter/owner_todo_rules_test.go`（规则文本不再有「Never record a merge or deploy approval」和确认框）、`server/cmd/multica/cmd_todo_fork_test.go`（guide 写着审批卡同样代记、不再弹确认框）、`packages/core/router/owner-todo-message.test.ts`（点选消息的解析，和服务端格式一致，标题和文案里有「→」、冒号、引号时字段不错位，旧格式整段读成一段文字，别的消息不认）、`packages/core/router/owner-todo.test.tsx`（审批卡和改过的卡照常报告、发送；起点取第一次插入：第一次按键后、写进 store 前换版的卡不算确认过；没有编辑就出现的草稿、和编辑出来的文字不同的草稿（按 Tab 后放回排队的旧消息）不报告）、`packages/views/router/owner-todo-composer.test.tsx`（只在空输入框里的插入标记起点，Tab 和删除不算，输入框有字或在输入框外不算，卸载后不再标记；每次编辑后读输入框文字，粘贴等由编辑器自己插入的内容在事件处理完后再读）、`packages/views/router/owner-todo-bar.test.tsx`（有未结的卡默认展开、手动收起后保持、来新卡再展开；没有未结的卡收成一行；卡只显示编号、标题和选项，点标题看详情；已决定的卡一行「No. 3 · chose B, waiting for Mika」；归档 chat 只读）、`packages/views/router/owner-todo-message.test.tsx`（对话里显示一行「在 3 号卡选了 A：测试：批准」，不显示 to-do id 和命令；文案里的「→」留在文案里；旧格式整段显示）、`packages/views/router/router-chat-dock.test.tsx`（开关关闭或普通 chat 照上游排列；Super Agent chat 和有账本的 chat 放进同一个区域，顺序和高度上限）。区域的宽度、对齐和滚动是 CSS，单测里不算，要上线后在真实页面上核对。

M-741 审查 R4 补的：`server/internal/agentrouter/owner_todo_undo_db_test.go`（窗口内、别的选择、别的 chat 都占不到；同一个 chat 再占拿到同一个占用；已占用、没标记的卡在它的 chat 里照常列出；卡被迭代搬走后，旧 chat 的占用不再列出，新 chat 也占不到；用别的占用写标记不生效，标记写入后不再列出、也占不到；已 `ack` 的占不到；`submission_id` 区分卡、chat 和选择）、`server/internal/handler/agent_router_owner_todo_undo_test.go` 的 `TestOwnerTodoHandOverClaimedBeforeTheSend`（占用写入失败时不发，扫描补发一次；发送后标记写入失败时只有一条消息，列里留着占用；占用后、发送前重启，扫描补发一条并写上标记，再扫不再列出；占用后重启、扫描前 chat 被迭代；最后用真实接口续聊并删掉旧 chat，四张卡都不再列出，新 chat 里没有决定消息）。

M-741 审查 R3 补的：`server/internal/agentrouter/owner_todo_undo_db_test.go`（标记为交出过的选择，所有 chat 里都没有消息也不再列出；标记后卡仍读作 Owner 自己点选的；R4 起标记先写占用，见上）、`server/internal/handler/agent_router_owner_todo_undo_test.go`（交出后、`ack` 前续聊，再用真实的删除接口删掉旧 chat，旧消息没了，扫描不再列出这次选择，新 chat 也没有决定消息）。

M-741 审查 R2 补的：`server/internal/agentrouter/owner_todo_undo_db_test.go`（按 `(decided_at, id)` 一页一张读完；消息在旧 chat、卡被迭代搬到新 chat 后不再列出，还没交出的卡在新 chat 照常列出；归档 chat 里的不列）、`server/internal/handler/agent_router_owner_todo_undo_test.go`（交出后、`ack` 前迭代 chat，新 chat 不再收到决定消息；每页一张时，排在两张交不出去的卡后面的那张照样交出）。

M-741 审查 R1 补的：`server/internal/agentrouter/owner_todo_undo_db_test.go`（窗口内 `ack` 被拒、过了窗口 `ack` 成功；撤销另一次选择被拒；撤销后重新点选，迟到的「撤销第一次」不动第二次；补发扫描只列已过窗口、没 `ack`、不是代记、1 小时内、chat 里还没有这张卡决定消息的选择，别的卡的消息不算；选择的 `submission_id` 随卡和 `decided_at` 而定）、`server/internal/handler/agent_router_owner_todo_undo_test.go`（撤销不带 `decided_at` 400；窗口内智能体 `ack` 409；迟到的撤销 409 且第二次选择仍在窗口内；同一次选择再交一次不多发消息、扫描不再列出；服务端在窗口内停掉（定时器不跑）后，扫描在窗口内不交、过窗口交出一条、撤销的那张不交、再扫一遍不多发）、`packages/core/router/owner-todo.test.tsx`（每个响应给卡记下截止时间；撤销请求带 `decided_at`；撤销一张卡后另一张卡的截止时间不变，重新读列表失败时也是）、`packages/views/router/owner-todo-bar.test.tsx`（每张卡按自己的截止时间倒数；没有未结和可撤销的卡时整条隐藏，只剩等智能体处理的卡也隐藏；来新卡再出现；最后一张卡的撤销窗口结束后隐藏）。

M-741：`server/internal/agentrouter/owner_todo_undo_db_test.go`（窗口内 `undo_left_ms` 在 0 到 10000 之间、智能体视图是 `settling` 且不带选择、计数算作 settling；别人和别的 chat 撤销 404；撤销后卡回到未结、版本不变；再撤销 409；撤销后和重新点选后，旧的那次叫醒都不发；过了窗口撤销 409、计数算作已决定、叫醒拿到这次决定；窗口内已 ack 的撤销 409、不叫醒；归档的 chat 撤销 409）、`server/internal/agentrouter/owner_todo_test.go`（回合说明里 settling 的那一句、`ForAgent`、Go 和 SQL 里的窗口一致）、`server/internal/handler/agent_router_owner_todo_undo_test.go`（点选返回 `scheduled` 且窗口内不发消息；智能体列表和单张都是 `settling`；提前触发的叫醒再等剩下的时间；智能体运行撤销 403；撤销后叫醒不发消息；重新点选、过了窗口后撤销 409，叫醒只发一条消息；窗口内已 ack 的撤销 409）、`server/internal/handler/agent_router_owner_todo_test.go`、`server/internal/handler/agent_router_owner_todo_all_test.go`（代记的决定 `undo_left_ms` 为 0、撤销 409、智能体立即看到 `decided`）、`server/cmd/multica/cmd_todo_fork_test.go`（guide 写着 10 秒撤销、不要处理 settling、代记不能撤销）、`packages/core/router/owner-todo.test.tsx`（`undo_left_ms` 的读取和缺省、撤销接口和缓存、撤销截止按收到响应的时间算、推荐选项的识别）、`packages/views/router/owner-todo-bar.test.tsx`（一张卡整块展开：理由、推荐、各选项后果、推荐标记、底部小字；多张卡一行一张、点哪张展开哪张、同时只展开一张；点一下就定、审批卡也一样、不弹确认；原地显示「已选 B」和撤销倒计时、点撤销调接口；只有一张刚点完的卡时待办条保持展开；窗口过后缩成一行；撤销被拒的提示；代记的决定没有撤销；归档 chat 只读）。字号、44px 触摸区、窄屏换行和展开动画是 CSS，单测里不算，要上线后在真实页面上（电脑和手机宽度）核对。

M-746 第 3 点：`server/internal/agentrouter/owner_todo_all_db_test.go`（`TestOwnerTodoNumbersArePlacesAmongOpenCards`：撤回、决定后后面的卡前移，已决定的卡没有号，撤销后位置回来，新卡排最后，迭代后位置不变，并发写入后是连续的 1..n；报告保留客户端的号，负数和重复的号被拒绝；代记按报告里的号）、`server/internal/handler/agent_router_owner_todo_all_test.go`（报告带号，「1A」按报告代记）、`server/internal/agentrouter/owner_todo_rules_test.go`（回合说明写着号是当前位置、按 Owner 看到的待办条核对）、`server/cmd/multica/cmd_todo_fork_test.go`（guide 写着顺序号会变、按 Owner 看到的待办条核对，不再写「一直不变」）、`packages/core/router/owner-todo.test.tsx`（报告带号，写的过程中挪了位置的卡不算确认过，保留开始写时的号；号由缓存按写出的先后算到微秒，不用服务端的旧号；审查 R2：甲乙丙排 1、2、3，写的过程中甲被点选又撤销，发送时乙、丙虽回到原位也不确认，起笔前后都算，经由真实的 QueryClient 缓存也一样，别的 chat 的账本变化不影响）、`packages/views/router/owner-todo-bar.test.tsx`（未结的卡按位置标号、按写出的先后排，时间按时刻比较；已决定的卡没有号，一行以标题开头；审查 R2：撤销、点选后缓存里留着服务端旧号时，待办条照样标 1、2，不重号、不空号）。审查 R3（新客户端接旧服务端、服务端回滚）：`server/internal/handler/agent_router_owner_todo_all_test.go`（账本响应带 `place_numbers: true`）；`packages/core/router/owner-todo.test.tsx`（`place_numbers` 缺失或不是 `true` 时读成没有；没有它时，第一张卡已结、其余旧编号 2、3 的账本按 2、3 显示和报告，旧编号为 0 的卡没有号；写的过程中缓存从顺序号换成旧编号（服务端回滚），换号的卡都不确认，之后新起的草稿按旧编号确认）；`packages/views/router/owner-todo-bar.test.tsx`（没有 `place_numbers` 时待办条标 2、3，不标 1）。审查 R4（回滚后缓存还是新版）：`server/internal/handler/agent_router_owner_todo_all_test.go`（`/todos/view/places` 和 `/todos/view` 一样代记，只有 Owner 能报告，试点 chat 上一样 404）；`packages/core/router/owner-todo.test.tsx`（从起笔到发送出现过按顺序号编的账本，报告就标成按顺序号；按顺序号的报告发到 `/todos/view/places`，旧服务端在这个接口回 404 时不返回提交 id，消息不带报告发出；服务端回滚的那个用例里，换号前起笔的草稿报告标成按顺序号，回滚后新起的草稿不标）。

M-746：`server/internal/handler/agent_router_owner_todo_test.go`（点选消息以 `to-do "<标题>"` 开头，有没有编号都不带号）、`packages/core/router/owner-todo-message.test.ts`（新格式和 M-746 之前的 `card 3 "…"`、`card "…"` 都按标题读出，不带编号）、`packages/views/router/owner-todo-message.test.tsx`（对话里显示「prod 换镜像：选了 A（测试：批准）」，旧消息里的编号不显示，英文「Merge?: chose B」）、`server/internal/agentrouter/owner_todo_rules_test.go`（回合说明写着对 Owner 称「待办」、不用编号、已定决定不报条目号）、`server/cmd/multica/cmd_todo_fork_test.go`（guide 两节写着同样的规则，例子里不再有「第 3 张」「号卡」）。

M-795：`server/internal/agentrouter/owner_todo_note_db_test.go`（补充说明按原样（前后空白、换行）随选择写入、窗口内智能体看不到、撤销后删掉、重新点选不带旧的、settle 后智能体读得到、ack 后保留；自写答案没内容或只有空白被拒、超长被拒、旧版本被拒、有内容时成功；自写答案的键长于选项键上限，写卡时用它当选项键被拒；`TestOwnerTodoOptionsNamedOtherStayOptions`：选项键叫 `_other`、`other` 的卡照常写出，不写话选 `_other` 就是这个选项；迭代后跟着卡走）、`server/internal/handler/agent_router_owner_todo_note_test.go`（真实接口：带补充说明点选，窗口内智能体看到 `settling` 不带话，交出后决定消息带 `note "…"` 和对应指令，智能体读到 `owner_note`；自写答案不带或只带空白 400、卡仍未结，带内容时消息是 `own answer "…"`；撤销后不发消息、表里没有这一行；不写时消息和以前逐字相同）、`server/internal/handler/agent_router_owner_todo_test.go`（`TestOwnerTodoDecisionMessageCarriesTheOwnersWords`：三种格式，引号、箭头、换行、开头缩进留在 JSON 字符串里）、`server/cmd/multica/cmd_todo_fork_test.go`（OWNER NOTE 一列、`other (own answer)`，guide 的「Owner 写的话」）、迁移往返测试和工作区删除清单、`packages/core/router/owner-todo-message.test.ts`（两种新格式的解析，别的指令不认）、`packages/core/router/owner-todo.test.tsx`（请求按原样带 `note`（缩进、换行都在），空白不带，读回 `owner_note`，旧服务端读成 null）、`packages/views/router/owner-todo-bar.test.tsx`（整张卡和每一行都有输入框，写的话按原样随点的选项发出、空白不发；「其他」排在选项最后，没写不提交、提示并聚焦，写了发自写答案；行展开后输入框里的字还在；审查 R1：卡改了版本后输入框是空的、旧的话不随新版本发出，同一版本撤销后字还在；撤销窗口里、等处理的一行显示补充说明和自己写的答案；归档 chat 没有输入框和「其他」）、`packages/views/router/owner-todo-message.test.tsx`（对话里补充说明在下一行，自己写的答案一行显示，英文指令不显示）。输入框的高度、窄屏排版要上线后在真实页面上（电脑和手机宽度）核对。

M-733：`server/internal/handler/chat_owner_todo_badge_fork_test.go`（三张卡时列表带 3；选定一张、撤回一张各减一，已决定未确认的不算；归档的对话仍带卡数；`owner_todo_all` 关闭、没有未结卡时不带字段）、`packages/core/chat/owner-todo-badge.test.ts`（红标数字和圆点、正在看的对话、归档、总数，没有未结卡时和 `countUnreadChatMessages` 一致；字段格式不对时丢掉字段不丢行）、`packages/views/chat/components/chat-thread-list.test.tsx`（正在看的对话仍显示卡数、别的对话显示卡数而不是未读数、没有卡时照旧清掉）、`packages/views/chat/components/chat-bar.test.tsx`（智能体在跑时标签上仍有卡数；只有未结卡的对话也有标签）、`packages/core/realtime/use-realtime-sync-ws-instance.test.tsx`（`chat:owner_todo` 让对话列表重新读取；别的标签页恢复归档后，这一行直接带着卡数显示，不重新读列表）。

M-794：`server/internal/agentrouter/owner_todo_round_test.go`（一轮的 `submission_id` 只看 chat 和开始时间，与时区无关，换一轮、换 chat 都不同，也不同于单张卡的占用；余下的卡的 `submission_id` 和卡的先后无关，换一组卡、换一轮都不同）、`server/internal/handler/agent_router_owner_todo_round_test.go`（多条消息的格式；连着选三条，第一条的 `decided_at` 就是一轮的开始，后两条各有自己的 `decided_at`、记的是同一轮、能撤销的时间不超过第一条；撤销其中一条；窗口内定时器提前跑不发消息；窗口结束后再选的开始下一轮；两轮都到期时交出第一轮只发一条消息，含前两条的 id、选项、版本和 `ack` 命令，不含撤销的和下一轮的，最多起一轮；再交出不多发，扫描把下一轮单独发出、格式和以前一样；三条各自 `ack`，撤销的那条仍未结；两路并发交出、第一路只标记了一张卡时，第二路的正文和回执不同，读回原消息，不再写消息，另一张卡标记成同一条消息；占到的卡不在这一轮的消息里时单独发一条，没标记就停了、再交出也不多发，两张卡各标记成自己的消息；撤销后在这一轮里重选同一个选项、再重选别的选项，每次都有新的 `decided_at`、仍在同一轮，迟到的撤销前一次被拒、卡上的选择不变，撤销这一次成功；一轮还剩 1.5 秒时加入、撤销，这一轮结束后再选，开始新的一轮，迟到的撤销被拒，第一轮只发第一张卡；上线前选的（没有轮次记录、`decided_at` 末尾是 9999 微秒）撤销时间照旧是自己的 7 到 8 秒，这时新选的加入它那一轮，窗口没到不发，照旧能撤销；一轮全部撤销时什么都不发）、`server/internal/agentrouter/owner_todo_test.go`（回合说明写着一起选的合成一条消息）、`server/cmd/multica/cmd_todo_fork_test.go`（guide 写着合成消息的第一行和逐条 `ack`）、`server/internal/migrations/router_tables_migration_test.go`（9035 的 up/down 往返、建在 DO 块里）、`server/internal/handler/workspace_delete_manifest_test.go`（新表随工作区删除）、`packages/core/router/owner-todo-message.test.ts`（合成消息按先后读出每条，单条读成一条，合成消息不会被当成单条，条数不对、行格式不对、重复、多余文字都不认）、`packages/views/router/owner-todo-message.test.tsx`（一个气泡：「你一次决定了 2 条待办」和每条一行，不显示英文指令）。

M-1093：`packages/views/router/owner-todo-bar.test.tsx`（多张时第一张整张显示、没有收起按钮，展开其余一张时第一张不收回、其余之间只展开一张；第一张选定或撤回后下一张展开，撤销后恢复；在这里点选后撤销按钮滚动到看得见的位置，别处点选的不滚动；桌面端和不是 Super Agent 的 chat 仍然每张一行、不滚动；写到一半的补充说明、焦点和光标在行和整张之间切换时保留；归档的 chat 只读；全屏时每张整张）。上线后在真实页面核对（单测没有布局）：电脑和手机宽度下，区域到高度上限时能滚动到其余几张，输入框不被挤出屏幕。

端到端（真实 chat 里点选、叫醒、迭代后在新 chat 看到待办条、打字回复后代记）要部署并打开开关后观察。
