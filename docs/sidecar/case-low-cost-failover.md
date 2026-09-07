# 用例方案：低成本优先渠道的故障切换与恢复回流

> 场景：modelA 由三个渠道提供——C1（成本 0.2x，质量波动大、线程易满）、C2（0.5x，中等）、C3（0.8x，最稳）。运营目标：让价格敏感用户平时以最低成本渠道 C1 为主承接；C1 故障或线程满时，失败重试能落到 C2；C1 恢复后流量自动回流 C1。
>
> 生成时间：2026-09-01。本文是 `profit-max-master-plan.md` 的具体用例落地，机制依据见 `channel-failover-mechanism.md` 与 `cost-routing-design.md`。

## 目录

- [1. 场景设定与目标](#1-场景设定与目标)
- [2. 结构配置（事前静态，一次配置）](#2-结构配置事前静态一次配置)
- [3. 稳态权重演算（为什么 C1 承接主力流量）](#3-稳态权重演算为什么-c1-承接主力流量)
- [4. 故障期：三条切换路径](#4-故障期三条切换路径)
- [5. 恢复期：流量回流 C1 的三条路径](#5-恢复期流量回流-c1-的三条路径)
- [6. 配置清单](#6-配置清单)
- [7. 全周期时序图](#7-全周期时序图)
- [8. 注意事项与边界](#8-注意事项与边界)

---

## 1. 场景设定与目标

| 项 | 值 |
|---|---|
| 模型 | modelA（一个池名，一个 model） |
| C1 | 成本 0.2x，历史故障率偏高、并发线程易满，**最便宜** |
| C2 | 成本 0.5x，质量中等 |
| C3 | 成本 0.8x，质量最稳 |
| 用户画像 | 价格敏感（default 组），希望主走低成本渠道 |
| 目标 1（稳态） | C1 承接主要流量（成本最优） |
| 目标 2（故障） | C1 失败/线程满 → 失败重试选中 C2（次低成本） |
| 目标 3（恢复） | C1 修复后流量自动回流 |

三个目标分别由**权重设计**、**重试+熔断**、**分数回升+自动启用**实现。

---

## 2. 结构配置（事前静态，一次配置）

### 2.1 渠道侧

三个渠道**同 group、同 priority、同 modelA**，进同一个竞争层：

```
Channel C1: Models=modelA, Group=default, Priority=10, Tag=cost-router
Channel C2: Models=modelA, Group=default, Priority=10, Tag=cost-router
Channel C3: Models=modelA, Group=default, Priority=10, Tag=cost-router
```

**为什么不分层（C1 高 priority、C2/C3 低 priority）**：分层意味着 C2/C3 平时零流量——sidecar 对它们没有质量信号（冷启动），C1 恢复时也无从对比；且"线程满"常是软失败（429/超时），C1 仍在服务部分请求，一刀切分层会浪费 C1 的低成本容量。同层竞争 + 权重悬殊即可实现"C1 为主"，且给 C2/C3 保留受控的真实流量（探索配额 + 温度），统计信号持续新鲜。

### 2.2 用户/令牌侧

价格敏感用户在 default 组（或令牌显式设 `group=default`）。无需 model_limits（该组可见的池只有 modelA）。

---

## 3. 稳态权重演算（为什么 C1 承接主力流量）

sidecar 打分（`Score = λ·Q + (1-λ)·P`，default 组 λ=0.3 偏成本）：

**成本分 P**（归一化，越低越好）：

| 渠道 | 成本 | P = (max−cost)/(max−min) |
|---|---|---|
| C1 | 0.2 | **1.0** |
| C2 | 0.5 | 0.5 |
| C3 | 0.8 | 0.0 |

**质量分 Q**（稳态假设，来自 ClickHouse 聚合）：C1=0.60、C2=0.80、C3=0.95。

**综合分与权重**（T=0.3，`weight = exp(score/T)`）：

| 渠道 | score = 0.3·Q + 0.7·P | weight 原始值 | **命中概率** |
|---|---|---|---|
| C1 | 0.3×0.60 + 0.7×1.0 = **0.88** | exp(2.93) ≈ 18.7 | **≈ 65%** |
| C2 | 0.3×0.80 + 0.7×0.5 = **0.59** | exp(1.97) ≈ 7.2 | **≈ 25%** |
| C3 | 0.3×0.95 + 0.7×0.0 = **0.29** | exp(0.95) ≈ 2.6 | **≈ 10%** |

**结果**：成本最低的 C1 凭价格分优势（λ 偏低使其权重占 0.7）拿到约 2/3 流量——这就是"用户选最低成本"的量化实现；C2/C3 各保留约 25%/10% 的真实流量，保证质量信号连续。

> **λ 的杠杆作用**：λ 越小越偏成本（C1 占比越高），λ 越大越偏质量。default 组 λ=0.3，vip 组可覆盖为 λ=0.7（质量优先，C3 占比反超）。

---

## 4. 故障期：三条切换路径

C1 故障（假设错误率冲到 80%，线程满表现为 429/超时/5xx）：

### 路径 ①：单请求内失败重试（用户无感，秒级）

1. 请求抽中 C1 → 失败（5xx/超时/429）→ `shouldRetry` 判定可重试（`AutomaticRetryStatusCodes` 覆盖这些码）；
2. retry=1 重新选渠道：此时 C1 的 weight **尚未**被 sidecar 降（评估周期 5 分钟未到），仍是同层随机，可能再次抽中 C1；retry=2 同理；
3. `RetryTimes=3` 耗尽后返回最后一次错误。

**结论**：纯重试机制在故障初期切换不彻底——这就是为什么需要路径 ②③ 尽快介入压低 C1 的 weight。

### 路径 ②：sidecar 短窗熔断降权（3 分钟级，主路径）

```yaml
circuit_breaker:
  short_window: 3m
  error_rate_threshold: 0.5   # 3 分钟窗口错误率 > 50%
  penalty_factor: 0.1         # weight × 0.1
```

C1 错误率超阈值 → weight 18.7 × 0.1 = 1.87 → 命中概率从 65% 骤降至 **≈16%**，C2 升至 **≈62%**：

| 渠道 | 故障期 weight | 命中概率 |
|---|---|---|
| C1 | 1.87（熔断 ×0.1） | ≈ 16% |
| C2 | 7.2 | **≈ 62%** |
| C3 | 2.6 | ≈ 22% |

此后：**新请求**直接大概率命中 C2；**重试请求**在 retry=1 时大概率换到 C2（C1 weight 已被压低，重抽中 C1 概率仅 16%）。与路径 ① 的组合效果：故障爆发 3 分钟内，用户体验的请求成功率由 C2/C3 托底。

### 路径 ③：AutoBan 自动禁用（故障持续时的确定性兜底）

若 C1 故障持续（如彻底宕机），`ShouldDisableChannel` 触发 → 渠道禁用 → 从路由表移除 → **后续 100% 走 C2/C3**。触发阈值由 `AutomaticDisableStatusCodes` / `AutomaticDisableKeywords` 配置。

> 注意与 sidecar 的关系：AutoBan 是硬摘除（status 变禁用），sidecar 是软降权（weight 变小）。两者互补：熔断管"快速减压"，AutoBan 管"彻底下线"。

---

## 5. 恢复期：流量回流 C1 的三条路径

### 路径 ①：短窗熔断解除（最快，分钟级）

C1 修复 → 3 分钟短窗错误率回落到阈值以下 → 熔断解除，weight 恢复（回到 18.7）→ 命中概率立刻回到 ≈65%。**回流几乎是即时的**，这是同层竞争结构的核心优点。

### 路径 ②：AutoBan 后自动启用（若曾被禁用）

```
AutomaticEnableChannelEnabled = true   （自动启用开关）
monitor_setting.auto_test_channel_enabled = true, auto_test_channel_minutes = 10
```

被禁用的 C1 由定时测速探测，测速通过 → 自动重新启用 → weight 字段值未被破坏（禁用只改 status）→ sidecar 恢复管理。**注意**：禁用期间 C1 无流量，sidecar 分数陈旧——靠 `explore_ratio=0.05` 的探索配额先给 5% 流量验证，配合贝叶斯平滑（先验 α=β=5）避免旧数据误判，分数在 1-2 个评估周期内回升。

### 路径 ③：主评估窗口分数回升（平滑回流）

30 分钟主窗口内 C1 的成功率/延迟数据逐步修复 → Q 上升 → score 上升 → weight 逐步回升。温度 T=0.3 下回流平滑，不会瞬间从 16% 跳到 65% 造成冲击（短窗解除会跳，但短窗本身要求连续 3 分钟健康，已是保守信号）。

**回流速度排序**：熔断解除（~3 分钟）> AutoBan 自动启用（测速周期 10 分钟级）> 主窗口回升（30 分钟级）。三条路径叠加，C1 恢复后约 3-30 分钟内流量完全回流。

---

## 6. 配置清单

### 6.1 new-api 侧（`PUT /api/option/`，全部热生效）

```jsonc
// 重试
{"key": "RetryTimes", "value": "3"}
{"key": "AutomaticRetryStatusCodes", "value": "429,500,502,503,504,529"}

// 自动禁用/启用
{"key": "AutomaticDisableChannelEnabled", "value": "true"}
{"key": "AutomaticDisableStatusCodes", "value": "500-529"}
{"key": "AutomaticEnableChannelEnabled", "value": "true"}

// 主动测速（加速发现故障与恢复）
{"key": "monitor_setting.auto_test_channel_enabled", "value": "true"}
{"key": "monitor_setting.auto_test_channel_minutes", "value": "10"}
{"key": "monitor_setting.channel_test_mode", "value": "scheduled_all"}
{"key": "monitor_setting.channel_test_concurrency", "value": "4"}

// 前提：亲和性必须显式关闭（代码默认 true！）
{"key": "channel_affinity_setting.enabled", "value": "false"}

// 数据前提
{"key": "LogConsumeEnabled", "value": "true"}
// 环境变量（需重启）：ERROR_LOG_ENABLED=true
```

### 6.2 sidecar 侧（cost-router config.yaml）

```yaml
scoring:
  lambda: 0.3
  group_overrides:
    "default": { lambda: 0.3 }   # 价格敏感组偏成本
    "vip":     { lambda: 0.7 }   # 质量敏感组偏质量（对照）
  bayes_prior: { alpha: 5, beta: 5 }

routing:
  temperature: 0.3
  min_weight: 1
  max_weight: 1000
  explore_ratio: 0.05

circuit_breaker:
  short_window: 3m
  error_rate_threshold: 0.5
  penalty_factor: 0.1

scheduler:
  interval: 5m
  window: 30m

cost:   # channel_cost 表录入
  - { channel: C1, model: modelA, cost_per_1k_tokens: 0.002 }
  - { channel: C2, model: modelA, cost_per_1k_tokens: 0.005 }
  - { channel: C3, model: modelA, cost_per_1k_tokens: 0.008 }
```

### 6.3 渠道侧（admin API，一次性）

```
PUT /api/channel/  三个渠道：
  - Models: modelA（一渠道一 model）
  - Group: default
  - Priority: 10（同层竞争）
  - Tag: cost-router
  - Weight: 由 sidecar 接管（初值可设 100/40/15 近似稳态比例）
  - status: 全部启用
```

---

## 7. 全周期时序图

```
流量占比
100% ┤ C1 ████████████████████░░░░ C2/C3 托底 ██████████ C1 回流 ██████████████
     │    稳态(~65%)      │故障爆发  │熔断生效 │C1 恢复  │完全回流(~65%)
   0% └────────────────────┴─────────┴────────┴────────┴──────────────► 时间
                          ↑         ↑        ↑        ↑
                     C1 错误率↑   3min 短窗  熔断解除   30min 主窗口
                     429/超时/5xx 熔断降权    或自动启用  分数回升
                                  weight×0.1  weight 恢复  weight 平滑上升
                                  C1≈16%      C1 立即回 65%
                                  C2≈62% 托底
```

故障期用户请求的实际体验：新请求 ~62% 直达 C2；抽中 C1 的 ~16% 请求中，大部分在 retry=1 时换到 C2/C3 成功；端到端成功率由 C2/C3 托底，仅 P99 延迟略升（多一次重试）。

---

## 8. 注意事项与边界

1. **纯重试机制不能实现"C1 故障就选 C2"**：重试时的渠道选择仍是同层 weight 随机，weight 未变前可能反复抽中 C1。必须依赖 sidecar 熔断降权（或 AutoBan）快速压低 C1 weight，重试才会"偏向"C2。
2. **"weight 大者故障期被选中"是概率而非保证**：若要求 100% 不打故障渠道，只能 AutoBan 禁用（status 层面摘除）——sidecar 的软降权设计正是为了在"完全摘除"与"保留探索"之间取平衡。
3. **亲和性必须关闭**：若亲和性开启（代码默认开启），老用户被 sticky 在 C1，故障期依然持续打 C1，以上全部失效。这是本用例的第一前置条件。
4. **恢复期分数陈旧风险**：C1 被禁用/长时间低流量后，历史数据代表性下降。贝叶斯先验 + 探索配额 + 主窗口滚动（新数据逐步稀释旧数据）共同兜底；极端情况可在 sidecar 加"禁用恢复后强制探索期"逻辑。
5. **线程满（429）的信号价值**：429 是"渠道容量信号"而非"质量信号"。V1.5 可将 429 单列统计并纳入打分（高频 429 → 该渠道接近容量上限 → 适度降权），让"线程已满"的渠道在完全报错前就提前分流。
6. **验证方式**：本用例的三段行为（稳态 65/25/10 → 故障期 16/62/22 → 恢复回流）应通过 switchback 实验或至少 shadow 模式观察日志验证，避免拍脑袋参数。C1 稳态占比若偏离 65% 过多，调整 λ 或 T 即可（λ↓ 更偏成本，T↓ 更集中）。
