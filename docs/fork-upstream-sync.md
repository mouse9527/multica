# 同步上游时 fork 侧要注意的钩子

本文件属于 `mouse9527/multica` fork（上游没有）。这里记录同步上游时 fork 侧的钩子：上游新加了某个文件或接口，fork 要在同步 PR 里补的 fork 文件，以及历次同步里文本合并不报、但语义会断的地方。

做法：从 fork `main` 切同步分支，`git merge --no-ff upstream/main`，保留合并提交（2026-11-12 #78 起）。合并提交里只解决冲突，语义修复各自单独提交。

## 私有项目路由登记（M-166，M-277 已接上）

上游 `server/cmd/server/private_project_routes_test.go`（`TestEveryRouteByProjectObjectIDHidesPrivateProjects`）遍历全部路由，要求每个路由参数都登记过——**包括它不探测的路由**：参数没登记就先报错，不看「不探测」名单。fork 的登记写在 `server/cmd/server/fork_private_project_routes_test.go`，不进上游的表，由 `server/cmd/server/fork_private_project_routes_hook_test.go` 的 `init` 合并进去：

- `forkRouteParamsOutsideProjects` → `routeParamsOutsideProjects`：不在项目内的对象。`subscriptions/{id}`（Super Agent 订阅是工作区级对象，`issue_tree` 范围可以跨多个项目；它触达的 issue 和事件对项目外的调用者按 issue 过滤掉，`TestRouterSubscriptionFiltersPrivateProjects`），以及 MCP OAuth 的 `mcp-oauth/{name}`、`mcp-oauth/{serverId}`。上游已有的键（`agents/{id}`、`workspaces/{id}`）以上游为准，钩子不覆盖。
- `forkIssueRouteParams` → `projectScopedRouteParams`：指向 issue 的参数，解析成探测夹具里的 issue。现在只有 Evolution 的 `proposals/{issueId}`。
- `forkPrivateProjectRoutesNotProbed` → `privateProjectRoutesNotProbed`：带项目内参数、但上游探测判断不了的路由。上游的探测路由不开功能开关，`/api/router`、`/api/evolution` 全部 404，项目成员那一侧的对照必然失败；分别由 `TestRouterIssueCoveringHidesPrivateProjects`、`TestEvolutionProposalInPrivateProject` 在开着开关时做同样的探测。

`TestForkPrivateProjectRouteRegistrations` 按上游同样的规则检查 fork 路由：每个参数要么在 fork 表里、要么上游已登记；带项目内参数的 fork 路由必须列为「不探测」；每条登记都还在用。包级变量在所有 `init` 之前初始化，所以钩子改到的是上游已经建好的表；上游文件一行不改。上游如果改了这几个表的名字或类型，按新名字改钩子文件即可。

## `pkg/remotemcp` 的内网 origin 放行（M-230）

上游文件 `server/pkg/remotemcp/client.go` 里有两处 fork 钩子（#184 加的），都标着 `Modified for the mouse9527/multica fork (M-230)`：

- `ValidatePublicHTTPSEndpoint`：HTTPS、userinfo、query、fragment 的检查之后，localhost 和公网地址的检查之前，`originAllowedByContext(ctx, endpoint)` 为真（并且 `allowedHosts` 为空或包含这个 host）就直接返回。
- `NewSecureHTTPClient` 的 `DialContext`：拒绝非公网地址的条件里多一个 `!originAllowedByContext(ctx, endpoint)`。

其余代码在 fork 文件 `server/pkg/remotemcp/allowed_origins_fork.go`（`AllowedOrigins`、`WithAllowedOrigins`、`originAllowedByContext`）。放行名单只放在 context 里传递，目前只有 `server/internal/mcpoauth` 的 `withAllowedOrigins` 会挂上它（环境变量 `MULTICA_MCP_OAUTH_ALLOWED_ORIGINS`）；OAuth 条目列工具也经过它，M-1096），Plugin 发现和 daemon broker 不受影响。

同步时：上游改了这两个函数，文本冲突会落在这两处。解冲突时要保证：放行只跳过「地址必须是公网」这一条，HTTPS、证书校验、主机钉住、不跟随重定向、不走代理都照旧；拨号器仍对每个候选地址逐个判断。上游如果把这些检查挪到别的函数或文件，钩子要跟着搬过去，这种情况文本合并可能不报冲突，这时 `allowed_origins_fork_test.go` 里的 `TestValidatePublicHTTPSEndpointHonorsContextOrigins`、`TestSecureClientDialHonorsContextOrigins` 会先失败。

## 2026-11-25 同步（M-277）

合并基 `cd969f848`（M-131），上游 `1fda78b0d`。

**文本冲突 8 个文件，每个一处，都在 fork 钩子上**：

| 文件 | 解法 |
|---|---|
| `server/go.mod`、`go.sum` | fork 的 `golang.org/x/crypto`（密码登录）和上游新加的 `golang.org/x/image` 并存 |
| `server/internal/handler/handler.go` | import 并存（fork `passwordauth`，上游 `projectaccess`） |
| `server/internal/daemon/client.go` | 能力列表并存：上游 `DaemonCapabilityDocCommentV1`，fork `DaemonCapabilityMCPOAuthProxyV1` |
| `server/cmd/multica/cmd_daemon.go` | 保留 fork 的 `logsToTerminal` 判断（launchd 下 stderr 是空设备时写 daemon.log），终端分支改用上游带日志级别的 `NewWriterLoggerDefault` |
| `server/internal/service/delegated_failure_recovery_settled_test.go` | 取上游：触发器改在隔离数据库里建，fork 用 `testutil.ExecDDL` 做的清理不再需要 |
| `server/pkg/db/generated/models.go` | 两个新 struct 按 sqlc 的表名顺序并存（fork `CommentExternal`，上游 `CommentIdempotencyReceipt`）；CI 的 `sqlc-check` 确认与重新生成一致 |
| `packages/views/issues/components/issue-detail.tsx` | 上游把侧栏「详情」段换成一行创建信息页脚（已含「代为」），fork 的 Super Agent 行移到属性网格里 Evolution 行的后面 |

**文本合并不报、需要单独修的**：

- **`mcpoauth` 刷新失败的判定**：上游 #11162 让 `pkg/remotemcp` 把令牌端点的非 2xx 答复报成 `*remotemcp.OAuthError`，文本带上错误码（`HTTP 400: invalid_grant`）。fork 原来按 `HTTP 400` / `HTTP 401` 文本匹配，会把被拒的刷新当成暂时错误、永远不提示重连。现在用 `errors.As` 和 `Rejected()`；`TestTokenEndpointRejectionNeedsReconnect` 用真实的 OAuth 错误体验证。以后 fork 依赖 `remotemcp` 的行为时只用它导出的类型，不匹配错误文本。
- **lean brief（M-259）**：`runtime_config_lean.go` 是上游 brief 的手写精简版，上游每改一次 `runtime_config_sections.go` 就要跟一次。这次补了 `issue edit-description` 与 `--description-base-revision`、docs 命令与 doc 提及链接、doc 讨论任务、项目 workflow 状态映射规则、开头并行读取、Background Task Safety 的 chat wakeup 和 antigravity 分支。标题防漂移测试只看得到标题，段内新增规则要对着 `git diff <合并基> upstream/main -- server/internal/daemon/execenv/runtime_config_sections.go` 逐条看。
- **私有项目路由登记**：见上一节，Evolution 的 `proposals/{issueId}` 原先只列在「不探测」里，在上游测试下会失败，补进 `forkIssueRouteParams`。

- **上游 main 自己红的测试**：`packages/views/agents/components/agent-detail-inspector.description.test.tsx` 的「saves 128 emoji」期望自动保存同时发 `name`，但 #11495 之后只发改过的字段（上游 main 的 CI 在 `6d54300f3`、`4c6c33f78` 上也是这条红）。fork 把期望改成只有 `description`；上游修了以后，下次同步取上游的版本即可。
- **fork 的事件发布绕过了上游的脱敏**：上游在 `handler.publish` 里去掉指向私有项目的阻塞项，fork 的 `publishWithActorTask`（M-193）直接 `Bus.Publish`，UpdateIssue 和 BatchUpdateIssues 的 `issue:updated` 会带出私有阻塞项。现在同样脱敏，`TestPublishWithActorTaskRedactsLikePublish` 比对两者的输出。以后上游在 `publish` 里加处理，这个测试会先红。
- **接口签名变化**：`mergeRuntimeAndAgentMcpConfig` 多了 `cliVersion`（fork 的 OAuth MCP 挂载跟着传）；`paths.issueDetail` 改收 `IssueRouteRef`（Evolution 运行列表、Super Agent 看板链接改用 `useIssueRouteRef`）；上游新加了 `renderHelp`，fork 的 CLI 帮助测试辅助函数改名 `renderRouterHelp`。
- **上游的文案规范测试**对 fork 的 locale 生效：en 和 zh-Hans 用 ASCII 省略号，zh-Hans 用直引号、`skill` 不译。
- **上游的「操作触发智能体即归档」**（`auto_archive_on_agent_trigger`，默认开）会在 owner 自己改派时先归档 owner 的条目；`TestInboxResolveThroughBatchUpdate` 关掉这项偏好，只测 Super Agent 的 resolver。

**看过、不用改的**：

- 上游新的 inbox 类型 `doc_comment`、`doc_mentioned`、`app_tool_calls_quota_exceeded` 不带 issue，Super Agent 的 hold（`agentrouter/hold.go`）从不接；`blockers_done` 带 issue，和已有的 `children_done` 一样按影子模式记录。inbox 规则（`agentrouter/inbox_rules.go`）对未命中的类型判给 owner，新类型不会被误判为「规则处理」。
- 上游迁移 685–754 与 fork 的 9000 段不冲突，也没有改 fork 的表。

## 2026-11-30 同步（M-343）

合并基 `1fda78b0d`（M-277），上游 `78fb71705`，58 个提交。

**文本冲突 6 个文件**：

| 文件 | 解法 |
|---|---|
| `Dockerfile` | fork 的 `reset_password` 与上游新加的 `agent_secrets`、`rekey_secrets` 并存 |
| `server/internal/events/bus.go` | fork 的 `ActorTaskID` 与上游的 `ToolDetailsRestricted`、`ToolDetailReaders` 并存 |
| `server/cmd/server/router.go` | 取上游给 owner/admin 组写接口加的 `RequireHumanActor`；fork 的 `/cross-read-grants` 保留（`MountCrossWorkspaceReadGrants` 本来就要求人类操作） |
| `server/internal/handler/agent.go`、`workspace_mcp_api.go` | fork 的 OAuth 条目校验对明文配置做，然后走上游的加密写入 |
| `packages/views/auth/login-page.tsx` | 上游的 CLI 授权卡片、`accessNotAllowed` 与 fork 的密码登录钩子并存 |

**文本合并不报、需要单独修的**：

- **OAuth MCP 读加密列**：见上一节 `agent_secrets.go`。不修的话，一旦配置数据密钥，每次保存智能体的 `mcp_config` 都会删光它的 OAuth 连接，列表和 claim 也看不到智能体自己的 OAuth 条目。
- **密码登录的 CLI 授权**：上游 MUL-10288 要求验证码登录后先确认回调主机再把 token 交给 CLI；`usePasswordLogin` 改为通过 `onCliToken` 把 token 交回登录页，进入同一个确认步骤。
- **密码登录与 `ACCESS_ALLOWED_EMAILS`**：上游在发码、验码、Google 登录前都检查名单，fork 的 `/auth/password-login` 原来不查。现在密码核对通过后检查，名单外返回 403 `access_not_allowed`。
- **lean brief**：上游把「`--status todo` 立即开始」改成「等它依赖的阶段和 `--blocked-by` 完成后开始」，`runtime_config_lean.go` 跟着改。另外上游新加的 `internal/daemon/reply_post_guard_test.go`（`TestNoHandWrittenReplyPost`）禁止 `reply_instructions.go` 以外的文件手写 `&& rm ./reply.md`，lean brief 的 `## Comment Formatting` 改用同包的 `gatedReplyPost` 生成发帖加清理命令（Windows 上同时给 PowerShell 和 Git Bash 两种写法）。以后 lean brief 里凡是给出发帖命令，都走这个函数。
- **sqlc**：`fork_run_dedup.sql` 的 `RETURNING b.*` 展开后要带上上游迁移 756 给 `agent_task_queue` 加的两列。
- **接口签名变化**：`canUseRuntimeForAgent` 改成 Handler 方法 `h.canUseRuntimeForAgent(r, member, runtime)`，智能体运行还要运行背后每个人都同意使用该运行时（Evolution 启用跟着改）；`buildRuntimeMCPOverlay` 多返回一个 error（覆盖层无法加密时），Super Agent 的 chat 入队和上游一样让入队失败。

**看过、不用改的**：

- **任务令牌按最低角色执行**（MUL-10311，`TaskRun`）：fork 的跨工作区只读钩子在 `mat_` 分支里先于 `TaskRun` 返回。只读身份的 `X-Actor-Source` 是 `cross_ws_reader`、`X-User-ID` 是授权 id，合成成员角色排在最低，`requestIsUser`、`CapMachineRole`、`canViewAgentSecrets` 都不会把它当成某个人或更高角色。
- **M-237**（401/503 拆分）只在 `middleware/auth.go` 的 `mat_` 和 PAT 分支，上游改名的 `rejectDeniedUser` 不影响它；M-325 的 `WorkflowHandoff` 一行仍在 agent 分支。
- **运行日志工具详情可见性**（`ToolDetailsRestricted`）：fork 不自己发布或转发 `task:message`；`api_retry` 行是 `error` 类型，不含工具输入输出。
- **移除成员时停掉其资产**（#11662）：Super Agent 订阅绑定的是智能体，上游会归档该成员拥有的智能体。成员离开后，他在 OAuth MCP 里存的连接令牌不再被用到，但没有删除；这是 fork 原有的空缺，不是这次同步引入的。
- **部署前提**（交部署任务，不在本任务改）：`APP_ENV` 不是 `development`/`dev`/`local`/`test` 时，`JWT_SECRET` 为空或是已知弱值会让服务**拒绝启动**；Linux 上进程加固（关 core dump、`PR_SET_DUMPABLE`）失败也会拒绝启动，唯一的退路是设 `MULTICA_ALLOW_PROCESS_DUMP=true`，代价是放弃这层保护；上游的 `MULTICA_<NAME>_SECRET_KEY_PREVIOUS` 轮换**不覆盖** fork 的 `MULTICA_MCP_OAUTH_SECRET_KEY`（`mcpOAuthBox` 只读当前密钥，`rekey_secrets` 也不处理它），换这个密钥仍会让已有 OAuth 连接和 client secret 读不出来。
- **迁移**：上游 756–761 都有 down，与 fork 的 9000 段不冲突，也不改 fork 的表。759、760 在还有加密值时拒绝回滚。
- **路由**：上游只新增 `DELETE /api/tasks/{taskId}/messages`，其余是加 `RequireHumanActor` 的重排，路径不变；跨工作区只读白名单默认拒绝，不受影响。
- **上游删掉的 291 个 locale key**：fork 前端没有引用。

## 2026-12-03 同步（M-459）

合并基 `78fb71705`（M-343），上游 `6db5101ff`（含 v0.14.0），82 个提交。

**文本冲突 4 个文件**：

| 文件 | 解法 |
|---|---|
| `packages/views/issues/components/inline-comment-run.tsx` | 上游的「工具详情已隐藏」（`callDetailsHidden`）与 fork 的 API 重试行（M-316，`isAPIRetryEvent`）并存 |
| `server/cmd/server/router.go` | 保留 fork 的 `WithCrossWorkspaceRead`（M-307）；`Auth` 用上游去掉 cloud PAT 校验器后的签名（#11872） |
| `server/internal/featureflags/keys.go` | 上游的 `docsCompat` 与 fork 的前端开关并存 |
| `server/internal/middleware/auth.go` | 取上游：`mat_` 和 `mul_` 分支的 401/503 拆分由上游自己实现（#9999、#11964），fork M-237 的 `rejectTokenLookupError` 调用去掉 |

**令牌查库失败的处理只留一份**：

- `Auth`（`mat_`、`mul_`）用上游实现，删掉 fork 的 `token_lookup_fork.go` 和它的测试。理由：上游已经做了同样的区分，上游文件里不再需要 fork 钩子；上游的 `TestAuth_PATLookupErrors`、`TestAuth_TaskTokenLookupFailure` 覆盖这个行为。行为对照：查不到 → 401，响应体仍是 `{"error":"invalid token"}`；其他查库错误 → 503；`mat_` 分支客户端取消 → 499（上游新增，fork 原来是 503）；`mul_` 分支客户端取消仍是 503，和 fork 原来一样。503 的响应体从 fork 的 `auth backend unavailable` 变成上游的 `task token lookup unavailable` / `pat lookup unavailable`；CLI 和 daemon 只看状态码，不看响应体。
- `DaemonAuth`（`mdt_`、`mul_`）上游仍然一律 401，所以 M-244 的 `rejectDaemonTokenLookupError` 保留（401 / 503 / 499 不变），常量 `errAuthBackendUnavailable` 挪到 `daemon_token_lookup_fork.go`（跨工作区只读钩子也用它）。
- #11900（领取任务时查智能体出错不再一律报 agent not found）只改日志文案，fork 没有代码依赖这段文字。

**文本合并不报、需要单独修的**：

- **同包同名声明**（文本合并不报，编译才报）：上游在 `middleware/ratelimit.go` 新增了导出的 `ClientIP(r, trustedProxies)`，函数体和 fork 给密码登录加的 `client_ip_fork.go` 一模一样，删掉 fork 文件，`passwordauth` 改用上游的同名函数（调用不变）。`daemon_auth.go` 里上游原本用 `errors.Is` 判客户端取消，fork 的 M-244 钩子替掉了那段，`errors` 导入随之删掉。删 `token_lookup_fork_test.go` 时，它定义的测试桩 `failingDBTX` / `failingRow` 挪进仍在用它的 `daemon_token_lookup_fork_test.go`。以后同步先在 CI 看编译结果；本机不能编译时，至少按包检查同名顶层声明和失去引用的 import。
- **上游新测试 `TestRootHelpListsEveryCommand`**：根命令帮助只列有 `GroupID` 的命令，fork 的 `notify` 没设，补成 `groupCore`（在 fork 文件 `cmd_router_dispatch.go` 里设，和 `router`、`evolution` 一样不动 `main.go`）。以后 fork 新加顶层命令都要设 `GroupID`。
- **`mcn_` 云端令牌移除**（#11872）：`auth.CloudPATPrefix`、`cloud_pat` 来源、`Auth`/`DaemonAuth` 的第三个参数都没了。fork 跟着改：密码登录路由的 `Auth` 调用、`AuthenticatedBySession` 的前缀表（`mcn_` 令牌本来也过不了 JWT 形状检查）、几个 fork 测试的调用签名；Evolution 应用测试里模拟 `cloud_pat` 来源的一段删掉（`Auth` 已经不会写出这个来源，`isMachineCredentialActor` 也不再认它）。OAuth MCP 测试里的 `mcn_` / `cloud_pat` 请求没有会话 JWT，仍然被 403，保留。
- **lean brief**：上游新增 `## Shell Safety` 段（MUL-10466），把 stderr、Git 身份、stash 三条规则移出 Available Commands（quick-create 只保留 stderr 那条）；整段替换描述要带 `--description-base-revision` 的规则挪到 `issue update` 那一行（MUL-10469）；`in_review` 不再说会推进阶段（MUL-10465）；`--status todo` 的子任务要等依赖完成或关闭才开始。lean 版逐条跟上，`TestLeanBriefFollowsUpstreamSync1203` 检查这些段内规则。关闭/重复的规则（MUL-10467）lean 用的是共享常量，自动跟上：有状态图时两边都走共享的 `writeIssueStatusRulesForStatusMap`，输出 `issueStatusClosedRuleStatusMap`；没有项目 workflow 时两边都输出 `issueStatusClosedRule`。`TestLeanBriefFollowsUpstreamStatusRules` 原来在状态图场景期望旧规则，已改成期望状态图版本。
- **Antigravity 不再走 lean**：上游 MUL-10124 把 Antigravity 的 brief 拆成 `.agents/rules/` 下的规则文件，`InjectRuntimeConfig` 直接用上游装配器，不经过 `buildMetaSkillContent` 的 lean 钩子。名单里的 Antigravity 智能体拿到上游 brief，`TestLeanBriefDoesNotReachAntigravityRuleFiles` 固定这一点；lean 版 Background Task Safety 原来给 Antigravity 留的分支已经走不到，删掉。
- **上游新增 pt-BR**（#11623）：locale 一致性测试和 `LocaleResources` 要求每种语言都有全部命名空间，补了 fork 的 `router`、`passwordauth`、`evolution`、`mcpoauth` 四个命名空间和 `agents.transcript.kind_retry`（M-316）的 pt-BR 文案，注册方式同 `es.ts`。以后 fork 加 locale key，pt-BR 也要加。

**看过、不用改的**：

- **迁移 762**：只用 `CREATE OR REPLACE VIEW` 改 `effective_issue_blocker` 视图：同级子任务之间，阶段已经排好先后的手工阻塞边，按 `stage` 显示（不再作为可删除的手工边）；视图返回的 (issue, blocker) 对不变。不改表、不动存量数据。down 还原成 746 的定义。
- **迁移 763**：新建表 `workspace_object_purge`，不改已有表。只有删除工作区的事务会写这张表（`RecordWorkspaceObjectPurge`），提交后立即清一遍对象存储里 `workspaces/<workspace_id>/` 前缀，一小时后再清一遍，然后删行；服务启动的 `WorkspaceObjectPurger` 每分钟只处理表里已有的行（重试失败、接管过期租约）。所以它只会删已删除工作区的对象，不会在启动或定时任务里碰到现存工作区。#11956 删掉了处理历史遗留前缀的一次性命令，这次同步不带这个命令。down 是 `DROP TABLE`。编号与 fork 9000–9030 不冲突。
- **Docs 全面开放**（#11882）：`docs_v1` 开关删了，Docs 对所有人可用，brief 里会出现 `multica doc` 命令和 doc 提及（lean 版同样跟着 `DocsEnabled`）。fork 没有引用 `DocsV1Enabled`。
- **collab 回调换端口**（#11904）：配置了 `COLLAB_SECRET` 时，后端另起一个监听（默认 `:8096`，`COLLAB_CALLBACK_ADDR`）给 collab 服务读写文档，collab 的 `MULTICA_API_URL` 要指向这个端口；`COLLAB_MAX_SOCKETS_PER_CLIENT` 默认 100。没开 collab 时不起这个监听。交部署任务确认。
- **访客上限**（#11909）：`guest_count` 门限只由 Cloud 下发，没有时为 `off`，自建实例行为不变。
- **计费试用界面**（#11916）：在默认关闭的 `billing_workspace_subscriptions` 后面，自建实例不显示。
- **任务消息异步提交**（#11961）：只关这条语句的 `synchronous_commit`，影响的是崩溃时的持久性，不影响可见性；fork 的 chat 迭代按 `task_message` 计数不受影响。
- **内容过滤**（#11982）：新增失败原因 `provider_content_filter`，fork 的 Claude API 重试放弃前缀（M-312）不含这个字段，不冲突。
- **fork 钩子位置**：`forkPrepareHandoffRun`、`WorkflowHandoff`、`forkSupersedeForComment`、`forkFoldCoveredRuns`、`forkAutoIterateChat`、`forkChatIterationClaim` 都还在原位，上下文顺序没变。

## 2026-12-08 同步（M-644）

合并基 `6db5101ff`（M-459），上游 `4f53a9e1e`（含 v0.14.1），67 个提交。

**文本冲突 6 个文件**：

| 文件 | 解法 |
|---|---|
| `Dockerfile` | 取上游的单次 `go build`（BuildKit 缓存挂载），fork 的 `./cmd/reset_password` 加进同一条命令 |
| `packages/core/package.json` | fork 的 `./passwordauth` 与上游的 `./account-deletion` 导出并存 |
| `packages/views/chat/chat-page.tsx` | fork 的 `chatIteratedBanner`（M-473）与上游的 `IssuePeekHost`、`ChatPeekScope` 导入并存 |
| `packages/views/settings/components/account-tab.tsx` | fork 的 `PasswordSettingsSection` 在前，上游的「删除账号」危险区在后 |
| `server/cmd/server/main.go` | 上游的账号删除清理任务与 fork 的 `agentrouter.Register`、`evolution.Register` 并存 |
| `server/internal/handler/workspace.go` | import 并存；上游把删除工作区抽成 `deleteWorkspaceDataTimed(ctx, wsID, …)`（账号删除也走它），fork 的五步删除参数从 `requester.WorkspaceID` 改成 `wsID` |

**文本合并不报、需要单独修的**：

- **#12205 删掉了没人用的 sqlc 查询**：其中 `GetWorkspaceMcpServer` fork 的 OAuth MCP 还在用（`mcp_oauth.go`、`mcp_oauth_client.go`、`workspace_mcp_config.go`），放回 fork 文件 `server/pkg/db/queries/fork_workspace_mcp.sql`。其余被删的查询、函数、TS 导出、i18n key、依赖和图片 fork 都没有引用。以后上游再清理死代码，fork 用到的查询一律放进 `fork_*.sql`。
- **sqlc**：迁移 769 给 `agent_task_queue` 加了 `first_dispatched_at`，`fork_run_dedup.sql` 的 `RETURNING b.*` 展开要带上（同 M-343 的 756）。
- **账号删除（#12010 及后续，迁移 764–778）**：上游删号不删 `"user"` 行，改成墓碑（`deleted_at`、邮箱换成 `deleted-<id>@deleted.invalid`），个人数据只删 `DeletePersonalDataByUser` 里写死的表；fork 表都没有外键，不会挡住删号，但会留下密码哈希和 OAuth 令牌。`accountDeletionPersonalData` 在 `DeletePersonalDataByUser` 之后加一行钩子 `h.forkDeleteAccountData`（fork 文件 `handler/account_deletion_fork.go`），删 `user_credential`（`passwordauth.DeleteAccountData`）和这个人在所有工作区的 `mcp_oauth_connection`、`mcp_oauth_state`（`mcpoauth.DeleteAccountData`）；`mcp_oauth_client` 是条目级的 client secret，保留。可重复执行，失败时随上游的退避重试。`TestAccountDeletionRemovesForkSecrets` 覆盖。以后 fork 加按用户存的表，要加进这个钩子。只有这个人独占的工作区走 `deleteWorkspaceDataTimed`，fork 的工作区删除步骤照常执行。
- **密码登录与已删除账号**：上游的 `issueJWT` 拒绝已删除账号（`auth.ErrAccountDeleted`），每个请求的 `rejectDeniedUser` 也拒绝。fork 的密码登录在查到用户后把已删除账号当成不存在的邮箱（同样做一次哈希，同样答 401，不清零失败计数，也不先于 `ACCESS_ALLOWED_EMAILS` 名单暴露「密码正确」）；handler 里 `ErrAccountDeleted` 兜底答 401；`reset_password` 对已删除账号报找不到用户。`TestDeletedAccountHasNoPassword` 覆盖。
- **Evolution 的评论事件**：上游给评论 API 的返回加了置顶三列（`pinned_at`、`pinned_by_type`、`pinned_by_id`，#12085）。fork 的 `evolution/apply.go` 里 `commentEventPayload` 是手写的评论 API 形状（M-229），文本合并不会报，要跟着补上；`TestEvolutionApplyCommentEventIsAFullComment` 拿 `commentToResponse` 的键集做比对，漏了就会红。以后上游再给评论响应加字段，这里同样要补。
- **账号检查里的客户端取消**：上游在 `rejectDeniedUser` 开头加的账号状态检查（以及原有的访问名单检查）会读库，凭据已经验证通过（任务令牌、PAT、daemon 令牌已查到，或 JWT 验签通过）之后客户端取消，上游答 503。fork 在两处 503 之前各加一行 `writeClientClosedIfCancelled`（fork 文件 `middleware/account_check_cancel_fork.go`），和 M-244 的令牌查询一样答 499；其他读库失败仍是 503。`TestRejectDeniedUser_CancelledAfterCredential`、`TestAuth_CancelledDuringAccountStateRead`、`TestDaemonAuth_CancelledAfterTokenLookup` 覆盖。上游以后在 `rejectDeniedUser` 里加别的读库检查，同样补这一行。
- **回滚与删号**：删号事务里已经删掉这个人的 PAT、任务令牌和 daemon 令牌，只有 JWT 是无状态的。旧镜像不看 `deleted_at`，回滚后被删账号未过期的 JWT（`AUTH_TOKEN_TTL`，默认 30 天）会重新可用；fork 旧版的密码登录也会接受清理前还留着的密码；旧镜像也不看 `workspace.deletion_pending_at`，会让人加入即将被删的工作区。这些数据只有新版 server 进程会写（删号请求和清理任务都在 server 里），所以回滚只能先停后起，不能滚动切换：先停掉全部新版实例，再在主库做最终检查。有进行中的删号（`account_deletion.status = 'running'`）或带 `deletion_pending_at` 的工作区时，不回滚，只向前修复。只有已完成的删号时，不执行 764–768 的 down，先删掉残留的 `user_credential`；如果最后一次删号距今不到 `AUTH_TOKEN_TTL`，回滚必须同时轮换 `JWT_SECRET`（所有人重新登录，属于 Secret 变更，要 Owner 授权），拿不到授权就向前修复。全部为零才执行 782→764 的 down。具体步骤和 SQL 写在 PR #246 的回滚一节。
- **lean brief**：Available Commands 的 docs 行跟上游改成「读和维护已有文档（SSOT）」，去掉 `create`，只在明确要求时 `doc create` / `doc folder create`（MUL-10692）；issue 的 `## Output` 末尾调用共享的 `writeDocsBoundary`（Docs 开启时的 SSOT 边界，措辞自动跟随上游）；Workflow 第 1 步加 `pinned_comments` 和 `issue comment pin`（MUL-10636）。#12152 去掉的 `<name>.md` 附件说法 lean 本来没有。`TestLeanBriefFollowsUpstreamSync1208` 检查这些段内规则；`TestLeanBriefByteComparison` 加了 Docs 开启的 issue 场景。

**看过、不用改的**：

- **认证**：上游对 `middleware/` 的改动只有 `rejectDeniedUser` 开头的已删除账号检查（查账号状态失败一律 503）。`Auth` 的 `mat_`（401 `{"error":"invalid token"}` / 503 / 499）、`mul_`（401 / 503），`DaemonAuth` 的 fork `rejectDaemonTokenLookupError`（401 / 503 / 499）都不变；`serveCrossWorkspaceRead` 仍在 `checkTaskTokenWorkspaceTarget` 之前。#9999、#11964 在上次的合并基里已有，这次没有新差异。
- **排队运行改派**（#12198）：走 `ReassignQueuedIssueTask`，不经过 fork 的任何去重钩子；源任务的取消和 `ForkFoldCoveredQueuedRuns` 都带 `status='queued'` 条件，由行锁串行，后到的一方 409 或跳过。迁移 767 只加索引，769 只加可空列，没有新的任务状态。
- **Windows 自启动**（#12027）：只改 `enable` 成功后的 PATH 提示；fork 的 `windowsLoginRunCommand`、登录重试和 `Long` 说明都在，两段文案不重复。
- **65,536 字符上限**（#12073、#12116）：只在应用层（`internal/fieldlimit`），没有数据库约束。fork 直接写评论的只有 Evolution 的 `addComment`，内容有界（固定模板、最多 20 条证据）。chat 迭代写的是 `chat_message`，不受影响。
- **只读副本**（#12101、#12105、#12043）：`DATABASE_REPLICA_URL` 为空时一律走主库，环境变量名没变。fork 后端没调用改走副本的查询。已知局限：配了副本后，chat 迭代成功后前端立即重拉的会话列表走副本，副本延迟时界面可能停在旧 chat（迭代本身已成功）；不配副本时不存在。
- **#12097**（被点名的智能体全被拒时交给 squad leader）：兜底入队不经过 `forkSupersedeForComment`，以前这种情况不入队，不算回归。
- **fork 钩子位置**：M-230（上游只改了 `readSSEResponse` 和 `canonicalJSON` 改名）、M-280/M-325、M-295、M-307、M-353/M-473/M-498、M-564 的钩子都在原位；前端 `chatIteratedBanner` 被包进上游新的 `conversationWithPeek`，`InlineCommentRun` 仍由新的 `process-activity-block.tsx` 渲染，M-316 的重试行仍生效。
- **新 env、开关、启动前提**：没有新的环境变量或 featureflags key（只删了 `TriageV1`）。长评论自动折叠是用户偏好（默认关，设置 → 偏好），阅读模式始终可用。开了 collab（设置了 `COLLAB_SECRET`）的实例要**先升级 collab，再升级 API**：新 API 对超过 65,536 字符的存量文档在 collab 读取接口答 413（`handler/doc_collab.go`），只有新 collab（`apps/collab/src/documents.ts`）会把它转成 `content-too-large`，让页面退回不带实时协作的保存；旧 collab 不认这个 413，那段窗口里这些文档打不开实时会话。没开 collab 的实例不受影响。交部署任务核对。`Dockerfile` 用了 `RUN --mount=type=cache`，需要 BuildKit（fork 的镜像构建用 buildx；手工 `docker build` 要开 BuildKit）。
- **迁移 764–782**：都有 down，与 fork 的 9000 段不冲突，也不改 fork 的表。764 给 `verification_code` 加 NOT NULL DEFAULT 的 `purpose` 和 CHECK（存量行填 `login`），779–781 给 `comment` 加可空的置顶列和约束（781 单独 VALIDATE，存量行都是 NULL）。
- 上游新加的 `GET .../pinned-comments` 不在跨工作区只读白名单里（默认拒绝）。

## 2026-12-14 同步（M-898）

合并基 `4f53a9e1e`（M-644），上游 `21f0fdd36`（含 v0.14.3、v0.15.0、v0.15.1），266 个提交。合并提交 `609105c68` 只解决文本冲突，语义修复都是之后的单独提交。

**文本冲突 36 个文件**：

| 文件 | 解法 |
|---|---|
| `server/cmd/server/main.go` | fork 的 `agentrouter.Register`、`evolution.Register` 与上游的 `IssueNotifySweepJob`（MUL-10967）并存 |
| `server/internal/cli/update.go` | 保留 fork 的 `releaseRepoAPIPath()`（发布仓库可配置），取上游的 `Transport: DefaultTransport()`（`MULTICA_CA_BUNDLE`） |
| `server/internal/service/issue_trigger.go` | 上游在 agent 分支也设了 `WorkflowHandoff: in.EnteredHandoffStep`，取上游，fork 那一行（M-325）删掉 |
| `server/internal/daemon/repocache/cache.go` | 4 处，保留 fork 的后台构建（M-161）入口，上游的部分克隆和克隆串行化移进 fork 的构建路径（见下面语义修复） |
| `server/internal/testutil/ddl.go`、`ddl_test.go` | add/add：上游收了同一个 `ExecDDL`（签名相同，`lock_timeout` 100ms，40P01 也重试），取上游，fork 文件删除 |
| `server/internal/handler/{autopilot_subscriber,daemon_runtime_access,task_supplement,webhook_delivery,workspace_delete_fence,worktree_claim_gate}_test.go`、`server/internal/service/autopilot_quota_test.go` | fork 在这些测试里把 `DROP TRIGGER` 换成 `testutil.ExecDDL` 的行，上游改成了同样的写法，取上游 |
| `packages/views/auth/login-page.tsx` | 上游重排了登录卡片布局；fork 的密码登录（`passwordMode`、`PasswordLoginField`、切换按钮）和 OIDC 按钮放进上游的新布局 |
| `packages/views/chat/components/chat-message-list.tsx` | 上游把 `trace-event-presenter` 的导入改成多行，fork 的 `isAPIRetryEvent`（M-316）加进去 |
| `packages/views/chat/components/chat-window.tsx` | 取上游的 `Spinner` / `text-success` 图标，未读点保留 fork 的 `!hasOwnerTodos` 条件 |
| `packages/views/common/task-transcript/agent-transcript-dialog.tsx` | `stepFilterKey` 取上游的 `TranscriptStep`，加上上游的 `steer` 分支和 fork 的 `retry` 分支 |
| `packages/views/settings/components/preferences-tab.tsx`、`.test.tsx` | 上游 MUL-11006 撤掉了收件箱操作栏开关（`inbox/bar-store`），fork 只在这里有文案和计数；取上游，fork 的自启动行（M-752）保留，「仅此设备」计数 3 |
| `packages/views/locales/*/agents.json`（8 种语言） | fork 的 `kind_retry` 与上游的 `kind_steer` 并存 |
| `packages/views/locales/*/settings.json`（9 种语言） | 删除 `inbox_bar` 段（随上游撤掉） |

**文本合并不报、需要单独修的**：

- **`mcp_oauth_client` 表名撞车**（`47771dc7e`、`7f6d6ec84`）：上游 796 为公开 MCP 的 OAuth 授权服务器建了 `mcp_oauth_client`（动态注册的客户端），fork 的 9027（M-295）用同一个名字存 OAuth MCP 条目的预注册 client secret，形状不同，两边都是 `CREATE TABLE IF NOT EXISTS`。线上库先有 9027，796 会跳过，上游的客户端注册会失败。处理：
  - fork 的表改名 `mcp_oauth_entry_client`，代码（`mcpoauth/client.go`、`store.go` 的 `entryTables`）和测试跟着改；API 错误码 `mcp_oauth_client_secret_*` 不变。
  - 9027 改成直接建 `mcp_oauth_entry_client`（新库不再撞车）。已经跑过旧 9027 的库由新迁移 `9039_mcp_oauth_entry_client` 改名：表、主键索引和约束名一起改，数据不动，再按 796 的定义建上游的表。新库上 9039 什么都不做。
  - 9039 的 down 只在「9027 先于 796 应用」的库上执行（读 `schema_migrations.applied_at`；改名后两种库的结构完全相同，只能这样区分）：上游表为空才删，有已注册客户端就拒绝；然后把 fork 的表改回原名。9027 的 down 两个名字都删，但只删 fork 形状（有 `server_ref` 列）的那张，不碰上游的表。
  - 上游 796 的 down 无条件删 `mcp_oauth_client`：9039 回滚后那张表是 fork 的，不要再往下滚过 796。
  - `workspace_delete_manifest_test.go`：fork 那一行改成 `"mcp_oauth_entry_client": workspaceDelete`（原来的键和上游的 `"mcp_oauth_client": workspaceDeleteKeep` 在同一个 map 里重复，编译失败）。
  - 以后上游再加 `mcp_oauth_*` 的表，先查 fork 有没有同名表（fork 的是 `mcp_oauth_connection`、`mcp_oauth_state`、`mcp_oauth_entry_client`、`mcp_oauth_keepalive`）。
- **repocache**（`06d7f0a33`）：上游新增部分克隆（`MULTICA_REPO_PARTIAL_CLONE`，默认开，`--filter=blob:none`，远端不支持时退回完整克隆）、按仓库串行克隆（`cloneLocks`）、`fetch --prune`。fork 的缓存不在请求路径上克隆，而是后台 `BuildContext` / `runBuild` 在 staging 目录里建（M-161），上游这三项原本只改了它自己的同步克隆路径。移进 `rebuild.go` 的 `runBuild`：先拿 `cloneLocks`，`blobless := c.partialClone.Load() || bloblessEnabled(repoURL)`，默认分支预取只在部分克隆的仓库上做，`cloneBareContext` 遇到不支持部分克隆的远端删掉目录、改完整克隆重试，被忽略时清 promisor 配置。上游的 `gitCloneBareWithOptionsContext` 等同步克隆函数没有调用方，删掉。`MULTICA_REPO_CACHE_BLOBLESS`（fork）仍可对单个仓库打开，`CLI_AND_DAEMON.md` 写明两者关系。
- **磁盘用量**（`2badfa275`）：上游把仓库缓存统计抽成 `scanRepoCaches`，循环开头就跳过点目录，fork 统计 `.repos/.partial`（进行中的克隆，M-168）的分支到不了，还引用了不存在的变量。改到跳过之前，计入逻辑和物理两个总数。`TestScanDiskUsageCountsStagingClonesAsBytesOnly` 覆盖。
- **MCP 配置合并**（`2badfa275`）：`mergeRuntimeAndAgentMcpConfig` 多了 `customEnv` 参数，fork 的 `mountMCPOAuthServers` 跟上游调用点一样传 `sanitizeAgentEnv(task.Agent.CustomEnv)`。
- **`notifyTaskSupplementAvailable` 加了 ctx**（`55f804d12`）：fork 的待办决定（`agent_router_owner_todo.go`）调用点补上。
- **run dedup**（`db1235575`、`536c812d6`）：上游 MUL-10597 在工作流交接时自己把还没领取的指派运行改到新步骤并当作交接运行（`createDirectWorkflowHandoffTask`、`RebindUnclaimedAssignmentTasks`）。fork 的 `ForkRebindQueuedRunsToStep` 重复了这件事，删掉；`ForkPrepareHandoffRun` 只剩取代宽限期内刚领取的运行。另一个冲突：交接发生在别的运行进行中时，被改到新步骤的排队运行会在那个运行完成时被并掉（并入只看领取前的变更）。并入条件加上「排队运行的 `workflow_step` 为空或与完成运行相同、没有带另一个交接版本」。`TestForkRunDedup_HandoffDuringRunKeepsReboundRun` 覆盖；`docs/fork-run-dedup.md` 同步更新。删掉查询后 `fork_run_dedup.sql.go` 按 sqlc 的输出重新生成（文件头注释挂到第一条查询上）。
- **lean brief**（`172bfa086`）：跟上游这次的 brief 改动：
  - mentions 段换成共享的 `writeMentionsLean(&b, ctx.DocsEnabled, kind)`，issue 场景多一段「发评论前想清楚下一步谁来做」；
  - docs 命令行末尾指向 `## Output` 的 Workspace Docs 规则；
  - Shell Safety 写明 `## Managed Git Identity` 块优先；
  - Repositories 加 sparse 路径（`leanSparsePaths`）和 cone 模式说明；
  - Workflow 第 1 步去掉 pin 那句（上游挪走了）。
  `TestLeanBriefFollowsUpstreamSync1214` 检查；`TestLeanBriefFollowsUpstreamSync1208` 去掉已经不成立的断言。大小（CI 实测，`TestLeanBriefByteComparison` 同一组输入；同步前取 `execenv` 与 `0da2ca344` 完全相同的 CI 运行 48816627320，同步后取 `execenv` 与本分支 HEAD 相同的运行 49270526040，数据来自它们上传的 `go test -json`）：

  | 场景 | full 前 → 后 | lean 前 → 后 |
  |---|---|---|
  | issue | 20,783 → 21,057（+274） | 14,513 → 14,883（+370） |
  | issue（Docs 开启，当前 server 发的） | 22,588 → 22,674（+86） | 15,900 → 16,197（+297） |
  | chat | 11,248 → 11,341（+93） | 8,178 → 8,252（+74） |
  | quick-create | 7,408 → 7,408 | 5,933 → 5,933 |
- **reduced motion**（`9ee044920`）：上游的 `check-ui-reduced-motion` 要求每个 `animate-spin` 都配 `motion-reduce:animate-none`，fork 的 Evolution 设置页和 OIDC 回调页补上。
- **Evolution 评论事件**（`e69fb179b`）：上游所有 `comment:created` 都带 `issue_updated_at`、`issue_last_activity_at`（`AddCommentIssueTouch`），Evolution 的 `PublishComment` 补上。上游 803 加的 `actor_source` / `actor_source_label` 在评论响应里是 omitempty，Evolution 写的评论没有这两个值，`commentEventPayload` 不用补。
- **聊天里的模型重试行（M-316，fork 差异，Owner 2026-12-14 选择保留）**：上游 `9c8972123` 把聊天的过程折叠块 `OuterProcessFold` 改成流式时也默认收起（之前流式时展开），折叠头显示最新一步的摘要。fork 的 API 重试行（`api_retry`，弱化样式的「模型重试中」）因此被收进折叠块，`chat-message-list.test.tsx` 的 M-316 用例失败。处理：
  - 流式时 `TimelineView` 用 `liftAPIRetryRows`（fork 文件 `packages/views/chat/lib/api-retry-rows.ts`）把重试行从折叠块里拿出来，按原顺序以 `RetryRow`（弱化样式）显示在折叠块下面、最新旁白上面；其余过程照上游默认收起。任务结束后重试行回到折叠块里。
  - 折叠头的最新一步是真正的错误时，摘要用错误的红色（`isFailureStep`），收起的折叠块不会把运行失败显示成弱化的进度。
  - `chat-message-list.tsx` 只有一行导入、两处钩子；M-316 用例不改，`api-retry-rows.test.ts` 覆盖拆分规则。以后上游再改折叠块，保持「流式时重试行可见」。
- **测试 helper 重名**：上游在 `internal/migrations` 加了 `stripSQLComments`，fork 测试里同名的函数改名 `stripSQLLineComments`。

**看过、不用改的**：

- **认证**：上游把 `mul_` 分支抽成 `resolvePAT`（查不到 401 / 查询失败 503 / 客户端取消 499，499 是上游新加的），加了带 scope 的 PAT（迁移 795，`scopes`、`workspace_id` 为 NULL 表示全权限，存量 PAT 不变）和只接受 `moa_` / `mul_` 的 `MCPAuthWithPublicURL`。fork 的 `mat_`（401 `{"error":"invalid token"}` / 503 / 499）、`DaemonAuth` 的 `rejectDaemonTokenLookupError`、`rejectDeniedUser` 前的 `writeClientClosedIfCancelled` 都在；合并带进 `middleware/` 和 `handler/auth.go` 的改动与上游原始 diff 逐行一致。`serveCrossWorkspaceRead` 仍在 `checkTaskTokenWorkspaceTarget` 之前，`serveCrossWorkspaceReaderMember` 在任务令牌和绑定工作区 PAT 检查之前（只认 `X-Actor-Source: cross_ws_reader`，MCP 请求是 `mcp`）。`moa_` 在 `Auth`、`DaemonAuth` 里按 JWT 解析，答 401。
  - **公开 MCP 的令牌查询**（审查 R1 后补）：上游的 `MCPAuthWithPublicURL` 对 `moa_` 查询失败一律答 401 加 `invalid_token` 质询，`mul_` 分支也在查询前就设好质询（`resolvePAT` 的 503 / 499 也带着它），客户端会以为凭据失效、重走授权。`resolveMCPOAuthAccessToken` 里加一行钩子 `rejectMCPOAuthTokenLookupError`（fork 文件 `middleware/mcp_auth_lookup_fork.go`）：`pgx.ErrNoRows` → 401 加质询，客户端取消 → 499，其他 → 503 `auth backend unavailable`、不带质询。`mul_` 分支改成 `resolvePAT(challengeOnUnauthorized(w, …), …)`，质询只随 401 发出。`TestMCPAuth_TokenLookupFailureStatus` 覆盖。上游以后在 MCP 认证里加别的令牌查询，同样走这个规则。
- **OIDC**：`MULTICA_OIDC_ENABLED` 关闭时 `MountOIDCAuth` 直接返回，上游没动这两处挂载点，行为同合并前。路由不冲突：fork 的 `/auth/oidc/{start,exchange}`、`/login/oidc` 与上游的 `/.well-known/*`、`/oauth/{authorize,register,token,revoke}`、`/api/oauth/mcp/*` 不重叠；fork 的 OIDC 只是 RP，不在自己域名上提供 `/.well-known/openid-configuration`，上游在那里返回的是 MCP 授权服务器元数据。未登录打开 `/oauth/authorize` 跳到 `/login?next=...`，OIDC 登录保留 `next`，能走完授权同意。上游没有新的签发会话 / JWT 的入口；OAuth 同意要求已有会话、人类操作者，签出的是 `moa_` / `mor_`，每次使用都走 `rejectDeniedUser`。
- **数据库连接（M-879）**：上游没改 `dbstartup/`，只在 `cmd/server/dbstats.go` 给连接池配置加了 `querycancel.Tracer`，不碰 `DialFunc`。主库、只读副本、迁移都经过 `ParsePoolConfig`（keepalive 30s/10s/3 次，Linux 上 `TCP_USER_TIMEOUT=30s`）；上游的 MCP OAuth 服务和公开 MCP 复用主库连接池。
- **fork 钩子位置**：M-280（`forkPrepareHandoffRun` 仍在 `case "agent"` 第一行、在新的 `EnqueueTaskForWorkflowHandoff` 之前；`forkSupersedeForComment`、`forkFoldCoveredRuns` 位置不变）、M-295、M-296（`activity_log` 字段名、「有工作流交接就不写 assignee 行」不变）、M-307（上游新加的读接口都不在白名单里，默认拒绝；上游的私有文档对只读身份按授权 id 判断）、M-353、M-564、M-659 / M-671（`isChatPrivateEvent` 不变，`task:*` 载荷只多了 `issue_revision`）、账号删除钩子都在原位。上游新加的 `mcpoauth/service.go` 和 fork 的 `mcpoauth` 文件在同一个包里，没有同名顶层声明。
- **可能要再看的（没改）**：并入检查的动作名单（`status_changed`、`assignee_changed`、`title_changed`、`description_updated`）不含上游新写的 `project_changed`、`parent_changed`、`stage_changed`、`blocker_added`、`blocker_removed`，这些以前不写记录，不算回归。Evolution 应用 workflow 的 `writeEvolutionWorkflow` 没有跟上游 MUL-11131 的 `route_by_instructions`（提交内容不带这个字段时上游保留原值，fork 会清掉）。

**迁移 783–818（上游）**：都与 fork 的 9000 段不冲突（除了上面的 `mcp_oauth_client`），不改 fork 的表。

| 迁移 | 内容 | 存量数据 |
|---|---|---|
| 783–785 | `project_folder` 加可空 `parent_id` 和 `(workspace_id, parent_id, lower(name))` 唯一索引，删掉原来按工作区的同名唯一索引 | 存量行 `parent_id` 为 NULL；785 的 down 重建旧唯一索引，嵌套后有同名文件夹时会失败 |
| 786–788 | 新表 `issue_notify_cursor` 及两个索引 | 新表 |
| 789、790 | `agent_task_queue` 加活跃运行索引；`status` 列统计目标 1000 并 `ANALYZE` | 不改数据 |
| 791–793 | `doc`、`doc_folder` 加 `visibility`（NOT NULL DEFAULT `'workspace'`）和可空 `owner_id`，及索引 | 存量都是 `workspace` |
| 794 | `"user"` 加可空 `github_user_id`、`github_login`、`git_name`、`git_email` | 都为 NULL |
| 795、808 | `personal_access_token` 加可空 `scopes`、`workspace_id` 及索引 | NULL = 全权限，存量 PAT 不变 |
| 796–802、809–812 | 新表 `mcp_oauth_client`、`mcp_oauth_auth_code`、`mcp_oauth_grant`、`mcp_oauth_token` 及索引 | 新表（`mcp_oauth_client` 见上） |
| 803 | `comment` 加可空 `actor_source`、`actor_source_label` | 都为 NULL |
| 804–807、813 | 新表 `mcp_call_log` 及索引 | 新表 |
| 814、815、817、818 | 新表 `lark_app_connection` 及索引、`auth_version`（NOT NULL DEFAULT 0） | 新表 |
| 816 | `channel_chat_session_binding` 加索引 | 不改数据 |
| 9039（fork） | 见上 | 只改名，不动数据 |

索引都是单语句 `CREATE INDEX CONCURRENTLY`。每个迁移都有 down；上游的 down 不参与 fork 的往返检查（`scripts/fork-migrations-roundtrip.sh`），回滚镜像时不执行。

**回滚**（审查 R1、R2 后改成停写流程加可执行脚本）：旧镜像有三处会出问题。它只认识 fork 形状的 `mcp_oauth_client`；它不看 `personal_access_token.scopes` / `workspace_id`，带 scope 或绑定工作区的 PAT 会变成全权限；它不看 `doc.visibility` / `doc_folder.visibility`（旧的 `ListDocs` 按工作区列出全部），私有文档和文件夹会对整个工作区可见。这些数据只有新版 server 会写（建私有文档、建 scoped PAT、公开 MCP 的注册和授权），所以回滚只能先停后起，不能滚动切换。数据库部分写成脚本 `server/rollback/m898_9039.sql`，`TestRollbackM898Script*` 在 CI 里覆盖：

1. **新版还在运行时**，查出未吊销的 scoped / 绑定工作区 PAT（`SELECT id, user_id, name FROM personal_access_token WHERE (scopes IS NOT NULL OR workspace_id IS NOT NULL) AND NOT revoked`），通过 API 或界面吊销，PAT 缓存会一起失效；直接改库的话，缓存里的条目到期前仍然有效。
2. **停掉全部新版实例**，确认没有一个还在运行。从这一步起，没人能再建私有文档、scoped PAT，或注册公开 MCP 客户端、签发令牌，服务中断到第 4 步。
3. **在主库执行脚本**（用这次合并的代码，任何目录都可以）：`psql "$DATABASE_URL" -X -f server/rollback/m898_9039.sql`。脚本在一个事务里做完下面的事，开了 `ON_ERROR_STOP`，任何一步出错都整体回滚、psql 非零退出：
   - 检查 9039 确实已应用；有私有文档或文件夹就拒绝（**不回滚**，重新启动新版向前修复；要回滚就得另做一个经 Owner 批准的保密方案，不在这次的授权里）；有未吊销的 scoped / 绑定工作区 PAT 就拒绝（回到新版按第 1 步吊销，再从第 2 步来）。
   - 吊销公开 MCP 的全部授权：所有 grant 和 token 写 `revoked_at`（新版查访问令牌要求两者都未吊销），未使用的授权码标为已用，删掉已注册的客户端。重新升级后这些令牌仍然无效，客户端要重新授权。
   - 用 `\ir` 执行 9039 的 down（相对脚本所在目录，找不到文件就停）。down 在检查上游表为空时锁住这张表。
   - 删掉 `schema_migrations` 里 9039 的记录。
   - 提交前核验：`mcp_oauth_entry_client` 已不存在，`mcp_oauth_client` 是 fork 的形状（有 `server_ref`、没有 `client_secret_hash`），`schema_migrations` 里没有 9039。任何一项不符就报错回滚。
4. **只有脚本打印出最后一行 `rolled back 9039: …` 并以 0 退出，才启动旧镜像。** 不要执行 `migrate down`（它会回滚全部迁移），也不要执行 796 的 down（它会删 `mcp_oauth_client`，那时这张表又是 fork 的了）；上游其他迁移的 down 不用跑，旧镜像不读新表和新列。部署前在数据库副本上按这个顺序演练一遍（M-896）。

**适用范围**：这套流程只适用于同步前就有的库（旧 9027 先于 796 应用，比如现在的线上库）。同步之后新建的库，9027 在 796 之后应用，9039 的 down 什么都不做，脚本会在提交前核验处报错、整体回滚；这种库上 `mcp_oauth_client` 是上游的表，旧镜像用不了，没有回到同步前镜像的路径，只能向前修复。

重新升级时 9039 会再次改名并建上游的表，fork 存的 client secret 不丢。PR #294 的回滚一节和这里一致。

**新 env、开关、启动前提**：没有必填的新变量，`featureflags/keys.go` 没改。

- server：`RATE_LIMIT_PUBLIC_MCP`（默认 120 次/分钟，按令牌）、`RATE_LIMIT_MCP_OAUTH_DCR`（默认 20 次/小时，按 IP，只限 `/oauth/register`；在反向代理后面要配好 `RATE_LIMIT_TRUSTED_PROXIES`）、`MULTICA_PUBLIC_URL`（已有，现在也决定 OAuth issuer，不设就从 `X-Forwarded-Host` / `Host` 推）、`MULTICA_CLOUD_SERVICE_TOKEN`、`GITHUB_APP_BOT_USER_ID`（可选）。
- 公开 MCP 和 OAuth 授权服务器**没有开关，始终挂载**：`/.well-known/oauth-protected-resource[/*]`、`/.well-known/oauth-authorization-server`、`/.well-known/openid-configuration`、`GET /oauth/authorize`、`POST /oauth/{register,token,revoke}` 不需要认证；`/mcp`、`/w/{slug}/mcp`、`/api/mcp`、`/api/w/{slug}/mcp` 要 Bearer `moa_` 或 `mul_`（存量全权限 PAT 可以直接调用）。实例对公网开放时，部署前确认网关是否放行这些路径。
- 新的后台任务：`IssueNotifySweepJob`（每 5 分钟）、`MCPCallLogPruneJob`（每小时，保留 30 天）。
- daemon（改变默认行为）：`MULTICA_REPO_PARTIAL_CLONE`（默认 true，新建的缓存是部分克隆，设 `false` 保持旧行为）、`MULTICA_GC_MAX_BYTES`（默认 50GiB 配额，超出按 LRU 淘汰，`0` 关闭）、`MULTICA_GC_UNCHANGED_CHECKOUT_TTL`（默认 24h，删未关闭 issue 上干净、只读的 checkout）、`MULTICA_GC_IDLE_CHAT_CHECKOUT_TTL`（默认 7d）、`MULTICA_GC_CLAUDE_SESSION_TTL`（默认 14d，删孤儿 Claude 会话记录）、`MULTICA_GC_REPO_PRUNE_AGE`（7d）、`MULTICA_GC_ARTIFACT_PATTERNS` 默认列表扩充（`dist`、`build`、`out`、`target`、`.venv`、`.cache` 等，已跟踪文件和嵌套仓库受保护）。另有可选的 `MULTICA_CA_BUNDLE`、`MULTICA_LARK_CLI_PATH`（受默认关闭的开关控制）。
- 镜像：运行时基础镜像 `alpine:3.24`；`Dockerfile.web` 构建时 `NODE_OPTIONS=--max-old-space-size=6144`；复制 `server/ee/LICENSE`、`packages/ee/LICENSE`。

## 2026-12-22 同步第 1 段：v0.16.0（M-1011）

合并基 `21f0fdd36`（M-898），上游 tag `v0.16.0`（`122478446`），48 个提交。从这次起按上游版本分段同步，一段一个 PR，只合到 tag，不带 tag 之后的提交。合并提交 `b37dc5a30` 只解决文本冲突，语义修复是之后的单独提交。

**文本冲突 7 个文件，每个 1 处，都是两边保留**：

| 文件 | 解法 |
|---|---|
| `server/internal/daemon/client.go` | 能力列表并存：上游 `DaemonCapabilityLarkCLIAutoInstallV1`，fork 的 `DaemonCapabilityMCPOAuthProxyV1`（M-230）、`DaemonCapabilityMCPOAuthProxyHeadersV1`（M-820） |
| `apps/docs/content/docs/environment-variables.{mdx,fr,ja,ko,zh,zh-Hant}`（6 个） | 同一行表格的 6 种语言：fork 加的 `MULTICA_CLAUDE_API_RETRY_FAIL_AFTER` 行（M-312）保留，下一行 `MULTICA_CODEX_SEMANTIC_INACTIVITY_TIMEOUT` 取上游改写后的说明（Codex `clock.sleep`） |

**文本合并不报、需要单独修的**：

- **新 lint 规则 `multica-ime/composition-guard`**（上游 #12766）：文本框的 `onKeyDown` 处理 Enter / Escape 前必须先过 `isImeComposing`。fork 的 `packages/views/chat-iterate/chat-iterate-threshold-section.tsx` 没有，补上。以后 fork 新写的文本框都要带。
- **lean brief**：跟上游这次的 brief 改动，`TestLeanBriefFollowsUpstreamSync1222` 检查：
  - Mentions：已有 workflow 交接或指派覆盖下一步时不再提及（MUL-11231），否则同一步会跑两次；
  - Output：提及链接写错时允许补一条只含更正的评论（MUL-11229）。共享的多线程回复说明和内置 skill 都指向这一条，lean 版必须有；
  - `--no-sparse` 的适用范围改成「创建或重建 checkout 时」（MUL-11234）；
  - 第 2 步的豁免条件改成「没有**其他**新评论」。

**看过、不用改的**：

- **双方都改过的文件**：Go、TS 和 `en` locale 文件逐个比对，合并带进来的改动与上游原始 diff 逐行一致（冲突的 7 个文件除外，见上表；`client.go` 的增删行也一致）。同包重名声明、上游删掉而 fork 仍引用的符号、签名变化后只有 fork 在调用的函数、各语言 locale key 是否齐全，都用脚本查过，没有发现。
- **认证**：新增 `multica login --remote`。`POST /api/cli-login-code`（要登录，`RequireHumanActor`，拒绝绑定工作区的 PAT）签发绑定 PKCE 挑战的一次性码，`POST /auth/cli-login`（公开，按 IP 限流）凭码加 verifier 换会话 JWT；兑换时再查 `ACCESS_ALLOWED_EMAILS`、停用和已删除账号。**没有开关，始终挂载**。`middleware/` 没有改动，`Auth` / `DaemonAuth` 的 fork 钩子不受影响；`IssueCliToken` 的检查抽成 `requireSessionMintingUser`，条件不变。未登录打开 `/cli/authorize` 会跳 `/login?next=...`，密码登录和 OIDC（`features/auth/oidc-login.ts`）都保留 `next`，能走回授权页。
- **GitHub Managed Bot 令牌**：安装授予了 Actions write 时，智能体令牌现在带 `actions: write`（以前最多 read），能重跑、取消 workflow。只影响用 GitHub App Managed Bot 的实例。
- **`activity_log`**：上游不再写 `task_completed` / `task_failed`，读时间线时也过滤掉旧行。fork 的 Evolution 指标和 run dedup 只读 `status_changed`、`assignee_changed` 等，不读这两种；Super Agent 的 `task_failed` 是自己的事件类型和收件箱类型，不来自 `activity_log`。
- **智能体重名**：名字只在未归档的智能体之间唯一。fork 没有按名字查智能体的代码。
- **委派失败恢复**：从每个副本各跑一遍改成调度器任务 `delegated_failure_recovery`（每 5 分钟，全局一份），扫描改回主库。
- **lark-cli**：daemon 注册时会在本机找 `lark-cli` 并执行 `--version`，上报到 runtime 元数据；只有智能体启用了飞书应用、用户在界面点安装、或运行带飞书应用的任务时才下载（固定版本，校验 SHA256，存到 `~/.multica/bin`）。新的可选变量 `MULTICA_LARK_CLI_DOWNLOAD_BASE_URL`。
- **其他**：CORS 预检缓存从 300 秒改成 7200 秒；没有新的必填变量，`featureflags/keys.go` 没改；`pnpm-lock.yaml`、`go.mod`、工作流文件没改。

**迁移 819–831（上游）**：与 fork 的 9000 段不冲突，不改 fork 的表。但**不是只加表**：825 去掉 `agent` 上的一个约束，821 替换一个函数。

| 迁移 | 内容 | 存量数据 |
|---|---|---|
| 819、827 | 新表 `cli_login_code`，加可空 `consumed_at` | 新表 |
| 828–831 | `cli_login_code` 的 4 个索引 | 新表 |
| 820 | `issue_wakeup` 部分索引 | 不改数据 |
| 821 | 替换函数 `rollup_task_usage_hourly_window`：只重算有变化的小时，结果与 755 相同（上游的说明） | 不改数据 |
| 822、823 | `github_pull_request`、`github_pull_request_check_run` 部分索引 | 不改数据 |
| 824 | `agent (workspace_id, name) WHERE archived_at IS NULL` 唯一索引 | 原约束更严，存量必然满足 |
| 825 | 去掉 046 的约束 `agent_workspace_name_unique` | 不改数据；要 `agent` 的 ACCESS EXCLUSIVE 锁，`lock_timeout` 2 秒，拿不到就失败，重跑即可 |
| 826 | up 什么都不做，down 重建旧唯一索引 | 不改数据 |

索引都是单语句 `CREATE INDEX CONCURRENTLY`，都登记了中断后的清理。

**回滚**（审查 R1 后补）。分两种，先选第一种：

- **只换回旧镜像，不动数据库**：旧镜像不读新表和新索引，能正常运行。要接受的差别是：数据库里**没有**恢复原来的约束，归档智能体的名字仍可被复用（只有未归档的不能重名，由 824 的索引保证）；重名时旧代码只认原约束名，会答 500 而不是 409。以后再升级不用做额外处理。
- **连数据库一起退回 818**（要恢复原约束时）：用 `server/rollback/m1011_819_831.sql`，不要用迁移器的 `migrate down`。后者会回滚全部迁移，而且跳过没登记的版本：升级停在「825 已登记、826 没登记」时，825 的 down 因为缺 826 重建的索引而失败；停在「825 已执行、还没登记」时两个都跳过，约束没恢复也不报错。

脚本的步骤：

1. **停掉全部新版实例**，确认没有一个在运行，也不要在做完之前启动（新版启动会重新 `up`）。
2. **在主库执行**（用这次合并的代码，任何目录都可以）：`psql "$DATABASE_URL" -X -f server/rollback/m1011_819_831.sql`。脚本按 `schema_migrations` 判断升级走到哪一步，并多撤销一步（可能执行了但没登记），825 总是和 826 一起处理，所以**升级中断后也直接跑它**，不用先补完升级。它拿迁移器的同一把锁。
3. **报 `agents share a name` 时**：有归档智能体的名字已被复用，原约束容不下。这时什么都没改，报错里列出工作区、名字和智能体 ID。给其中一个改名（一般改归档的那个）：启动新版，执行 `multica agent update <id> --name <新名字>`，停掉新版，再跑脚本。
4. **中途失败、断线，或者没看到最后一行**（例如 825 的 down 2 秒内拿不到 `agent` 的锁）：直接重跑，会从断点接着做，也会清掉没建完的索引。每个版本都是先删登记再执行 down，所以停在任何一步，重跑都成立。最后一步其实已经提交、只是没收到结果时也一样：库已经回到 818，重跑不改任何东西，重新做一遍最终校验，再打印成功行。
5. **打印出最后一行 `rolled back 819-831: …` 并以 0 退出，才启动旧镜像。**

如果中途失败后决定不回滚、改为继续用新版：先确认约束没有恢复（`SELECT 1 FROM pg_constraint WHERE conname = 'agent_workspace_name_unique'` 没有结果），再执行 `DROP INDEX CONCURRENTLY IF EXISTS agent_workspace_name_unique` 去掉残留的索引，然后 `migrate up`；不去掉的话，归档智能体的名字仍然不能复用。约束已经恢复时直接 `migrate up`，825 会去掉它。

最终校验包括：原约束已恢复且有效、821 的函数已换回、新表和新索引都不在、819–831 没有登记。库没有登记过 818 时脚本拒绝执行（不是这次同步升级过的库）。

撤销会删掉 `cli_login_code`，里面只有 `multica login --remote` 的一次性码和 24 小时内的已用标记，已经签发的令牌不受影响。脚本拒绝在已经合入后面几段（编号 832–8999）的库上执行。

CI 的 `migrations-roundtrip` 执行的就是这个脚本（`scripts/fork-rollback-m1011.sh`）：13 个版本各停一次，分「已登记」和「已执行、没登记」两种，共 26 个断点；再加迁移器自己的 down / up、名字被复用时拒绝和改名后成功、索引建失败后的恢复；**回滚脚本自己**在每条会改东西的语句之后各断一次（27 处，含最后一步），分别验证重跑能完成，以及按上面的办法改为继续用新版能回到升级后的结构；已经在 818 的库重跑得到成功，但约束或函数不对时仍会失败。每次都比对结构和登记与 818 时一致，并验证能重新升级。CI 用的是几乎空的库，锁等待和耗时要在数据库副本上演练。

## 2026-12-22 同步第 2 段：v0.16.1（M-1008）

合并基 `122478446`（v0.16.0，M-1011），上游 tag `v0.16.1`（`c0409c266`），63 个提交，不带 tag 之后的提交。合并提交 `be5f23826` 只解决文本冲突，语义修复是之后的单独提交。

**文本冲突 10 个文件、16 处**，都是两边保留，没有舍弃 fork 功能，也没有改上游行为：

| 文件 | 处数 | 解法 |
|---|---|---|
| `packages/core/api/client.ts` | 1 | `sendChatMessage` 的选项并存：fork 的 `submissionId`（M-714）、上游的 `workspace`（MUL-11094） |
| `packages/views/chat/components/use-chat-controller.ts` | 2 | 取上游的单一调用（总是带发送时的工作区），有待办回报时再加 `submissionId`；fork 的回报本来就按 `wsId` 发 |
| `packages/core/realtime/use-realtime-sync-ws-instance.test.tsx` | 1 | import 并存 |
| `packages/views/common/task-transcript/transcript-follow.ts` | 3 | 取上游的 `checkReaderReturn`（在底部边缘内回到底部也恢复跟随），返回值保留 fork 的 `readerRests`（M-555） |
| `server/cmd/server/main.go` | 1 | 上游的 `runTaskTranscriptWatchRefresher` 与 fork 的 `RunOwnerTodoHandOvers`（M-741）并存 |
| `server/internal/daemon/daemon.go` | 2 | fork 的 `flushNow` 和上游新的 `requestFlush` 是同一件事，删掉前者；重试行改用 `requestFlush`，仍不占用首次可见输出的那次刷新（M-316） |
| `server/internal/daemon/health.go` | 2 | 上游的 `checkoutCtx`（Managed Bot 凭据）建在 fork 带共享等待上限的 ctx（M-168）上；非 bot 模式退回的也是这个 ctx，不是 `r.Context()` |
| `server/internal/daemon/repocache/cache.go` | 1 | 保留 fork 的后台构建；上游加在同步克隆上的凭据移进构建任务（见下） |
| `server/internal/handler/daemon.go` | 1 | 领取响应字段并存：fork 的 OAuth MCP（M-230）、上游的 `AppsOverlayMerged` / `McpConfigWithoutApps` |
| `server/pkg/agent/claude.go` | 2 | fork 的 `api_retry` 处理（M-312）在上游的后台任务状态处理之前返回，它不改变后台状态；结果里先判 fork 的放弃原因，再判上游的 `promptDropped` |

**文本合并不报、需要单独修的**：

- **仓库缓存的 Managed Bot 凭据**（`bf95bed88`）：上游 #12730 让缓存的克隆和拉取带上 GitHub App 令牌，令牌放在请求的 ctx 里。fork 的克隆和文件下载在 `rebuild.go` 的后台任务里跑（M-161），用的是干净的 ctx，直接合并会**不报错地丢掉令牌**，没有本机 GitHub 凭据的机器克隆私有仓库会失败。
  - `jobContext` 只把 `RemoteAuthFunc` 带进任务，不带请求的取消和期限；`runBuild`、`startBlobFetch` 各自解析凭据。
  - fork 自己拼的两条 `git fetch`（`runGitFetchOutputContext`、`runBlobFetchContext`）改用 `newGitCommandContext`，输出经过 `scrubRemoteAuth`。以后 fork 再加会连远端的 git 命令，都要这样写。
  - 带凭据的请求如果并入了一个不带凭据的任务（后台工作区同步起的），那个任务失败后会带凭据重做，不直接报失败（`retryWithRemoteAuth`）。
  - `rebuild_remoteauth_test.go` 覆盖；上游的 `TestRepoCheckoutHandler_ManagedBotClonesEmptyCacheWithoutHostCredentials` 也会走 fork 的任务。上游测试调用的 `gitCloneBareFullContext` 在 fork 里已经没有，作为测试辅助函数补在这个文件里。
- **lean brief**（`2b362e1c5`）：上游 MUL-10453 起，Claude 的运行会等 Claude Code 自己跟踪的后台任务结束，brief 里只对 Claude 改了 Background Task Safety 的第一段。lean 版按 provider 分开写，`TestLeanBriefFollowsUpstreamSync1222V0161` 检查。上游这次的其他 brief 改动在共享的 `BuildConnectedAppsBlock` 里，自动跟上。

**看过、不用改的**：

- **双方都改过的 66 个文件**：除上表里 5 个文件（`client.ts`、`use-chat-controller.ts`、`daemon.go`、`health.go`、`cache.go`）外，合并带进来的增删行与上游原始 diff 逐行一致；只有上游改过的文件与 tag 完全相同。同包重名声明、两个方向上被删或改了签名的符号、TS 导出、各语言 locale key 都用脚本查过，除上面的 `gitCloneBareFullContext` 外没有发现。
- **OAuth MCP（M-230）**：上游给不支持托管 MCP 的运行时改用 `McpConfigWithoutApps`。服务端在 `applyMCPOAuthServers` 之后才取它，daemon 的 `mountMCPOAuthServers` 处理的是选定之后的有效配置，所以 OAuth 条目的摘除和代理在这条路径上照样生效。
- **跨工作区只读（M-307）**：`GET /api/issues/{id}` 新增 `?include=pinned_comments`，只读身份因此能在详情里看到置顶评论；它本来就能读 `/comments`，不扩大范围。新接口 `GET /api/attachments/{id}/preview-binary` 不在白名单里，默认拒绝。详情改成一次批量读取，隐藏项目仍由 `hiddenProjects` 判断，只是同一请求内缓存。
- **运行记录的实时推送**：新客户端只收自己打开的 issue 运行的 `task:message`，chat 的不过滤。fork 的 Super Agent、chat 迭代、Evolution 都不订阅这个事件。
- **认证**：`middleware/`、`internal/auth/`、登录页都没有改动，没有新的登录入口。公开 MCP 新增只读工具 `list_members`，以调用者的身份读成员列表（姓名、邮箱、角色），访客按原有规则过滤。退役自定义运行时实例只允许 owner / admin 本人，拒绝机器凭据。
- **必需检查**：上游把 `backend-tests` 里的 `internal/handler` 和 `cmd/migrate` 拆成 `backend-handler-tests`、`backend-migrate-tests`，views 从两片变三片。汇总检查 `backend`、`frontend` 的名字没变，都已把新 job 列进依赖，ruleset 不用改。`backend-db-no-skip` 仍然跑全部非 agent 的包。
- **开关和启动前提**：`featureflags/keys.go`、`go.mod` 没改；没有必填的新变量。

**行为变化（release notes 只是提交列表，没有标出破坏性变更）**：

- Claude 的运行在它跟踪的后台任务结束、报告处理完之前不算完成。永不结束的后台任务（开发服务器、watcher）会让运行一直开着，直到空闲看门狗（默认 2 小时）判失败；以前在结果出来时就结束。需要 Claude Code 上报会话状态，旧版本不上报时行为不变。
- 配了 `REDIS_URL` 时，没人打开的 issue 运行每 2 秒上报一次记录（`MULTICA_TASK_MESSAGE_SLOW_FLUSH_INTERVAL`，设 `150ms` 恢复原样）；有人打开的和 chat 仍是 150 毫秒。上报失败会重试，以前直接丢。
- daemon 清理工作目录前会检查嵌套仓库、子模块和 stash，发现没推送的工作就保留；磁盘配额淘汰也一样，所以可能占用更多磁盘。
- HTTP 心跳改成每个 daemon 一次批量请求，旧服务端自动退回逐个发送。
- 归档小队改成一个事务，任何一步转移失败就整体失败，以前会部分成功。
- 离线且没有任务的自定义运行时实例可以单独删除。
- SMTP 服务器只提供 LOGIN 时直接用 LOGIN。`MULTICA_LLM_BASE_URL` 指向 `api.deepseek.com` 时自动关闭思考模式。
- 前端新增依赖 `dompurify`、`fflate`、`mammoth`、`read-excel-file`（附件预览）。

**迁移 832（上游）**：给 `activity_log` 加部分索引 `idx_activity_log_status_changed (issue_id, created_at) WHERE action = 'status_changed'`，单语句 `CREATE INDEX CONCURRENTLY`，登记了中断后的清理。不改表结构和存量数据，与 fork 的 9000 段不冲突。`activity_log` 大的库上建索引要一些时间，不阻塞写入；fork 的 Evolution 指标读同一类行，也可能用上它。

**回滚**：

- **只换回旧镜像，不动数据库**（一般用这个）：旧镜像不受多出的索引影响，以后再升级不用额外处理。
- **数据库也要退**：只有想继续退到 818（见第 1 段）时才需要，因为 `m1011_819_831.sql` 拒绝在有后续上游迁移的库上执行。停掉全部新版实例后先执行 `psql "$DATABASE_URL" -X -f server/rollback/m1008_832.sql`，看到最后一行 `rolled back 832: …` 再执行第 1 段的脚本。中断、断线后直接重跑；已经在 831 的库上重跑不改任何东西，也报成功。

CI 的 `migrations-roundtrip` 执行这个脚本（`scripts/fork-rollback-m1008.sh`）：已登记、已执行没登记、已登记但索引不在三种状态，迁移器自己的 down / up，已在 831 时重跑，有更新的上游迁移或没到 831 时拒绝，以及接着用第 1 段的脚本退到 818 再升级回来。每次都比对结构和登记。CI 用的是几乎空的库，建索引的耗时要在数据库副本上看。

## 2026-12-22 同步第 3 段：v0.17.0（M-1009）

合并基 `c0409c266`（v0.16.1，M-1008），上游 tag `v0.17.0`（`1d0a81802`），115 个提交，不带 tag 之后的提交。合并提交 `0f13d26fe` 只解决文本冲突，语义修复是之后的单独提交。

**文本冲突 11 个文件、14 处**（`git merge-tree` 重放的冲突块数，以后各段都用这个口径；按 `diff3` 风格数是 16 处）：

| 文件 | 处数 | 解法 |
|---|---|---|
| `packages/core/query-client.test.ts` | 1 | 两边各自新建了这个文件，用例都保留 |
| `server/cmd/multica/cmd_daemon_autostart.go` | 2 | 上游自己做了「升级后由 launchd 重启」（见下），取上游的渲染；fork 的 `ProcessType`、lean brief 变量保留 |
| `server/cmd/multica/cmd_daemon_autostart_test.go` | 1 | 取上游 |
| `server/cmd/multica/cmd_issue.go` | 1 | fork 的 Super Agent 范围提示（M-194）与上游的 `reportIssueRunOutcome` 并存 |
| `server/cmd/server/router.go` | 1 | fork 的 `WithCrossWorkspaceRead`（M-307）放在最外层，`AuthFailures`、`Auth`、限流保持相邻（`TestAPIRateLimitCoversRESTRoutes` 要求） |
| `server/go.sum` | 1 | 依赖并存 |
| `server/internal/daemon/client.go` | 1 | 能力列表并存 |
| `server/internal/daemon/config.go` | 1 | fork 的 M-312、M-822 与上游的 `MULTICA_CODEX_INHERIT_USER_HOOKS` 并存 |
| `server/internal/daemon/daemon.go` | 3 | 变量、`ExecOptions` 字段、运行开头的提示各自并存 |
| `server/internal/handler/comment.go` | 1 | 取上游的新签名，前面保留 fork 的 `forkSupersedeForComment`（M-280） |
| `server/internal/handler/issue.go` | 1 | 上游的 `RunOutcome` 与 fork 的 `SuperAgentScope`（M-194）并存 |

生成文件（`db/generated`）自动合并后用 sqlc v1.31.1 重新生成，逐字一致。

**文本合并不报、需要单独修的**：

- **评论的交付义务与运行去重（M-280）**（`a93ecbdba`）：上游 #13077 新增 `comment_delivery_obligation`，评论被接受后一直记着，直到某个运行确实收到它；后台每 5 秒扫一次，把没有运行覆盖的评论重新排队。fork 并掉排队运行时把它取消，但它没有送达回执，扫描会在约 30 秒内把同一条评论再排成一次运行，去重失效。现在并入的同一事务里结清这些评论（`ForkSettleFoldedCommentObligations`）；加锁按上游的顺序，先义务、后任务（`ForkLockCommentObligations`）。另外，评论在领取之后又被编辑过的，不再并入。`TestForkRunDedup_FoldSettlesCommentObligation`、`TestForkRunDedup_CommentEditedAfterClaimKeepsItsRun` 覆盖。
- **义务重放与 `handoff_reply_wake`（M-89）**（`882b56b46`）：重放时用一个只带数据库的精简 `Handler` 重新算收件人，没有功能开关，fork 的「交还给人时，成员评论也叫醒处理人」算不出来，评论会被当作作废。`commentDeliveryReader` 加一行带上 `FeatureFlags`，`TestHandoffReplyWakeSurvivesDeliveryReplay` 覆盖。以后 fork 在 `computeCommentAgentTriggers` 里再用到 `Handler` 的别的字段，这里也要带上。
- **launchd 重启**（`11b2a1a38`）：上游 #13085 做了 fork M-125 的同一件事（`KeepAlive`、退出码 42），还会在强制停止前先 `launchctl bootout`。删掉 fork 的重复实现，只留两点：标记在启动时读一次就从环境里清掉，并核对 `XPC_SERVICE_NAME`（否则智能体在自己的 shell 里 `daemon start` 会继承标记，退出后没人拉起）；继续认旧标记 `MULTICA_DAEMON_LAUNCH_AGENT`，因为已装载的旧 plist 要到下次登录才换。新 plist 只写上游的 `MULTICA_DAEMON_LAUNCHD_JOB`。
- **lean brief**（`c3945f56f`）：跟上「向人提问」（命令行加一段，直接用上游的 writer）、chat 里提及链接的说明、每个工作区可配置的停放状态、Claude 后台任务只在上报会话状态时才保持运行、`issue get --compact`、父 issue 的读取规则、提及写错时可以就地编辑、`--no-sparse` 的说法，以及单次挂载的 skill 不进 brief。`TestLeanBriefFollowsUpstreamSync1222V0170`、`TestLeanBriefParkedStatuses` 检查。
- **签名变化**（`148c388e8`）：`attachAgentSkills` 改收 `*http.Request`（按读者过滤 skill），Evolution 跟着改。
- **`apps/web/app/text-contrast.test.ts` 超时**：这条用例要解析全部界面源码，上一段 3.4 秒，这次在 CI 上超过默认的 5 秒（`main` 的 push CI 以前也因它红过）。单独放宽到 20 秒，断言没动。
- **密码登录的 `/api/me/password`**（`c85fbb36a`）：它单独挂 `Auth`，不在上游的限流组里，挂载点移到限流器之后并接上。

**看过、不用改的**：

- **双方都改过的 107 个文件**：除上面改到的几个外，合并带进来的增删行与上游原始 diff 逐行一致；只有上游改过的 1043 个文件，除 `comment_delivery_obligation.go` 和 `text-contrast.test.ts` 各一处外，与 tag 完全相同。同包重名声明、两个方向上被删或改了签名的符号、TS 导出、各语言 locale key 都用脚本查过。
- **OAuth MCP（M-230）**：上游让「只加了 Connected Apps」的 Claude 运行不再用严格 MCP 模式。有 OAuth 条目时服务端给的配置至少是空对象，不会走这条路，名字的摘除照样生效。
- **跨工作区只读（M-307）**：`GET /api/skills/*` 对「仅指定成员可见」的 skill，只读身份不是成员，拿到 403；列表里看不到。新的 `GET /api/runtimes/rate-limits` 不在白名单里。
- **Super Agent 收件箱**：新类型 `agent_question` 的级别是 `action_required`，按现有规则判给 owner。
- **Evolution**：提案建在 `backlog` 且不指派，新工作区的 `backlog` 会自动开工也不影响它。
- **必需检查**：job 名没变。上游新增 `.github/workflows/actions.lock`，只列上游的 workflow，fork 自己的不在里面。

**已知局限**：

- 跨工作区只读的请求在限流里按「登录会话」计，不按智能体运行计：只设 `RATE_LIMIT_API_TASK_PER_HOUR` 时不受限。这些限制默认都是 0（不限）。
- 由 `handoff_reply_wake` 叫醒处理人的评论，如果没能马上排上运行，而且重放前 issue 已经离开「交还给人」的状态，重放时不再叫醒。
- 刚领取、还没写下送达回执的运行被取代时（毫秒级窗口），它的评论可能多跑一次，不会丢。

**认证**：没有新的登录入口，`Auth` / `DaemonAuth` 没改。认证后的 REST 接口加了按调用者的限流（见下），默认不限。

**行为变化（release notes 只是提交列表，没有标出破坏性变更）**：

- **智能体可以向人提结构化问题**，没有开关，所有人可用：`multica issue question ask` 发一张带选项的卡片并结束本轮，成员点选后作为回复叫醒它。收件箱多一种 `agent_question`。
- **每个状态可以设置是否自动开工**。已有工作区不变（只有 `backlog` 停放）；**新建的工作区 `backlog` 默认自动开工**。已完成、已关闭类状态上指派智能体不再开工。
- **评论不再因为运行槽位被占而丢失**，会在之后补跑。
- **skill 可以只给指定成员看**；成员在评论或 chat 里用 `$skill` 可以把没绑定的 skill 挂到这一次运行。
- daemon 启动时先停掉上一个崩溃的 daemon 留下的智能体进程；`daemon stop --force` 也会停掉它们，在 macOS 上会先把 LaunchAgent 移出 launchd（plist 还在，下次登录照常启动）。
- daemon 每 10 分钟调用本机的 Codex、Antigravity、Grok CLI 查一次剩余额度，显示在底栏。
- 界面上可以请本机 daemon 用已登录的 `gh` 给上游仓库点 star：点 star 只在本人点击时执行，是否已点过由 daemon 用 `gh` 查询。
- 自建 Git 实例的地址不能是回环、链路本地或云元数据地址，内网地址仍可用。
- 请求路径上的 Redis 缓存改用 250 毫秒超时的独立连接，Redis 慢时直接查库。连接数会多两组。

**新设置，都不必填**：`RATE_LIMIT_API_{PAT,SESSION,TASK,UNAUTHENTICATED}_PER_HOUR`（默认 0，不限，需要 `REDIS_URL`）、`RATE_LIMIT_API_ACTION`、`MULTICA_AUTOPILOT_SCHEDULE_JITTER`（默认 0）、`MULTICA_CODEX_INHERIT_USER_HOOKS`（默认关）。`featureflags/keys.go` 没改；`go.mod` 新增 `redis_rate`。

**迁移 833–857（上游，19 个，843–846、854、855 是上游跳过的号）**：与 fork 的 9000 段不冲突，不改 fork 的表。**不是只加表**，改了 4 张现有表：

| 迁移 | 内容 | 存量数据 |
|---|---|---|
| 833–838、840、847、851 | 现有表上的 9 个索引 | 不改数据 |
| 839 | `comment` 加 4 个可空列（提问和回答） | 都为 NULL |
| 841 | `skill` 加 `visibility`（默认 `workspace`）、`visible_to`（默认空）及一个 CHECK | 都是全员可见，和原来一样 |
| 842、853 | `issue_status` 加 `parks_agent`、`parks_agent_disabled_at` 两个可空列、一个函数和一个触发器 | NULL 表示沿用原来的规则。触发器只在改 `parks_agent` 时执行，会清掉该状态下已到期的等待唤醒 |
| 848–850、856、857 | 新表 `comment_delivery_obligation` 及 4 个索引 | 新表，存评论正文的副本，随评论、issue、智能体和工作区删除 |
| 852 | `autopilot_trigger` 加可空列 `schedule_changed_at` | 都为 NULL |

索引都是单语句 `CREATE INDEX CONCURRENTLY`，登记了中断后的清理。加列要短暂的 ACCESS EXCLUSIVE 锁；842、853 设了 2 秒 `lock_timeout`，拿不到就失败，重跑即可。

**回滚**：

旧镜像不认识 `skill.visibility`：它一启动，「仅指定成员可见」的 skill 就对全工作区可见，**只换镜像、不动数据库也一样**。这个设置只有新版能写，只要还有一个新版实例在运行，查完之后仍可能有人新设。所以**两条回滚路径都要先过下面的门禁，只能先停后起，不能滚动切换**（审查 R1）。

**共同前置门禁**：

1. **停写并排空**：停掉全部新版实例（副本数降到 0，不是滚动更新），等进行中的请求结束，确认没有一个还在运行，也不会被自动拉起。从这一步到旧镜像启动，服务是中断的。
2. **最终复核**：在主库（不是只读副本）执行 `SELECT id, workspace_id, name FROM skill WHERE visibility = 'members' ORDER BY workspace_id, name;`。停机之前可以先查一次，提前处理，但不能代替这一次。升级停在 841 之前时没有这一列，查询会报列不存在，也就不可能有受限的 skill。
3. **结果不为空就停止切换**：不启动旧镜像，也不执行回滚脚本。重新启动新版，由 skill 的创建者或工作区管理员决定删除，或改成全工作区可见；不要替他们直接改库。处理完从第 1 步重来。不能公开也不能删的，就不回滚，向前修复。
4. 结果为空，才走下面其中一条；旧镜像启动之前，不要再启动任何新版实例。

**门禁通过之后**：

- **只换回旧镜像，不动数据库**（一般用这个）：启动旧镜像。它不读新列和新表，能正常运行。差别是：自定义的停放状态失效，只有 `backlog` 停放；提问卡片显示成普通评论；还没送达的评论不会补跑，再升级后继续。
- **数据库也要退到 832**：执行 `psql "$DATABASE_URL" -X -f server/rollback/m1009_833_857.sql`，看到最后一行 `rolled back 833-857: …` 再启动旧镜像。脚本开头会再查一次受限的 skill，有就拒绝执行，什么都不改；这只是兜底，它不检查新版是否已经停掉，不能代替门禁。升级停在哪一步都可以直接跑；中断、断线后重跑即可；要继续往前就重新 `migrate up`。会丢掉停放设置、提问和回答的结构（评论正文还在）、还没送达的评论记录。
- **再往前退到 818**：接着依次执行 `m1008_832.sql`、`m1011_819_831.sql`。

CI 的 `migrations-roundtrip` 执行这个脚本（`scripts/fork-rollback-m1009.sh`）：19 个版本各停一次，分已登记和已执行没登记，共 38 个断点；脚本自己在每条会改东西的语句之后各断一次，共 38 处，分别验证重跑和改为继续升级；另外覆盖受限 skill 的拒绝、已在 832、有更新的迁移、没到 832，以及连着退到 818 再升级回来。CI 用的是几乎空的库，建索引和锁等待要在数据库副本上看。

## 2026-12-23 同步第 4 段：v0.17.1（M-1010）

合并基 `1d0a81802`（v0.17.0，M-1009），上游 tag `v0.17.1`（`bfdc2dcd8`），126 个提交，不带 tag 之后的提交。合并提交 `6f21a7a63` 只解决文本冲突，语义修复是之后的单独提交。

**文本冲突 22 个文件、29 处**（`git merge-tree` 重放的冲突块数；按 `diff3` 风格数是 30 处）。没有舍弃 fork 功能，也没有改上游行为：

| 文件 | 处数 | 解法 |
|---|---|---|
| `packages/core/api/client.ts` | 1 | `sendChatMessage` 取上游的 `ChatSendOptions`，加上 fork 的 `submissionId`（M-714） |
| `packages/core/api/schemas.ts` | 1 | 消息种类并存：上游的 `project_*`，fork 的 `router_batch`、`chat_iteration*` |
| `packages/core/api/schemas.test.ts`、`realtime/use-realtime-sync-ws-instance.test.tsx`、`packages/views/chat/chat-page.tsx` | 各 1 | 两边都留 |
| `packages/views/chat/components/chat-message-list.tsx` | 1 | 上游多过滤 `project_kickoff`，外面仍包 fork 的 `hideSilentRouterTurns` |
| `packages/views/chat/components/stick-to-bottom.ts` | 1 | 见下 |
| `packages/views/common/date-only-picker.test.tsx` | 2 | 取 fork 的固定时钟，上游新用例自己再设时间 |
| `packages/views/issues/components/issue-mention-card.tsx` | 3 | 参数并存：上游的 `anchorKey`，fork 的 `identifier`（M-772） |
| `packages/views/settings/components/settings-page.tsx` | 1 | 见下 |
| `server/cmd/multica/cmd_daemon.go` | 3 | 取上游的双日志去向；是否当作终端仍由 fork 的 `daemonLogsToTerminal` 判断；重启条件保留 `underOwnLaunchAgent` |
| `server/cmd/server/main.go` | 1 | 两边都留 |
| `server/go.mod`、`go.sum` | 各 1 | 取上游的新版本，加 fork 的 `x/oauth2`；另见下面 `x/crypto` |
| `server/internal/daemon/client.go` | 1 | 能力列表并存 |
| `server/internal/daemon/daemon.go` | 1 | 见下 |
| `server/internal/handler/chat.go` | 1 | 隐藏的消息种类并存 |
| `server/internal/handler/daemon.go` | 1 | fork 的两层说明（M-135、M-175）保留，skill 加载取上游的「快速创建不带 skill」 |
| `server/internal/service/task.go` | 3 | 取上游的 `ChatSupplementSettlement`，fork 的草稿恢复（M-312）接在后面 |
| `server/pkg/agent/claude.go` | 1 | 字段并存 |
| `server/pkg/db/generated/chat.sql.go` | 1 | 用 sqlc v1.31.1 重新生成 |
| `server/pkg/remotemcp/client.go` | 1 | 上游把公网地址检查收进 `internal/publicip`；fork 的放行（M-230）改为和 dev origin 走同一条不检查公网的解析分支，主机钉住、HTTPS、证书校验不变 |

三处要多说一句：

- **OAuth MCP 的挂载点（M-230）**：上游把远程 MCP、插件工具和 Connected Apps 收进一个常驻的会话代理，配置在代理接管前复制一份当底稿，温启动时还会从底稿重算。`mountMCPOAuthServers` 因此移到底稿复制**之前**；放在原来的位置，温启动重算出来的配置会丢掉 OAuth 条目，同名条目也不再摘除。快速创建不挂任何 MCP，OAuth 条目也不挂。远程 MCP 和插件的条目现在在 OAuth 之后才加进来。
- **设置页**：上游把可见标签页抽成 `use-settings-tabs.ts`，设置页和 ⌘K 共用。fork 的「Router」「进化」两页在那里登记，`use-router-settings-tabs.tsx`、`use-evolution-settings-tabs.tsx` 只返回标签信息，页面内容在 `settings-page.tsx` 的 `renderTabContent` 里渲染。开关打开时 ⌘K 也能搜到这两页。
- **触摸跟随（M-555）**：上游把滚动判断提到边缘处理之前。手势还没结算时不进上游的判断，结算仍在边缘处理之后。

**文本合并不报、需要单独修的**：

- **`golang.org/x/crypto`**：上游没有直接依赖它，升级 `x/net` 到 v0.64.0 后要求 crypto 至少 v0.60.0，fork 原来写的 v0.58.0 会让构建报 `go.mod` 需要更新。跟着升到 v0.60.0。以后上游升 `golang.org/x/*`，都要对一下 fork 的 `x/crypto`、`x/oauth2`。
- **去外键后的写入栅栏**：上游删掉了 51 个外键，改由每条插入语句先锁住工作区，`TestWorkspaceScopedTablesHaveNoRawInserts` 禁止在 `pkg/db/queries` 之外直接插入这些表。Evolution 建标签的那条 SQL 改用 `CreateLabel`。以后 fork 往 `workspaceFencedTables` 里的表写数据，都要走带栅栏的查询。
- **恢复 chat 草稿（M-312）**：上游的输入锁现在也会返回「重试时保留下来的补充消息」。沿用旧写法会把它们一起删掉，却只恢复第一条。改成每条各写一份草稿恢复，按发送顺序。`TestFailTask_APIRetryGaveUp_RestoresRetainedGuidance` 覆盖。
- **项目主会话不能迭代（M-353）**：上游的项目工作台让项目指向一个主会话。迭代会把它归档，项目就指着一个归档的会话。手动、按阈值、领取时三条路径都排除，菜单也不显示。
- **远程重启的回执**：上游新增从「运行时」页面重启 daemon，新进程要读上一个进程留下的回执才能确认成功，条件是环境里还有 LaunchAgent 标记。fork 启动时就清掉了标记（M-1009），macOS 上会一直确认不了。条件加上 `underOwnLaunchAgent`。
- **lean brief**：快速创建只带一条命令；第 1、2 步接受领取时已经读好的 issue 和「没有评论」；第 4 步指向提问卡片；项目主会话带 Lead Agent 约定；外部应用统一走 `multica app`。`TestLeanBriefFollowsUpstreamSync1223V0171` 检查。快速创建能省的只剩约 720 字节，下限从 1300 调到 600。
- **签名变化**：`settleTerminalTaskState` 变成方法，`SendDirectChatMessageWithSubmission` 改收 `ChatSendMode`。
- **测试清理**：`TestCrossWorkspaceRead` 删工作区改用 `testutil.DeleteWorkspaceByID`。没有外键以后，直接 `DELETE FROM workspace` 会留下成员、智能体等行。

**看过、不用改的**：

- **双方都改过的 109 个文件**：除上面改到的外，合并带进来的增删行与上游原始 diff 逐行一致；只有上游改过的 1550 个文件，除 `use-settings-tabs.ts` 外与 tag 完全相同。Go 的重名声明和两个方向上被删或改了签名的符号、TS 的导入导出都用脚本查过。
- **评论的交付义务与去重（M-280）**：上游给等待中的评论加了退避，运行结束时再叫醒。并入时已经结清的评论不在表里，不受影响。
- **跨工作区只读（M-307）**：新的读接口都不在白名单里。
- **必需检查**：job 名没变。上游让 PR 只跑受影响的 Go 包和前端用例，完整的留给 merge queue；fork 没有 merge queue。Go 由 fork 的 `backend-db-no-skip` 在每个 PR 上跑全部非 agent 的包，不受影响；**`packages/views` 的完整用例只在合入 `main` 之后和定时任务里跑**，PR 上只跑相关的。

**两个安全修复**：

- **MCP OAuth 回调地址（#13237）**：登记和授权时都拒绝带用户名密码、带 `#`（哪怕是空的）、指向非公网 IP 的 `https` 回调，包括浏览器会解析成内网 IPv4 的写法；回环地址仍可用。以前登记过的不合规地址在同意页和批准时会被拒绝，返回 400 `unsupported_redirect_uri`，客户端要重新登记。只影响把 Multica 当 MCP 服务器用的客户端，fork 的 OAuth MCP（M-230）是另一个方向，不经过这里。
- **评论只能由作者编辑（#13335）**：工作区 owner / admin 不能再改别人的评论（包括智能体的），返回 403 `comment_author_required`；仍然可以删除。fork 没有代替他人编辑评论的功能。

**认证**：没有新的登录入口，`Auth` / `DaemonAuth` 没改。新增一个不需要登录的接口 `POST /api/github/setup/bind`，只认服务端签发、10 分钟有效的 HMAC 凭证，用来绑定已有的 GitHub App 安装。

**行为变化（release notes 只是提交列表，没有标出破坏性变更）**：

- 快速创建不再带智能体的说明、skill、项目和工作区说明，也不挂 MCP。
- 回复进行中再发消息，默认是补充当前回合；要排队用 Alt+发送、右键或长按发送。
- daemon 把 `gh` 换成自己的代理（`MULTICA_GH_PATH`）：GitHub App 覆盖的仓库用 App 令牌，其余在个人运行时上退回本机 `gh`。用本机 `gh` 建的 PR 也会同步到侧栏，有这种未合并 PR 时每 90 秒查一次。
- 可以在「运行时」页面重启命令行启动的 daemon，要等它空闲。
- 外部应用（飞书 CLI 等）改为用到时才连接，命令是 `multica app …`。
- 自动化 webhook 的排队有了上限：以前无限排队，现在超出时答 429 和 `Retry-After`。
- 内置主题只剩 Default；正在用 Pop、GitHub、Blueprint、Notion 的设备会把那个主题转成已安装的主题，外观不变。
- 项目工作台（Lead Agent、主会话、定时检查）在 `multica_v1` 开关后面，默认关闭。
- **保存评论时扫描密钥，自建实例默认打开**：代码在 `server/ee/secretscan`，上游只在云端套餐里限制它，自建的 ee 构建（fork 的镜像就是）一直可用。默认是「提醒」：评论照常保存，作者和管理员在评论上看到提示；可以在「设置 → 安全」改成自动打码。读不到这个设置时，会先把密钥打码再保存。它不写收件箱，Super Agent 收不到。

没有必填的新变量。新开关 `multica_v1`（`FF_MULTICA_V1`）。

**迁移 858–963（上游，90 个，中间有跳号）**：与 fork 的 9000 段不冲突，不改 fork 的表。**不是只加表**：

| 迁移 | 内容 | 存量数据 |
|---|---|---|
| 858–861 | 新表 `secret_finding`、`secret_scan_setting` 及 3 个索引 | 新表 |
| 862、869–872、885–903 | 删 24 个多余的索引。870–872 只在 `pg_bigm` 索引可用时才删 | 不改数据 |
| 868、873、904、905、951、954、955、962、963 | 建 9 个索引 | 不改数据 |
| 906、908–950 | 删 51 个外键：指向工作区的 28 个、指向用户的 15 个、其他 8 个 | 不改数据；清理改由应用代码做 |
| 907、956、957 | 用量汇总改成分批，`task_usage_hourly_dirty` 加 `first_enqueued_at` | 已有行填迁移时间 |
| 952、959 | 新表 `issue_notify_sweep_state`、`chat_session_agent_state` | 新表 |
| 953 | `project` 加 17 列（工作台） | 空或默认值 |
| 958 | `chat_session` 加 `is_project_main`，默认 false | 不变 |
| 960、961 | `autopilot` 加 `target_chat_session_id`，执行方式的 CHECK 多一种 `chat_turn` | 不变 |

索引都是单语句 `CONCURRENTLY`。删外键每条都要短暂锁住子表和父表（`workspace`、`"user"` 等），`lock_timeout` 2 秒，拿不到就失败，下次启动重试；上游建议在低峰期先手工逐条执行，语句在 `server/cmd/migrate/README.md`。

**回滚**：

**只换回旧镜像、不动数据库不行**：旧版删工作区时靠外键级联清理成员、智能体、令牌等，外键没了，这些行会留下来；上游的 down 文件故意不恢复外键。所以两条路径都要先停新版、再跑脚本，不能滚动切换。

**用过项目工作台的库不回滚**（审查 R1、R2），两条路径都一样。旧版不认识工作台，会这样弄坏它：

- 写给 Lead Agent 的提示存成 `project_kickoff`、`project_checkin` 两种消息，新版从不把正文发给客户端，旧版会当普通消息显示给会话的主人。
- 往主会话发消息的自动化（`chat_turn`，暂停的也算）旧版跑不了；960 的 down 还会把它改成 `run_only` 并删掉目标会话，再升级也找不回来。
- 主会话在旧版里就是普通会话，主人可以点「在新对话中继续」把它归档，或者删掉，项目却还指着它，再升级后定时检查会停。Lead Agent 离线时建的主会话没有开场提示，所以不能只看消息。
- 项目的 Lead Agent 和定时检查设置，完整回滚会永久丢掉。

工作台在 `multica_v1` 后面，默认关闭，没开过就不会有这些数据。有的话重新启动新版，向前修复；脚本不替 Owner 删数据。

步骤：

1. 停掉全部新版实例，等请求结束，确认不会被自动拉起。停机之前可以先查一次，但不能代替脚本停机后的检查：脚本看不出新版是否还在运行。
2. 第 3 段的「共同前置门禁」只在要退到 v0.16.1 或更早时需要；v0.17.0 的镜像认识受限的 skill。
3. 二选一。两个脚本在改任何东西之前都先执行共用的门禁 `server/rollback/m1010_gate.sql`，有上面任何一种工作台数据就拒绝：
   - **数据库留在新版**：执行 `psql "$DATABASE_URL" -X -f server/rollback/m1010_foreign_keys.sql`，看到最后一行 `restored the 51 foreign keys …` 再启动旧镜像。数据都留着，以后再升级，`migrate up` 会重新删掉这些外键。
   - **数据库也退到 857**：执行 `psql "$DATABASE_URL" -X -f server/rollback/m1010_858_963.sql`，看到最后一行 `rolled back 858-963: …` 再启动旧镜像。它包含上一条，另外还拒绝会永久丢失的密钥扫描记录和「自动打码」设置（丢了以后再升级会变回只提醒）。
4. **脚本拒绝时不要启动旧镜像**，这时什么都没改：重新启动新版。只有密钥扫描的数据挡住时，可以备份后清空，再跑脚本：

   ```sh
   pg_dump "$DATABASE_URL" --data-only -t secret_scan_setting -t secret_finding > secret_scan_backup.sql
   psql "$DATABASE_URL" -X -v ON_ERROR_STOP=1 -c 'DELETE FROM secret_finding; DELETE FROM secret_scan_setting;'
   ```

   以后再升级时，`migrate up` 完成之后、启动新版之前，执行 `psql "$DATABASE_URL" -X -v ON_ERROR_STOP=1 -f secret_scan_backup.sql` 放回去。清空以后如果决定不回滚，也在启动新版之前放回去。备份里有打码后的片段和指纹用的盐，按敏感文件保管。
5. 再往前退：接着执行 `m1009_833_857.sql`、`m1008_832.sql`、`m1011_819_831.sql`，旧镜像更早时按各段的门禁来。

恢复外键时，父行已经不在的子行按原外键的规则处理：级联的删掉，置空的清空，并打印条数；不允许删父行的那几个（创建人、所有者）则停下来报出是哪个外键，人工改好再跑。两个脚本中断、断线后都可以直接重跑，也可以改为 `migrate up` 继续升级。门禁通过以后，完整回滚丢掉的只有能重建或重新计数的：会话里已换下的智能体的续接状态、项目说明的修订号和更新时间、通知扫描的位置、用量队列的等待时间。重建 24 个索引、校验 51 个外键在大库上要一些时间，上线前在副本上量。

旧版的已知差别（两条路径都有）：不再扫描密钥，包括设成自动打码的工作区，这期间改过的评论，原来的扫描记录要到升级后再次编辑才更新；chat 里等多个 issue（条件类型 `issues`）或等 `ready` 状态的唤醒，旧版认不出来，条件满足时不触发，只在到期时叫醒一次。可以先列出来：`SELECT id, chat_session_id, title, condition FROM chat_wakeup WHERE status = 'active' AND (condition->>'type' = 'issues' OR condition->>'state' = 'ready');`

CI 的 `migrations-roundtrip` 执行这些脚本（`scripts/fork-rollback-m1010.sh`）：90 个版本各停一次（已执行没登记，每 10 个再测一次已登记）；两个脚本各抽样断开（24 处、16 处），在有项目、会话、自动化的库上分别验证重跑和改为继续升级，继续升级后数据与原来一致；工作台留下的每一种数据单独存在时（隐藏提示、暂停的 `chat_turn` 自动化、没有提示的主会话、只剩主会话标志、只剩 Lead Agent），两个脚本都拒绝，结构、登记和数据都没变；密钥扫描按上面的命令备份、回滚、升级、放回后一致。另外覆盖孤儿行的三种处理、恢复后级联删除生效、已在 857、有更新的迁移、没到 857，以及连着退到 818 再升级回来。

## 2026-12-30 同步：v0.17.2

合并基 `bfdc2dcd8`（v0.17.1，M-1010），上游 tag `v0.17.2`（`a1b38eb19`），192 个提交，不带 tag 之后的提交。合并提交 `735d8dbc5` 只解决文本冲突，语义修复是之后的单独提交。

**文本冲突 26 个文件**（`git merge-tree` 重放）：25 个文件共 43 处，另外 1 个是上游删、fork 改。没有舍弃 fork 功能，也没有改上游行为：

| 文件 | 处数 | 解法 |
|---|---|---|
| `server/cmd/multica/cmd_daemon.go` | 1 | 取上游的新注释，保留 fork 的 `underOwnLaunchAgent` 条件 |
| `server/cmd/server/router.go` | 1 | fork 的 `/cross-read-grants` 与上游的 `/storage-cleanup` 并存 |
| 9 种语言的 `packages/views/locales/*/settings.json` | 各 1 | 用 fork 的 MCP 配置文案 |
| `packages/views/settings/components/`：`mcp-tab.tsx`、`preferences-tab.tsx`、`preferences-tab.test.tsx`、`use-settings-tabs.ts`、`workspace-tab.tsx` | 1、3、1、2、1 | 上游的新布局，加 fork 的 OAuth 状态、默认落地页、Router / 进化两页、迭代阈值 |
| `packages/views/agents/components/agent-detail-inspector.description.test.tsx` | 删 / 改 | 上游删了（#13512），跟着删 |
| `packages/views/common/task-transcript/agent-transcript-dialog.tsx` | 3 | 上游的瀑布图，加 fork 的 API 重试行（M-316） |
| `packages/views/chat/chat-page.tsx`、`components/chat-window.tsx`、`use-chat-controller.ts`、`chat-session-header.tsx` | 3、2、4、1 | 取上游。会话逻辑挪到了 `use-chat-conversation.ts`、`chat-conversation-body.tsx`，fork 的钩子跟着搬过去，见下 |
| `packages/views/chat/components/chat-message-list.tsx` 及两个测试 | 5、1、1 | 见下 |
| `packages/views/chat/components/stick-to-bottom.ts` | 4 | 见下 |

三处要多说一句：

- **聊天页、悬浮窗、项目主会话共用一套会话代码**：以前 fork 的钩子在聊天页和悬浮窗各有一份，现在只在共用的 `use-chat-conversation.ts`（发到已归档会话时的提示、待办栏的上报）和 `chat-conversation-body.tsx`（「已在新对话中继续」横幅）里。
- **思考过程的新样式**：上游把过程、工具、错误合成一条时间线。流式输出时，fork 的 API 重试行仍放在时间线下面、答案上面；旧的折叠块随上游删掉，`isFailureStep` 没有调用了，和它的测试一起删。
- **滚动跟随**：上游改成按滚动位置判断（上滑超过 24 像素停止跟随，离底部 48 像素以内恢复）。fork 的触摸跟随（M-555）接到新的判断上，抖动不停止跟随、拖回底部恢复跟随都还在。`transcript-follow.ts` 的 `resync` 没有调用了，和它的测试一起删。

**文本合并不报、需要单独修的**：

- **打字选待办（M-714）**：上游在调用发送**之前**就清空输入框，待办栏的起点跟着丢了，手打的「2B」会发出去但记不上。起点现在保留到这一轮事件结束，发送时还读得到。`chat-conversation-integration.test.tsx` 从点发送开始检查这个先后。发送失败后上游把文字放回输入框，没有新的输入事件；发送途中保留起点并继续跟踪卡片，原样放回时接着用，直接重发照样记得上，途中变过的卡片不确认。这个保证只限同一会话内的本地回填，不含点 Stop 和服务端异步恢复的草稿。发送成功就丢掉起点。跟踪包在 `use-chat-conversation.ts` 返回的 `handleSend` 外面，所有失败出口都经过它。
- **API 重试被标成错误**：重试存成 `error` 类型的行，上游的瀑布图和结束后的过程列表会把它画成红色。两处都排除。
- **排队的消息**：上游删了输入框上方的队列列表，改成对话末尾的虚线气泡。`RouterChatDock` 去掉 `queue`；Super Agent 会话里排队的消息也显示在对话里，不在输入框上方那一块。
- **lean brief**：运行结束会杀掉它起的所有进程，要长期运行的服务只能用 `multica env start`；评论可以带回复按钮（`--action`）。`TestLeanBriefFollowsUpstreamSync1230V0172` 检查。
- **测试清理**：直接 `DELETE FROM chat_session` / `agent` 不再带走消息，fork 测试改用 `testutil.DeleteChatSessionByID`、`DeleteAgentsWhere`。

**删掉的 16 个外键，对 fork 的影响**：

- 9000 段迁移没有任何外键或级联，不受影响。
- fork 的生产代码只在两处删这些父行：迭代时删平台自己写的交接消息（`chatiterate/handoff.go`，不带附件），恢复草稿时删消息（`service/chat_api_retry_restore.go`，先解绑附件）。会话、评论、项目、工作区的删除都走上游的清理。不需要补清理代码。
- 写入侧：上游要求写子行前先锁父行。fork 往 `chat_message` 写的三处（迭代交接、批次、系统提示）都先锁会话；进化建 issue 用上游的 `CreateIssue`，自带项目锁。

**看过、不用改的**：

- **双方都改过的 123 个文件**：除上面改到的外，两边的增删行都完整保留；只有上游改过的文件，除有意加钩子的两个外与 tag 完全相同。Go 的重名声明、两个方向上改了签名的函数、TS 的导入导出和被删的文案 key 都用脚本查过，没有发现问题。
- **迁移按数字排序（#13379）**：以前按字符串排，9000 段在 `899_` 与 `900_` 之间执行；现在排在最后，以后上游的 1000 段也在它前面。已有数据库按版本名登记，不会重跑。9000 段只建、改 fork 自己的表，全新库换了顺序结果不变，`migrations-roundtrip` 的 `upgrade-matches-fresh` 检查。
- **运行结束杀进程（#13109）**：靠进程组和环境变量 `MULTICA_RUN_SCOPE` 认。fork 没有在运行里起常驻进程：OAuth MCP 代理在 daemon 进程里，launchd 起的 daemon 不带这个变量。但在运行里用 `&`、`nohup` 或不经 launchd 的 `multica daemon start` 起的东西会被一起杀掉。要退回旧做法设 `MULTICA_AGENT_PROCESS_CLEANUP=group`。
- **跨工作区只读（M-307）**：新的读接口（`GET /api/issues/{id}/tree`、`GET /api/chat/history/search`）不在白名单里，默认拒绝。
- **`GET /api/issues` 不再返回 `description`（#13580）**：fork 的代码不从列表读它。
- **项目会话的滚动摘要（#13530）**：只对项目主会话生效，和 fork 的会话迭代（M-353）不重叠；主会话本来就不能迭代。同一个提交还让所有会话在上下文超限失败后不再续接旧的模型会话；Super Agent 的增量批次（M-1113）遇到新会话本来就发完整批次，不受影响。
- **Multica 1.0 的单侧栏布局**在 `multica_v1` 后面，默认关闭。fork 的待办徽标（M-733）和默认落地页（M-752）接在现有侧栏上，新侧栏里没有核对。

**认证**：没有新的登录入口，`Auth` / `DaemonAuth` 没改。限流读整条 `X-Forwarded-For`（#13554），有空的或解析不了的一段就退回直连地址；密码登录用同一个函数，跟着变。登录页只把跳转收进一个函数。

**行为变化（release notes 只是提交列表，没有标出破坏性变更）**：

- 运行结束时，它起的所有进程都会被结束，见上。
- 系统代发的最终回复里提到的智能体、小队会被叫起来（#13439），以前不会。
- 智能体提问只通知该回答的人（#13488）。
- `GET /api/issues` 不再返回 `description`；直接调接口的脚本要改成逐个读 issue。
- 标题留空也能建 issue，配置了 `MULTICA_LLM_*` 时由模型起标题，会把描述发给它（过长时只发首尾）；没配置时取描述的第一句。
- 暂停、停用或归档的自动化，排队中的 webhook 作废（#13448）。
- 同一个智能体的 Codex MCP 登录在各次运行之间共享（#13491）。
- `local_directory` 的运行用固定的 worktree 路径（#13434）。
- Linux 上 daemon 更新时原地替换自己（#13438）。
- 副本数大于 1 又没有可用的 `REDIS_URL` 时后端拒绝启动，副本数从 `MULTICA_BACKEND_REPLICAS` 读（#13080）。
- 设置页合并了几个标签：API 令牌和 Multica MCP 归「访问」，标签和属性归一页；旧链接仍可用。

没有必填的新变量，没有新的功能开关。

**迁移 964–992（上游，29 个）**：与 fork 的 9000 段不冲突，不改 fork 的表。**不是只加表**：

| 迁移 | 内容 | 存量数据 |
|---|---|---|
| 964、992 | 清理附件的预览表及索引 | 新表 |
| 965 | `project` 加 `checkin_quiet_hours` | 空 |
| 966–981 | **删 16 个外键**：指向会话 5 个、会话消息 1 个、评论 4 个、项目 3 个、skill 2 个、成员 1 个 | 不改数据；清理改由应用代码做 |
| 982、983、990 | 3 个索引 | 不改数据 |
| 984–986、989 | 新表 `qoder_session_cleanup` 及 3 个索引 | 新表 |
| 987 | `issue_view_preference` 的 CHECK 多一种 `v1_sidebar` | 不变 |
| 988 | `comment` 加 `reply_actions` | 空 |
| 991 | `chat_session` 加 5 列（滚动摘要） | 空 |

索引都是单语句 `CONCURRENTLY`。删外键每条都要短暂独占子表和父表，`lock_timeout` 2 秒，拿不到就失败，下次启动重试；上游建议在低峰期先手工逐条执行，语句在 `server/cmd/migrate/README.md`。上游还要求先把带清理代码的版本**全部**换上再执行，v0.17.1 就是，所以必须从 v0.17.1 升级，不能从更早的版本滚动过来。

**退不回原状的**：966–981 的 down 是空操作（`SELECT 1`），外键不会回来。其余 13 个的 down 可用，但会丢掉这些列和表里的数据。

**回滚**：

1. **只换回 v0.17.1 镜像，数据库留在新版**：可以，不用跑脚本。v0.17.1 已经自己清理子行，不靠这 16 个外键；新加的列都可以为空，旧版不读。旧版看不到评论上的按钮和项目的安静时段。
2. **数据库也退到 963**（例如还要继续往更早的版本退）：停掉全部新版实例，等请求结束，确认不会被自动拉起，再执行

   ```sh
   psql "$DATABASE_URL" -X -f server/rollback/v0172_964_992.sql
   ```

   看到最后一行 `rolled back 964-992: …` 再启动旧镜像。它把 16 个外键也恢复，父行已经不在的子行按原来的规则删除或置空，并打印条数。
3. 库里有新版才有的数据（安静时段、评论按钮、会话摘要、新侧栏偏好、还没归档的 Qoder 会话）时，脚本列出条数并拒绝，什么都不改。确认可以丢，加 `-v accept_data_loss=1`。
4. 再往前退：接着按上一节执行 `m1010_858_963.sql` 等。

脚本中断后可以直接重跑，也可以改为 `migrate up` 继续升级。CI 的 `migrations-roundtrip` 执行它（`scripts/fork-rollback-v0172.sh`）。

## 2026-12-30 同步：v0.17.3

合并基 `a1b38eb19`（v0.17.2），上游 tag `v0.17.3`（`3c2aec8b4`），88 个提交，不带 tag 之后的提交。合并提交 `6ae17bb20` 只解决文本冲突，语义修复是之后的单独提交。

**文本冲突 12 个文件、17 处**，没有舍弃 fork 功能，也没有改上游行为：

| 文件 | 处数 | 解法 |
|---|---|---|
| `Dockerfile` | 1 | fork 的 `reset_password` 与上游的 `reset_two_factor` 都构建 |
| `packages/core/api/client.ts` | 1 | 发消息的请求体同时带 `submission_id` 和 `quoted_message_id` |
| `packages/core/platform/auth-initializer.tsx` | 2 | 两边读的配置都留 |
| `packages/core/realtime/use-realtime-sync-ws-instance.test.tsx` | 1 | 类型导入合并 |
| `packages/views/auth/login-page.tsx` | 2 | 密码、OIDC 与 passkey 按钮并存；passkey 进行中其他按钮都禁用 |
| `packages/views/chat/chat-page.tsx` | 1 | `RouterChatDock` 里放上游按 `multica_v1` 选择的唤醒条 |
| `packages/views/chat/components/chat-message-list.tsx` | 3 | 见下 |
| `packages/views/chat/components/chat-message-list.autoscroll.test.tsx` | 1 | 保留 fork 的行位置模型（M-555） |
| `server/cmd/server/main.go` | 1 | fork 的注册加上游的新注释 |
| `server/go.mod` | 1 | 间接依赖取并集 |
| `server/internal/handler/config.go` | 2 | passkey 字段与密码、OIDC 字段并存 |
| `server/pkg/db/generated/models.go` | 1 | 生成文件，两边的结构体都在，`sqlc-check` 核对 |

**聊天列表换掉了 Virtuoso**：上游改用自己的 `chat-virtual-list.tsx`（`@tanstack/react-virtual`），按行的 key 和行内偏移保持阅读位置，没量过的行按角色给固定估计值。fork 给 Virtuoso 打的两个补丁（M-360 的 `stable-first-item-index.ts`、`row-height-estimate.ts`）没有对象了，连同测试删掉。`e2e/chat-history-scroll.spec.ts` 不依赖列表的实现，留作验收：它查出新列表在顶端加载更早消息时，正在看的那行会跳（测到 333 像素），因为库把按估算高度算的位置写回页面，丢掉了刚量到的差额。fork 文件 `chat-prepend-anchor.ts` 在写回那一步按真实高度重算，`chat-virtual-list.tsx` 里有四处钩子；上游自己修了就可以删。`McpSignInButtons` 照旧包在列表外面。

**文本合并不报、需要单独修的**：

- **两步验证漏掉 fork 的密码登录**：上游只在邮箱验证码和 Google 登录后检查第二步。密码登录现在签发会话前也检查（`server/internal/handler/two_factor_fork.go`），网页端接了第二步的页面。以后上游再加登录检查，要同时看 `passwordLogin`。`TestPasswordLoginRequiresSecondFactor` 检查：开了两步验证的账号拿不到令牌和 cookie，完成第二步后才有。
- **OIDC 登录有意不过两步验证**（Owner 2026-12-30）：多因素交给 IdP 负责，`oidcExchange` 成功后直接签发会话，不看 `amr` / `acr`，也没有开关。代价是 IdP 没有强制多因素时，从 OIDC 进来会绕过账号自己开的两步验证。以后同步不要把它当成漏掉的检查补上。`TestOIDCSignInSkipsSecondFactor` 检查：同一个账号走 OIDC 直接登录，走密码和邮箱验证码仍要第二步。
- **折叠的运行会吞掉结果通知**：上游按「请求」归并通知，由这个请求里**最后结束**的运行判断结果。fork 折叠重复运行（M-280）时，被折叠的那次在真正完成的那次之后才标成取消；两次出自同一个请求时，请求会被当成中止，结果通知就丢了。现在被折叠的运行的结束时间记在覆盖它的运行之前。`TestForkRunDedup_FoldKeepsTheRequestResult` 检查。
- **恢复草稿丢引用**：消息可以引用本会话的旧消息了。`service/chat_api_retry_restore.go` 把重试失败的消息放回输入框时，要把引用一起带上。
- **lean brief**：问题卡自己能带附件；唤醒不会通知人。`TestLeanBriefFollowsUpstreamSync1230V0173` 检查。
- **待办选择气泡的内边距**：上游的检查不再允许 `px-3.5`，跟着聊天气泡改成 `px-4`。
- **测试清理**：直接 `DELETE FROM issue`、`agent_task_queue`、`chat_session`、`issue_label` 不再带走子行，fork 测试改用 `testutil` 的删除函数。

**删掉的 39 个外键，对 fork 的影响**：

- 9000 段迁移没有任何外键或级联，不受影响。
- fork 的生产代码不删这些父行（会话、issue、运行、智能体、运行时、标签、小队、自动化、飞书安装），删除都走上游自带清理的入口，不需要补清理代码。
- fork 写子行的两处用的是上游带父行锁的查询：迭代建会话（`chatiterate/iterate.go`）、进化写评论（`evolution/apply.go`）。

**看过、不用改的**：

- **最终回复在事务里预留**：完成运行的事务先在 `issue_pending_report` 登记，评论随后写，没写成由扫描补。fork 的三个钩子（取代、折叠、自动迭代）位置和先后不变。
- **收件箱写入放进了事务**：Router 的拦截器（M-97）仍走自己的连接，最多等 250 毫秒，只读 issue 和评论、只写 `router_hold`，不与事务抢锁。事务失败重试时，影子记录可能多一条。
- **智能体列表精简（#13672）**：不再带说明和描述，老版本的网页和桌面端除外。fork 的三处调用（用量、进化配置、Router 页）和提示词只用它找 ID。
- **跨工作区只读（M-307）**：没有新的读接口进白名单，默认拒绝。
- **带引用的批次**：Super Agent 的增量批次（M-1113）要求内容与存库的逐字相同，一起送达的消息带引用时发完整批次。

**已知限制**：会话迭代（M-353）把排队的消息移到新会话时，消息引用的旧消息留在原会话，新会话里显示引用不可用，智能体看到的是「原消息已不存在」。消息正文不受影响。

**行为变化**：

- `GET /api/issues?open_only=true` 返回 400（#13628），改用 `status_categories=unstarted,started` 加分页。
- `GET /api/agents` 不带说明和描述（#13672），要用就逐个读；`GET /api/agents/{id}/tasks` 的 `result` 恒为空（#13668）。
- 通知按请求归并：一个 issue 上互不相干的请求各自通知，不再互相覆盖。
- 平台自己安排的唤醒按智能体的 Access 设置判断（#13686）；任务令牌的限流算在智能体所有者头上（#13627）。
- 项目访问权限在运行领取时再查一次，撤权后排队的运行会被取消，原因是 `project_access_revoked`（#13670）。
- 小队成员把活交给人时，不再叫醒外部小队的组长（#13631）。
- 引用聊天里的旧消息；工作区和自动化可以设安静时段。

**新的可选变量**，没有必填的：`FF_TWO_FACTOR_AUTH`（两步验证，默认关）、`MULTICA_TWO_FACTOR_SECRET_KEY`（验证器密钥的加密密钥，不设就不能绑定验证器）、`MULTICA_PASSKEY_RP_ID`。

**打开两步验证之前**：它不管 OIDC 登录（见上）。要让从 OIDC 进来的人也过多因素，在 IdP 上强制。

**迁移 993–1045（上游，53 个）**：与 fork 的 9000 段不冲突，不改 fork 的表。**不是只加表**：

| 迁移 | 内容 | 存量数据 |
|---|---|---|
| 993–1026 | **删 39 个外键**：指向 issue 13 个、智能体 7 个、运行 6 个、飞书安装 5 个、运行时 3 个、自动化 3 个、小队 1 个、标签 1 个 | 不改数据；清理由应用代码做，v0.17.2 就已经在做 |
| 1028 | 新表 `issue_pending_report` | 新表 |
| 1029、1030、1031、1033、1034、1035、1044 | 加列（含安静时段、检查说明、引用、项目频道、验证器） | 不改已有列 |
| 1031、1036、1041 | 项目频道、两步验证、passkey 的新表 | 新表 |
| 1027、1032、1037、1038、1042、1043 | 索引 | 不改数据 |
| 1039、1040 | **改现有约束**：`verification_code.purpose` 的 CHECK 多一种 `two_factor`，先 `NOT VALID` 再校验 | 旧约束只允许 `login`、`account_deletion`，是新约束的子集，存量数据必然满足 |
| 1045 | 重写触发器函数并加列 | 不改已有数据 |

删外键要短暂独占子表和父表，`lock_timeout` 2 秒，拿不到就失败，下次启动重试；放在低峰期。上游要求先把带清理代码的版本**全部**换上再执行，所以必须从 v0.17.2 升级。

**退不回原状的**：993–1026 和 1040 的 down 是空操作（`SELECT 1`）。其余的 down 可用，但会丢掉这些列和表里的数据，包括两步验证的绑定。

**回滚**：

1. **只换回 v0.17.2 镜像，数据库留在新版**：可以，不用跑脚本。v0.17.2 已经自己清理子行。**但旧镜像不认识两步验证，开了的账号只凭第一步就能登录**，直到再升级；绑定的数据还在。
2. **数据库也退到 992**：停掉全部新版实例，等请求结束，确认不会被自动拉起，再执行

   ```sh
   psql "$DATABASE_URL" -X -f server/rollback/v0173_993_1045.sql
   ```

   看到最后一行 `rolled back 993-1045: …` 再启动旧镜像。它把 39 个外键也恢复，父行已经不在的子行按原来的规则删除或置空，并打印条数；智能体的运行时或小队的组长不存在时先停下，什么都不改，人工改好再跑。
3. 库里有新版才有的数据（两步验证、passkey、项目频道、安静时段、检查说明、引用、还没送达的报告）时，脚本列出条数并拒绝，什么都不改。确认可以丢，加 `-v accept_data_loss=1`。
4. 再往前退：接着按上一节执行 `v0172_964_992.sql` 等。

脚本中断后可以直接重跑，也可以改为 `migrate up` 继续升级。CI 的 `migrations-roundtrip` 执行它（`scripts/fork-rollback-v0173.sh`）。

## 2026-12-30 同步：v0.17.4

合并基 `3c2aec8b4`（v0.17.3），上游 tag `v0.17.4`（`62f74502c`），79 个提交，不带 tag 之后的提交。合并提交 `0c00a8341` 解决文本冲突，并把待办计数移进上游新的共享 hook；其余语义修复是之后的单独提交。

**文本冲突 20 个文件、23 处**，没有舍弃 fork 功能，也没有改上游行为：

| 文件 | 处数 | 解法 |
|---|---|---|
| `packages/views/chat/components/chat-session-header.tsx` | 1 | 上游的加载骨架加 fork 的 Super Agent 标记 |
| `packages/views/chat/components/chat-thread-list.tsx` | 2 | 两边的 hook 都留；徽标用上游样式，读屏标签用 fork 的待办说法 |
| `packages/views/chat/components/chat-virtual-list.tsx` | 1 | fork 的阅读位置锚点与上游的 `reportHeight` 都留 |
| `packages/views/chat/components/stick-to-bottom.ts` | 1 | effect 依赖取并集 |
| `packages/views/layout/app-rail.tsx` | 2 | 用上游的共享 hook `useChatUnreadCount` |
| `packages/views/locales/*/settings.json`（8 种语言） | 8 | fork 的「默认落地页」与上游的「布局」文案都留 |
| `packages/views/search/root-view.tsx` | 1 | 导入合并，保留 `landingPathFor` |
| `packages/views/search/search-command.test.tsx` | 1 | 用上游的相对时间 |
| `packages/views/settings/components/preferences-tab.tsx` | 2 | 「启动」与「布局」两节都留 |
| `packages/views/settings/components/workspace-tab.tsx` | 1 | fork 的会话迭代阈值与上游的加载判断都留 |
| `server/internal/handler/issue.go` | 1 | 上游的 `processChildEvents` 与 fork 的 `SuperAgentScope` 都留 |
| `server/internal/handler/project_access.go` | 1 | 先执行 fork 的跨工作区附件拒绝，再执行上游的项目聊天附件检查 |
| `server/internal/service/task.go` | 1 | 项目聊天走上游的 `publishProjectChatActivity`，其他聊天仍受 fork 的回复提醒规则控制 |

**文本合并不报、需要单独修的**：

- **新侧栏的 Chat 数字漏掉待办**：上游的新旧侧栏共用 `useChatUnreadCount`，fork 的待办计数（M-733）改在这个 hook 里做，两个侧栏都算。`app-rail.test.tsx`、`v1-sidebar.test.tsx` 检查。
- **收件箱对账会误归档后到的结果**：上游的一条交接通知可以后来变成请求的结果，到达时间记在新列 `result_at`。fork 的对账（`agentrouter/inbox_resolve.go`）原来只看 `created_at`，会把「issue 离开等待之后才到的结果」归档。现在取两者中较晚的；归档那一步再核对 `result_at` 没变，因为等行锁期间通知可能正好变成结果。`TestInboxResolveReconcileKeepsAResultThatArrivedLater`、`TestInboxResolveReconcileRacingAResult` 检查。
- **聊天列表的锚点会过期**：上游让行高变化直接改 DOM，不再触发 React 渲染，fork 的 `chat-prepend-anchor.ts` 就记不到新位置。现在列表变化时也刷新；插入更早的消息到写回之间不刷新。`chat-prepend-anchor.test.ts` 和 `e2e/chat-history-scroll.spec.ts` 检查。

**每人自己的 Lead Agent 聊天（#13752）、新侧栏（#13731）**：都在 `multica_v1` 后面，默认关，本段没有改任何开关的默认值。项目聊天不参与 fork 的会话迭代（`chatiterate` 排除 `IsProjectMain`）；跨工作区只读（M-307）没有把新接口 `/api/chat/project-activity` 放进白名单，默认拒绝。

**凭据打码**：评论、提问和系统回复写库前统一打码的改动（#13862）**不在 v0.17.4，在 v0.18.0**。本段只扩充了 `pkg/redact` 的规则（#13735、#13773、#13791）。合入 v0.18.0 时要核对 fork 自己写正文、现在没有经过 `redact` 的地方：

- `evolution/apply.go`（提案的评论）、`evolution/notice.go`、`evolution/effect_store.go`
- `service/router_chat_notice.go`、`service/router_chat_run.go`（批次消息）
- `service/chat_iteration_handoff_fork.go`、`chatiterate/iterate.go`（会话迭代的交接）
- `agentrouter/notice.go`（收件箱通知）、`agentrouter/owner_todo.go`（待办卡和备注）

**认证与权限**：登录流程没有改动。项目聊天的会话、附件和运行现在跟随项目的可见性。

**行为变化**：

- 排队顺序改为：优先级每高一级相当于多等一小时，低优先级不会一直排不到；改 issue 的优先级会带动它排队中的运行。
- 子任务每一波全部关闭时都会唤醒父任务（#13751），不再只唤醒一次。
- `no_agent_route` 的适用范围扩大。
- 搜索超时会返回部分结果，用 `comments_incomplete` 标出。
- 项目聊天不能移到其他项目，附件不能转给 issue。
- PR 正文里的「Requested by」不再带 `@`。

**升级 daemon 才有的**（先升服务端，再升 daemon；旧 daemon 能继续用）：

- Go 构建缓存由 daemon 管理，默认上限 20 GiB。
- 磁盘剩余低于 30 GiB 或 15% 时加紧清理；低于 5 GiB 或 10% 时**停止领取新任务**。小盘的运行环境升级前先核对剩余空间。
- 自己重启时等服务端恢复；空闲看门狗准时触发。

**新的可选变量**，没有必填的：`MULTICA_GC_GO_CACHE_MAX_BYTES`（0 为关闭）、`MULTICA_GC_DISK_LOW_WATERMARK`、`MULTICA_GC_DISK_CRITICAL_WATERMARK`。

**迁移 1046–1054（上游，9 个）**：与 fork 的 9000 段不冲突，不改 fork 的表，不删外键。**不是只加表**：

| 迁移 | 内容 | 存量数据 |
|---|---|---|
| 1046、1048、1051、1054 | 索引，`CONCURRENTLY` | 不改数据 |
| 1047 | 新表 `project_member_chat` | 新表 |
| 1049 | **改现有约束**：`issue_view_preference.scope_type` 的 CHECK 多一种 `v1_projects` | 旧约束是新约束的子集，存量数据必然满足；重建时短暂独占这张表并校验全表，`lock_timeout` 2 秒，拿不到就失败，下次启动重试 |
| 1050 | `user.layout_tour_seen_at` 列 | 不改已有列 |
| 1052 | **删索引** `idx_agent_task_queue_claim_candidates`，由 1051 代替 | 不改数据；旧镜像仍能用 004 建的索引 |
| 1053 | `inbox_item.settled_at`、`result_at` 列 | 不改已有列 |

**退不回原状的**：结构都能退回。数据会丢：成员自己的项目聊天的关联（1047）、新侧栏的项目列表设置（1049）、谁看过布局引导（1050）、收件箱的「已处理」标记和结果到达时间（1053）。

**回滚**：

1. **只换回 v0.17.3 镜像，数据库留在新版**：可以，不用跑脚本。成员自己的项目聊天在旧版里看不到，再升级就回来。
2. **数据库也退到 1045**：停掉全部新版实例，等请求结束，确认不会被自动拉起，再执行

   ```sh
   psql "$DATABASE_URL" -X -f server/rollback/v0174_1046_1054.sql
   ```

   看到最后一行 `rolled back 1046-1054: …` 再启动旧镜像。
3. 库里有成员自己的项目聊天或新侧栏的项目列表时，脚本列出条数并拒绝，什么都不改。确认可以丢，加 `-v accept_data_loss=1`；聊天的消息还在，但和项目的关联不会再回来。1050 和 1053 的数据不计数，直接丢。
4. 再往前退：接着按上一节执行 `v0173_993_1045.sql` 等。

脚本中断后可以直接重跑，也可以改为 `migrate up` 继续升级。CI 的 `migrations-roundtrip` 执行它（`scripts/fork-rollback-v0174.sh`）。

## 2026-12-31 同步：v0.18.0

合并基 `62f74502c`（v0.17.4），上游 tag `v0.18.0`（`6fa2e2ea9`），99 个提交，不带 tag 之后的提交。合并提交 `c6fcf4db6` 只解决文本冲突；语义修复、打码、回滚脚本是之后的单独提交，所以合并提交自己编译不过。

**文本冲突 11 个文件、13 处**，没有舍弃 fork 功能，也没有改上游行为：

| 文件 | 处数 | 解法 |
|---|---|---|
| `CLI_AND_DAEMON.md` | 1 | fork 的仓库缓存几行保留，工作区根目录一行用上游新版 |
| `apps/web/app/(auth)/login/page.tsx` | 1 | 上游的新结构（在桌面打开的提示）加 fork 的 `oidc` |
| `packages/core/package.json` | 1 | 两边的 export 都留 |
| `packages/views/chat/components/chat-conversation-body.tsx` | 2 | 导入都留；fork 的「已迭代」横幅与上游的 `pendingFocusRequest` 都留 |
| `packages/views/chat/components/chat-session-header.tsx` | 1 | 上游的「在桌面打开」在前，fork 的菜单项在后 |
| `packages/views/search/root-view.tsx` | 1 | 用上游的 `useProjectWorkbenchEnabled`，保留 `landingPathFor` |
| `packages/views/settings/components/preferences-tab.tsx` | 2 | 默认落地页与新标签页两行、「启动」与「桌面应用」两节都留 |
| `packages/views/settings/components/use-settings-search-index.ts` | 1 | 两边的条目都留 |
| `server/go.sum` | 1 | 取并集 |
| `server/internal/daemon/daemon.go` | 1 | 两个变量都留 |
| `server/internal/handler/config.go` | 1 | 上游的 `PasskeySignInAvailable` 与 fork 的密码、OIDC 配置都留 |

**文本合并不报、需要单独修的**：

- **密码和 OIDC 登录的会话**：上游把会话分成浏览器 cookie（`client=login`）和响应体里的令牌（`client=login_token`），浏览器推送只认前者。`passwordauth.go`、`oidcauth.go` 改用 `issueLoginSessions`。可信代理的类型也改成了 `netip.Prefix`。
- **恢复放弃的聊天草稿**：上游把失败原因分成原文 `diagnostic`（只用来判断）和打码后的文本（用来存）。fork 加在 `service/task.go` 的调用改传 `diagnostic`，否则判断读到的是打码后的文字。
- **Super Agent 的系统消息不推送到浏览器**：订阅了推送的浏览器不再显示本地横幅，而 fork 的 `PostRouterChatNotice` 不发 `chat:done`，上游的推送看不到它。`browser_delivery.go` 多接一个事件。
- **精简版运行说明**：原来写 `in_review` 不会唤醒父任务，现在父任务可以设成「子任务交付即唤醒」，`runtime_config_lean.go` 跟上上游的说法。

**两步验证（#13879）**：上游删掉了开关 `two_factor_auth`，对所有人开放。设了第二步的账号，邮箱验证码、Google 和**密码登录都要第二步**；**OIDC 登录不要**，由 IdP 负责。环境里残留的 `FF_TWO_FACTOR_AUTH=false` 不起作用。`TestPasswordLoginRequiresSecondFactor`（含残留开关为关的情况）、`TestOIDCSignInSkipsSecondFactor` 检查。

**OAuth 撤销（#14019）**：只改 Multica 自己作为授权方的 `/oauth/revoke`：现在校验客户端身份，撤销失败会报错而不是返回成功。fork 的自动续期（`mcpoauth/keepalive.go`）和聊天里的「重新登录」按钮是 Multica 作为客户端去连别人的 MCP，两者没有共用的代码路径，不用改。

**凭据打码（#13862）**：上游在评论、提问和运行结果写库前打码。fork 自己写正文的路径不经过那些函数，逐个核对如下。规则和上游一样：智能体写的正文用 `redact.Comment`，写库前做；人写的文字不改。

| 位置 | 结论 |
|---|---|
| `evolution/apply.go` | 补：提案 issue 上的评论 |
| `evolution/proposal_store.go` | 补：提案 issue 的标题和描述 |
| `evolution/effect_store.go` | 补：收件箱的标题和正文；评论走 `apply.go` 的同一个函数 |
| `evolution/condense.go` | 补：月度精简评审里复制的智能体名字 |
| `evolution/notice.go`、`job.go` | 不需要：只有固定文案 |
| `service/router_chat_notice.go` | 补：消息入口，存下来的和通知里的预览都是打码后的 |
| `service/router_chat_run.go` | 补：批次消息 |
| `service/chat_iteration_handoff_fork.go` | 补：交接消息 |
| `chatiterate/iterate.go`、`handoff.go`、`auto.go`、`carryover.go` | 补：交接文档、决定卡、带到新会话的历史、新会话的标题和旧会话里的通知；旧会话自己的标题和消息不改 |
| `agentrouter/notice.go` | 补：收件箱通知 |
| `agentrouter/exclusion.go` | 补：排除的理由 |
| `agentrouter/hold.go` | 补：`router_hold` 里收件箱项副本的标题和正文 |
| `agentrouter/owner_todo.go` | 补：待办卡的标题、正文、选项和撤回理由；键、issue 和 HEAD 不动 |

不打码的：

- Owner 自己写的待办备注和答复（`router_owner_todo_note`、`owner_words`）：人写的文字，和上游一致。
- 进化提案里要逐字应用的配置值：提案入库前由 `evolution.Redact` 检查，带凭据的直接拒绝。它在 fork 自己的规则之后再跑一遍上游的 `redact.Comment`，上游新增的格式不用另外抄。
- `router_event`：事件的 id 和字段变化，不含正文。
- 智能体的订阅状态：智能体自己的工作数据，进批次消息时打码。

`TestOwnerTodoMasksCredentials`、`TestOwnerNoticeMasksCredentials`、`TestExclusionReasonMasksCredentials`、`TestHoldShadowMasksCredentials`、`TestNextTitle`、`TestIterateMasksCredentialsInItsCopies`、`TestEvolutionProposalMasksCredentials`、`TestEvolutionEffectMasksCredentials`、`TestEvolutionCondenseReviewMasksCredentials`、`TestEvolutionProposalRejections`、`TestIterateChatSessionMasksCredentialsInEvents`、`TestRouterChatWritesMaskCredentials` 检查。以后 fork 新增写正文的路径，也要在写库前打码。

**行为变化**：

- **评论列表默认只返回最近 200 条**，`--limit` 最大 2000，更早的用 `X-Multica-Next-Before` 游标取。靠一次调用拿到全部评论的脚本和智能体说明要改。
- 访问令牌读很大的评论列表另有限流（每人每个 issue 每小时 30 次），跟随 API 限流的动作，没开 API 限流就不生效。
- 父任务可以设成「子任务交付即唤醒」。新建的工作区默认是这样，已有的工作区不变，仍等子任务关闭。
- 停在 blocked 的 issue，按处理人路由的评论现在会起运行。
- 指派给小队时，负责人的运行环境离线也会排队，不再拒绝。
- `task:progress` 不再经 WebSocket 发给客户端。
- `/oauth/revoke` 校验客户端并报告失败。
- 技能附件上限提高到 2 MiB。
- 新的项目工作台有单独的开关 `new_project`，默认关。

**升级 daemon 才有的**（先升服务端，再升 daemon；旧 daemon 能继续用）：

- Codex 首轮没有输出时最多等 6 分钟，不再过早判失败。
- 运行时写进 worktree 的文件不会进智能体的提交；环境还在使用的 worktree 不清理。
- 一次 WebSocket 请求检查全部运行中的任务；本地 PR 有变化时才同步。

**变量**：

- **`MULTICA_TRUSTED_PROXIES` 现在管所有取客户端地址的地方**（限流、webhook、请求日志、审计）。`RATE_LIMIT_TRUSTED_PROXIES` 是弃用的旧名，仍然有效，两个都设时取并集。只设了旧名的部署不用马上改；两个设得不一样的，上线前确认并集里的地址段都可信。
- 新的可选变量：`WEB_PUSH_PRIVATE_KEY`、`WEB_PUSH_CONTACT`（两个都设才开浏览器推送）、`RATE_LIMIT_API_PAT_UNIT_BYTES`、`RATE_LIMIT_API_PAT_HEAVY_COMMENT*`。
- 身份验证器应用要配 `MULTICA_TWO_FACTOR_SECRET_KEY`，没配就只能用 passkey。

**迁移 1055–1062（上游，8 个）**：与 fork 的 9000 段不冲突，不改 fork 的表，不删外键。**不是只加表**：

| 迁移 | 内容 | 存量数据 |
|---|---|---|
| 1055 | **改现有约束**：`issue_child_event.kind` 的 CHECK 多 `changed`、`ran` 两种；加列 `previous_status`；加触发器，子任务的运行结束时记事件 | 旧约束是新约束的子集，存量数据必然满足。新约束先不校验（`NOT VALID`），只短暂独占这张表，`lock_timeout` 2 秒，拿不到就失败，下次启动重试 |
| 1056 | 校验 1055 的约束 | 扫描全表，不挡读写 |
| 1057 | `issue.status_changed_at` 列和触发器 | 存量行取迁移那一刻，不重写表 |
| 1058 | 替换视图 `effective_issue_blocker` | 结果不变，只是更快 |
| 1059、1061、1062 | 索引，`CONCURRENTLY` | 不改数据 |
| 1060 | 新表 `browser_push` | 新表 |

**退不回原状的**：结构都能退回；1055 自己的 down 把旧约束留在未校验状态，回滚脚本补上校验。数据会丢：浏览器推送的订阅（1060），issue 状态最近一次变化的时间（1057），子任务事件的 `previous_status` 和还没处理的 `changed`、`ran` 事件（1055）。

**回滚**：

1. **只换回 v0.17.4 镜像，数据库留在新版**：可以，不用跑脚本。但旧镜像的两步验证默认关：不设 `FF_TWO_FACTOR_AUTH=true` 就不问第二步。
2. **数据库也退到 1054**：停掉全部新版实例，等请求结束，确认不会被自动拉起，再执行

   ```sh
   psql "$DATABASE_URL" -X -f server/rollback/v0180_1055_1062.sql
   ```

   看到最后一行 `rolled back 1055-1062: …` 再启动旧镜像。
3. 库里有浏览器推送的订阅时，脚本列出条数并拒绝，什么都不改。确认可以丢，加 `-v accept_data_loss=1`；各人要在各自的浏览器里重新打开。1055 和 1057 的数据不计数，直接丢。
4. 再往前退：接着按上一节执行 `v0174_1046_1054.sql` 等。

脚本中断后可以直接重跑，也可以改为 `migrate up` 继续升级。CI 的 `migrations-roundtrip` 执行它（`scripts/fork-rollback-v0180.sh`）。

## 2026-12-31 同步：v0.19.0

合并基 `6fa2e2ea9`（v0.18.0），上游 tag `v0.19.0`（`f1decae6d`），98 个提交，不带 tag 之后的提交。合并提交 `90befd351` 只解决文本冲突；语义修复、回滚脚本是之后的单独提交，所以合并提交自己编译不过。

**文本冲突 29 个文件、31 处**，没有舍弃 fork 功能，也没有改上游行为：

| 文件 | 处数 | 解法 |
|---|---|---|
| `CLI_AND_DAEMON.md`、`server/internal/daemon/config.go` | 各 1 | fork 的设置和上游的 `MULTICA_ENV_PUBLIC_HOST` 都留 |
| `apps/mobile/components/chat/chat-timeline.tsx`、`apps/mobile/components/issue/run-transcript.tsx` | 各 1 | fork 的重试行和上游的提示行（`notice`）都留 |
| `apps/mobile/locales/{en,zh-Hans,zh-Hant}/issues.json` | 各 1 | 两条文案都留 |
| `packages/views/chat/components/chat-thinking-stream.tsx`、`packages/views/common/task-transcript/trace-event-presenter.ts` | 各 1 | 重试行和提示行都留 |
| `packages/views/issues/components/inline-comment-run.tsx` | 2 | 同上 |
| `packages/views/locales/*/agents.json`（9 种语言） | 各 1 | 两条文案都留 |
| `packages/views/settings/components/mcp-tab.test.tsx` | 1 | 两边的 mock 都留 |
| `server/internal/daemon/diskusage.go` | 1 | 用上游可取消的并行扫描，仍把 fork 的暂存克隆计入总量 |
| `server/internal/daemon/repocache/cache.go` | 2 | 保留 fork 可取消的 clone 和 fetch，上游「不写 bitmap」的设置移进去（`rebuild.go`） |
| `server/internal/handler/agent_secrets.go` | 1 | 两边的函数都留 |
| `server/internal/handler/auth.go` | 1 | 保留 fork 的 `findOrCreateUserIn`；编译进去的停用名单跟上游一起删 |
| `server/internal/handler/comment.go` | 1 | fork 的函数名，上游的新注释 |
| `server/internal/handler/project_access.go` | 1 | fork 的跨工作区拒绝，放在上游前移的项目聊天检查之后 |
| `server/internal/middleware/auth.go` | 1 | 用上游的 switch，fork 对已取消请求返回 499 的处理放进 default 分支 |
| `server/pkg/db/queries/chat_cancel.sql` 和它的生成文件 | 各 1 | 两个条件都要：提示行和重试行都不算有输出 |

**文本合并不报、需要单独修的**：

- **清理附件会误删**：上游的存储清理（#14198）现在也永久删除「没有任何地方引用」的旧附件，但它只查上游的表。只在 fork 表里被引用的文件会被当成没人用：待办卡和选项、待办备注和答复、暂缓的通知、Owner 通知、订阅状态、进化提案和可以回滚的配置快照。`storage_cleanup_fork.go` 补查这些表，查不了就一个都不删。不能写进上游的 sqlc 查询：fork 的表是在 `DO` 块里建的，sqlc 看不见。**以后 fork 加存正文的列，要加进这个查询**，否则 `TestStorageCleanupCoversEveryContentColumn` 会红。
- **密码和 OIDC 登录**用的内置停用名单没有了，见下。
- **恢复会话被拒后重开**：上游改成按「没有旧会话」重新生成整段提示，fork 在 `prompt.go` 的条件（`forFreshFallback`）不再需要，已删。
- 跟上改了签名的函数：`enqueueMentionTask`、`routeAssigneeFallback`、`dispatchIssueRun`、`NewAccountStates`。
- 上游的新 lint 规则要求日期和数字按界面语言显示，进化设置页的运行列表改了一处。

**账号停用（#14194）**：编译进代码的停用名单换成 `"user".suspended_at`，由运维用 `/app/maintenance account suspend` 操作，见 `docs/account-suspension.md`。

- 密码登录：密码正确但账号停用时返回 403 `account disabled`，不给令牌、cookie，也不给两步验证的挑战；密码错误时回答和以前一样，不透露账号已停用。
- OIDC 登录：返回 `account_disabled`。首次登录（按邮箱匹配）和已绑定的都拒绝，首次登录被拒时不新建绑定。
- 解除停用后都能重新登录。
- `TestPasswordLoginRefusesSuspendedAccount`、`TestPasswordLoginSuspendedAccountGetsNoChallenge`、`TestOIDCSignInSignupPolicy`、`TestOIDCSignInBoundAccountStillChecked` 检查。

**MCP 登录地址发现（#13550）**：fork 的 MCP OAuth 用得到。`mcpoauth/server.go` 调用的 `DiscoverOAuthServer`、`DiscoverOAuthForIssuer` 都经过 `authorizationMetadataURLs`，issuer 带路径时多试一个 `<issuer>/.well-known/openid-configuration`。fork 仍要求文档里的 issuer 完全一致。

**运行没读到的回复（#14119）**：会变成智能体的下一次运行。「一次操作只起一次运行」不会把它折叠掉：回复晚于认领，不满足折叠条件。`TestForkRunDedup_MissedSteerKeepsItsRun` 检查。

**行为变化**：

- 新邀请链接默认 7 天、100 人，最多 30 天、1000 人；移除成员时，工作区的邀请链接全部停用。
- 存储清理也删没人引用的旧附件。仍然只在管理员手动执行时才删。
- 维护端口 `MAINTENANCE_PORT` 要令牌：服务端每次启动生成，写在自己的临时目录里。`/app/maintenance` 会自己读；直接调端口的脚本要改。
- 把 issue 从小队改派出去，小队还没开始的运行会取消。
- 智能体发起的运行算在启动它的人头上，不再算 issue 创建者。
- 阻塞中的 issue 上，被中断的评论运行会自动重试。
- 上传碰到存储上限时，所有者和管理员收到收件箱通知。
- 收件箱去掉悬停按钮，「标记完成」移进菜单。
- 项目聊天不再自动换新的模型会话。

**升级 daemon 才有的**（先升服务端，再升 daemon；旧 daemon 能继续用）：

- 运行环境的提示显示成系统提示，不再像智能体说的话；fork 的 MCP 未登录提示也是。Claude 连不上的 MCP 会点名。
- 子模块里的改动会进智能体的分支。
- 可选变量 `MULTICA_ENV_PUBLIC_HOST`：让 issue 上的预览链接用局域网地址。

**迁移 1063–1072（上游，10 个）**：与 fork 的 9000 段不冲突，不改 fork 的表，不删外键。**不是只加表**：

| 迁移 | 内容 | 存量数据 |
|---|---|---|
| 1063–1066、1070、1072 | 索引，`CONCURRENTLY` | 不改数据 |
| 1067 | `entitlement_limit_overage` 加列：已通知过哪些上限 | 默认空 |
| 1068 | `"user"` 加 `suspended_at`、`suspended_by`、`suspended_reason` | 默认空 |
| 1069 | `workspace_share_link` 加 `code_hash`、`code_sealed`，`code` 改为可空 | **改存量**，见下 |
| 1071 | `storage_cleanup_preview_attachment` 加列 | 默认 false |

**1069 对正在生效的邀请链接**：

- **2026-11-29 00:00 UTC（北京时间 08:00）之前创建的，全部停用**，要用就重新建。
- 其余的：没有有效期的改成 7 天；有效期最长不超过迁移后 30 天；没有人数上限的，改成已用次数加 100。

上线前可以先看会停用哪些：

```sql
SELECT workspace_id, created_at, expires_at, max_uses, use_count
FROM workspace_share_link WHERE is_active AND created_at < '2026-11-29 00:00:00+00';
```

**退不回原状的**：结构都能退回，数据不能：

- 1069 停用的链接、补上的有效期和人数上限都不恢复。
- 1068 的停用状态会丢，**停用的账号又能登录**。
- 1067 的通知记录会丢，最多重复通知一次。

配了 `MULTICA_DATA_KEY_KMS_KEY_ID` 的部署，新链接只存密文，旧镜像读不了。回退（包括只换镜像）前要用新镜像执行 `./agent_secrets decrypt`，否则 down 和回滚脚本都会拒绝。没配就没有密文，不用做。

**回滚**：

1. **只换回 v0.18.0 镜像，数据库留在新版**：没有密文链接时可以，不用跑脚本。但旧镜像不认停用，停用的账号又能登录。
2. **数据库也退到 1062**：停掉全部新版实例，等请求结束，确认不会被自动拉起，再执行

   ```sh
   psql "$DATABASE_URL" -X -f server/rollback/v0190_1063_1072.sql
   ```

   看到最后一行 `rolled back 1063-1072: …` 再启动旧镜像。
3. 有停用的账号时，脚本列出个数并拒绝，什么都不改。确认可以让它们重新登录，加 `-v accept_data_loss=1`。有密文链接时总是拒绝，先解密。
4. 再往前退：接着按上一节执行 `v0180_1055_1062.sql` 等。

脚本中断后可以直接重跑，也可以改为 `migrate up` 继续升级。CI 的 `migrations-roundtrip` 执行它（`scripts/fork-rollback-v0190.sh`）。

## 2026-12-31 单独挑入：验证码每日上限

上游 [#14293](https://github.com/multica-ai/multica/pull/14293)（`bc80d22ec`），在 v0.19.0 之后、还没进发版。只挑这一个提交，没有冲突，内容和上游逐行一致；不依赖 v0.19.0 之后的其他提交。**以后同步到包含它的版本时**，这些文件两边相同，保留一份即可。

- **上限**：同一邮箱、同一用途（登录、注销账号、开启两步验证各算各的），从第一次发码起 24 小时内发满 10 次后，每小时最多再发一次；满 24 小时、并且到了允许再发的时间，才重新计数：例如第 10 次在第 23 小时 50 分发出，要等到第 24 小时 50 分。两次之间至少隔 60 秒，和以前一样。`name+tag@` 和 `name@` 合并计数。用掉一个验证码，这个用途的计数清零。
- **和按邮箱锁定的关系**：两者各记各的表，同时生效。锁定（`verification_code_lockout`）管输错次数，上限（`verification_code_send`）管发码次数；输错、锁定、锁定到期都不影响发码计数，换新码也不解除锁定。只有输对验证码才同时清掉两者；开了两步验证的账号，此时还没完成登录。`verification_code_limits_fork_test.go` 检查。
- **密码和 OIDC 登录**不看也不清这两张表，到了上限照常能登录，同一个测试文件检查。
- **解除某个邮箱的上限**：`DELETE FROM verification_code_send WHERE email = '<去掉 +tag 的小写邮箱>';`

**迁移 1079**：只新建一张表，不改现有表。编号保持上游的，中间空着 1073–1078：迁移程序按版本名逐个判断有没有执行过，空号不影响现在执行，以后补进来也会执行，不会重做 1079。

**回滚**：只换回旧镜像不用动数据库，旧镜像不认这张表，也就没有每日上限。要接着执行 `v0190_1063_1072.sql` 时，它会因为 1079 在而拒绝，先停掉全部新版实例，再执行

```sh
psql "$DATABASE_URL" -X -f server/rollback/1079_verification_code_send.sql
```

看到 `rolled back 1079: …` 再继续。只丢最近 24 小时的发码计数。已经执行了 1080 或更新的上游迁移时，脚本会列出它们并拒绝，先退掉那些；补进来的 1073–1078 不挡。

## 一次操作只起一次运行（M-280）

逻辑在 fork 自己的文件里（见 `docs/fork-run-dedup.md`），上游文件只各加一行钩子，同步时确认它们还在原位、上下文语义没变：

- `server/internal/handler/issue_trigger.go`：`dispatchIssueRun` 的 `case "agent":` 第一行调用 `h.forkPrepareHandoffRun`。它必须在智能体运行入队**之前**，因为要先腾出被取代运行占的槽位。上游如果把入队挪出 `dispatchIssueRun`，钩子跟着挪到新的入队点前面。
- `server/internal/service/issue_trigger.go`（M-325）：`WillEnqueueRun` 的 `case "agent":` 返回的 `IssueRunTrigger` 要带 `WorkflowHandoff: in.EnteredHandoffStep`，`forkPrepareHandoffRun` 靠它识别交接。2026-12-14（M-898）起上游自己在 agent 分支设这个字段，fork 那一行已删；上游以后如果又去掉，交接取代会静默失效，`TestForkRunDedup_UpdateIssueHandoff*` 会先失败。
- `server/internal/handler/comment.go`：`triggerTasksForComment` 里 `steerCommentAgentTriggers` 之后、`enqueueCommentAgentTriggers` 之前调用 `h.forkSupersedeForComment`。必须在入队之前（先取消被取代的运行），在转向之后（已经转给运行中回合的触发不算）。
- `server/internal/handler/daemon.go`：`CompleteTask` 里 `reconcileCommentsOnCompletion` 之后、`NotifyTaskFinished` 之前调用 `h.forkFoldCoveredRuns`。必须在补发之后（补发出来的运行也按同样条件判断），在唤醒 daemon 之前（否则排队运行可能先被领取）。

`ForkFoldCoveredQueuedRuns`、`ForkListRunsSupersededByComment` 直接读 `agent_task_queue`、`comment`、`activity_log` 的列（`trigger_evidence_kind`、`workflow_step`、`comment_thread_id`、`coalesced_comment_ids`、`activity_log.action` 的取值、`comment_thread_root_id()` 等）。上游改了这些列或 `activity_log` 的动作名，CI 的 `sqlc-check` 只能发现列不存在，取值改名要对着 `TestForkRunDedup_*` 的失败去看。上游如果自己修了 multica-ai/multica#7237（完成补发重复），对照着看 fork 的取代和并入是否还需要。

## 进化的指标来源（M-296）

全部在 fork 文件里，上游文件一行不改：新文件 `server/internal/evolution/signals_metrics.go`、`server/internal/evolution/structure_review.go`（每周结构复盘，挂在 fork 文件 `job.go` 的 `startRun` 上）、`server/internal/evolution/metric_evidence.go`（`metric` 证据，由 fork 文件 `proposal_store.go` 调用）、`server/internal/handler/evolution_metrics.go`（及各自的测试）、`server/cmd/server/evolution_handoff_metrics_test.go`，`evolution_data.go`、`config.go`、`cmd_evolution.go`、`packages/core/evolution/schemas.ts` 是 fork 已有文件。没有迁移。

同步时要看的是它手写 SQL 依赖的上游数据形状，`sqlc-check` 只能发现列不存在，发现不了取值改名：

- `activity_log.action` 的 `status_changed`（`details` 的 `from`、`to`，工作流交接时的 `handoff_to_type`、`handoff_to_id`、`handoff_from_*`）和 `assignee_changed`（`details` 的 `from_type`、`from_id`、`to_type`、`to_id`，以及 fork 的 `router_from_*`），写入方在 `server/cmd/server/activity_listeners.go`。上游在那里「有工作流交接就不写 assignee 行」，指标按这条规则不去重；上游如果改成两行都写，交接会被计两次，`TestEvolutionMetricsCountsWorkflowHandoffs` 会先红；
- `agent_task_queue` 的 `status` 取值（`completed`、`failed`、`cancelled`）、`started_at`、`completed_at`、`chat_session_id`、`autopilot_run_id`、`trigger_comment_id`、`trigger_evidence_kind`；
- `issue_workflow.steps` 的 `back_status_key`（经 `issueworkflow.DecodeSteps`）、`issue_status` 的 `key`、`name`、`category`。

上游改了这些，`TestEvolutionMetricsSource` 会先红；对照 `git diff <合并基> upstream/main -- server/cmd/server/activity_listeners.go` 看。

## OAuth MCP 预注册客户端（M-295）

逻辑在 fork 文件里：`server/internal/mcpoauth/client.go`、`server/internal/handler/mcp_oauth_client.go`、`server/pkg/remotemcp/oauth_issuer_fork.go`、`packages/views/mcp-oauth/mcp-oauth-client-secret.ts`，迁移 `9027_mcp_oauth_client`。上游文件里的钩子：

- `server/internal/handler/agent.go`：`UpdateAgent` 里 `forgetRemovedAgentMCPOAuthEntries` 之后调用 `h.settleChangedAgentMCPOAuthClients(r.Context(), existing, updated)`。`existing` 必须是写入前的智能体（比较新旧 `mcp_config` 的客户端）。
- `server/internal/handler/workspace_mcp_api.go`：`UpdateWorkspaceMcpServer` 在 `UpdateWorkspaceMcpServer` 查询之前读旧配置（`workspaceMCPOAuthConfigBefore`），成功之后调用 `settleChangedWorkspaceMCPOAuthClient`。上游如果把这个更新改成事务或换了查询名，两行钩子跟着挪。
- `packages/views/agents/components/tabs/mcp-server-dialog.tsx`：表单状态的 `oauth` 字段、`oauthClientSecretSet` / `onSaveOAuthClientSecret` 两个 prop，以及 `handleSave` 里「先 `onSave` 存条目、再存 client secret」那一段；secret 失败后用 `savedEntry` 记住已存的条目，再次保存只重试 secret（重名校验也放过这个名字），页脚显示 `McpOAuthSavedEntryNote`。
- `packages/views/agents/components/tabs/mcp-config-tab.tsx`、`packages/views/settings/components/mcp-tab.tsx`：各一个 `use…McpOAuthClientSecret` 调用和传给对话框的两个 prop。
- `packages/views/settings/components/mcp-tab.test.tsx`：react-query 的 mock 多了 `useQueryClient`。
- `server/internal/handler/workspace_delete_manifest_test.go`：`mcp_oauth_client` 登记为随工作区删除。
- `server/internal/handler/agent_secrets.go`（M-343）：文件末尾两个只做转发的 fork 函数 `workspaceMcpServerEntry`、`agentMcpServerEntry`。上游把智能体的 `mcp_config` 和工作区 MCP 库条目改成可静态加密（见 `docs/agent-secret-encryption.md`），加密后明文列是 NULL；上游的守卫测试 `TestAgentSecretColumnsOnlyAccessedThroughCodec` 只允许这个文件直接读这些列。fork 的 OAuth MCP 代码一律经 codec 读：智能体用 `h.agentMcpConfig`，绑定条目和库条目用这两个函数。读不出来时什么都不改（不删连接、不标重连、claim 不挂载）。`mcp_oauth_sealed_test.go` 在加密打开的情况下覆盖保存配置、列表和 claim。

`oauth_issuer_fork.go` 和上游 `oauth.go` 同包，直接用它的未导出函数和类型（`probeResourceMetadataURL`、`protectedResourceMetadataURL`、`validateOAuthURL`、`getOAuthJSON`、`authorizationMetadataURLs`、`containsString`、`protectedResourceMetadata`、`authorizationServerMetadata`）。上游改名会直接编译失败；上游如果改了 `DiscoverOAuth` 的检查（比如新增对元数据的校验），要对照着同步到 `DiscoverOAuthForIssuer`，文本合并不会提示。

阶段二（手工端点、`resource`、`audience`，M-295）只改 fork 文件，新增 `server/internal/mcpoauth/server.go`，上游文件没有新钩子。手工端点在连接时走上游 `remotemcp.ValidateOAuthMetadata`（与发现到的端点同一套 SSRF 检查和运维白名单）；上游如果改了它的检查范围，手工端点跟着变，要确认它仍然校验授权端点和 token 端点。

阶段二另外补了规范要求的两项校验，也都在 fork 文件里：`remotemcp.DiscoverOAuthServer`（`oauth_issuer_fork.go`）代替上游 `DiscoverOAuth` 做 OAuth 条目的发现，多了 RFC 8414 §3.3 的 `issuer` 校验，并读出 `authorization_response_iss_parameter_supported`；上游 `DiscoverOAuth` 不动，Plugin 等其他调用方行为不变。上游以后如果自己给 `DiscoverOAuth` 加了 issuer 校验，可以考虑合回去。回调的 RFC 9207 `iss` 校验在 `server/internal/mcpoauth/issuer_response.go`，预期的 issuer 编码在 state 里（存的是整个 state 的哈希），没有给 `mcp_oauth_state` 加列。

阶段三（额外授权参数白名单，M-295）同样只改 fork 文件，新增 `server/internal/mcpoauth/authorization_params.go`，上游文件没有新钩子。白名单键在服务端 `authorizationParamKeys` 和前端 `MCP_OAUTH_AUTHORIZATION_PARAMS` 各一份，要一起改。

## OAuth MCP 闲置连接的后台续期（M-1063）

默认关闭，开关 `mcp_oauth_keepalive_v1`（`FF_MCP_OAUTH_KEEPALIVE_V1`），并且要求 `mcp_oauth_v1` 也开着。逻辑在 fork 文件里：`server/internal/mcpoauth/keepalive.go`、`server/internal/handler/mcp_oauth_keepalive.go`、`server/internal/featureflags/mcp_oauth_keepalive_fork.go`、`server/pkg/remotemcp/oauth_lifetimes_fork.go`、`packages/views/mcp-oauth/mcp-oauth-idle-limit.ts`，迁移 `9040_mcp_oauth_keepalive`（只新增一张表）。上游文件里的钩子：

- `server/pkg/remotemcp/oauth.go`：`OAuthTokenResponse` 多一个 `Lifetimes` 字段，`requestOAuthToken` 的响应结构内嵌 `oauthLifetimeFields`，返回时填 `response.lifetimes()`。上游如果自己开始解析 `refresh_token_timeout` 之类的字段，改用上游的。
- `server/cmd/server/main.go`：`RunOwnerTodoHandOvers` 之后一行 `defer h.StartMCPOAuthKeepAlive(sweepCtx)()`。必须是 `defer`，并且在 `defer pool.Close()` 之后注册：退出时要等进行中的续期写完，否则会丢掉刚换到的 refresh token。
- `server/internal/featureflags/keys.go`：对前端公布这个开关。
- `packages/views/agents/components/tabs/mcp-server-dialog.tsx`：`oauthIdleLimit` prop，以及 `handleSave` 里存条目之后、存 client secret 之前的那一段。`mcp-config-tab.tsx`、`mcp-tab.tsx` 各一个钩子调用和一个 prop。
- `server/internal/handler/workspace_delete_manifest_test.go`：`mcp_oauth_keepalive` 登记为随工作区删除。

闲置上限存在新表里，不放进条目 JSON 的 `auth`：`mcpoauth.ParseEntry` 拒绝不认识的键，回滚到旧版本后这些条目会挂不上。

## 聊天里的 MCP「重新登录」按钮（M-1070）

跟着 `mcp_oauth_v1` 走，没有新开关、新接口和迁移。连接接口的请求体多一个可选的 `confirmed_hosts`（用户看过并确认的手填端点主机）：和条目当前的主机不一致时返回 409 `mcp_oauth_hosts_changed`，不发起登录；旧客户端不带它，不检查。智能体在回复里写 `[…](mention://mcp/<agent id>/<条目名>)`，聊天把它显示成一行状态加按钮；状态、权限和登录地址都来自已有的 `/api/agents/{id}/mcp-oauth`。逻辑在 fork 文件里：`server/internal/mcpsignin/`（链接格式和给智能体的说明，server 与 daemon 共用）、`server/internal/daemon/mcp_sign_in.go`、`packages/views/mcp-oauth/mcp-sign-in-link.tsx`、`mcp-sign-in-href.ts`、`mcp-oauth-return.ts`。链接格式在 Go 的 `mcpsignin.Href` 和前端的 `parseMcpSignInHref` 各一份，要一起改。上游文件里的钩子：

- `packages/views/rich-content/rich-content.tsx`：`RichLink` 在 `isMentionHref` 分支之前认出这种链接。上游如果给 `mention://` 加了 `mcp` 类型，要改名避开。
- `packages/views/chat/components/chat-message-list.tsx`：`Virtuoso` 外面包一层 `McpSignInButtons`。没有这一层，链接只显示文字（评论、待办都是这样）。
- `packages/views/platform/open-external.ts`：桌面端把主进程的结果返回给调用方（上游是 `void` 掉），打不开浏览器时按钮才能提示重试。
- `server/internal/handler/agent.go`、`daemon.go`：claim 的 `mcp_oauth_sign_in` 字段；`server/internal/daemon/types.go` 对应的字段。
- `server/internal/daemon/prompt.go`：`perTurnContextBlocks` 里一行 `buildMCPSignInBlock(task)`。旧 daemon 不认识这个字段，行为和以前一样，所以要升级 daemon 智能体才会知道断的是哪个 MCP。
- `server/internal/service/builtin_skills/multica-platform/references/mentions.md`：「An MCP sign-in link for a chat」一节。

## 查看 MCP 的工具（M-1096）

没有开关和迁移。两个只读接口：`GET /api/workspaces/{id}/mcp-servers/{serverId}/tools`（工作区库条目，任何成员）和 `GET /api/agents/{id}/mcp-tools?name=<条目名>`（智能体自己的条目，能读它 MCP 配置的人）。读不到时返回 200 加 `problem` 代码，不带对方服务器的原文。OAuth 条目只用当前查看者自己的连接；智能体自己的 OAuth 条目只有所有者能看。查看不能弄坏连接（`TokenSource.ViewCredential`）：只在令牌到期或快到期、并且有 refresh token 时续期，和后台续期一样只有 `invalid_grant` 才标成需要重新连接；对方返回 401 时只报告，不改连接。工作区开了 `always_redact_env` 时，智能体自己的条目一律拒绝，和 `GET /api/agents/{id}` 一致。发出去的请求头值、令牌和地址里的密钥如果被对方写进工具的名称或说明，不论长短，整个名称或说明都不返回，只留 `name_withheld` / `description_withheld` 标记（`tools_fork.go` 的 `sentValues` 列出了全部凭证位置）；地址里只有 16 个字符以上的路径段算凭证，域名和短路径不算。请求头只有一个例外（M-1102，在 `ServerTools` 里）：`X-MCP-Servers`（LiteLLM 网关用它选服务）的值和这个条目在 Multica 里的名字逐字相同（区分大小写）时，不算凭证，因为看列表的人本来就看得到这个名字。其他情况一律算凭证：单凭请求头的名字不够（GitHub 的设置 `X-MCP-Exclude-Tools`，在 LiteLLM 是发给服务 `exclude` 的请求头，里面可以是密钥），对方返回的工具名也不能当依据。条目名同时作为密钥在别的请求头里发出时，仍然隐藏。所以用网关选服务的条目，名字要和请求头里的服务名逐字一致，工具名才看得到。带固定请求头的条目不享受 `MULTICA_MCP_OAUTH_ALLOWED_ORIGINS`，内网地址一律不连。

逻辑在 fork 文件里：`server/internal/handler/mcp_tools.go`、`server/internal/mcpoauth/tools.go`、`server/pkg/remotemcp/tools_fork.go`（复用上游的 `OpenSession`、`ListTools` 和 `Session.client`）、`packages/core/workspace/mcp-server-tools.ts`、`packages/views/common/mcp-server-tools.tsx`，文案在 `mcpoauth.json` 的 `tools`。`problem` 代码在 Go 的 `mcpTools*` 和前端的 `PROBLEMS` 各一份，要一起改。上游文件里的钩子：

- `server/cmd/server/router.go`：两条路由，都带 `RequireHumanActor`（`TestEveryAgentConfigurationRouteRefusesMachineCredentials` 会检查第一条）。
- `packages/views/common/mcp-server-row.tsx`：`tools` prop、行的 `flex-wrap`，以及包住 `connection` 的 `McpConnectionSlot`（手机上单独占一行）。
- `packages/views/agents/components/tabs/mcp-config-tab.tsx`、`packages/views/settings/components/mcp-tab.tsx`：每一行渲染 `McpServerTools`；智能体页的另外两种行同样加了 `flex-wrap`，工作区条目那种行也用 `McpConnectionSlot`。
- `packages/core/package.json`：一条 export。
- `apps/docs/content/docs/agents-create*.mdx`：一段「查看工具」。

## 跨工作区只读授权（M-307）

逻辑在 fork 文件里：`server/internal/crossread/`、`server/internal/middleware/cross_ws_read_fork.go`、`server/internal/handler/cross_ws_read_fork.go`、`server/internal/featureflags/cross_workspace_read_fork.go`、`server/cmd/multica/cmd_workspace_read_grant_fork.go`、`server/cmd/migrate/crossread_migrations.go`，迁移 `9028`–`9030`，说明见 `docs/cross-workspace-read.md`。上游文件里的钩子，都标着 `Modified for the mouse9527/multica fork (M-307)`：

- `server/internal/middleware/auth.go`：`mat_` 分支里，`rejectDeniedUser` 之后、`checkTaskTokenWorkspaceTarget` 之前调用 `serveCrossWorkspaceRead`。它必须在 `checkTaskTokenWorkspaceTarget` 之前（那里会拒绝别的工作区），也必须在把 `X-Workspace-ID` 改写成绑定工作区之前（否则看不到请求指向哪里）。返回 false 时一切照旧。
- `server/internal/middleware/workspace.go`：`buildMiddleware` 解析出工作区之后、任务令牌兜底检查之前调用 `serveCrossWorkspaceReaderMember`。
- `server/internal/handler/actor_guards.go`：`isMachineCredentialActor` 多一个 `middleware.ActorSourceCrossWorkspaceReader`。上游注释写明「未登记的来源按人类对待」，漏掉这一行，只读身份就能通过 `RequireHumanActor`。
- `server/internal/handler/handler.go`：`getWorkspaceMember` 开头先问 `middleware.CrossWorkspaceReaderMember`。只读身份没有 member 行，按用户查成员的读接口（状态、workflow、squad 等）靠它拿到合成成员。
- `server/internal/handler/project_access.go`：`requireAttachmentVisible` 里，附件不挂在 issue 或评论上、并且属于 chat（`isChatAttachment`：`chat_session_id`、`chat_message_id` 或 chat 运行的 `task_id`）时，只读身份直接 404；文档等其它附件照常可读。上游如果给附件加了新的 chat 归属列，要加进 `isChatAttachment`；改了附件可见性的判断，要确认这个分支仍然在最前面。
- `server/internal/handler/workspace.go`：删除工作区的步骤里多一步 `crossread.DeleteWorkspaceData`。
- `server/cmd/server/router.go`：主路由组在 `middleware.Auth` 之前 `Use(middleware.WithCrossWorkspaceRead(...))`；owner/admin 组里挂 `/cross-read-grants`。
- 测试：`cmd/server/cross_workspace_read_integration_test.go` 的 `TestCrossWorkspaceReadAllowlistAgainstTheRouter` 遍历全部路由，白名单只能放行读接口、每条都要对应已注册的路由；上游删改路由后它会先红。
- 测试登记：`workspace_delete_manifest_test.go` 两张表；`fork_private_project_routes_test.go` 的 `cross-read-grants/{grantId}`。

同步时要看的语义点（文本合并不会提示）：

- 上游新增读路由不会自动进白名单（默认拒绝，安全）；需要时手工加进 `crossWorkspaceReadRoutes`。上游如果把某个白名单里的 GET 改成有写入副作用，要从白名单里拿掉。
- 上游如果新增按 `X-User-ID` 查成员、但不经过 `getWorkspaceMember` 的读路径，只读身份在那里会得到 404/403（失败即拒绝，不会越权），按需补钩子。
- 上游如果改了 secret 脱敏的判断（目前按 owner/admin 角色或资源 owner 判断），要确认合成角色 `cross_ws_reader` 仍然拿不到 secret。
- 上游如果新增机器凭据类型或改了 `isMachineCredentialActor`，保留这一行。

## 从当前 chat 迭代出新 chat（M-353）

逻辑在 fork 文件里：`server/internal/chatiterate/`、`server/internal/agentrouter/chat_iterate.go`、`server/internal/handler/chat_iterate_fork.go`、`server/internal/service/chat_iteration_handoff_fork.go`、`server/pkg/protocol/chat_iterate_fork.go`、`server/internal/featureflags/chat_iterate_fork.go`、`packages/core/chat-iterate/`、`packages/views/chat-iterate/`，说明见 `docs/chat-iterate.md`。没有迁移。上游文件里的钩子：

- `server/internal/handler/daemon.go`：
  - `CompleteTask` 里 `forkFoldCoveredRuns` 之后、`NotifyTaskFinished` 之前调用 `h.forkAutoIterateChat`；`failTask` 里 `NotifyTaskFinished` 之前也调用一次。必须在终态事务提交之后（读的是已落库的状态和用量），在唤醒 daemon 之前（否则同一 chat 的下一轮可能先被领取，又续接一次超大会话）。
  - chat 领取分支末尾（设置 `ThreadName` 之后）调用 `h.forkChatIterationClaim`：没有可续接的会话时把新 chat 的接续上下文放在本轮输入前面；要续接的会话超过阈值时不再续接（迭代并把这一轮移到新 chat，迭代不了就从新会话开始），并改写 `task.ChatSessionID`、`resp.ChatSessionID`、`resp.PriorSessionID`、`resp.ChatResumeMessage`。它必须在 `resp.ChatMessage` 和续接字段都组装完之后、`finalizeClaimDelivery` 之前；上游改了这些字段的组装位置，钩子跟着挪。
- `server/cmd/server/router.go`：chat 会话路由里 `r.Post("/iterate", h.IterateChatSession)`。
- `server/internal/featureflags/keys.go`：`EvaluateFrontendPublicFlags` 里发布 `chat_iterate_v1`。
- `packages/views/chat/components/chat-session-header.tsx`：`useChatIterateMenu` 的一行导入、一行调用、菜单里的 `{iterate.menuItem}` 和 `{iterate.dialog}`。
- `packages/views/chat/components/chat-message-list.tsx`：Router 批次卡片那一行判断多了 `isChatIterationMessage`，一行导入。
- `packages/core/package.json`：`./chat-iterate` 导出。
- `packages/views/chat/chat-page.tsx`、`packages/views/chat/components/chat-window.tsx`（M-473）：各一行导入、一行 `chatIteratedBanner(...)` 调用，状态横幅的三元链最前面多了 `iteratedBanner ? iteratedBanner :`。
- `server/internal/handler/chat.go`（M-498）：`visibleChatMessages` 里跳过 onboarding kickoff 的判断多了一个条件，也跳过 `protocol.ChatMessageKindChatIterationHandoff`（新 chat 第一轮的隐藏输入）。
- `server/pkg/db/queries/chat.sql`（以及生成的 `chat.sql.go`，M-498）：`ListChatSessionsByCreator`、`ListAllChatSessionsByCreator` 取最新消息的子查询在 fork 已有的 Router 批次过滤之后多一行 `AND m.message_kind != 'chat_iteration_handoff'`；`LockUserChatInputByTask`（v0.17.1 之前是 `DeleteUserChatMessageByTask`）在排除 `wakeup` 之后多一行排除 `chat_iteration_handoff`，停止一轮时不会把交接输入当成草稿还给 Owner。上游改了这两处的过滤条件，这几行跟着挪。
- `packages/views/chat/components/use-chat-controller.ts`（M-473）：一行导入、一行 `useChatArchivedSendFailure(wsId)`，`handleSend` 里 `sendChatMessage` 失败的 `catch` 开头一行 `if (handleArchivedSend(err)) return false;`，以及 `handleSend` 依赖数组里的 `handleArchivedSend`。上游改了发送失败的处理位置，钩子跟着挪。

同步时要看的语义点：`chatiterate` 手写 SQL 直接读写 `chat_session`（`status`、`session_id`、`work_dir`、`last_read_at`、`pinned_at`、`created_at`）、`chat_message`（`message_kind`、`created_at`；`lastActivity` 照抄了 `ListChatSessionsByCreator` 里取最新消息的过滤条件，上游改了会话列表的排序或这个过滤，要跟着改）、`chat_wakeup`（`status`、`updated_at`）、`agent_task_queue`（非终态取值 `queued`、`deferred`、`dispatched`、`waiting_local_directory`、`running`，`chat_input_task_id`）、`task_usage`、`task_message.type`（`tool_result` 之后出现 `text` / `thinking` / `tool_use` 算一次新的模型请求）、`channel_chat_session_binding`、`lark_chat_session_binding`。上游给任务加了新的非终态、改了 wakeup 触发时的加锁顺序（目前是 wakeup 行 → chat 行）或 `fire` 的快照比较字段，要对照 `Iterate` 的加锁顺序和「忙」判断；上游给 chat 加了新的挂载对象（按 `chat_session_id` 指向会话的表），要决定是否随迭代迁移。项目的主会话（`is_project_main`，v0.17.1 起）不迭代，因为项目和往主会话发消息的自动化都指着它。

## Windows 自启动改为无窗口后台启动（M-564）

逻辑在 fork 文件里：`server/cmd/multica/cmd_daemon_autostart_login.go`（隐藏子命令 `daemon autostart run`、Run 值的拼装、登录时的重试）和 `cmd_daemon_autostart_login_windows.go`（取 System32 下的 `conhost.exe`）。Run 值是 `<System32>\conhost.exe --headless "<multica.exe>" daemon autostart run [--profile <name>]`。上游文件里的钩子：

- `server/cmd/multica/cmd_daemon_autostart_windows.go`：`platformWriteAutostart` 用 `windowsLoginRunCommand(profile, spec)` 代替上游的 `windowsAutostartCommand(spec)`。旧的 `--foreground` 值和新值不同，靠同一个比较被改写，所以 `daemon start` 的自愈会顺手迁移老登记。
- `server/cmd/multica/cmd_daemon_autostart.go`：文件头注释和 `daemonAutostartCmd` 的 `Long` 里 Windows 的说法。
- `server/cmd/multica/cmd_daemon_autostart_windows_test.go`：期望值改成新 Run 值，多了一段老值迁移。

Run 值不超过 259 个字符（Run 键命令上限 MAX_PATH）：超长时先改用可执行文件的 8.3 短路径，还超长就去掉 conhost，直接登记 `"<multica.exe>" daemon autostart run`（比旧的 `--foreground` 命令短，所以凡是旧值放得下的安装都能迁移）。启动器在 Windows 上先把自己转成脱离控制台的子进程（`cmd_daemon_autostart_login_windows.go` 的 `detachAutostartLauncher`，非 Windows 是 `cmd_daemon_autostart_login_other.go` 里的空实现），这种登记只会让控制台窗口闪一下。连直接登记都放不下才报错、不写入。启动器把「仍在启动」的 daemon 等到就绪或退出，退出了就在 30 分钟窗口内重试。

同步时要看的语义点：`daemon autostart run` 直接调用上游的 `runDaemonBackground`、`requireDaemonAuth`、`resolveHealthPort`、`checkDaemonHealthOnPort`、`daemonIdentityMismatch`。上游如果改了后台启动在「已在运行」「仍在启动」时的返回值，要对照 `startDaemonFromLogin` 的判断；上游如果自己把 Windows 自启动改成不挂窗口，删掉 fork 的钩子，保留登录重试的需求再看怎么合。

## Super Agent chat 的待发事件（M-659）

逻辑在 fork 文件里（说明见 `docs/router.md`「chat 里的待发事件和立即发送」）：`server/internal/agentrouter/chat_pending.go`、`server/internal/handler/agent_router_chat_pending.go`、`packages/core/router/pending.ts`、`packages/core/router/pending-helpers.ts`、`packages/views/router/router-chat-pending.tsx`、`apps/mobile/data/queries/router-pending.ts`、`apps/mobile/components/chat/router-pending-bar.tsx`。没有迁移。`agentrouter` 里的 `capture.go`、`reconcile.go`、`dispatch.go`、`chat.go`、`store.go`、`register.go` 和 `server/internal/chatiterate/iterate.go` 都是 fork 文件，在事件写入、批次投出、回合结算、订阅暂停 / 恢复 / 删除 / 改绑和 chat 迭代之后推送。chat 批次在调度事务里入队（`server/internal/service/router_chat_run.go` 的 `EnqueueRouterChatRunInTx`，也是 fork 文件）：上游 `TaskService` 的 `TxStarter` 接口被 `pgx.Tx` 满足（savepoint），上游如果改了这个接口或 `broadcastTaskEvent` / `NotifyTaskEnqueued` 的签名，要一起调整。上游文件里的钩子：

- `packages/views/chat/chat-page.tsx`：一行导入，`<ChatQueue>` 和 `<ChatInput>` 之间一个 `<RouterChatDock …>`（M-732 起待发条和待办条合在这个组件里）。`router_chat` 关闭时它不读查询也不取工作区上下文。
- `packages/core/types/events.ts`：`WSEventType` 多一个 `"chat:router_pending"`，`WSEventPayloadMap` 多一行 `{ chat_session_id: string }`。
- `packages/core/package.json`：`./router/schemas`、`./router/pending-helpers` 两个导出（手机端只能从纯模块子路径导入）。
- `apps/mobile/data/api.ts`：三行导入，`getRouterChatPending`、`sendRouterChatPending` 两个方法（放在 `markChatSessionRead` 前面）。
- `apps/mobile/app/(app)/[workspace]/(tabs)/chat.tsx`：一行导入，`<ChatComposer>` 上面一行 `<RouterPendingBar sessionId={activeSessionId} />`。
- `apps/mobile/locales/{en,zh-Hans,zh-Hant}/chat.json`：`router_pending` 段（web 的文案在 fork 的 `router` 命名空间里，九种语言都加了 `pending` 段）。

同步时要看的语义点：`chat:router_pending` 靠 `server/cmd/server/listeners.go` 的 `isChatPrivateEvent`（`chat:` 前缀）只发给 chat 的创建者；上游改了这条规则，要确认它仍然不会广播到整个工作区。web 的 `use-realtime-sync.ts` 对没有专门处理的事件按前缀刷新，`chat` 前缀目前没有刷新项；上游如果加了，这个事件会顺带触发它。手机端的 `ws.on` 依赖 `WSEventType` 里有这个类型。

## Super Agent 批次到点就发（M-671）

逻辑全在 fork 文件里（说明见 `docs/router.md`「到点就发（M-671）」）：新增 `server/internal/agentrouter/due_timer.go` 及测试 `due_timer_db_test.go`，改了 fork 文件 `dispatch.go`（`dueSub.WhenDue`，`dispatchOne` 在锁内复核到期；失败结算在退回的事件 `payload` 里写 `returned_by_task_id`）、`chat_pending.go`（`announcePending` 里重定定时器，`estimated_at` 改为到期时间）、`register.go`（`router_chat` 打开时建定时器、订阅任务结束事件）。没有迁移，没有改上游文件。

同步时要看的语义点：回合一结束就结算，靠上游 `events.Bus` 上的 `task:completed`、`task:failed`、`task:cancelled`（`server/pkg/protocol/events.go`）在任务状态提交之后发布，载荷是 map、带 `retry_pending`（`server/internal/service/task.go` 的 `taskEvent` 和失败时的附加字段）。上游如果改了这些事件名、发布时机或载荷形状，回合结束不会立刻结算，批次退回到下一次派发任务才投；`TestADueBatchWaitsForTheOpenTurn` 直接调处理函数，测不到发布方的变化，要对照上游改动看。
