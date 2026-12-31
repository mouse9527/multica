# 密码登录（fork）

本文件属于 `mouse9527/multica` fork，上游 `multica-ai/multica` 没有这部分功能。代码在 `server/internal/passwordauth/`。实施跟踪见 #42。

本文件随实施阶段补充；当前内容对应阶段 1（#37：数据表、凭据存取、哈希封装）、阶段 2（#38：开关、接口、失败锁定、限流；#39：管理员重置命令）和阶段 3（#40：网页端登录表单与设置密码）。

打开开关、上线前检查、Owner 实测清单、安全测试汇总和已接受的风险见 [password-login.md](password-login.md)（阶段 4，#41）；本文件写设计与实现细节。

## 数据表

迁移 `9018_passwordauth_user_credential` 新建 `user_credential`，不改现有表（包括 `user`）。fork 的迁移编号从 9000 起，取当时最大号加一；CI 的 `migrations-roundtrip` 会对所有 fork 迁移做 up/down 往返，见 [fork-ci.md](fork-ci.md)。

| 列 | 说明 |
|---|---|
| `user_id` | 主键：一个用户最多一条凭据；没有行就是没设密码 |
| `password_hash` | PHC 字符串 `$argon2id$v=19$m=..,t=..,p=..$<salt>$<hash>`，自带盐和参数，校验只读它 |
| `algo` | 目前只允许 `argon2id`（CHECK 约束） |
| `params` | 生成该哈希时的参数（JSON），便于运维统计还有多少哈希停在旧参数，不必解析哈希 |
| `failed_count`、`locked_until` | 按账号的失败计数与锁定，策略见下文「失败锁定与限流」；`locked_until` 为 NULL 表示未锁 |

- 无外键（`AGENTS.md`）。上游目前没有删除用户的代码；以后若有，删除方要一并删这张表的行。
- 唯一性由主键保证，没有其他索引，所以没有 `CONCURRENTLY` 索引迁移，也不需要在 `server/cmd/migrate/main.go` 登记钩子。
- 回滚：`9018_…down.sql` 只 `DROP TABLE user_credential`，会删除所有已设密码；回滚后用户仍可用验证码登录。

## 哈希

argon2id（`golang.org/x/crypto/argon2`）。

| 参数 | 默认值 | 环境变量 |
|---|---|---|
| 内存 | 65536 KiB（64 MiB） | `MULTICA_PASSWORD_ARGON2_MEMORY_KIB` |
| 迭代 | 3 | `MULTICA_PASSWORD_ARGON2_ITERATIONS` |
| 并行度 | 4 | `MULTICA_PASSWORD_ARGON2_PARALLELISM` |
| 同时计算的内存预算 | 262144 KiB（256 MiB） | `MULTICA_PASSWORD_ARGON2_MEMORY_BUDGET_KIB`，见「失败锁定与限流」 |
| 盐 | 16 字节 | 不可配 |
| 输出 | 32 字节 | 不可配 |

依据：默认值取 RFC 9106 第 4 节第二推荐方案（t=3、64 MiB、4 路并行，用于每次哈希不能占 2 GiB 内存的场景）；盐与输出长度取 RFC 9106 推荐的 128 位与 256 位。它高于 OWASP Password Storage Cheat Sheet 的 argon2id 最低配置（19 MiB、t=2、p=1）。

覆盖规则（`ParamsFromEnv`）：内存不低于 19456 KiB 且「内存 × 迭代」不低于 38912（即不低于 OWASP 最低配置的成本）；内存不超过 1 GiB，迭代不超过 64，并行度 1–255。不合规时返回错误，由调用方在启动时失败，不会悄悄用弱参数。

- 校验用常量时间比较（`crypto/subtle`）。
- `NeedsRehash`：存储的哈希参数与当前参数有任何不同（含盐、输出长度）即为真。`Store.CheckPassword` 在密码正确时自动用当前参数重哈希；重哈希只在库里仍是刚校验过的那个哈希时生效，并发改过密码则放弃，新密码优先。重哈希失败只记日志，不影响本次登录。
- 没设密码的账号也做一次等价的哈希计算（`VerifyDummy`），响应时间不暴露「是否设了密码」。

## 密码规则

- 最短长度按 Unicode 字符计，不按字节。默认 12；环境变量 `MULTICA_PASSWORD_MIN_LENGTH` 可改（#138），最低 6：设得更低按 6 处理，不是整数按 12 处理，两种情况都记一条 warn 日志。`HasherFromEnv` 读取它，所以服务端和 `reset_password` 用同一个值；`NewHasher` 固定用默认值。
- 最长 1024 字节：防止超大输入消耗 CPU。登录时超长输入一定判错，但仍对前 1024 字节做一次哈希，耗时与普通错误密码、没设密码的账号相同。
- 只在设置密码时校验（`Hasher.ValidatePassword`、`Hasher.Hash`、`Store.SetPassword`）；登录时按存储的哈希原样比对，所以改了最短长度后已有的密码照样能登录。
- 太短的错误用 `errors.Is(err, ErrPasswordTooShort)` 判断，错误文字里带当时的最短长度。

## 不泄露密码与哈希

- 本包返回的错误都是固定值，不含密码、哈希或其片段；数据库错误按 `%w` 包装，`pgconn.PgError.Error()` 不含 `Detail`（Postgres 会把失败行放在 `Detail` 里），`%#v` 打印包装后的错误时内层只显示指针。调用方不要用 `errors.As` 取出 `*pgconn.PgError` 再整体打印或记日志。
- sqlc 生成的 `db.UserCredential` 的 `PasswordHash` 带 `json:"password_hash"`。本包只对外返回 `Credential`；阶段 2 写接口时不要直接序列化生成的 model。
- `Credential` 的哈希是未导出字段；`fmt`（所有动词，含 `%#v`）、`slog`、`encoding/json` 都不输出它。
- 日志只记 `user_id` 和错误。测试见 `store_test.go`（伪造数据库返回带密码与哈希的 `Detail`，断言错误与日志都不含）。

## 开关

环境变量 `MULTICA_PASSWORD_AUTH_ENABLED`，`true` 或 `1` 为开，默认关。

- 关：不注册任何密码路由（请求得到 404），`/api/config` 不含 `password_login_enabled`，行为与上游一致。
- 开：注册下面三个路由，`/api/config` 返回 `"password_login_enabled": true`。
- 开但 argon2id 环境变量不合规：服务照常启动，记一条 error 日志，密码登录保持关闭（同上「关」），不会用弱参数存哈希。
- 新密码的最短长度由 `MULTICA_PASSWORD_MIN_LENGTH` 决定，见下文「密码规则」（#138）。开关打开时 `/api/config` 同时返回 `"password_min_length": <N>`，关闭时没有这个字段。
- 按 IP 限流另有开关 `MULTICA_PASSWORD_IP_LIMIT`，默认开，`0` 或 `false` 为关，见下文「失败锁定与限流」（#136）。

上游文件里的钩子：`server/cmd/server/router.go` 一行 `h.MountPasswordAuth(...)`，`server/internal/handler/handler.go` 的 `PasswordAuth` 字段，`server/internal/handler/config.go` 的 `PasswordLoginEnabled`、`PasswordMinLength` 两个字段和一处赋值。其余在 `server/internal/handler/passwordauth.go` 和本包；取客户端地址用上游 `middleware.ClientIP`（`ratelimit.go`，M-459 起上游自带，fork 原来的 `client_ip_fork.go` 删掉）。

## 接口

| 路由 | 鉴权 | 说明 |
|---|---|---|
| `POST /auth/password-login` | 无 | 请求 `{"email","password"}`。成功返回与验证码登录相同的 `{"token","user"}`，并设置相同的 Cookie（`issueJWT`、`SetAuthCookies`、CloudFront Cookie）。不创建用户。CLI 的 `cli_callback` 流程不变：网页登录后照旧换 CLI token |
| `GET /api/me/password` | 登录会话 | `{"has_password": bool}`，设置页据此决定要不要填当前密码 |
| `POST /api/me/password` | 登录会话 | 请求 `{"current_password","new_password"}`。第一次设置只需会话；已有密码时必须给对当前密码。新密码最短 `MULTICA_PASSWORD_MIN_LENGTH` 个字符（默认 12），太短返回 400 `invalid_password`，`error` 里写明最短长度。只作用于会话里的现有用户，用户不存在返回 401，不建用户、不建凭据 |

`/api/me/password` 只接受会话 JWT：判断的是鉴权中间件实际用的那个凭据（先看 `Authorization`，没有再看 Cookie，与中间件一致），不看它放在哪里。**直接提交的**任务令牌（`mat_`）、云节点令牌（`mcn_`）和个人访问令牌（`mul_`）都返回 403，放进 `multica_auth` Cookie 也一样（持有 PAT 的人能自己算出与它绑定的 CSRF 值，所以 CSRF 挡不住）。判断在 fork 文件 `server/internal/middleware/session_credential_fork.go`。

**不保证会话 JWT 的来源（已接受的风险）**：上游的 `POST /api/cli-token` 允许用 PAT 换一个普通的会话 JWT，用这个 JWT 就能给**还没设过密码**的账号设第一个密码（第一次设置只需要会话）。所以 PAT 泄露后，攻击者可以经 `/api/cli-token` 换到会话，给没密码的账号设一个自己知道的密码；之后只吊销 PAT 撤不掉这个密码。这是 Owner 2026-11-19 选定的方案 B：保留上游的换票行为，不改 CLI 流程，接受这个风险，列入 [password-login.md](password-login.md)「已接受的风险」。发现 PAT 泄露时，除了吊销 PAT，还要查这个账号是否被设了密码（`GET /api/me/password`），必要时用管理员重置命令改掉。

错误响应（`code` 供前端翻译）：

| 情况 | 状态码 | `code` |
|---|---|---|
| 邮箱不存在、账号没设密码、密码错误 | 401 | `invalid_credentials`（三者响应体逐字节相同） |
| 账号锁定中、按 IP 限流（开着时） | 429 | `too_many_attempts`（两者相同） |
| 新密码太短或太长 | 400 | `invalid_password` |
| 修改时没给当前密码 | 400 | `current_password_required` |
| 修改时当前密码错误 | 403 | `current_password_incorrect` |
| 修改时库里的哈希超出内存预算（见下文） | 409 | `password_reset_required` |

账号设了两步验证（上游 v0.18.0 起对所有人开放，没有开关）时，密码正确也不签发会话，只返回一个 challenge，完成第二步后才登录。实现在 `server/internal/handler/two_factor_fork.go`，`TestPasswordLoginRequiresSecondFactor` 检查。

上游临时停用名单（`server/internal/auth/temporary_disabled_users.go`）里的用户，密码正确时也返回与验证码登录相同的 403，签发不了会话。

设置了上游的 `ACCESS_ALLOWED_EMAILS` 时，名单外的账号密码正确也签发不了会话：返回与 API 中间件相同的 403（`access_not_allowed`），不设 Cookie。名单只在密码核对通过之后才检查，密码错误照旧是 401，未登录的调用方看不出谁在名单里（M-343）。

## 失败锁定与限流

不依赖 Redis（现网没有 Redis，上游按 IP 的限流在没有 Redis 时关闭，`router.go` 那段不动）。

- **按账号锁定**（存 `user_credential`）：连续失败 5 次后锁 1 分钟，此后每多失败一次时长翻倍，最长 1 小时。失败次数只在登录成功或设置新密码时清零，所以等锁过期后再猜一次就会锁更久。锁定期间不校验密码，正确密码也返回 429。修改密码时当前密码输错同样计数。
- **锁定按计算那一刻判断**：请求先排队等哈希内存预算，拿到预算后再读一次凭据和锁定状态，已经锁了就直接 429，不计算；输错时在释放预算**之前**记下失败（第 5 次就上锁），所以排在后面的请求一定能看到这把锁；密码对了还会再查一次锁，计算期间账号被锁的话也不签发会话。同时进行中的猜测最多只有预算允许的并发数（默认 4 个），它们照样计入失败次数。排队期间密码被改掉的请求按 401 处理，不计算也不计失败。客户端断开时排队的请求随之取消，不计算、不计失败。
- **没有密码的邮箱也"锁"**：不存在的邮箱和没设密码的账号在进程内按同样规则计数并返回同样的 429，否则"猜 5 次后会不会锁"就能判断某个邮箱有没有密码。这张表只存邮箱的 SHA-256，最多 1 万条；24 小时没有新失败就忘掉（真实账号的计数不会自己清零，因此停一天后两者可能再次不同，探测一次要等一天）；服务重启后清空。
- **按 IP 限流**（进程内）：每个地址每分钟 10 次登录尝试，IPv6 按 /64 计。客户端地址的取法与上游 `RateLimit` 相同（`MULTICA_TRUSTED_PROXIES` 里的代理才看 `X-Forwarded-For`；旧名 `RATE_LIMIT_TRUSTED_PROXIES` 已弃用，仍然有效，两个都设时取并集）。**开启功能前必须核对**：服务在反向代理或 Ingress 后面时，要把代理的地址段配进 `MULTICA_TRUSTED_PROXIES`。否则所有用户看起来都来自代理的地址，全站共用每分钟 10 次的配额，任何人连续输错 10 次就能让所有人收到 429。上游的按 IP 限流在没有 Redis 时不生效，所以这是这套部署里第一个真正生效的按 IP 限流，以前没配也不会出问题。表最多 1 万个地址，满了且都未过期时新地址不计数直接放行（不因地址洪水挡住所有人；按账号锁定仍然有效）。
  - **关掉**（#136）：`MULTICA_PASSWORD_IP_LIMIT` 设为 `0` 或 `false`（不分大小写）时不再按地址计数，启动时记一条 warn 日志 `password login: per-IP limit off`。不设或其他任何值都保持开启；这个变量只是开关，每分钟 10 次不可调。按账号锁定、"无密码邮箱"的锁定、哈希内存预算都不受影响，所以单个账号能被猜的次数不变。代价见 [password-login.md](password-login.md)「已接受的风险」：失去的是对**总请求量**的限制，同一个来源换着邮箱就能让每个请求都做一次 argon2id。
- **多副本的局限**：IP 限流和"无密码邮箱"的计数都在单个进程内。现网单副本；N 个副本时每个地址最多可得 N 倍配额，同一个无密码邮箱也要在每个副本上分别累计才会"锁"，不再与真实账号完全一致。按账号锁定存在数据库里，不受影响。
- **哈希内存预算**：同一进程里同时进行的 argon2id 计算（登录校验、`VerifyDummy`、设密码、重哈希）占用的内存合计不超过预算 `MULTICA_PASSWORD_ARGON2_MEMORY_BUDGET_KIB`（默认 262144，即 256 MiB；可设 19456 到 67108864）。每次计算按**它实际用的参数**占预算：校验旧哈希时按旧哈希自带的内存计，不按当前配置；预算不够就排队。默认参数下一次约 50 ms、64 MiB，最多 4 个并发。
  - 当前参数的内存必须不超过预算，否则启动时记错误日志、密码登录保持关闭。
  - **单次超预算**：库里某个哈希的内存大于整个预算（运维把预算调到旧参数以下）时不计算它。登录按密码错误处理：返回 401、做一次 `VerifyDummy` 拉平耗时、不计失败次数。在设置页修改密码时返回 409 `password_reset_required`（当前密码无法核对）。两种情况都记一条 error 日志，提示调大预算或用管理员重置命令重置该账号的密码。所以**调低参数时**，预算要先保持不低于旧参数的内存，等活跃账号登录后自动重哈希，再调低预算。

所有失败路径耗时一致：返回 401 的路径都恰好做一次 argon2id 校验（不存在的账号用 `VerifyDummy`），返回 429 的路径都不做（唯一例外是上面说的「排队期间密码被改掉」）。没有密码的邮箱同样在拿到预算后再查一次"锁"，再在释放预算前记下失败，与真实账号的顺序一致。

## 网页端

开关关闭（`/api/config` 不含 `password_login_enabled`，或上游服务端）时，登录页与设置页与上游完全一致：前端只认显式的 `true`。

- **登录页**（`packages/views/auth/login-page.tsx` 里的薄钩子，逻辑在 `packages/views/auth/password-login.tsx`）：开关打开时，第一步默认是邮箱加密码表单，「改用邮箱验证码」切回上游的验证码流程，Google 登录按钮照旧显示。邮箱框 `autocomplete="username"`、密码框 `type="password"` `autocomplete="current-password"`，密码管理器可自动填充。
- **错误提示**：`invalid_credentials` 统一显示「邮箱或密码不正确」，`too_many_attempts`（锁定与限流）统一显示「尝试次数过多」，都不显示服务端原文，不区分账号是否存在；临时停用账号（403）沿用验证码登录的提示；其他失败显示通用的「登录失败」。失败后清空密码框。
- **CLI 授权**（`?cli_callback=`）：密码登录与验证码登录一样，拿到 token 后先进入上游的确认页（显示回调地址的主机），用户点「授权」后才交给 CLI 的本地回调（M-343 起；上游 MUL-10288 对验证码登录加了这一步）。
- **设置密码**：设置 → 个人资料页底部的「密码」区块（`packages/views/settings/components/password-section.tsx`），开关关闭时不渲染、也不请求接口。先读 `GET /api/me/password`：没有密码时只填新密码和确认（第一次设置），已有密码时还要填当前密码。新密码在前端先按服务端规则检查（至少 `/api/config` 下发的 `password_min_length` 个字符，没下发或不合法时按 12；按 Unicode 字符计，不超过 1024 字节，两次一致），服务端仍是最终判断。服务端错误码按上文「错误响应」逐一翻译，`password_reset_required` 提示联系管理员重置。表单带一个隐藏的 `autocomplete="username"` 字段（当前邮箱），新密码框为 `new-password`。
- **状态与接口**：开关状态和最短长度在 `packages/core/passwordauth/config.ts`，由 `AuthInitializer` 读 `/api/config` 时写入；接口调用、查询与校验规则在 `packages/core/passwordauth/`；会话建立在 auth store 的 `loginWithPassword`，与验证码登录相同（Cookie 模式不在本地存 token）。文案在独立的 `passwordauth` 命名空间（`packages/views/locales/*/passwordauth.json`）。
- **桌面端**与网页共用登录组件，开关打开时同样可用，但不专门适配也不测试；原生 mobile app 不包含。

## 日志

记录事件，不记密码、哈希，也不记尝试的邮箱（攻击者输入，甚至可能是填错位置的密码）：

- 登录成功：`user logged in with password`，带 `user_id` 和客户端地址 `ip`。
- 失败：`password login: wrong password`（带 `user_id`）、`password login: no password for this email`（只带 IP）、`password login: account locked`、`password login: account locked after failures`（带次数和时长）、`password login: rate limited`（带 IP，按 IP 限流关掉时不会出现）。
- 设置或修改：`password set`、`password change: wrong current password`，带 `user_id`；修改时哈希超出预算记 error `password change: stored hash exceeds the hashing memory budget…`。

测试对响应体、响应头和日志断言不含测试用的密码与库里的任何哈希（`server/internal/passwordauth/service_db_test.go`、`server/internal/handler/passwordauth_test.go`）。

## 管理员重置密码

忘记密码、又没有邮件服务可发验证码时，由管理员在服务端给**已存在的用户**设置或重置密码。命令是镜像里的独立二进制 `reset_password`（源码 `server/cmd/reset_password/`），与 `server`、`migrate` 在同一目录 `/app`。

```bash
# 交互输入（推荐）：提示输入两次，不回显
kubectl exec -it deploy/<后端> -- ./reset_password --email user@example.com

# 非交互：stdin 只放密码一行（可带一个换行）
kubectl exec -i deploy/<后端> -- ./reset_password --email user@example.com < password.txt
```

- 密码**只从 stdin 读**，没有 `--password` 之类的参数，不会进 shell 历史和进程列表。stdin 是终端时关闭回显、输入两次核对（Linux、macOS）；不是终端时整个 stdin 就是密码，只允许末尾一个换行，多行报错。
- 先按邮箱找用户（与登录相同：去首尾空白、转小写），找不到就报错退出，**不创建用户**；找到后才提示输入密码。
- 密码规则与用户自己设置时相同（最短 `MULTICA_PASSWORD_MIN_LENGTH` 个字符、默认 12，最长 1024 字节）。成功后失败计数清零、解除锁定（`UpsertUserCredential` 一条语句完成）。
- 读环境变量 `DATABASE_URL`（必需）、`MULTICA_PASSWORD_ARGON2_*` 和 `MULTICA_PASSWORD_MIN_LENGTH`，在容器里与服务端一致；argon2id 参数不同也不要紧，用户下次登录时会自动重哈希。
- 输出只有用户 ID，不回显密码。审计：在 stderr 写一行 JSON，`msg` 为 `passwordauth: audit: password reset by admin command`，含 `user_id`、`email`、`at`（UTC 时间），不含密码和哈希。这一行不走业务日志，`LOG_LEVEL` 设成 `warn` 或 `error` 也照样输出；写不出去时命令报错、退出码 1（此时密码已经改了，按报错提示另行留档）。注意 `kubectl exec` 的输出只回到执行人的终端，不进容器日志；需要留档时由执行人保存这条输出。
- 退出码：0 成功；1 失败（用户不存在、密码不合规、数据库错误、审计记录写不出去）；2 用法错误。
- 这个命令不看功能开关：开关只控制登录接口；关闭时设置的密码在打开后生效。
