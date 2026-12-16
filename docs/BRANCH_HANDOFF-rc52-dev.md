# rc52-dev 分支交接说明

> 用途：协作方在 `rc52-dev` 上继续二次开发；同时作为本仓分支布局的参考。
> 逐步操作教程见 [`DEVOPS-rc52-dev.md`](DEVOPS-rc52-dev.md)。
> 记录日期：2026-12-11

## 1. 开发分支地址

- 仓库 SSH：`git@github.com:yecllsl/new-api.git`
- 仓库 HTTPS：`https://github.com/yecllsl/new-api.git`
- 分支：`rc52-dev`
- 基点：`v1.0.0-rc.52`，commit `04dfcbb7128982d78b63a2ecb15f6d20c7305f44`（2026-11-28）
- 网页：`https://github.com/yecllsl/new-api/tree/rc52-dev`

协作方拉取：

```bash
git clone git@github.com:yecllsl/new-api.git
cd new-api
git checkout rc52-dev
```

已持有仓库时：

```bash
git fetch origin
git checkout -b rc52-dev origin/rc52-dev
```

## 2. 分支布局

本地与 origin 各有 4 个同名分支，SHA 一致；`rc52-dev` 为当前开发分支，其余三个冻结作回滚。

| 分支 | HEAD | 基点 / 内容 | 用途 |
|---|---|---|---|
| `rc52-dev` | `04dfcbb71` | v1.0.0-rc.52（干净，无私有提交） | **日常开发** |
| `main` | `49ec46966` | 上游 rc.33（2026-09-06） | 回滚存档 |
| `rc30` | `27ff6a876` | 上游 rc.30（2026-08-31） | 回滚存档 |
| `rc30-recon` | `41405a4ca` | rc.30 + 10 个「上游按量计费单价」私有提交 | 回滚存档 / 私有功能存档 |

origin 另有历史分支 `backup-rc30-docs-20260910`（`559ef1f15`），本地无对应分支，保留不删。

`upstream` 指向开源上游 `QuantumNous/new-api`，`upstream/main` 当前为 `bdad04609`（2026-12-10）。

## 3. 版本关系

fork 相对 `upstream/main` 的落后情况（2026-12-11 实测）：

| 分支 | 相对 upstream/main |
|---|---|
| `origin/main`（rc.33） | 落后 467 个提交 |
| `origin/rc30`（rc.30） | 落后 488 个提交 |
| `origin/rc30-recon` | 落后 488，另有 10 个私有提交（上游不存在） |

`v1.0.0-rc.52` 是 `upstream/main` 的祖先，`upstream/main` 比它多 11 个 bugfix 提交（至 12-10）。因此 `rc52-dev` 的基点是 rc tag，不含这 11 个 fix。

`VERSION` 文件在所有 ref 中为空，版本以 tag 区分。

## 4. 维护方式：集成分支 + 短生命周期 feature 分支 + PR

团队构成：两人 + agent，长期在 `rc52-dev` 上做二次开发。采用以下约定，已在 GitHub 对 `rc52-dev` 开启分支保护。

### 4.1 分支角色

- `rc52-dev` 是唯一集成分支，**不直接 push**，所有改动通过 PR 合并。
- 每次改动从 `rc52-dev` 切短生命周期分支，命名：`feature/<主题>`、`fix/<问题>`、`agent/<任务ID>`（区分人和 agent 的产出）。
- 任务结束即提 PR，不要多个任务堆在同一分支上。
- `main` / `rc30` / `rc30-recon` 冻结作回滚点，任何人不得直接改动。

### 4.2 PR 与合并

- 每个 PR 单一主题，squash 合并，保持 `rc52-dev` 历史线性整洁。
- 合并前必须通过：至少 1 人 approve + CI（`ci.yml`：后端 4 个 Go module 的 vet/build/test，前端 typecheck/test）。
- 分支保护已配置：`require_pull_request`、`required_approving_review_count=1`、`dismiss_stale_reviews=true`、两个 CI status check 必过、`allow_force_pushes=false`、`allow_deletions=false`、`enforce_admins=false`（管理员可应急绕过，但应保留记录）。
- PR 描述写清改了什么、为什么、测试怎么跑的。agent 产出的 PR 必须由人 review 后合并。
- 仅仓库管理员（Owner，凭 `enforce_admins=false`）在极小改动（typo、配置微调）或应急场景下可直推；普通 `Write` 协作者与 agent 一律走短分支 + PR。

### 4.3 agent 开发约束

- agent 只在自己的 feature 分支上工作，禁止直接操作 `rc52-dev` 及三个回滚分支。
- agent 提交要小步、频繁，便于 review；任务完成提 PR 即止，不自行合并。

### 4.4 上游同步

- 不要直接在 `rc52-dev` 上 merge 上游。正确做法：从 `rc52-dev` 切 `sync/upstream-YYYYMMDD` 分支，在其上 `git fetch upstream && git merge upstream/main`，提 PR 并重点 review 冲突解决，合并时使用 **Create a merge commit**（不要 Squash，以保留 `upstream/main` 合并基点避免后续重复冲突）。
- 频率建议每月一次或按需（上游修复了关心的 bug 时），避免积累过多导致一次性冲突爆炸。
- 这会把基点从 rc.52 推进到 main HEAD，多带入 11 个 fix，PR 中需确认这些 fix 与本地改动无冲突。

### 4.5 私有功能移植

那 10 个按量计费私有提交目前只在 `rc30-recon`。若将来要移植到 rc.52 基线，需 cherry-pick `b48bb1ad8` 到 `41405a4ca`，跨 480+ 个上游提交，预计要解冲突。移植走独立 feature 分支 + PR，不在 `rc52-dev` 上直接操作。

## 5. 回滚路径

三个历史回滚分支（本地与 origin 同时存在）：

```bash
git checkout rc30-recon   # 回到按量计费私有实现
git checkout main         # 回到 rc.33 快照
git checkout rc30         # 回到 rc.30 快照
```

若将来把 `main` 对齐到上游，`git checkout main` 将不再回到 rc.33，届时 rc.33 只能用 SHA `49ec46966` 访问。当前未做此对齐。

新基线以里程碑 tag 回滚：`rc52-m0` 指向 `04dfcbb71`（v1.0.0-rc.52 基点），后续每个开发阶段完成可打 `rc52-m1`、`rc52-m2` 等。
