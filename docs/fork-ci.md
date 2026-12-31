# fork 的 CI 检查与证据

本文件属于 `mouse9527/multica` fork（上游没有）。从 M-100 起，研发验证「CI 优先」：编译和测试交给 GitHub Actions，开发、审查、验收引用 PR 上**这个 HEAD** 的检查结果作为证据，本机只做 CI 覆盖不到的事。

PR 上有两个工作流：

- **`CI`**（`.github/workflows/ci.yml`）：上游的工作流，fork 原则上不改它。例外有两处，同步上游时可能冲突：M-161 在 `macos-runtime` 最后一步加的一行（Owner 2026-11-19 批准）；M-1048 收窄两项 macOS 检查的触发条件（见「macOS 检查什么时候跑」）。多数检查按改动路径选择，`backend`、`frontend` 两个汇总检查会核对「该跑的都跑过、跳过的确实不该跑」。
- **`CI (fork)`**（`.github/workflows/ci-fork.yml`）：fork 补的检查，`migrations-roundtrip`、`backend-db-no-skip`，以及跑 fork 脚本测试和必需检查一致性的 `fork-ci-config`。每个 PR、每次推 `main` 都跑，不按路径跳过；每天定时跑一次，也可以手动触发。

## 本机验证项和对应的检查

下表盘点了 #83、#84、#85、#86 里开发、审查、验收在本机跑过的验证。

| 本机跑过的验证 | 对应的检查（PR 上的名字） | 说明 |
|---|---|---|
| Go 编译（`go build ./...`） | `backend-tests` | `go build -race ./...`，整个模块 |
| `go vet` | `backend-tests` | `go vet -race -tags agentintegration ./...`，整个模块（打了 tag 的文件也查） |
| 单元测试和集成测试（含 `DATABASE_URL` 的数据库用例） | `backend-tests`、`backend-handler-tests`、`backend-migrate-tests`、`backend-agent-tests` | 全量 `go test`，`-count=1`；CI 先在 Postgres 17（pgvector 镜像）上 `migrate up` 再跑 |
| 数据库用例**没有被 skip** | **`backend-db-no-skip`**（新增） | 见下文。上游没有这项：数据库连不上时，用例 skip、包照样显示 `ok` |
| `-race` | `backend-tests`、`backend-handler-tests`、`backend-migrate-tests`、`backend-agent-tests`、`backend-db-no-skip` | 都开 `-race` |
| sqlc 一致性（`make sqlc` 后无差异） | `sqlc-check` | 只在改了 `server/pkg/db/queries`、`generated`、`server/migrations`、`sqlc.yaml` 等路径时跑；没跑时 `backend` 汇总会确认它本来就不该跑 |
| 迁移从头 `up` | `backend-tests`（`Run migrations` 步骤）、`migrations-roundtrip` | |
| 迁移 up → down → up 往返，全新库和「旧 main 先 up、再补跑新迁移」两条路径，`pg_dump -s` 比对 | **`migrations-roundtrip`**（新增） | 见下文。原来只有 `internal/migrations` 里的 Go 测试在沙箱 schema 里做往返，不比对完整结构 |
| 迁移测试（`go test ./internal/migrations ./cmd/migrate`） | `backend-tests`、`backend-migrate-tests` | 前者跑 `internal/migrations`，后者跑 `cmd/migrate`（上游 v0.16.1 起拆开） |
| 真实 HTTP 端到端的 Go 测试（`cmd/server` 的 `TestRouter*` 等） | `backend-tests` | 同上 |
| 前端 typecheck、lint、build | `frontend-build` | `turbo build typecheck lint`（不含 docs、mobile） |
| 前端 knip、脚本测试、依赖 catalog | `frontend-build`（只改质量相关路径时是 `frontend-quality`） | 共用 `.github/actions/frontend-quality` |
| vitest | `frontend-test`、`frontend-views-test (1/3)` 到 `(3/3)` | views 分三片 |
| mobile lint、typecheck | `mobile`（`Mobile Verify` 工作流） | 只在改了 mobile 依赖的路径时出现 |
| `git diff --check` | 没有 | 不用编译，本机跑就行 |

前端检查只在改了前端路径时跑，后端同理；没跑时看 `frontend`、`backend` 两个汇总检查是否通过。

## macOS 检查什么时候跑

GitHub 的 macOS 机器可能要排队几小时，`backend` 会一直等它。所以 PR 和推 `main` 时，下面两项只在各自保护的代码变了才用 macOS 机器（M-1048，路径在 `.github/ci-paths.json`）：

| 检查 | 路径组 | 触发路径 |
|---|---|---|
| `macos-processtree` | `processtree` | `server/internal/daemon/processtree/**` |
| `installer (macos-latest)` | `installer_macos` | `scripts/install.sh`、`scripts/install.test.sh` |

- `installer` 的 Ubuntu、Windows 两项触发条件与上游相同。`installer_macos` 里的路径必须也在 `installer` 组里，否则整个 job 不会启动（`scripts/ci-scope.test.mjs` 会检查）。
- 定时和手动运行仍是全量，另外还跑 `macos-runtime`。
- **取舍**：只改 CI 配置（`ci.yml`、`ci-paths.json`、`ci-scope*.mjs`）的 PR，合并前不再在 macOS 上验证。改到这两个 job 本身时，在 PR 分支上手动跑一次全量补验：`gh workflow run ci.yml --repo mouse9527/multica --ref <分支>`。

## `migrations-roundtrip`

脚本：`scripts/fork-migrations-roundtrip.sh`。用真实的迁移程序（`server/cmd/migrate`）和服务端同版本的 `pg_dump --schema-only` 比对结构，比对前只去掉 `pg_dump` 每次都不同的行（`\restrict` 密钥、版本横幅）。

- **base** 是 PR 合并提交的第一个父提交（即当前 `main`）；推 `main` 时是上一个提交。
- **升级路径**：库 A 用 base 的迁移 `up`，再用 head 的迁移 `up`；库 B 用 head 从头 `up`。A 和 B 的结构必须一致（`upgrade-matches-fresh`）。上游同步带来的新迁移也由这一项覆盖。
- **往返**：只对 fork 的迁移做（编号 ≥ 9000；上游有故意不可回滚的迁移，例如 494），而且每次都覆盖**全部** fork 迁移，不只是 PR 新增的（空库上只要几秒，后来的改动也可能弄坏旧的 down 文件）。fork 迁移在库 B 上全部 `down`，结构必须等于「head 去掉这些迁移后从头 `up`」的库（`down-matches-without`）；再 `up`，结构必须回到库 B（`reup-matches-fresh`）。fork 迁移没有 down 文件也算失败。
- **上游 v0.16.0 的迁移 819–831**（M-1011）：825 改了现有表的约束，所以单独检查回滚。`scripts/fork-rollback-m1011.sh` 用真实的 `psql` 执行 `server/rollback/m1011_819_831.sql`，覆盖升级可能停下的 26 个断点、回滚脚本自己可能断开的 27 处、名字冲突和重新升级。迁移集合固定在这次同步的范围（上游到 831、fork 到 9039），以后的同步不影响它。
- **上游 v0.16.1 的迁移 832**（M-1008）：`scripts/fork-rollback-m1008.sh` 用真实的 `psql` 执行 `server/rollback/m1008_832.sql`，并验证接着执行上一条的脚本能退到 818。
- **上游 v0.17.0 的迁移 833–857**（M-1009，共 19 个）：`scripts/fork-rollback-m1009.sh` 用真实的 `psql` 执行 `server/rollback/m1009_833_857.sql`，覆盖升级可能停下的 38 个断点、回滚脚本自己可能断开的 38 处、有「仅指定成员可见」的 skill 时拒绝，并验证接着执行前两条的脚本能退到 818。
- **上游 v0.17.1 的迁移 858–963**（M-1010，共 90 个）：上游的 down 不恢复它删掉的 51 个外键，所以 `scripts/fork-rollback-m1010.sh` 检查两个脚本：`server/rollback/m1010_858_963.sql` 把库退到 857，`m1010_foreign_keys.sql` 只恢复外键（旧镜像靠它们级联删除），两个都先执行门禁 `m1010_gate.sql`。覆盖升级可能停下的 90 个版本，两个脚本自己断开的情况抽样检查（24 处、16 处，继续升级后还比对数据），有项目工作台数据时拒绝且什么都不改，密钥扫描数据的备份和放回，并验证接着执行前三条的脚本能退到 818。
- **上游 v0.17.2 的迁移 964–992**（共 29 个）：上游的 down 不恢复它删掉的 16 个外键，`server/rollback/v0172_964_992.sql` 恢复。`scripts/fork-rollback-v0172.sh` 覆盖升级可能停下的 29 个版本、脚本自己断开的情况（抽样）、孤儿行、有新版数据时拒绝，并验证接着执行上一条的脚本能退到 857。
- **上游 v0.17.3 的迁移 993–1045**（共 53 个）：上游的 down 不恢复它删掉的 39 个外键，`server/rollback/v0173_993_1045.sql` 恢复。`scripts/fork-rollback-v0173.sh` 覆盖升级可能停下的 53 个版本、脚本自己断开的情况（抽样）、孤儿行、该拒绝的情况（有新版数据、智能体或小队指向不存在的父行），并验证接着执行上一条的脚本能退到 963。
- **上游 v0.17.4 的迁移 1046–1054**（共 9 个）：上游的 down 都能用，`server/rollback/v0174_1046_1054.sql` 按顺序执行它们，并加上门禁和断开后可重跑的保证。`scripts/fork-rollback-v0174.sh` 覆盖升级可能停下的 9 个版本、脚本自己断开的 18 处、有新版数据时拒绝，并验证接着执行上一条的脚本能退到 992。
- **上游 v0.18.0 的迁移 1055–1062**（共 8 个）：1055 的 down 把旧约束留在未校验状态，`server/rollback/v0180_1055_1062.sql` 补上校验，并加上门禁和断开后可重跑的保证。`scripts/fork-rollback-v0180.sh` 覆盖升级可能停下的 8 个版本、脚本自己断开的 15 处、有浏览器推送的订阅时拒绝，并验证接着执行上一条的脚本能退到 1045。
- **上游 v0.19.0 的迁移 1063–1072**（共 10 个）：上游的 down 都能用，`server/rollback/v0190_1063_1072.sql` 按顺序执行它们，并加上门禁和断开后可重跑的保证。`scripts/fork-rollback-v0190.sh` 覆盖升级可能停下的 10 个版本、脚本自己断开的 20 处、1069 对存量邀请链接的改动、有停用账号或密文链接时拒绝，并验证接着执行上一条的脚本能退到 1054。
- **上游迁移 1079**（单独挑入，中间空着 1073–1078）：`scripts/fork-rollback-1079.sh` 执行上游的 down 和 `server/rollback/1079_verification_code_send.sql`，覆盖已执行但没登记、重复执行，并验证接着执行上一条的脚本能退到 1062；再放一个编号 1073 的迁移，验证以后补进空号时会执行它、不会重做 1079，也不挡 1079 的回滚；放一个编号 1080 的迁移，验证回滚脚本拒绝，表、计数和迁移记录都不变。
- 失败时，结构 dump 和 diff 作为构件 `migrations-roundtrip` 上传，保留 7 天。日志开头列出新增迁移、被改动的已有迁移、参与往返的迁移。
- 不加迁移的 PR 上，升级路径的 base 和 head 迁移相同，这一项只是空跑。要用真的新迁移跑一遍升级路径，手动触发 `CI (fork)` 并填 `base`（例如某个更早的 `main` 提交）：`gh workflow run ci-fork.yml -f base=<commit>`。手动触发要求工作流已经在 `main` 上。

本机复现（需要 Go 和一个可写的 Postgres）：

```bash
git worktree add --detach /tmp/base origin/main
DB_URL_PREFIX=postgres://multica:multica@localhost:5432/ \
  bash scripts/fork-migrations-roundtrip.sh --base /tmp/base --head . --out /tmp/roundtrip
```

`PG_CLIENT='docker exec -i <容器>'` 可以让 `psql`、`pg_dump` 在数据库容器里跑，避免客户端和服务端版本不一致。

这项检查不替代**真实数据副本上的迁移演练**：它只用空库，验证不了存量数据。部署前的演练仍由运维在集群做。

## `backend-db-no-skip`

在 Postgres 和 Redis 就绪、`migrate up` 之后，用 `go test -race -json` 跑 `backend-tests`、`backend-handler-tests`、`backend-migrate-tests` 三个检查的包（不含不读数据库的 `pkg/agent`），再由 `scripts/fork-go-test-skips.mjs` 读 JSON：

- 任何 skip 原因提到数据库（`database`、`postgres`、`DATABASE_URL`、`DB`、`not migrated`）就失败；唯一放行的是 pgvector 镜像没有的 `pg_bigm` 扩展。
- 包的 `TestMain` 连不上数据库时会打印 `Skipping … database not reachable` 后直接退出，这种也失败；包级输出里其他提到 skip 又带数据库原因的行（例如 `SKIP: DATABASE_URL not set`）同样算。
- 一个用例都没通过（输出为空或被截断）也失败。
- 运行摘要写进这次 run 的 Summary：有测试的包数、通过、失败、跳过的数量，数据库相关的 skip 数，以及其他 skip 的列表。失败时上传构件 `backend-db-no-skip`（原始 JSON）。

## 审查和验收怎么引用

1. 先确认 PR 的 HEAD：`gh pr view <PR> --json headRefOid`。
2. 列出这个 HEAD 上的检查：`gh pr checks <PR>`（名字、结果、run 链接）；需要按提交核对时用 `gh api repos/mouse9527/multica/commits/<SHA>/check-runs --jq '.check_runs[] | [.name, .conclusion, .html_url] | @tsv'`。
3. 评论里写检查名和 run 链接，例如「`migrations-roundtrip` pass，<run 链接>」。只有当前 HEAD 上的结果算数；推了新提交就要重新核对。
4. `skipped` 只有在对应的汇总检查（`backend`、`frontend`）通过时才算正常。

## 必需检查

配置在 `.github/rulesets/main-required-checks.json`（GitHub ruleset 的 REST 请求体），作用于默认分支 `main`：

- 必需检查：`backend`、`frontend`（`CI`），`migrations-roundtrip`、`backend-db-no-skip`、`fork-ci-config`（`CI (fork)`）。路径跳过的子检查由 `backend`、`frontend` 汇总检查兜底，所以不单独列。
- 只认 GitHub Actions（`integration_id` 15368）产生的结果，用 API 伪造同名 status 不算。
- 要求源分支包含最新 `main`（`strict`），和项目的合并规则一致。
- 没有 bypass：智能体用 Owner 的 `gh` 登录合并，有管理员 bypass 的话门禁对它们不生效。紧急情况下由 Owner 临时停用（见下文「回滚」）。
- 这个规则也会拦直接推到 `main` 的提交（没有这些检查结果的提交推不上去）；tag 不受影响。

`scripts/fork-required-checks.test.mjs`（`fork-ci-config` 里跑）核对 ruleset 和工作流对得上：每个必需检查恰好对应一个 job，job 没有改名、不是 matrix、没有 `continue-on-error`，只允许 `if: ${{ !cancelled() }}`（跳过的 job 会被当成通过），有 `needs:` 的 job 必须带这个 `if`（否则依赖被跳过时它也被跳过），所在工作流对 `main` 的 `pull_request` 不按路径过滤（否则无关 PR 上永远等不到这个检查）。

### 什么时候启用

GitHub 对 `pull_request` 事件读取的是 PR 合并提交里的工作流。`main` 上还没有 `ci-fork.yml` 时，除本 PR 外，其他 PR 的合并提交里没有它（分支自己带了的除外），`CI (fork)` 的三个检查永远不会出现，这些 PR 会一直卡在「等待检查」。所以按这个顺序：

1. 本 PR 合并（`main` 上有了 `ci-fork.yml`）。
2. 启用 ruleset（需要 Owner 本人操作或明确授权，见下）。
3. 还开着的 PR 要再触发一次 CI 才会有新检查：合入最新 `main` 再推（strict 本来也要求这一步）。旧 run 的「重新运行」用的是旧合并提交，不会出现新检查。

### 启用、核对、修改、回滚

需要仓库管理员权限，属于权限变更，**不在合并预授权里**，要 Owner 本人做或明确授权。

```bash
# 启用（返回的 id 记下来）
gh api --method POST repos/mouse9527/multica/rulesets \
  --input .github/rulesets/main-required-checks.json --jq '.id'

# 核对：main 上生效的规则里应有 required_status_checks 和这几个检查名
gh api repos/mouse9527/multica/rules/branches/main \
  --jq '.[] | select(.type == "required_status_checks") | .parameters.required_status_checks[].context'

# 修改（改完仓库里的 JSON、合并之后）
gh api --method PUT repos/mouse9527/multica/rulesets/<id> \
  --input .github/rulesets/main-required-checks.json

# 回滚：临时停用，或者删除
gh api --method PUT repos/mouse9527/multica/rulesets/<id> -f enforcement=disabled
gh api --method DELETE repos/mouse9527/multica/rulesets/<id>
```

仓库里的 JSON 是唯一来源：改必需检查时先改 JSON（测试会检查），合并后再用 `PUT` 同步到 GitHub。

## CI 覆盖不到、仍在本机或集群做的事

- 测试环境上的端到端实测（真实实例、真实 daemon 与智能体）。
- 真实数据副本上的迁移演练（运维在集群做）。
- UI 截图（本次不做自动截图）。
- `git diff --check` 这类不用编译的小检查。
