# rc52-dev DevOps 流程教程

> 面向参与 `rc52-dev` 二次开发的成员（人 + agent），从零到提交 PR 的完整步骤。
> 配套文档：`BRANCH_HANDOFF-rc52-dev.md`（分支布局与版本关系）。
> 更新：2026-12-11

本教程的目标是所有参与者按同一套流程操作，避免理解不一致。核心约定：**`rc52-dev` 不直接 push，所有改动走 feature 分支 + PR；CI + 1 人 approve 后才能合并。**

## 0. 角色与分支速查

| 标识 | 类型 | 谁动它 | 说明 |
|---|---|---|---|
| `rc52-dev` | 集成分支 | 只通过 PR 合并 | 日常开发的唯一主干，已开启分支保护 |
| `feature/<主题>` | 短分支 | 开发者 / agent | 每个任务一个，完成即提 PR |
| `fix/<问题>` | 短分支 | 开发者 / agent | 修 bug 用 |
| `agent/<任务ID>` | 短分支 | agent | agent 产出专用，便于区分 |
| `sync/upstream-YYYYMMDD` | 短分支 | 负责同步的人 | 吸收上游更新用 |
| `main` / `rc30` / `rc30-recon` | 冻结分支 | 谁都不动 | 回滚存档 |
| `rc52-m0` | tag | 只读 | 基线里程碑，指向 `04dfcbb71` |

## 1. 一次性环境准备

### 1.1 克隆仓库

```bash
git clone git@github.com:yecllsl/new-api.git
cd new-api
git checkout rc52-dev
```

已有仓库的：

```bash
git fetch origin
git checkout rc52-dev
git pull --ff-only origin rc52-dev
```

### 1.2 配置上游（仅负责同步上游的人需要）

```bash
git remote add upstream git@github.com:QuantumNous/new-api.git
git fetch upstream
git remote -v   # 确认 origin=yecllsl, upstream=QuantumNous
```

普通开发者不需要配置 upstream，同步由专人通过 PR 带入。

### 1.3 确认分支保护生效

打开 `https://github.com/yecllsl/new-api/settings/branches`，确认 `rc52-dev` 规则为：PR 合并、1 approval、CI 必过、禁 force push、禁删除。

## 2. 日常开发：每个任务的完整流程

### Step 1 — 同步主干到本地

```bash
git checkout rc52-dev
git pull --ff-only origin rc52-dev
```

### Step 2 — 从主干切出任务分支

```bash
git checkout -b feature/<主题> rc52-dev
# 或 fix/<问题>、agent/<任务ID>
```

**一个任务一个分支，不要在一条分支上堆多个任务。** agent 必须由人指定分支，禁止 agent 自行 checkout `rc52-dev` 或回滚分支。

### Step 3 — 开发与本地验证

改完代码后，在本地跑与 CI 等价的检查：

```bash
# Go（仓库根，4 个 module 全查）
GOWORK=off go vet ./...
GOWORK=off go build ./...
make test                      # 依次跑 root / relaykit / tokenkit / pluginkit 的 go test
(cd relaykit && GOWORK=off go vet ./... && GOWORK=off go build ./...)
(cd tokenkit && GOWORK=off go vet ./... && GOWORK=off go build ./...)
(cd pluginkit && GOWORK=off go vet ./... && GOWORK=off go build ./...)

# 前端（需要 Bun 1.4.4）
cd web
bun install --frozen-lockfile
bun check -b                   # typecheck
bun run test
cd ..
```

CI 会在 PR 上自动跑同样的检查（后端 4 module 的 vet/build/test + 前端 typecheck/test）。本地先跑能避免 PR 上反复失败。

### Step 4 — 提交

```bash
git add -A
git commit -m "feat: <简述>"
```

提交信息用中文 conventional commit（`feat:` / `fix:` / `docs:` / `refactor:` / `test:` / `chore:`）。提交要小步，每个提交一个明确意图。

### Step 5 — 推送任务分支

```bash
git push -u origin feature/<主题>
```

**推的是任务分支，不是 `rc52-dev`。** 直接推 `rc52-dev` 会被分支保护拒绝（管理员应急绕过除外，且必须留下说明）。

### Step 6 — 提 PR

在 `https://github.com/yecllsl/new-api/pull/new/<你的分支>` 创建 PR，目标分支选 `rc52-dev`。PR 描述写清三点：

1. 改了什么（内容）
2. 为什么改（目的 / 背景）
3. 测试怎么跑的（本地命令 + 结果，涉及 UI 的附截图）

### Step 7 — 等 CI + review

- CI 必须通过（`Backend vet, build, and test` 和 `Frontend typecheck and test` 两个 check）。
- 至少 1 人 approve。agent 产出的 PR 必须由人 review 后再 approve。
- CI 失败就看 Actions 日志修，修完 push 到同一任务分支，PR 会自动更新并重新跑 CI。新的 push 会撤销旧 approve（dismiss stale reviews）。

### Step 8 — 合并

由 reviewer 执行 **Squash and merge**，保持 `rc52-dev` 历史线性。合并后删除远程任务分支：

```bash
git checkout rc52-dev
git pull --ff-only origin rc52-dev
git branch -D feature/<主题>    # Squash merge 生成新提交，本地删分支需用 -D
git push origin --delete feature/<主题>
```

## 3. agent 开发规则

- 一个 agent 任务对应一个 `agent/<任务ID>` 分支，任务结束提 PR 即止，不自行合并。
- 给 agent 的指令里明确写："只在 `agent/xxx` 分支工作，禁止 checkout `rc52-dev` 和 `main`/`rc30`/`rc30-recon`，禁止 push 到 `rc52-dev`，禁止 force push。"
- agent 的 PR 描述要包含改了什么、为什么、测试结果；人 review 时重点看：是否误改回滚分支、是否引入无意义注释、测试是否真正断言行为。

## 4. 同步上游（按需，专人执行）

上游 `QuantumNous/new-api` 持续更新，fork 的 `rc52-dev` 基于 `v1.0.0-rc.52`（11-28），`upstream/main` 此后还有 11 个 fix（至 12-10）。同步走 PR，不在主干上直接 merge。

```bash
# Step 1: 更新主干
git checkout rc52-dev
git pull --ff-only origin rc52-dev

# Step 2: 切同步分支
git checkout -b sync/upstream-$(date +%Y%m%d) rc52-dev

# Step 3: 拉取上游并合并
git fetch upstream
git merge upstream/main
# 有冲突就解决：git status 看冲突文件，改完后 git add + git commit

# Step 4: 本地验证（同 Step 3 的检查命令）

# Step 5: 推送并提 PR
git push -u origin sync/upstream-$(date +%Y%m%d)
# 到 GitHub 提 PR，目标 rc52-dev，标题写 "sync: upstream main YYYY-MM-DD"
# PR 描述重点说明：带入哪些上游提交、冲突怎么解的、是否影响本地改动
```

> **合并方式注意**：普通 `feature/`、`fix/`、`agent/` PR 用 **Squash and merge**；唯独 `sync/upstream-*` PR 应使用 **Create a merge commit**，保留 `upstream/main` 父提交拓扑，避免下次同步时 `merge-base` 回退而重复触发已解决的冲突。

频率建议每月一次或按需（上游修了关心的 bug 时）。避免积累太多导致一次性冲突爆炸。

## 5. 回滚

### 场景 A：回退某次已合并的改动

用 revert 生成反向提交，走 PR 合并，不要 force push：

```bash
git checkout rc52-dev
git pull --ff-only origin rc52-dev
git checkout -b revert/<主题> rc52-dev
git revert <要回退的 commit>
git push -u origin revert/<主题>
# 提 PR 到 rc52-dev
```

### 场景 B：整体回到某个基线

历史基线 tag / 分支（只读，不要在上面开发）：

```bash
git checkout rc52-m0       # 基线 v1.0.0-rc.52 = 04dfcbb71
git checkout main          # rc.33 快照 = 49ec46966
git checkout rc30          # rc.30 快照 = 27ff6a876
git checkout rc30-recon    # rc.30 + 10 个按量计费私有提交 = 41405a4ca
```

**整体回滚是破坏性操作，必须两人确认后再做**，且操作前先 `git tag backup-before-rollback-YYYYMMDD` 给当前状态打个备份 tag。

## 6. 镜像构建与部署（可选）

分支镜像 workflow（`.github/workflows/docker-image-branch.yml`）支持把任意分支构建成 Docker 镜像：

- 触发：GitHub 页面 Actions → `Publish Docker image (manual branch)` → Run workflow → 输入分支名（如 `rc52-dev`）。
- 产物：`calciumion/new-api:rc52-dev`（多架构 amd64 + arm64，cosign 签名）。
- 前提：需要 `DOCKERHUB_USERNAME` / `DOCKERHUB_TOKEN` secrets。fork 仓库默认不继承上游 secrets，如需使用要么在仓库 Settings 配好并改镜像名，要么由我方代构建。

日常开发不需要构建镜像，CI 通过 + 合并即可。部署由我方统一处理。

## 7. 红线清单

1. **禁止直接 push 到 `rc52-dev`**（管理员应急绕过必须留说明）。
2. **禁止 force push 到任何共享分支**。
3. **禁止修改 `main` / `rc30` / `rc30-recon`**。
4. **agent 禁止 checkout 或提交到 `rc52-dev` 和回滚分支**。
5. **禁止在一条任务分支上堆多个无关改动**。
6. **CI 没过、没人 approve 的 PR 不能合并**。
7. **整体回滚必须两人确认 + 先打备份 tag**。

## 8. 常见问题

- **PR 的 CI check 一直 pending**：检查 workflow 文件里的 status check 名称（`Backend vet, build, and test` / `Frontend typecheck and test`）是否与分支保护里配的一致；首次给新分支加保护时 GitHub 要看到至少一次 check run 才能识别。
- **push 被拒 "Changes must be made through a pull request"**：说明你在直推 `rc52-dev`，改推任务分支并提 PR。
- **approve 被撤销**：有人 push 了新提交到同一 PR 分支（dismiss stale reviews），重新 review 即可。
- **本地 `go build` 报找不到 `web/dist`**：CI 会先 `mkdir -p web/dist && touch web/dist/index.html` 造占位；本地也要这么做，或先构建前端。
- **`bun check -b` 报版本不符**：用 Bun 1.4.4，与 CI 保持一致。
