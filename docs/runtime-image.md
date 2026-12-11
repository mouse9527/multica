# Multica 运行时镜像

本文件属于 `mouse9527/multica` fork（上游没有）。`Dockerfile.runtime` 构建一个常驻的 Multica 运行时：容器里跑 `multica daemon`，带 claude、codex、pi、dsh 四个 code agent CLI。镜像发布到 `ghcr.io/<owner>/multica-runtime`，**只有 `linux/amd64`**（`Dockerfile.runtime` 里的 arm64 sha256 只供本地构建用，GHCR 上没有 arm64 镜像；调度到 arm64 节点会报 `exec format error`）。

镜像里**没有任何模型 provider 配置和凭据**。每个 CLI 用哪个模型服务、key 是什么，属于部署配置：部署时把各 CLI 的配置文件挂载进家目录（见「各 CLI 的配置文件」）。

## 内容

| 组件 | 版本来源 | 校验 |
|---|---|---|
| `multica`（CLI + daemon） | 用同一次提交的 `server/` 源码在镜像里编译 | 发版构建报告 tag 版本 |
| claude（`@anthropic-ai/claude-code`）、codex（`@openai/codex`）、pi（`@earendil-works/pi-coding-agent`）、dsh（`@deepseek-ai/dsh`） | CI 构建时取 npm 上各自 `latest` 指向的版本（见「CLI 版本怎么定」） | npm 校验 registry 完整性 |
| dsh 安装插件要用的 pnpm | `Dockerfile.runtime` 里的 `PNPM_VERSION` 固定版本 | npm 校验 registry 完整性 |
| Node.js（LTS）、gh | 固定版本 | tarball 校验 sha256 |
| 基础镜像 `debian:bookworm-slim`、编译用 `golang` | 固定 digest | — |
| git、ripgrep、fd、jq、Python 3（含 venv）、openssh-client、tini | Debian bookworm 软件源 | apt |

实际装进去的版本（从各个二进制读回来，不是照抄构建参数）写在镜像的 `/opt/multica-runtime/VERSIONS`，同时写进镜像 label：`multica-runtime.{multica,claude,codex,pi,dsh,pnpm,node,gh}`。

```bash
docker run --rm --entrypoint cat ghcr.io/<owner>/multica-runtime:<tag> /opt/multica-runtime/VERSIONS
docker image inspect ghcr.io/<owner>/multica-runtime:<tag> --format '{{json .Config.Labels}}'
```

`multica` 的版本：发版构建是 tag 去掉 `v`（如 `0.14.1-mouse.15`），和 `release-fork.yml` 发布的 runner 二进制一致；`main` 和 PR 构建是 `git describe` 结果（如 `0.14.1-mouse.14-3-gabcdef0`）。两种都能通过服务端的最低 CLI 版本检查。

## 什么时候构建

- **fork 每次发 CLI 新版本**（推送 `vX.Y.Z-mouse.N` tag，`release-fork.yml` 为同一个 tag 发布 runner 二进制）：自动构建一次运行时镜像，镜像 tag 就是这个版本号，里面的 `multica` daemon 就是这个版本，四个 code agent CLI 是构建当时 npm 上的最新版。
- `main` 每次 push、改到镜像构建输入的 PR：同样构建，CLI 同样取最新版。
- 没有定时重建。想要更新的 CLI，就等下一次发版（或 `main` 的下一次 push）。

### CLI 版本怎么定

`docker/runtime/resolve-cli-versions.sh` 在构建前取 npm 上 claude / codex / pi / dsh 各自 `latest` dist-tag 当时指向的版本（只接受形如 `1.2.3` / `1.2.3-rc.4` 的版本号），作为构建参数传给 `Dockerfile.runtime`。

**已发布的镜像 tag 不会重建，也不会被覆盖。** 构建前先用 `docker/runtime/published-digest.sh` 查这次要推送的 tag（发版 tag，或 `main` 的 `sha-<commit>`）在 GHCR 上是否已经存在：

- 已存在，且是用同一个提交构建的（按 digest 读镜像的 `org.opencontainers.image.revision` label 核对；比如重跑一次已推送过的构建，或对已发布的提交手动运行）：不解析版本、不构建、不推送，沿用已发布的 digest；发版 tag 的 `latest` 也指向这个 digest。所以同一个 tag 的内容（连同 npm 依赖）永远是第一次推送的那份。
- 已存在，但是用另一个提交构建的（发版 tag 被删掉后重打到别的提交，见 `docs/fork-release.md`）：构建失败，已发布的镜像和 `latest` 都不动。运行时镜像 tag 一旦发布就不会被替换，新提交要用新的版本号（`-mouse.N` 加一）发版。
- 查询 GHCR 出错（不是「不存在」）：构建直接失败，不会把「查不到」当成「还没发布」去覆盖。
- 同一个 tag 的运行按 tag 串行（job 级 `concurrency`，组名是要推送的 tag）：两次运行不会同时看到「还没发布」再各推一次，后面那次会看到已发布并沿用。不同提交的运行不在同一组，互不排队。

PR 构建不推送，总是取最新版，所以 PR 的 smoke test 测的就是下一次发版会装的那组 CLI。上游 CLI 出了坏版本时，PR、`main` 和发版的 smoke test 会失败，镜像不推送。

实际装上的版本从二进制读回来，写进镜像的 `/opt/multica-runtime/VERSIONS` 和 label `multica-runtime.{claude,codex,pi,dsh}`（见上文「内容」），构建摘要里也有一份。所以任何一个镜像 tag 都能查到当时装的是哪组版本。npm 的完整解析结果（含依赖）在镜像的 `/opt/multica-runtime/cli/package-lock.json`。

要用某一组指定版本重建（比如复现旧镜像），在本地构建时把这组版本作为 `--build-arg` 传进去（见「构建与 smoke test」）。

## 标签与回滚

规则和 `build-image.yml` 一样：

- `main` 上每个提交：`sha-<完整提交 SHA>`。
- `vX.Y.Z-mouse.N` 发版 tag：镜像 tag 就是这个 git tag；只有它是最新的 `-mouse.N` 时才把 `latest` 移过来，重跑旧 tag 不会把 `latest` 拉回去。
- PR 只构建、跑 smoke test、在本地临时 registry 上演练打标签，不推送到 GHCR。PR 在改到镜像的构建输入时触发：`Dockerfile.runtime`、`.dockerignore`、`docker/runtime/`、`server/`、`LICENSE`、`NOTICE`、本 workflow、`scripts/fork-release-is-newest.sh`；`main` 的每次 push 都会构建。
- 移动 `latest` 用 `docker/runtime/point-tag.sh`：保留原 manifest，不包成新的 index（`--prefer-index=false`），并核对 `latest` 和发版 tag 解析到同一个 digest。

**回滚**：把部署里的镜像改回之前的 tag（上一个 `vX.Y.Z-mouse.N`，或某个 `sha-<commit>`），重启 Pod。CLI 版本跟着镜像走，回滚到旧 tag 也就回到了那时的 CLI 版本（用上面的命令查 `VERSIONS` 确认）。旧 tag 一直保留在 GHCR 上。家目录卷不用动：登录状态和各 CLI 的配置都在卷里。用 `latest` 的部署回滚时要改成固定 tag，否则下次拉取又回到 `latest`。

## 运行方式

- 用户：UID/GID `10001`（`agent`），家目录 `/home/agent`。镜像里的家目录是空的。
- 只读的部分：`multica` 在 `/usr/local/bin`，四个 CLI 在 `/opt/multica-runtime/cli`，都属于 root，运行用户改不了，自更新也写不进去。可以开 `readOnlyRootFilesystem`。
- 入口：`tini` 作为 PID 1，运行 `/opt/multica-runtime/bin/multica-runtime-entrypoint`。它等到 `multica login` 完成，再运行 `multica daemon start --foreground`，停止信号转给 daemon，daemon 退出码就是容器退出码。没登录时不会退出，每 30 秒打一行提示，方便进容器登录。
- 日志：容器里 stderr 不是终端，daemon 只把日志写进 `~/.multica/daemon.log`（按大小轮转）。入口脚本跟随这个文件，把内容同时输出到容器日志，所以 `kubectl logs` 能看到。
- daemon 启动时连不上服务端会退出，容器随之退出，由 Kubernetes 重启。

### 挂载卷

| 路径 | 用途 |
|---|---|
| `/home/agent` | **持久卷**，属主 10001。存登录状态（`~/.multica`）、各 CLI 的配置和会话、工作区（默认 `~/multica_workspaces`，可用 `MULTICA_WORKSPACES_ROOT` 改到另一个卷）。 |
| `/tmp` | 可写的临时目录（如 `emptyDir`）。根文件系统只读时必须挂；daemon 给每个任务在这里建临时目录。 |
| 各 CLI 的配置文件 | 部署时挂载，见下一节。 |

### 环境变量

镜像只预设关掉自更新的变量：

| 变量 | 值 | 作用 |
|---|---|---|
| `DISABLE_AUTOUPDATER` | `1` | claude 不自更新 |
| `PI_SKIP_VERSION_CHECK` | `1` | pi 不检查新版本 |
| `GH_NO_UPDATE_NOTIFIER` | `1` | gh 不提示更新 |
| `NPM_CONFIG_UPDATE_NOTIFIER` | `false` | npm 不提示更新 |
| `pnpm_config_update_notifier` | `false` | pnpm 不提示更新 |
| `MULTICA_DAEMON_AUTO_UPDATE` | `false` | daemon 不自更新 |
| `MULTICA_DAEMON_AUTO_RELOAD` | `false` | daemon 不监视自身二进制（镜像里它不会变） |

部署时可以设的：

| 变量 | 说明 |
|---|---|
| `MULTICA_SERVER_URL` | Multica 服务端 API 地址；也可以在容器里 `multica config set server_url <url>` 一次，存在卷里 |
| `MULTICA_TOKEN_FILE` | 可选。挂载进来的 personal access token（`mul_…`）文件路径；还没登录时入口脚本用它执行 `multica login`。不设就进容器手动登录一次 |
| `MULTICA_DAEMON_DEVICE_NAME`、`MULTICA_AGENT_RUNTIME_NAME`、`MULTICA_WORKSPACES_ROOT`、`MULTICA_DAEMON_MAX_CONCURRENT_TASKS` 等 | daemon 的常规配置，见 `CLI_AND_DAEMON.md` |
| `MULTICA_DSH_PROFILE_BUNDLE` | dsh 的 Multica runtime profile，见下文「dsh」 |
| 各 CLI 自己读的环境变量 | 模型地址、key 等，属于部署配置，可以放在环境变量里，也可以写进下面的配置文件 |
| `MULTICA_RUNTIME_LOGIN_POLL_SECONDS` | 等待登录时的检查间隔，默认 30 |

### 登录

daemon 只用 `multica login` 存下的 token（`~/.multica/config.json`），不读 `MULTICA_TOKEN`。登录一次即可，token 在卷里，重启不丢：

```bash
kubectl exec -it <pod> -- multica login --token=   # 粘贴 token，不进 shell 历史
```

或者设 `MULTICA_TOKEN_FILE` 指向挂载进来的 token 文件，入口脚本启动时自动登录。

gh：`kubectl exec -it <pod> -- gh auth login --with-token`（登录状态存在卷里），或者部署时给 `GH_TOKEN`。

## 各 CLI 的配置文件

都在家目录卷里，部署时挂载进去，或者首次进容器写好。下表的路径是默认值；括号里是改位置的环境变量。

| CLI | 配置文件 | 说明 |
|---|---|---|
| claude | `~/.claude/settings.json`；`~/.claude.json` | `settings.json` 的 `env` 段可以放 `ANTHROPIC_BASE_URL`、`ANTHROPIC_AUTH_TOKEN`、`ANTHROPIC_MODEL` 等，也可以直接给环境变量。`~/.claude.json` 是 claude 自己的状态文件，会被频繁改写，不要只读挂载。 |
| codex | `~/.codex/config.toml`（`CODEX_HOME`） | provider 在这里配（`model_provider`、`[model_providers.<id>]`，key 用 `env_key` 指向环境变量）。daemon 每次任务把它**复制**到任务自己的 `CODEX_HOME`，所以只读挂载不影响 daemon 跑的任务。 |
| pi | `~/.pi/agent/models.json`、`~/.pi/agent/settings.json`（`PI_CODING_AGENT_DIR`） | `models.json` 配 provider，`apiKey` 可写成 `"$环境变量名"`；`settings.json` 里 `defaultProvider` / `defaultModel`。pi 会改写 `settings.json`，不要只读挂载它。 |
| dsh | `~/.dsh/cordis.patch.yml`（`DSH_HOME`）；`~/.dsh/profiles/multica/cordis.patch.yml` | 前者是所有 profile 最后应用的 home patch，后者只作用于 Multica 用的 `multica` profile。provider 写在 `llm-pi-ai` 条目里，key 用 `apiKeyEnv` 指向环境变量。界面里存的 key 在 `~/.dsh/.credentials.yaml`。 |
| multica | `~/.multica/config.json` | `multica login` / `multica config set` 写，不要只读挂载 |
| gh | `~/.config/gh/hosts.yml` | `gh auth login` 写；或用 `GH_TOKEN` |

挂载单个文件时注意：Kubernetes 的 `subPath` 挂载和 `docker -v` 会把**还不存在的父目录建成 root 所有**（比如 `~/.codex/`），运行用户就没法在里面写会话等文件。父目录要先在卷里建好（属主 10001），或者设 `fsGroup: 10001`，或者把整个目录挂进来。

模型在 Multica 里怎么选：agent 的「模型」字段，或 daemon 的 `MULTICA_CLAUDE_MODEL` / `MULTICA_CODEX_MODEL` / `MULTICA_PI_MODEL` 等环境变量（见 `CLI_AND_DAEMON.md`）。pi 和 dsh 的模型写成 `<provider>/<model>`。

## 自更新

| CLI | 怎么关 |
|---|---|
| claude | `DISABLE_AUTOUPDATER=1`（镜像预设） |
| pi | `PI_SKIP_VERSION_CHECK=1`（镜像预设） |
| gh | `GH_NO_UPDATE_NOTIFIER=1`（镜像预设） |
| multica daemon | `MULTICA_DAEMON_AUTO_UPDATE=false`（镜像预设） |
| dsh | 没有自更新 |
| pnpm | `pnpm_config_update_notifier=false`（镜像预设） |
| codex | 没有对应的环境变量。启动时的更新检查只在交互式 TUI 里跑；daemon 用的 `codex app-server` 不检查。交互使用时要关掉，就在挂载的 `config.toml` 里写顶层的 `check_for_update_on_startup = false`，或者运行时加 `-c check_for_update_on_startup=false`。 |

不管开关如何，CLI 目录属于 root 且只读，任何自更新都写不进去；升级 CLI 只能换镜像。

## dsh

Multica 通过 `dsh --profile multica --stdio` 驱动 dsh，需要 dsh 里装好 Multica 的 runtime profile（bridge 在 `multica-ai/dsh-multica-runtime`，目前没发布到 npm）。镜像带 dsh CLI 和它装插件用的 pnpm，不带这个 profile。部署时二选一：

- 设 `MULTICA_DSH_PROFILE_BUNDLE` 指向 bridge 的构建目录或 `npm pack` 出来的 tarball（挂载进容器），daemon 启动时自己装到 `~/.dsh`；
- 或进容器执行一次 `dsh plugin --profile multica add <bundle>`。

两条路都执行 `dsh plugin --profile multica add`，由它调用 PATH 上的 pnpm（镜像里是 `/usr/local/bin/pnpm`）。pnpm 的 store 在家目录卷里（`~/.local/share/pnpm`）。要换一个 pnpm，把它所在目录设给 `MULTICA_DSH_PLUGIN_PATH`，daemon 安装 profile 时把这个目录放到 PATH 最前面。smoke test 用一个本地占位包实跑了这条安装路径，真实 bundle 由部署提供。

profile 装在家目录卷里，换镜像不用重装；但升级 dsh 版本后要按 `install-agent-runtime` 文档用 `dsh --profile multica --probe` 检查兼容性。没装 profile 时 daemon 不注册 dsh，其他三个 CLI 照常可用。

## 构建与 smoke test

`.github/workflows/build-runtime-image.yml`：跑版本脚本的测试（`resolve-cli-versions.test.sh`）→ 查这次的 tag 是否已发布（已发布就到此为止，见「CLI 版本怎么定」）→ 决定 CLI 版本（`resolve-cli-versions.sh`）→ 构建 → `docker/runtime/smoke.sh` → 通过才推送。smoke test 用只读根文件系统、`/tmp` tmpfs、家目录卷、去掉所有 capability、非 root 的方式运行镜像，检查：

1. 以 10001:10001 运行；家目录可写，CLI 目录不可写。
2. `multica version` 的版本和提交与这次构建一致，并和 label 一致。
3. claude、codex、pi、dsh、pnpm 的 `--version` 与 label、`VERSIONS` 一致；pnpm 的更新提示已关；gh、git、rg、node、Python venv 能用；`dsh plugin --profile multica add <本地包>` 能装上（即 profile 安装路径可用）。
4. 镜像里家目录为空；家目录和 `/opt` 下没有 auth / 凭据 / provider 配置文件，也没有 token 形状的数据（`docker/runtime/scan_secrets.py`，同时用一个植入的假 token 验证扫描器本身有效）；镜像没有预设 provider 或凭据类环境变量。
5. `/opt/multica-runtime/` 里有 `LICENSE` 和 `NOTICE`。
6. 入口脚本没登录时保持运行并提示；写入登录信息后启动 daemon，daemon 自己写进 `daemon.log` 的第一行日志出现在容器输出里。

smoke test 之后，workflow 在一个本地临时 registry 上用发版同样的步骤推送镜像，再用 `point-tag.sh` 打 `latest`，核对两个标签指向同一个 digest。

本地构建（需要 Docker）：

不传 CLI 版本时用 `Dockerfile.runtime` 里的默认值；要和 CI 一样取最新版，或复现某个镜像，就传 `CLAUDE_VERSION` / `CODEX_VERSION` / `PI_VERSION` / `DSH_VERSION`：

```bash
docker build -f Dockerfile.runtime \
  --build-arg VERSION="$(git describe --tags --match 'v[0-9]*-mouse.*' --always | sed 's/^v//')" \
  --build-arg COMMIT="$(git rev-parse HEAD)" \
  --build-arg CLAUDE_VERSION=<版本> --build-arg CODEX_VERSION=<版本> \
  --build-arg PI_VERSION=<版本> --build-arg DSH_VERSION=<版本> \
  -t multica-runtime:dev .
bash docker/runtime/smoke.sh multica-runtime:dev "<同上 VERSION>" "$(git rev-parse HEAD)"
```

### 升级 CLI

claude / codex / pi / dsh 不用改仓库：下一次发版（或 `main` 的下一次 push）自动装上当时的最新版。Node、gh、pnpm 和基础镜像仍固定在 `Dockerfile.runtime` 里，升级要改版本号（Node、gh 还要改 sha256），走正常 PR。
