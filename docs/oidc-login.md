# OIDC 登录：开关、配置与 Authentik 示例（fork）

本文件属于 `mouse9527/multica` fork，上游 `multica-ai/multica` 没有这部分功能。网页登录页可以接一个通用的 OpenID Connect 提供方（IdP）：按 issuer 发现端点，用 Authorization Code + PKCE(S256)、`state`、`nonce`，并校验 ID Token。Authentik 是第一个使用方，换成别的标准 IdP 只改配置。实施跟踪见 M-881；按 IdP 用户编号绑定账号见 M-891。

## 开关与环境变量

全部默认为空，等于关闭。

| 环境变量 | 默认 | 说明 |
|---|---|---|
| `MULTICA_OIDC_ENABLED` | 关 | `true` 或 `1` 为开。关闭时不注册 `/auth/oidc/*`（请求得到 404），`/api/config` 里没有 `oidc_login_enabled`、`oidc_login_label` 这两个字段（不是返回 `false`），登录页和上游一致 |
| `MULTICA_OIDC_ISSUER` | — | IdP 的 issuer，必须和发现文档里的 `issuer` 完全一致（包括末尾的 `/`） |
| `MULTICA_OIDC_CLIENT_ID` | — | 客户端 ID |
| `MULTICA_OIDC_CLIENT_SECRET` | — | 客户端密钥，放 Secret，不进仓库 |
| `MULTICA_OIDC_REDIRECT_URI` | — | 网页回调地址，固定为 `https://<multica-host>/login/oidc`，要和 IdP 里登记的完全一致 |
| `MULTICA_OIDC_SCOPES` | `openid email profile` | 空格或逗号分隔；总会带上 `openid` |
| `MULTICA_OIDC_BUTTON_LABEL` | `SSO` | 按钮上的提供方名称，按钮显示为「使用 <名称> 登录」，最多 64 个字符 |

- issuer 和回调地址必须是 https。只有 `APP_ENV` 是 `development`、`dev`、`local` 或 `test` 时，本机回环地址（`localhost`、`127.0.0.1`、`::1`）才允许 http，供本地开发和测试；`APP_ENV` 为空或其他值都按生产处理，不允许。
- 发现文档里的授权、token、JWKS、userinfo 端点适用同一规则；issuer 是 https 时，这些端点也必须全是 https（回环 http 也算降级），任何一个不符合就当作发现失败。访问 IdP 时遇到从 https 跳到 http 的重定向（包括回环地址）一律拒绝。
- 开关打开但上面四个必填项缺任何一个，或者地址不符合上一条，服务照常启动，记一条 error 日志 `OIDC login disabled: invalid configuration`，OIDC 登录保持关闭。日志的 `error` 字段区分两种原因：缺配置是 `oidcauth: incomplete configuration: <变量名> not set`，地址不是 https 是 `oidcauth: issuer or redirect URI is not https: <变量名> must be …`。
- 关闭时 `/api/config` 省略 OIDC 字段而不是返回 `false`：字段带 `omitempty`，关闭时的响应和上游逐字一致；前端把缺省的 `oidc_login_enabled` 当作 `false`。所以判断开关要看有没有 `"oidc_login_enabled":true`。
- 启动时会访问一次 `<issuer>/.well-known/openid-configuration`（最多等 10 秒）。失败时记 `OIDC login disabled: provider discovery failed`，保持关闭；IdP 恢复后要**重启服务**才会打开。成功时记 `OIDC login enabled`。
- 关掉：去掉 `MULTICA_OIDC_ENABLED` 并重启。已有的绑定（见「账号对应」）留在表 `user_oidc_identity` 里，不影响其他登录方式；再打开时继续生效。
- 打开、关闭都只影响这个按钮；邮箱验证码、Google、密码登录不受影响，IdP 不可用时它们是后备。

## 登录流程

1. 登录页按钮先把要回到的页面（`next`，或者 CLI 授权的回调地址）存进当前标签页的 sessionStorage，再跳到 `GET /auth/oidc/start`。
2. 服务端生成 `state`、`nonce` 和 PKCE verifier，加密后放进 cookie `multica_oidc_tx`（10 分钟，HttpOnly，`SameSite=Lax`，回调地址是 https 时带 `Secure`；密钥由 `JWT_SECRET` 派生），然后 302 跳到 IdP。
3. IdP 登录后跳回 `/login/oidc?code=…&state=…`。页面把 `code` 和 `state` 用同站 `fetch` POST 给 `/auth/oidc/exchange`。会话 cookie 是 `SameSite=Strict`，从 IdP 跳回来属于跨站导航，所以不能在那一跳里直接设 cookie 再跳首页，而是由这个同站请求来设。
4. 服务端核对 `state`，用 client secret 和 verifier 换 token，校验 ID Token 的签名、`iss`、`aud`、`exp` 和 `nonce`，取出 `sub` 和邮箱，按下面「账号对应」找到账号，然后和其他登录方式一样签发会话（`issueJWT`、`SetAuthCookies`）。事务 cookie 用一次就清掉。
5. 页面跳到 `next`；没有 `next` 时和 Google 登录一样决定去处。CLI 授权时先显示确认卡片，用户点「授权」才把令牌交给 CLI。

账号开了两步验证（上游的 `two_factor_auth`，默认关）时，OIDC 登录**也不要第二步**，第 4 步照常签发会话。这是有意的取舍：多因素由 IdP 负责，服务端不看 `amr` / `acr`，也没有开关。IdP 没有强制多因素时，从 OIDC 进来就绕过了账号自己的两步验证，所以要在 IdP 上强制多因素。邮箱验证码、Google 和密码登录仍要第二步。`TestOIDCSignInSkipsSecondFactor` 检查。

登出只登出 Multica（现有的 `/auth/logout`），不联动 IdP。

## 账号对应

Multica 记住 IdP 的用户编号：ID Token 里的 `iss` 加 `sub`（Authentik 的 Subject mode 决定 `sub` 是什么，保持默认即可）。绑定存在表 `user_oidc_identity`（`issuer`、`subject`、`user_id`、`created_at`）里，同一个 `(issuer, subject)` 只对应一个账号，同一个账号在同一个 issuer 下只有一个 `subject`。

- **每次登录都先要已验证的邮箱**：只认 `email_verified` 为 JSON 布尔值 `true` 的 `email`，转成小写。缺少、为 `false`、字符串 `"true"` 或别的类型都拒绝，页面显示「身份提供方没有确认此账号的邮箱已验证。」（403 `oidc_email_unverified`）。ID Token 里没有 `email` 时，改读 userinfo（要求 `sub` 和 ID Token 一致）。
- **已绑定**：按 `(iss, sub)` 找到绑定的账号，按账号编号读出这个账号直接登录，不再看 IdP 给的邮箱，也不会按邮箱查找或新建账号。所以绑定之后，**在 IdP 一侧改邮箱不影响 Multica 账号**：改成任何邮箱（包括别人 Multica 账号的邮箱）都还是登录原来的账号，Multica 账号的邮箱也不跟着变。登录前对这个账号检查停用名单和 `ACCESS_ALLOWED_EMAILS`（按它在 Multica 里的邮箱）；账号已删除时拒绝，页面显示「此账号已被删除。」（403 `account_deleted`），不建任何账号。
- **第一次登录（还没绑定）**：按已验证的邮箱找账号，找到就把这个 `sub` 绑定到它；找不到且允许注册时新建账号并绑定。
- **同一个邮箱换了编号**：邮箱对应的账号已经绑定了同一 issuer 的另一个 `sub`（比如 IdP 里删掉重建了用户，或者另一个 IdP 用户改成了这个邮箱），一律拒绝，不登录、不改绑定，页面显示「此账号已绑定身份提供方的另一个用户。请联系管理员。」（403 `oidc_identity_conflict`），服务端记 warn 日志 `OIDC login refused: account bound to another identity`。确认是同一个人后，由管理员解绑（见下文），让新编号重新绑定。
- 第一次登录时，找账号和注册的规则和邮箱验证码、Google 登录完全一样：`ACCESS_ALLOWED_EMAILS`、停用账号、`ALLOW_SIGNUP` / `ALLOWED_EMAILS` / `ALLOWED_EMAIL_DOMAINS` / 有效邀请（都走 `findOrCreateUser`）。已绑定的账号只检查停用和 `ACCESS_ALLOWED_EMAILS`（和 `findOrCreateUser` 对已有账号做的检查相同）。这些规则检查的都是**实际登录的账号**；IdP 现在给的邮箱不参与已绑定账号的检查（比如它恰好在停用名单里，也不影响已绑定的正常账号）。只想让已有账号登录，就设 `ALLOW_SIGNUP=false`。
- 第一次登录时，新建账号和写绑定在同一个事务里提交：绑定写不进去就不留下账号，下次登录仍按新注册处理。写绑定前会锁住账号行，并确认账号没有被删除；账号删除也锁同一行，所以两者不会交错。已删除的账号不会被绑定，登录被拒（403 `account_deleted`）。
- 第一次绑定仍然靠邮箱：在某个账号还没绑定时，谁能在 IdP 里拿到这个账号的邮箱，谁就能先绑上它。所以 IdP 一侧仍应禁止用户自己改邮箱，并且只把应用开放给允许登录的用户组（见下文 Authentik 第 3 步）。
- 新建的账号用 IdP 给的 `name` 作为显示名；已有账号不改名字。`name` 不是字符串（数字、对象、数组等）时忽略它，按没有 `name` 处理，登录照常；`email` 和 `email_verified` 的校验不因此放宽。
- **删除账号后什么时候能重新绑定**：自助删除账号先把账号变成墓碑（已删除），绑定由之后的清理任务在 personal_data 步删除。
  - 墓碑之后、清理删掉绑定之前：这个 IdP 用户登录一律被拒（403 `account_deleted`），不会新建账号。
  - 清理删掉绑定之后：这个 IdP 用户就是没绑定的新身份，下次登录按已验证邮箱找账号（原账号的邮箱已被改写，所以找不到），允许注册时新建账号并绑定。
  - 清理一直失败、需要立刻放行时，管理员按下文「解绑」删掉这条绑定，效果相同。
  - 删除还没提交时登录照常进入原账号；删除提交后，已发的会话由会话校验拒绝（和其他登录方式一样）。

### 解绑

没有界面，由管理员在数据库里删行。解绑后，这个 IdP 用户下次登录会重新按已验证邮箱找账号并绑定。

```sql
-- 看某个账号的绑定
SELECT issuer, subject, created_at FROM user_oidc_identity
WHERE user_id = (SELECT id FROM "user" WHERE email = '<multica 账号邮箱>');

-- 解绑这个账号（全部 issuer）
DELETE FROM user_oidc_identity
WHERE user_id = (SELECT id FROM "user" WHERE email = '<multica 账号邮箱>');

-- 或者只解绑某个 IdP 用户
DELETE FROM user_oidc_identity WHERE issuer = '<issuer>' AND subject = '<sub>';
```

`issuer` 是 ID Token 里的 `iss`，和 `MULTICA_OIDC_ISSUER` 相同；`sub` 在 Authentik 的用户详情或 Provider 的 Preview 里能看到。换 issuer（比如改了 Authentik 的应用 slug）等于换了一个 IdP：旧绑定不再匹配，所有人第一次登录会按邮箱重新绑定。

### 迁移与回滚

两个只新增的迁移：`9037_oidc_identity_table`（建表）和 `9038_oidc_identity_user_idx`（`(user_id, issuer)` 唯一索引，`CONCURRENTLY`，登记在 `server/cmd/migrate/oidcauth_migrations.go`）。不改现有表，没有外键。回滚时先把服务换回不含本功能的版本，再按 9038→9037 执行 down，表和绑定一起删除（新版本的 OIDC 登录和账号删除要读写这张表）。建表语句放在 `DO` 块里，sqlc 看不到这张表，代码用手写 SQL（`server/internal/oidcauth/identity.go`）。

## 错误码

| HTTP | `code` | 含义 |
|---|---|---|
| 400 | `oidc_state_invalid` | 没有事务 cookie、已过期（10 分钟）、被篡改，或 `state` / `nonce` 不符。重新从登录页开始 |
| 400 | `oauth_code_invalid` | IdP 的 token 端点答 `invalid_grant`（授权码无效、过期或已用过） |
| 403 | `oidc_email_unverified` | 没有已验证的邮箱 |
| 403 | `oidc_identity_conflict` | 邮箱对应的账号已经绑定了同一 issuer 的另一个 `sub` |
| 403 | `account_deleted` | 绑定的账号已删除（清理删掉绑定之前），或第一次绑定时账号刚被删除 |
| 403 | `signup_prohibited` / `email_not_allowed` / `account_disabled` | 账号规则拒绝，和 Google 登录相同 |
| 502 | — | IdP 不可达、token 响应缺 `id_token`、ID Token 校验失败（签名、`iss`、`aud`、过期）、请求被重定向到 http。原因写在服务端日志 `OIDC login failed` 里 |

`/auth/oidc/exchange` 和其他登录接口共用 `RATE_LIMIT_AUTH` 的限流。

## Authentik 配置（占位写法）

1. **Providers → Create → OAuth2/OpenID Provider**
   - Client type：`Confidential`。
   - Redirect URIs：选 `Strict`，填 `https://<multica-host>/login/oidc`。
   - Signing Key：选一张证书（RS256）。不要留空，留空会退回 HS256，Multica 不接受。
   - Scopes：`openid`、`email`、`profile`。
   - Subject mode 保持默认。
   - 记下 Client ID 和 Client Secret。
2. **Applications → Create**：slug 用 `multica`，Provider 选上一步建的。在 Policy / Group / User Bindings 里只绑定允许登录 Multica 的用户组。
3. **禁止用户自改邮箱**：在用户设置流程（default user settings flow）里去掉或锁定邮箱字段。已绑定的账号不受 IdP 邮箱变化影响，但还没绑定的账号是按邮箱第一次绑定的，所以这一步仍然要做。然后在 Provider 的 Preview 里看一下 token，确认 `email_verified` 是 `true`；如果是 `false` 或字符串，自建一个 email scope mapping，返回布尔值 `"email_verified": True`（前提是上面这一步已经做了）。
4. **Multica 环境变量**：
   - `MULTICA_OIDC_ENABLED=true`
   - `MULTICA_OIDC_ISSUER=https://<authentik-host>/application/o/multica/`
   - `MULTICA_OIDC_CLIENT_ID=<client id>`
   - `MULTICA_OIDC_CLIENT_SECRET=<client secret>`（放 Secret）
   - `MULTICA_OIDC_REDIRECT_URI=https://<multica-host>/login/oidc`
   - `MULTICA_OIDC_BUTTON_LABEL=Authentik`

   重启后看启动日志有没有 `OIDC login enabled`。

## 常见问题

- 登录页没有按钮：看启动日志是哪一条 `OIDC login disabled: …`；`curl https://<multica-host>/api/config` 里应有 `"oidc_login_enabled":true`。
- 跳回来报「登录已过期，或是从另一个标签页发起的」：在 10 分钟内完成登录；回调地址的主机名要和打开登录页的主机名相同，否则事务 cookie 带不过去。
- 报 502：多半是 issuer 末尾斜杠、Signing Key 留空或服务器时钟偏差。服务端日志 `OIDC login failed` 里有具体原因。

## 不做的

- 不做多个 IdP、按工作区配置，不做解绑界面。
- 不做 IdP 联动登出（RP-initiated logout）。
- 不做桌面端的 OIDC 按钮：桌面端登录页没有这个按钮。
- 网页登录页的地址带 `platform=desktop` 时，一律不显示 OIDC 按钮：从桌面端跳到浏览器登录（交接，handoff）不显示，地址里同时带 CLI 回调（`cli_callback`）也不显示。这一点和 Google 按钮不同：未登录时，同样的地址下 Google 按钮照常显示（交接时，Google 登录后把会话交回桌面端）；已登录时做桌面端交接，页面直接显示交接卡片，Google 和 OIDC 两个按钮都不显示。
- CLI 的 `multica login` 打开的网页授权地址不带 `platform=desktop`，按钮照常显示，可以用。
- 邮箱验证码登录没有开关，一直保留。

## 测试

全部在 GitHub Actions 里跑：

- `server/internal/oidcauth`：用 `oidctest` 起一个假的 IdP（发现、临时 RSA 密钥的 JWKS、带 PKCE 校验的 token 端点、userinfo），覆盖正常登录、`state` / `nonce` 不符、事务 cookie 缺失 / 篡改 / 过期 / 换了密钥、`iss` / `aud` 错、过期、未知签名密钥、`email_verified` 的各种取值（字符串一律拒绝）、`name` 不是字符串（ID Token 和 userinfo 两条路径都忽略、登录成功）、userinfo 回退、`invalid_grant`、授权码重复使用、发现失败、生产环境下的 http（含回环）issuer / 回调（报 `ErrInsecureURL`，和缺配置的 `ErrIncomplete` 分开）、https issuer 公布 http（含回环）端点、https 被重定向到 http（含回环）、生产配置下走 https 的完整登录，以及按 `APP_ENV` 解析配置。
- `server/internal/handler/oidcauth_test.go`（连数据库）：已有账号登录、新账号注册、禁止注册、域名白名单、停用账号、未验证邮箱、`state` 不符、请求体不合法，以及开关关闭 / 配置不全 / 发现失败时 404 且 `/api/config` 不含 OIDC 字段；绑定：第一次登录绑定（已有账号、新账号）、再次登录按编号、IdP 改邮箱（改成别人的邮箱、改成没人用的邮箱）后仍登录原账号、同邮箱换编号被拒且不写绑定、已绑定的停用账号仍被拒、IdP 邮箱落进停用名单时已绑定的正常账号照常登录、绑定写失败时新账号一起回滚、首次绑定和账号删除并发时等删除的行锁并拒绝、受邀首登在单连接池上完成；删号：已绑定账号删除后被拒（`account_deleted`）且不建账号，删除进行中登录照常进入原账号、删除提交后被拒、清理删掉绑定后按邮箱注册新账号并重新绑定。
- `server/internal/migrations/oidc_identity_migration_test.go`：9037、9038 往返两轮、可重复执行、唯一约束（一个编号一个账号、一个账号在一个 issuer 下一个编号）、DDL 在 `DO` 块里；账号删除清掉绑定见 `account_deletion_fork_test.go`。CI 的 `migrations-roundtrip` 另外用真实迁移器比对整库 schema。
- 前端：`packages/core/oidcauth/api.test.ts`（接口、配置仓库、`/api/config` 字段的默认值和畸形值）、`packages/views/auth/login-page.test.tsx`（按钮显示与点击）、`apps/web/features/auth/oidc-login.test.ts`（sessionStorage 元数据）、`apps/web/app/(auth)/login/oidc/` 下的页面和错误映射测试。

和真实 Authentik 的联调要在部署后做，CI 覆盖不到。
