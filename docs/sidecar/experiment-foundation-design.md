# 实验与归因基座设计（cost-router 地基阶段）

> 目标：为性价比路由建立**可证伪的效果验证能力**。在不修改 new-api 代码的前提下，回答一个此前无法回答的问题——"某次策略调整，到底带来了多少真实收益？"
>
> 生成时间：2026-08-31。本文档是 `cost-routing-design.md` 的配套文档，实现归属 cost-router（独立进程），文档随主项目归档以便评审。
>
> **核心结论先行**：受 `Channel.Weight` 粒度限制，传统的用户级 A/B 分桶在零侵入前提下不可行。本方案采用 **switchback（时间片交替）实验** 作为主范式，渠道级 DiD 作为补充。

## 目录

- [1. 背景与问题](#1-背景与问题)
- [2. 目标与非目标](#2-目标与非目标)
- [3. 关键约束：为什么不能用用户级 A/B](#3-关键约束为什么不能用用户级-ab)
- [4. 总体设计：switchback 实验](#4-总体设计switchback-实验)
- [5. 指标体系](#5-指标体系)
- [6. 归因模型](#6-归因模型)
- [7. 统计方法](#7-统计方法)
- [8. 数据结构](#8-数据结构)
- [9. 模块结构](#9-模块结构)
- [10. 实验生命周期](#10-实验生命周期)
- [11. 失败模式与降级](#11-失败模式与降级)
- [12. 验收标准](#12-验收标准)
- [13. 待确认事项](#13-待确认事项)
- [14. 里程碑](#14-里程碑)

---

## 1. 背景与问题

`cost-routing-design.md` 定义的优化闭环（质量信号 + 成本信号 → score → weight → 写回）已经跑通骨架（§16.7），但它缺少一个决定性环节：**没有任何机制能证明调整是有效的**。

当前能做的只有"开关前后对比"，其证据强度不足：

| 问题 | 说明 |
|---|---|
| **混淆变量不可控** | 前后对比跨越的时段里，上游质量、流量结构、模型分布都在变，无法分离策略贡献 |
| **无法归因** | 成本下降 5%，是策略生效，还是恰逢上游降价？无法区分 |
| **调参无依据** | λ、温度 T、窗口长度均靠直觉设定，无法量化"哪个更好" |
| **回归风险** | 一次坏的策略调整可能长期驻留而不被察觉（如悄悄牺牲了成功率换取成本） |

这就是广告系统必须建实验平台的同一原因：**当优化目标变成多目标权衡（成本 vs 质量 vs 稳定性）时，没有测量就没有优化。**

## 2. 目标与非目标

### 目标

1. 能回答"策略 X 相对基线，单位真实成本变化 **Y% [置信区间]**，且护栏指标无显著退化"
2. 支持任意可通过 weight 表达的策略做对比（λ、温度 T、评估窗口、pacing 参数等）
3. 全流程零侵入 new-api（只写 `Channel.Weight`，走 admin API）
4. 实验结果可复现、可审计（实验配置、原始数据、分析过程全部留痕）

### 非目标

| 非目标 | 理由 |
|---|---|
| **自动决策（自动放量/自动回滚）** | V1 只出结论，人做判断。自动判定需长期校准误判率，过早引入风险高于收益 |
| **per-request 实验分桶** | 受 §3 约束，零侵入下不可行。属长期项，需改 new-api |
| **多变量实验（MVT）/ 因子设计** | 样本量要求呈组合爆炸，当前流量规模不支撑。V1 只做单变量 A/B |
| **替代业务监控告警** | 本方案面向"策略效果评估"，不是可用性监控。后者应走 new-api 既有告警 |
| **因果推断的完整工具箱** | 不做倾向性匹配、工具变量等。switchback 的设计本身已提供因果识别 |

## 3. 关键约束：为什么不能用用户级 A/B

这是本设计的**决定性约束**，必须先讲清楚。

### 3.1 分桶能力核查

| 实验范式 | 分桶对象 | 零侵入可行性 | 判定 |
|---|---|---|---|
| 用户级 A/B | 用户/请求 | ❌ | weight 是**渠道级**的，不携带用户维度，无法让不同用户命中不同 weight 分布 |
| 用户分组旁路 | `User.Group` | ⚠️ | 理论可行（配合 `GroupGroupRatio` 保价），但改用户分组副作用面大，见 §13.3 |
| 渠道级分桶 | 渠道 | ✅ | 可行，但两组是**不同渠道**，固有差异会污染结论 |
| **时间片交替（switchback）** | 时间 | ✅ | **可行，且两组是同一批渠道** |

### 3.2 渠道级分桶的致命缺陷

把受管渠道按哈希分成 control / treatment 两组：

- control：保持基线 weight
- treatment：应用新策略的 weight

**问题**：两组是不同的渠道集合。Channel #101（OpenAI 官方）与 #102（第三方聚合）的固有成本、延迟、成功率本就天差地别。组间差异中，**"渠道固有差异"与"策略效果"完全混淆，无法分离。**

唯一补救是 **DiD（双重差分）**：用实验前的基线期差异去校正实验期的差异。但 DiD 依赖"平行趋势假设"——要求两组渠道的成本/质量随时间变化是同向同幅的。上游各自调价、各自限流，这个假设**经常不成立**。

### 3.3 switchback 为何是正解

switchback 把"分组"从**空间维度**换到**时间维度**：同一批渠道，在相邻时间片内交替应用策略 A / B。

```
时间 →  |--A--|--B--|--A--|--B--|--A--|--B--| ...
策略     base  new   base  new   base  new
对象     同一批受管渠道（全集）
```

优势：

1. **对照组与实验组是同一批渠道** → 彻底消除渠道固有差异，无需平行趋势假设
2. **时间间隔短** → 流量结构、模型分布等慢变量在相邻片间近似不变
3. **零侵入** → 只写 weight，与现有机制完全兼容
4. **配对分析** → 可按"同一时段位置"配对，进一步消除日内周期效应

switchback 是外卖调度、网约车定价、广告 pacing 等**无法做用户分桶**的市场/调度场景的标准实验范式，与本场景约束高度匹配。

## 4. 总体设计：switchback 实验

### 4.1 架构位置

```
┌─────────────────────────────────────────────────────────┐
│  cost-router（独立进程）                                  │
│                                                          │
│  ┌────────────┐   ┌────────────┐   ┌────────────────┐   │
│  │ experiment │──►│  scoring   │──►│    writer      │   │
│  │  (调度器)   │   │ (策略A/B)  │   │ (写回 weight)  │   │
│  └─────┬──────┘   └────────────┘   └────────────────┘   │
│        │ 决定当前片用哪套策略                              │
│        ▼                                                 │
│  ┌────────────┐   ┌────────────┐   ┌────────────────┐   │
│  │  observe   │◄──│ ClickHouse │   │    analyze     │   │
│  │ (片内聚合)  │   │ (logs只读)  │   │  (统计检验)    │   │
│  └────────────┘   └────────────┘   └────────────────┘   │
└─────────────────────────────────────────────────────────┘
```

实验模块处于**调度器位置**：它决定每个时间片应用哪套策略参数，并在片结束后触发采集与分析。它不替换现有 scoring/writer，而是在其上加一层"策略选择"。

### 4.2 时间片参数

| 参数 | 默认值 | 依据 |
|---|---|---|
| `slice_duration` | 30min | 必须 ≥ 6 × 评估周期（5min），保证每片内有足够的策略生效与稳定时间 |
| `burn_in` | 5min | 每片**前 5 分钟数据丢弃**，处理切换瞬态（见 4.3） |
| `min_pairs` | 24 | 至少 24 个 AB 配对 = 24h，覆盖完整日内周期 |
| `recommended_pairs` | 168 | 7 天，覆盖周周期（工作日/周末流量结构差异显著） |
| `max_slice_duration` | — | 单片不宜超过 2h，否则慢变量漂移会重新引入混淆 |

> **为什么必须跑满整周期**：AI API 流量有强日内与周内周期性。若实验只覆盖白天时段，结论无法外推到夜间。这是 switchback 实验最常见的设计错误。

### 4.3 切换瞬态（carryover）处理 ⚠️

时间片切换时存在三类"上一片污染当前片"的效应，**必须显式处理**：

| 污染类型 | 机理 | 处理 |
|---|---|---|
| **飞行中请求** | 切换时刻已在途的请求（尤其流式、长上下文）仍按旧 weight 路由，但其 `created_at` 落在新片 | 按 `created_at` 归因（§6），并设 burn-in 丢弃片首 5min |
| **上游状态惯性** | 上游限流、连接池、错误恢复有惯性，切换后数分钟才反映新流量分布 | burn-in 覆盖 |
| **缓存刷新延迟** | `PUT` 后 `InitChannelCache()` 为异步 goroutine，多节点下最终一致 | burn-in 覆盖；写回后校验（见 11.2） |

> burn-in 是一个**保守但便宜**的代价：丢弃片首 17% 数据，换取消除系统性偏倚。

### 4.4 交替顺序

| 方案 | 说明 | 选择 |
|---|---|---|
| 固定 ABAB | 简单，但可能与时段的周期性混杂 | ❌ 不推荐 |
| **区块随机**（block randomization） | 每 2 片（1 个 AB 对）内随机决定 A/B 顺序 | ✅ **推荐** |
| 完全随机 | 可能出现长串同策略 | ❌ 不推荐 |

区块随机在保持配对平衡的同时，打破与周期性模式的对齐，是 switchback 的标准做法。随机种子必须**记录在实验配置中**以保证可复现。

## 5. 指标体系

### 5.1 北极星指标

**单位真实成本 = 上游实际花费 USD / 有效 token 数（归一化到 1M tokens）**

```
unit_cost = Σ_channel (Δbalance) / Σ (prompt_tokens + completion_tokens) × 1_000_000
```

| 性质 | 说明 |
|---|---|
| 为什么是它 | 直接对应方案的优化目标（己方成本结构），不受售价体系干扰 |
| 数据来源 | 分子依赖 `Channel.Balance` 差分（见 §13.1 待确认）；分母来自 logs |
| **降级口径** | 若 balance 差分不可用，退化为 `quota_consumed / tokens`——但这是**售价口径**，不能直接等同成本，仅可用于**相对比较**（两组售价体系相同，故相对差异仍有意义） |

> ⚠️ 降级口径必须**显式的标注在报告里**。用售价口径得出"成本下降 X%"是错误表述，正确表述是"单位计价消耗下降 X%"。

### 5.2 护栏指标（Guardrails）

护栏指标是**否决项**：北极星改善但任一护栏显著退化，实验判负。

| 指标 | 方向 | 显著性要求 | 说明 |
|---|---|---|---|
| **成功率** | 不可下降 | 下降且 p<0.05 → 否决 | `type=2 / (type=2 + type=5)` |
| **P95 延迟** | 不可上升 | 上升且 p<0.05 → 否决 | 分位数，非均值；**必须按 `is_stream` 分层** |
| **单位 quota 消耗** | 不应显著变化 | 变化 → 预警 | 反映用户侧账单。方案承诺用户账单不变（§12.1），此项用于验证承诺 |

> **为什么 quota 消耗是护栏而非目标**：优化的是己方毛利空间，用户账单不应因路由变化而波动。若此项显著变化，说明分组倍率配置或计费链路出了问题。

### 5.3 辅助诊断指标（不上显著性检验，仅供排查）

各渠道流量分布、各渠道平均 weight、写回次数与失败率、跨片漂移检测。

### 5.4 必须分层的维度

沿用 `cost-routing-design.md` §11.2 第 5 点的结论：

> 流式/非流式延迟分布完全不同，**必须按 `is_stream` 分开统计**，否则延迟分位数被污染。

分层维度清单：`is_stream`、`group`、`model`。北极星与护栏指标**均在每层内单独计算**，再按流量加权汇总。不做分层就做聚合，等于用辛普森悖论制造结论。

## 6. 归因模型

### 6.1 归因键

new-api 的 `Log` 一条记录同时承载计费凭证与质量信号（`cost-routing-design.md` §15.5），因此天然归因键为：

```
(channel_id, model_name, group, is_stream, created_at)
```

### 6.2 归因时点：按 `created_at`，不按策略生效时刻

这是归因正确性最关键的一条。

- **正确**：请求归属其**发起时刻**所在的时间片
- **错误**：请求归属其**日志记录写入时刻**或**策略切换时刻**所在的时间片

长请求（流式、长上下文）可能跨越片边界：一个在片 A 发起、片 B 完成的请求，其成本与延迟由**片 A 的策略**决定，必须记入片 A。

```
切片边界         |<-- burn-in -->|<-- 有效观测区 -->|
片 A (策略 base)  ────────────────┤
                                  ├── 片 B (策略 new) ───
请求 X:  created_at 落在 A 中，完成于 B
         → 归因到 A ✓（它按 A 的 weight 被路由）
         → 但其 completed_at 在 B 的 burn-in 内，被丢弃 ✓ 一致
```

burn-in 与 `created_at` 归因是**自洽**的：跨片飞行请求的完成时刻必然落在下一片的 burn-in 区。

### 6.3 聚合查询

按片聚合，ClickHouse 只读：

```sql
SELECT
    channel_id,
    model_name,
    `group`,
    is_stream,
    countIf(type = 2)                          AS success_cnt,
    countIf(type = 5)                          AS error_cnt,
    quantileIf(0.95)(use_time, type = 2)       AS p95_latency,
    sum(quota)                                 AS total_quota,
    sum(prompt_tokens)                         AS prompt_tokens,
    sum(completion_tokens)                     AS completion_tokens
FROM logs
WHERE created_at >= ?            -- slice.start + burn_in
  AND created_at <  ?            -- slice.end
GROUP BY channel_id, model_name, `group`, is_stream
```

> 注意：`group` 是保留字需反引号包裹；`use_time` 为整秒粒度（`cost-routing-design.md` §8 已知局限），P95 分辨力有限，但**两组同口径比较，相对差异仍有效**。

## 7. 统计方法

### 7.1 方法选择及理由

| 指标 | 方法 | 理由 |
|---|---|---|
| 成功率 | **两比例 z 检验** | 二项分布，样本量大时正态近似成立，计算廉价且解释直观 |
| 单位成本 / P95 延迟 | **Bootstrap 百分位法**（≥1000 次重采样） | 成本右偏、延迟长尾，**拒绝 t 检验**（正态假设不成立） |
| 多指标同时检验 | **Benjamini-Hochberg 校正** | 护栏 + 分层指标构成多重比较族，不做校正会系统性高估显著性 |

> **明确禁止**：对延迟类指标使用 t 检验。延迟分布是右偏长尾的，t 检验的中心极限定理依赖在 P95 这类分位数上**不成立**。

### 7.2 配对分析

switchback 的核心优势是可以配对。配对规则：

```
pair_i = (slice_{2i}, slice_{2i+1})   // 一个 AB 对内的两个片
Δ_i    = metric(B_slice) - metric(A_slice)
```

对 `Δ_i` 序列做单样本检验（均值是否显著 ≠ 0），等价于配对检验，能消除日内周期效应。

### 7.3 SRM 检测（样本比率失衡）⚠️ 必须做

weight 是概率性分流的，**实际流量比可能与预期显著不符**。一旦发生 SRM，实验的因果识别基础被破坏，结果必须作废。

```go
// 卡方拟合优度检验
// 期望：A/B 两组的请求数应各占 50%（按片数配平后）
chi2 := Σ (observed_k - expected_k)² / expected_k
p := chiSquarePValue(chi2, df=1)
if p < 0.001 {
    // SRM detected → 实验判废
}
```

触发 SRM 的典型原因：

| 原因 | 说明 |
|---|---|
| 自动禁用 | 某渠道被 `AutoBan` 禁用，导致其承担的计划流量消失 |
| priority 层变化 | 渠道 priority 被改动，退出竞争层 |
| 上游故障 | 渠道不可用，流量被重试重新分配 |
| 写回失败 | 部分片策略未真正生效 |

> **SRM 是本设计的"自检开关"**。它不改善效果，但能防止拿着废数据下结论——这是实验平台最容易漏、也最致命的一环。

### 7.4 报告内容（V1 只出结论，不自动决策）

```
实验: exp-2026-08-31-lambda-07
周期: 2026-08-31 ~ 2026-09-07 (168 片, 84 对, 有效 79 对)
SRM:  PASS (χ²=1.83, p=0.176)

北极星  单位真实成本      -8.3%   [95% CI: -12.1%, -4.2%]
护栏    成功率            -0.2pp  [p=0.21, 不显著]        ✅
护栏    P95延迟(流式)     +3.1%   [p=0.34, 不显著]        ✅
护栏    P95延迟(非流式)   +1.8%   [p=0.52, 不显著]        ✅
护栏    单位quota消耗     +0.1%   [p=0.88, 不显著]        ✅

判定: 成本显著下降 8.3%，护栏无显著退化 → 建议采纳
置信度: 中高 (样本 79 对，覆盖完整周周期)
异常: 3 对因 ClickHouse 超时作废；已排除
```

## 8. 数据结构

放在 cost-router 自有库（与 `channel_cost` 同库，SQLite 即可）。

### 8.1 `experiments` 表

```sql
CREATE TABLE experiments (
    id              TEXT PRIMARY KEY,        -- exp-2026-08-31-lambda-07
    name            TEXT NOT NULL,
    status          TEXT NOT NULL,           -- draft/running/analyzing/done/invalid
    arm_a_config    TEXT NOT NULL,           -- 策略A完整配置(JSON)
    arm_b_config    TEXT NOT NULL,           -- 策略B完整配置(JSON)
    slice_duration  TEXT NOT NULL,           -- 30m
    burn_in         TEXT NOT NULL,           -- 5m
    planned_pairs   INT  NOT NULL,           -- 168
    random_seed     INT  NOT NULL,           -- 保证可复现
    cost_basis      TEXT NOT NULL,           -- 'balance_delta' | 'quota_proxy'  ← 关键标注
    created_at      TIMESTAMP,
    started_at      TIMESTAMP,
    finished_at     TIMESTAMP
);
```

> `cost_basis` 字段是**强制的**：它决定了报告里"成本"二字的含义（真实成本 vs 计价代理）。没有它，报告会被误读。

### 8.2 `experiment_slices` 表

```sql
CREATE TABLE experiment_slices (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    experiment_id  TEXT NOT NULL,
    slice_index    INT  NOT NULL,           -- 0,1,2,...
    pair_index     INT  NOT NULL,           -- 所属AB对
    arm            TEXT NOT NULL,           -- 'A' | 'B'
    started_at     TIMESTAMP NOT NULL,
    ended_at       TIMESTAMP NOT NULL,
    obs_started_at TIMESTAMP NOT NULL,      -- started_at + burn_in
    status         TEXT NOT NULL,           -- ok/invalid_ck/invalid_write/underpowered
    invalid_reason TEXT,
    UNIQUE(experiment_id, slice_index)
);
```

### 8.3 `slice_observations` 表

```sql
CREATE TABLE slice_observations (
    slice_id            INT NOT NULL,
    channel_id          INT NOT NULL,
    model_name          TEXT NOT NULL,
    group_name          TEXT NOT NULL,
    is_stream           INT NOT NULL,       -- 0/1
    success_cnt         INT,
    error_cnt           INT,
    p95_latency         REAL,
    total_quota         REAL,
    prompt_tokens       INT,
    completion_tokens   INT,
    balance_at_start    REAL,               -- 可为 NULL（降级口径）
    balance_at_end      REAL,
    PRIMARY KEY (slice_id, channel_id, model_name, group_name, is_stream)
);
```

保留**片 × 渠道 × 模型 × 分组 × 流式**粒度的原始观测，而非只存汇总值。理由：分层分析、事后排查、指标口径变更时可以重算，无需重跑实验。

## 9. 模块结构

```
cost-router/internal/experiment/
├── design.go        # 实验配置定义与校验（参数合法性、周期完整性）
├── schedule.go      # 时间片调度：决定当前片用 A 还是 B（区块随机）
├── observe.go       # 片结束后从 ClickHouse 聚合，落 slice_observations
├── analyze.go       # 统计检验：z检验 / bootstrap / BH校正 / SRM
├── report.go        # 报告渲染（文本 + JSON）
└── store.go         # experiments / slices / observations 持久化
```

与现有模块的关系：

| 现有模块 | 交互 |
|---|---|
| `config` | 实验配置作为一等配置段；arm A/B 各持一套 scoring/routing 参数 |
| `scoring` / `routing` | 被 `schedule` 调用时传入当前 arm 的参数；**接口不变**，只是参数来源变化 |
| `writer` | 不变。但实验模式下需回报"本片写回是否全部成功"，用于判定片有效性 |

> 关键设计：`experiment` 是**参数选择器**，不是新算法。scoring/routing 的核心逻辑零改动，风险可控。

## 10. 实验生命周期

```
draft ──start──► running ──(片结束)──► observe ──► running(下一片)
                    │                                │
                    │                        planned_pairs 达成
                    │                                ▼
                    │                           analyzing
                    │                                │
                    │                    ┌───────────┴───────────┐
                    │                    ▼                       ▼
                    │                  done                  invalid
                    │              (出报告)              (SRM/数据不足/中断)
                    └──abort────────────────────────────────►┘
```

### 状态规则

| 状态 | 进入条件 | 允许操作 |
|---|---|---|
| `draft` | 配置创建 | 修改配置 / start / 删除 |
| `running` | start | 查看进度 / abort |
| `analyzing` | 片数达成 | 只读 |
| `done` | 分析完成 | 只读，出报告 |
| `invalid` | SRM / 有效片 < 50% / 人工中止 | 只读，保留作废原因 |

### 安全约束（写进代码，不可绕过）

1. **实验期间禁止人工改受管渠道的 weight** —— 否则污染。启动时校验：若检测到非本进程的 weight 变更，当前片标记 `invalid`
2. **abort 时必须恢复基线策略** —— 不能让实验停在某套实验性 weight 上
3. **同一时刻只允许一个 running 实验** —— 避免相互污染
4. **实验结束默认恢复到 arm A（基线）策略** —— 除非人工显式应用 arm B

## 11. 失败模式与降级

| # | 失败模式 | 检测 | 处理 |
|---|---|---|---|
| 1 | ClickHouse 不可用 | 聚合查询超时/报错 | 该片标记 `invalid_ck`；连续 3 片失败 → 实验自动中止 |
| 2 | 策略写回失败 | writer 回报失败 | 该片标记 `invalid_write`（策略没真正生效，数据无意义） |
| 3 | 缓存刷新未生效 | 写回后回读 `GET /api/channel/` 校验 weight | 不一致 → 重试一次；仍失败 → 该片作废 |
| 4 | 上游大规模故障 | 片内成功率环比暴跌 > 30pp | 该片标记 `invalid`，并在报告中显式列出 |
| 5 | 片内样本不足 | 片内请求数 < 阈值 | 标记 `underpowered`，不参与分析 |
| 6 | 有效片比例过低 | 有效片 < 计划片 50% | 实验判 `invalid`，不出结论 |
| 7 | 外部改了 weight | 定时比对实际 weight 与期望值 | 当前片作废并告警 |
| 8 | 进程重启 | 启动时从 DB 恢复实验状态 | 按 `created_at` 重建当前片；跨重启的片标记作废 |

> **设计原则**：宁可少出结论（作废片），不可出错结论。所有作废都必须在报告中**显式列出**，让决策者知道样本是怎么损失的——隐藏样本损失是实验报告最常见的欺骗形式（包括自欺）。

## 12. 验收标准

本模块自身如何算成功（不是业务收益，是能力验收）：

| # | 验收项 | 判定标准 |
|---|---|---|
| 1 | **能检出已知差异** | 构造一个"明显更差"的策略（如全部流量导向最贵渠道），实验应稳定检出成本显著上升 |
| 2 | **SRM 检测有效** | 人为制造流量偏斜（如手动禁用某受管渠道），SRM 检验应触发（p<0.001） |
| 3 | **零效应时不下结论** | 跑 A vs A（两组配置完全相同），不应出现显著结果（控制假阳性率 ≈ α） |
| 4 | **口径正确** | 跨片飞行请求按 `created_at` 正确归因；构造用例验证 |
| 5 | **降级可辨识** | 使用 quota 代理口径时，报告显著标注 `cost_basis=quota_proxy` |
| 6 | **可用性** | 一次完整实验（配置 → 7 天 → 报告）人工介入 < 1 人时 |
| 7 | **不污染主链路** | 实验模块 panic/崩溃不影响 scoring/writer 正常运行 |

> 第 3 项（A vs A）是最强的自检：**如果 A vs A 都能"显著"，整个实验平台的统计就是错的。** 建议作为每次统计逻辑变更后的回归测试。

## 13. 待确认事项

### 13.1 `CHANNEL_UPDATE_FREQUENCY` 是否开启 ⚠️ 阻塞北极星指标的口径

北极星"单位真实成本"依赖 `Channel.Balance` 的时间序列做差分。而余额更新由该环境变量控制：

```609:615:/home/yecll/github/new-api/controller/channel-billing.go
func AutomaticallyUpdateChannels(frequency int) {
	for {
		time.Sleep(time.Duration(frequency) * time.Minute)
		common.SysLog("updating all channels")
		_ = updateAllChannelsBalance()
		common.SysLog("channels update done")
	}
}
```

未开启则 `balance_updated_time` 不更新，差分不可行 → 北极星退化为 quota 代理口径（§5.1）。

**需你确认**：部署是否设置了该环境变量？更新频率是多少？

> 注：频率与 30 分钟片的采样对齐问题需要一并考虑——余额更新频率若远低于片长度，差分的时间精度不足。

### 13.2 多 Key 渠道与特殊渠道的处理

```584:589:/home/yecll/github/new-api/controller/channel-billing.go
		} else if result.RawResponse == "" {
			// err is nil & balance <= 0 means quota is used up
			if result.Balance <= 0 {
				service.DisableChannel(*types.NewChannelError(channel.Id, channel.Type, channel.Name, channel.ChannelInfo.IsMultiKey, "", channel.GetAutoBan()), "余额不足")
			}
```

已确认 `updateAllChannelsBalance` 跳过多 Key 渠道，Azure 为源码 TODO。需确认：受管渠道中多 Key / Azure / 订阅制（Codex）的占比。若占比高，balance 差分口径的覆盖度不足，需评估是否直接采用 quota 代理口径。

### 13.3 用户分组旁路路线的取舍（暂不采用）

理论上可用 `User.Group` 做用户级分桶，配合 `GroupGroupRatio` 保价：

```117:121:/home/yecll/github/new-api/service/quota.go
	actualGroupRatio := groupRatio
	userGroupRatio, ok := ratio_setting.GetGroupGroupRatio(relayInfo.UserGroup, relayInfo.UsingGroup)
	if ok {
		actualGroupRatio = userGroupRatio
	}
```

但改 `User.Group` 副作用面较大（用户默认分组、模型可见性、auto group 行为、缓存刷新），且其收益是"能做用户级分桶"——而 switchback 已能解决主要场景。**建议先不做**，待 switchback 触达能力天花板后再评估。

### 13.4 最小可检出效应（MDE）

需基于实际流量规模估算：当前每个 `(group, model)` 的日请求量是多少？这决定了 7 天实验能检出多大的成本差异。若流量过小，需延长周期或聚合到更粗粒度——**MDE 应在实验开始前算出，而非事后解释"样本不足"**。

## 14. 里程碑

| 阶段 | 交付物 | 依赖 |
|---|---|---|
| **M1 数据底座** | `experiments` / `slices` / `observations` 表 + store 层；按片聚合落库 | ClickHouse 只读连通 |
| **M2 调度器** | 区块随机分片、burn-in、策略参数注入、写回校验 | M1 + 现有 scoring/writer |
| **M3 分析引擎** | z 检验 / bootstrap / BH 校正 / 配对分析 / SRM | M1 |
| **M4 报告** | 文本 + JSON 报告，含作废片明细与口径标注 | M3 |
| **M5 自检** | A vs A 回归测试、人为偏斜 SRM 检出测试、归因正确性用例 | M3 |
| **M6 首个真实实验** | 跑一次真实策略对比（如 λ=0.5 vs λ=0.7），产出首份可信报告 | M5 + 13.1/13.2 确认 |

> **M5 完成前不上真实实验**。统计逻辑未自检过的实验平台，其产出比"没有实验平台"更危险——因为它会给错误结论披上"数据支持"的外衣。

---

## 附：与 `cost-routing-design.md` 的关系

| 项 | 说明 |
|---|---|
| 定位 | 本文档是 `cost-routing-design.md` 第 12 章（用户视角）与第 9 章（待讨论）的延伸，补齐"如何验证"这一环 |
| 独立性 | 实验模块不改动现有 scoring/routing 逻辑，仅做参数选择 |
| 后续衔接 | 本文档第 13.1/13.2 条确认后，可启动"成本自动校准"（余额差分反推 unit_cost）设计，两者的 balance 数据来源相同，可共享采集层 |
