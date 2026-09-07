# 性价比路由系统设计方案

> 目标：在不修改上游 new-api 代码的前提下，通过独立进程实现"性价比最优"的渠道路由——在用户质量体验与价格/毛利之间取得平衡，而非单纯追求毛利最高。
>
> 生成时间：2026-08-29。方案基于对 new-api 现有代码（渠道选择、日志结构、admin API）的实际核实。

## 目录

- [1. 背景与目标](#1-背景与目标)
- [2. 总体架构](#2-总体架构)
- [3. 关键机制依据（已核实代码）](#3-关键机制依据已核实代码)
- [4. 核心设计](#4-核心设计)
- [5. 模块结构](#5-模块结构)
- [6. 配置示例](#6-配置示例)
- [7. 关键实现要点](#7-关键实现要点)
- [8. 边界与风险](#8-边界与风险)
- [9. 关键发现与已确认结论](#9-关键发现与已确认结论)
- [10. 机器学习引入时机](#10-机器学习引入时机)
- [11. 评审意见与代码复核（2026-08-29）](#11-评审意见与代码复核2026-08-29)
- [12. 用户视角与渠道亲和性交互（2026-08-30）](#12-用户视角与渠道亲和性交互2026-08-30)
- [13. priority / weight / model 三者关系（源码级澄清）](#13-priority--weight--model-三者关系源码级澄清)
- [14. new-api 领域模型清单](#14-new-api-领域模型清单)
- [15. 业务实例：一次 gpt-4o 调用的全景穿越](#15-业务实例一次-gpt-4o-调用的全景穿越)
- [16. admin API 契约（骨架实现期核实，2026-08-30）](#16-admin-api-契约骨架实现期核实2026-08-30)
- [17. 方案定位：事后反馈本质与事前路由能力边界（2026-08-31）](#17-方案定位事后反馈本质与事前路由能力边界2026-08-31)
- [18. 前置 Gateway 反向代理可行性分析（2026-08-31）](#18-前置-gateway-反向代理可行性分析2026-08-31)
- [19. 池名路由与 sidecar 的正交关系（2026-08-31）](#19-池名路由与-sidecar-的正交关系2026-08-31)

---

## 1. 背景与目标

- **红线**：不改上游 new-api 的代码，本项目以独立进程/模块形式，与主项目严格分离。
- **职责边界**：只负责性价比评估 + 选出性价比最优路由，不碰鉴权、计费、中继。
- **性价比定义**：质量（成功率、延迟、稳定性）与价格（成本）之间的可调平衡。

## 2. 总体架构

本项目以**独立 sidecar 进程**运行，通过**读 new-api 的 `logs` 表 + 调用 admin API 写回 `channels.weight`** 的方式实现零侵入。

```
┌─────────────────────────────────────────────────────────────┐
│                     性价比评估服务（独立进程）                    │
│                                                             │
│  ① 数据采集   ──►  ② 特征计算   ──►  ③ 性价比打分   ──►         │
│  (读 logs 表)      (延迟/成功率/成本)   (λ 加权综合)             │
│                                                             │
│  ④ 分流策略  ──►  ⑤ 权重换算 + 写回                             │
│  (温度/探索率)       (score → weight) ──►  PUT /api/channel/  │
└─────────────────────────────────────────────────────────────┘
        ▲ 读                              │ 写（admin API）
        │                                 ▼
┌───────┴─────────────────────────────────────────────────────┐
│                     new-api（完全不动）                        │
│  logs 表(质量信号) ── channels.weight/priority ──► 渠道选择     │
│  GetRandomSatisfiedChannel: 按 priority 分组 → 组内 weight     │
│  加权随机 → 选中渠道                                          │
└─────────────────────────────────────────────────────────────┘
```

**技术栈：Go**（与 new-api 同栈），理由：

1. 部署形态一致（单二进制 / Docker / systemd 无缝）。
2. 可复用 GORM 直接读 `logs` 表，覆盖 ClickHouse/MySQL/PG 三库，无额外驱动。
3. 写回走标准 HTTP admin API，`net/http` 足够。
4. 调度（cron、信号、优雅退出）用 Go 原生，无额外运行时依赖。

> 若团队更熟 Python，也可用 SQLAlchemy + clickhouse-connect + requests 实现，逻辑不变。本方案按 Go 展开。

### 2.1 设计原则：应用层 API 优先，禁止直连业务库

**核心原则**：凡是能通过 new-api 应用层 API 完成的操作，一律走 API，**绝不直接读写数据库**。直连业务库是反模式——它会绕过 new-api 的业务逻辑、缓存刷新、权限校验与审计。

据此收敛三条数据路径：

| 数据路径 | 方式 | 依据 |
|---|---|---|
| **写渠道权重** | `PUT /api/channel/`（admin API） | 修改业务状态，必须走 API |
| **读渠道元数据** | `GET /api/channel/`（admin API） | 元数据查询，API 完全够用 |
| **读质量信号（日志聚合）** | ClickHouse 只读连接 | 已确认的唯一例外，见下方论证 |

#### 读日志聚合的例外论证

已核实 new-api 的日志 API（`router/api-router.go` 的 `/api/log` 路由组），其能力边界如下：

- `GET /api/log/`（`GetAllLogs`）：**分页列表查询**，返回原始日志记录，面向管理后台"看日志列表"，不是面向"下游分析系统"的聚合查询。
- `GET /api/log/stat`（`GetLogsStat`）：仅返回 `quota`（总配额）、`rpm`、`tpm` 三个标量，**没有成功率（成功/失败计数）、没有延迟分位数（P50/P95）、没有按 channel+model 的多维聚合**。

而本模块的质量信号恰恰需要：成功率（`type=2` vs `type=5` 的计数）、延迟 P50/P95、token 总量。**这些没有现成 API 能直接给出**。若强行走 API，只能分页拉取窗口内全部原始日志再在本地聚合，性能差且把分析负担压在应用层。

因此，"读日志做聚合分析"是唯一允许**只读连接 ClickHouse** 的例外，理由：

1. ClickHouse 本就是 new-api 明确分离的**日志仓库/分析库**（`LOG_SQL_DSN` 独立配置），不是业务主库；从数仓做只读分析是数据工程标准做法。
2. **只读不写**，不改变 new-api 任何状态，不绕过任何业务规则、缓存刷新或权限校验。
3. new-api 的日志 API 面向"展示"而非"分析"，功能与性能均不匹配。

> **结论（已确认）**：写路径与读元数据严格走 API；读日志聚合作为唯一例外走 ClickHouse **只读**连接。决策理由——分析库只读不改变业务状态，走 API 反而拖慢聚合速度；若未来 new-api 提供面向分析的聚合 API，可平滑迁移回 API 路径。

### 2.2 运行机制的精确表述

方案的完整运行机制，准确表述如下（避免常见误解）：

> sidecar 进程周期性（每 5 分钟）从 **ClickHouse 日志（质量信号）** 与 **自维护 `channel_cost` 成本表（价格信号）** 双源采集数据，对每个 `(group, model, channel)` 三元组计算性价比分数，经温度映射 `exp(score/T)` 换算为 **weight 数值**，通过 admin API `PUT /api/channel/` 写回 new-api。new-api 的**路由策略本身完全不变**（仍是 priority 分层 + 层内 weight 加权随机），本方案仅调整 weight 这一**输入参数**，从而改变**同优先级层内**加权随机的概率分布，使性价比高的渠道在该层内获得更高命中概率。

四个易被误解的要点：

| 常见误解 | 准确事实 |
|---|---|
| 数据只来自日志 | **双源**：日志给质量信号，`channel_cost` 表给价格信号 |
| 产出是"一份配置" | 产出是**各渠道的 weight 数值**（由 score 经温度映射得到） |
| 改变了路由策略 | **策略未变**，只调整 weight 参数；策略仍是 priority 分层 + 层内加权随机 |
| 能跨优先级影响路由 | 只能在**同一 priority 层内**生效；priority 是硬分层，weight 是层内软权重 |

## 3. 关键机制依据（已核实代码）

### 3.1 质量信号来源：`logs` 表（`model/log.go`）

`Log` 结构体提供全部质量信号：

| 字段 | 用途 |
|---|---|
| `Type` | 区分成败：`LogTypeConsume=2`（成功）与 `LogTypeError=5`（失败）→ 成功率 |
| `UseTime` | 响应耗时（秒）→ 延迟 |
| `Quota` | 实际消耗配额 → 成本 |
| `PromptTokens`/`CompletionTokens` | token 数 → 单位成本 |
| `ChannelId`/`ModelName`/`Group` | 评估聚合维度 |

日志可独立走 ClickHouse（`LOG_SQL_DSN`），`created_at` 有索引，大流量聚合查询性能好。

ClickHouse 聚合查询示意（按 `channel_id + model_name + group` 聚合最近窗口数据）：

```sql
SELECT
    channel_id,
    model_name,
    `group`,
    countIf(type = 2)            AS success_cnt,
    countIf(type = 5)            AS error_cnt,
    avgIf(use_time, type = 2)    AS avg_latency,
    quantile(0.95)(use_time)     AS p95_latency,
    sum(quota)                   AS total_quota,
    sum(prompt_tokens)           AS prompt_tokens,
    sum(completion_tokens)       AS completion_tokens
FROM logs
WHERE created_at >= now() - INTERVAL 30 MINUTE
  AND model_name IN (...)
GROUP BY channel_id, model_name, `group`
```

> 注意：`group` 是 ClickHouse/MySQL 保留字，查询时需用反引号包裹；实际列名需确认 new-api 落库时的真实命名。

### 3.2 真实上游成本：不在 new-api 中（关键发现）

已核实 `types/price_data.go`（`PriceData`）与 `model/pricing.go`（`Pricing`/`updatePricing`）的完整定价体系，结论：

- new-api 的价格体系是**面向用户的售价**（`ModelPrice`/`ModelRatio`/`CompletionRatio` 等，来自 `setting/ratio_setting`），用于计算"向用户扣多少 quota"。
- 渠道侧只有 `weight`/`priority`，**没有"该渠道真实每 token 成本是多少"的结构化字段**，不区分"真实上游成本"与"用户售价"。

因此价格分 P 的"真实上游成本"必须由**本评估模块自维护一张「渠道 → 单位成本」表**，而非从 new-api 现成字段读取。这恰好符合"独立进程、严格分离"的红线。

### 3.3 写回机制：`PUT /api/channel/`（`UpdateChannel`）

`channel.Weight` 是 `*uint` 字段，`UpdateChannel` 持久化后调用 `model.InitChannelCache()` 刷新内存缓存，下一请求即按新 weight 加权随机。

### 3.4 分流语义：weight = 组内加权随机

`GetRandomSatisfiedChannel`（`model/channel_cache.go`）逻辑：同 `group+model` 下先按 `priority` 取最高优先级组，组内按 `weight` 加权随机。因此性价比分数映射为 weight，体现为"分数高者命中概率更高"。

## 4. 核心设计

### 4.1 性价比分数公式

对每个 `(group, model, channel)` 三元组：

```
质量分 Q = 归一化(成功率, 延迟)        // V1 仅两个维度，稳定性留待 V2
价格分 P = 归一化(单位成本，越低越好)
性价比 Score = λ·Q + (1-λ)·P        （λ 可调，默认 0.5）
```

- **成功率**：`成功数 / (成功数 + 失败数)`，由 `type=2` 与 `type=5` 统计，做贝叶斯平滑。
- **延迟**：`UseTime` 分位数（P50/P95），长尾更敏感。
- **稳定性**：V2 引入（延迟方差 + 近期错误率突变），V1 暂不做。
- **价格**：`P = 归一化(渠道真实单位成本)`，来自自维护的 `channel_cost` 表，越低越好。成本单位按计费维度区分：文本 `元/1K token`、图像 `元/次`、视频/语音 `元/秒`。

#### 冷启动策略（显式探索配额 + 中性先验）

新渠道无历史日志（成功=0 失败=0），V1 采用：

- **中性先验**：贝叶斯平滑用先验 `(α, β)` 把无样本渠道的成功率拉向中性值（如 0.5），既不盲目乐观也不一棒打死。
- **显式探索配额**：无论分数高低，固定给新/低样本渠道分一小部分流量（复用 `routing.explore_ratio`），探索是有上限、受控的，不依赖分数猜高低。

#### 快速熔断规则

在"单一中等评估窗口"（稳定打分）之外，增加一条**短期熔断**：若某渠道在极短窗口（如最近 3 分钟）内错误率突增超过阈值，则临时大降权（而非等下一轮评估周期），实现"平时稳定、故障快速反应"。

### 4.2 分流温度（探索率）→ weight 映射

```
weight_i = exp(score_i / T)          // T = 温度
```

- **T 小（如 0.1）**：接近确定性，最高分渠道 weight 指数级碾压，几乎独占。
- **T 大（如 1.0）**：接近均匀概率分流（探索性强）。
- **T 可配置**，默认中等（如 0.3），可按 group/model 覆盖。

映射到 new-api 的 weight 整数域（`*uint`），并做下限保护（避免 weight=0 导致渠道被完全排除、失去兜底）。

### 4.3 分层与数据流

```mermaid
graph TD
    A[定时调度器 cron] --> B[采集: 读 logs 表聚合]
    B --> C[特征: 成功率/延迟/成本]
    C --> D[打分: λ 加权性价比]
    D --> E[分流: 温度映射为 weight]
    E --> F[写回: PUT /api/channel/]
    F --> G[new-api InitChannelCache 生效]
```

## 5. 模块结构

```
cost-router/                    # 独立项目，与 new-api 同级目录
├── go.mod                      # 独立 module
├── config.yaml                 # λ、温度、调度周期、new-api 地址、DB DSN
├── main.go                     # 入口：加载配置、启动调度
├── migrations/
│   └── 001_init.sql            # 自维护的 channel_cost 表建表
├── internal/
│   ├── collector/              # ① 读 ClickHouse logs 聚合（质量信号）
│   ├── coststore/              # ② 读 channel_cost 表（真实上游成本）
│   ├── metrics/                # ③ 特征计算：质量 + 成本归一化
│   ├── scoring/                # ④ 性价比打分（λ 加权）
│   ├── routing/                # ⑤ 分流温度 → weight 映射
│   ├── writer/                 # ⑥ 调用 admin API 写回
│   └── config/                 # 配置加载
└── README.md
```

### 5.1 `channel_cost` 表设计（自维护真实上游成本）

放在本模块独立的 DB（SQLite 即可，或与 ClickHouse 同库），用于存储每个渠道每个模型的真实成本：

```sql
CREATE TABLE channel_cost (
    channel_id          INT NOT NULL,
    model_name          VARCHAR(255) NOT NULL,
    -- 单位成本，按计费维度二选一或并存：
    cost_per_1k_tokens  DECIMAL(20,10),   -- 元/1K token（文本类）
    cost_per_request    DECIMAL(20,10),   -- 元/次（按次计费，如图像）
    cost_per_second     DECIMAL(20,10),   -- 元/秒（视频/语音）
    currency            VARCHAR(8) DEFAULT 'CNY',
    updated_at          TIMESTAMP,
    PRIMARY KEY (channel_id, model_name)
);
```

## 6. 配置示例

```yaml
database:
  log_dsn: "clickhouse://..."     # 只读 new-api 的 logs 表
  log_table: "logs"
  cost_dsn: "sqlite://cost.db"    # 本模块自维护的 channel_cost 成本表

new_api:
  base_url: "http://127.0.0.1:3000"
  admin_token: "sk-xxxx"          # root access token

scoring:
  lambda: 0.5                     # 质量 vs 价格权衡，可分组覆盖
  group_overrides:
    "vip": { lambda: 0.7 }
  bayes_prior:                    # 贝叶斯平滑先验（冷启动中性先验）
    alpha: 5                      # 先验成功数
    beta: 5                       # 先验失败数 → 先验成功率 0.5

routing:
  temperature: 0.3                # 分流温度
  min_weight: 1                   # weight 下限，保留兜底
  max_weight: 1000
  explore_ratio: 0.05             # 固定探索流量比例（新/低样本渠道）

circuit_breaker:                  # 快速熔断（短期错误率突增临时降权）
  short_window: "3m"
  error_rate_threshold: 0.5       # 短期错误率超过该值触发
  penalty_factor: 0.1             # 触发后 weight 乘以此系数（临时大降权）

scheduler:
  interval: "5m"                  # 每5分钟重算
  window: "30m"                   # 评估窗口（中等，兼顾稳定与灵敏）
```

## 7. 关键实现要点

1. **聚合查询**：只按 `(channel_id, model_name, group)` 聚合最近 `window` 数据，用 SQL `GROUP BY`，避免全量拉回。ClickHouse 下 `SUM`/`COUNT`/`quantile` 高效。
2. **冷启动与稀疏数据**：新/低流量渠道用**贝叶斯平滑**（先验 `(α, β)` = (5,5) → 先验成功率 0.5），配合 `explore_ratio` 显式探索配额，避免"0 失败 = 100% 成功"的过拟合，也保证新渠道有受控的曝光。
3. **快速熔断**：在中等评估窗口之外，用 `circuit_breaker.short_window`（如 3m）检测短期错误率突增，超过阈值则临时大降权，实现"平时稳定、故障快速反应"。
4. **写回幂等与保护**：
   - 只写白名单/带标识的渠道，避免覆盖管理员手设 weight；
   - 写回前 diff，未变化则不调 API（减少 `InitChannelCache` 全量刷新）；
   - 失败重试 + 熔断，写回失败不影响 new-api。
5. **不破坏性操作**：只改 `weight`，不碰 `priority`/`status`/`key`。
6. **可观测**：每次评估产出日志（各渠道 score、weight、命中率）。

## 8. 边界与风险

| 项 | 说明 |
|---|---|
| **非"指定渠道"** | 只能通过 weight 概率性影响，无法 100% 强制某渠道；确定性需"直接指定"方案（会侵入上游，违反红线） |
| **`logs` 依赖 `LogConsumeEnabled`** | 若关闭消费日志，`type=2` 缺失，成功率/成本失真。**已确认部署开启**，数据基础成立 |
| **延迟粒度** | `UseTime` 是整秒，短请求分辨力有限，够用但非毫秒级 |
| **多节点** | 多 master 下各节点 `InitChannelCache` 定时刷新，weight 写库后秒级最终一致 |
| **与自动禁用竞争** | new-api 会在渠道持续报错时自动禁用，评估应视其为"质量极低"信号而非对抗 |

## 9. 关键发现与已确认结论

| 项 | 结论 |
|---|---|
| **读日志 DSN** | ClickHouse（`LOG_SQL_DSN`），用 clickhouse-go 驱动，聚合 `GROUP BY (channel_id, model_name, group)` |
| **读日志方式** | ClickHouse 只读直连（已确认例外），分析库只读不改变业务状态，走 API 会拖慢聚合 |
| **真实上游成本** | new-api 不存储真实上游成本，需本模块自维护 `channel_cost` 表（见 5.1） |
| **价格分口径** | `P = 归一化(渠道真实单位成本)`，越低越好，不读 `logs.quota` 折算 |
| **成本维护方式** | V1 手动录入（配置文件/CLI），V2 按需对关键渠道对接上游账单 API 自动校准（先 A 再 C） |

### 后续待讨论

1. **是否引入毛利维度**：当前价格分 P 只基于"真实成本"；若后续要"毛利优先"，可扩展为 `P' = 归一化(售价 - 成本)`，售价从 new-api 的 `ratio_setting` 读出。
2. **λ 与温度的分组覆盖粒度**：按 group、还是 group+model 覆盖，默认值如何定。

## 10. 机器学习引入时机

### 结论

**V1 不引入机器学习，且过早引入是反模式。** 当前方案用显式的线性加权 `Score = λ·Q + (1-λ)·P` + 贝叶斯平滑 + 温度映射 + 熔断，足以覆盖 V1 目标。

### 为什么 V1 不引入

1. **数据基础不足**：核心信号只有 3 个（成功率、延迟、成本），且每个 `channel+model+group` 的样本稀疏。小样本上 ML 易过拟合，反而不如显式规则稳定。
2. **目标函数不明确**："性价比最优"本质是**多目标权衡**（质量 vs 价格 vs 探索 vs 稳定），没有单一可量化的 reward。目标没定义清楚前，ML 无从优化。λ 加权正是把多目标权衡显式化、可解释化的手段。
3. **可解释性与信任**：路由决策直接影响用户费用与体验，出问题需能解释"为什么选 A 不选 B"。显式公式可追溯，黑盒 ML 不能，运营/调试依赖它。
4. **分布非平稳**：渠道质量动态变化（上游波动、限流、密钥被封），非平稳环境里 ML 需频繁重训，成本高。

### 问题域的正确定位：这是「探索-利用」问题，不是「预测」问题

性价比路由的本质是 **sequential decision making / explore-exploit**（在"选已知最优"与"探索未知"之间决策），最匹配的工具是 **bandit 算法**（Thompson Sampling / UCB），而非一般意义的监督学习。

- 监督学习（预测延迟、预测成功率）可作为 bandit 的**输入特征**。
- 但决策层用 bandit 更合适：数学可解释、样本效率高、天然处理探索-利用权衡。

### 演进路径

| 阶段 | 做法 | 触发条件 |
|---|---|---|
| **V1（当前）** | 显式 λ 加权 + 贝叶斯平滑 + 温度映射 + 熔断 | 快速跑通闭环，可解释可控 |
| **V2（可选）** | 用 **在线 bandit**（Thompson Sampling / UCB）替代"温度映射 + 探索配额"这一层 | λ 与温度手动调参变得痛苦、信号维度变多时 |
| **V3（视情况）** | **contextual bandit / 离线 RL**（有约束的多目标优化） | 目标变成"保证 P95 延迟 < X 下最小化成本"这类有约束优化，且数据量足够 |

**引入 ML 的通用判据**：① 显式规则触达效果天花板（用 A/B 对比证明，而非凭感觉）；② 出现明确可优化的 reward；③ 样本量足够且分布可控。三者满足前，坚持显式规则。

## 11. 评审意见与代码复核（2026-08-29）

> 评审范围：第 3、4 章引用的全部代码机制逐一对照当前代码库核实，并补充文档未覆盖的细节。核实位置：`model/channel_cache.go`、`model/log.go`、`model/channel.go`。

### 11.1 文档引用机制的复核结论（全部属实）

| 文档章节 | 引用机制 | 复核结论 |
|---|---|---|
| 3.1 | 日志信号字段（`Type`/`UseTime`/`Quota`/tokens/`ChannelId`/`ModelName`/`Group`） | ✅ [log.go#L59-L80](../model/log.go#L59-L80)，且 `created_at`、`ChannelId`、`ModelName`、`Group` 索引齐全，`GROUP BY` 聚合可行 |
| 3.1 | `LogTypeConsume=2` / `LogTypeError=5` | ✅ [log.go#L85-L94](../model/log.go#L85-L94) |
| 3.3 | `Weight` 是 `*uint`，`UpdateChannel` 后 `InitChannelCache()` 刷新缓存 | ✅ [channel.go#L31](../model/channel.go#L31) |
| 3.4 | priority 分层 + 组内 weight 加权随机 | ✅ [channel_cache.go#L107-L222](../model/channel_cache.go#L107-L222) |

### 11.2 复核新增的关键细节（文档未覆盖，直接影响实现）

1. **weight=0 会被完全排除（硬约束）**：加权随机用 `randomWeight -= weight*factor + adjustment`，当层内 sumWeight>0 时 weight=0 的渠道永远选不中。第 6 章的 `min_weight: 1` 不只是建议配置，是**硬性必需**，实现时必须强制下限校验。
2. **3.4 节表述需精确化**：原文"先按 priority 取最高优先级组"不完全准确。实际是 `retry` 参数**索引第 N 高的 priority 层**（retry=0 选最高层，失败重试递增降级）。跨层是故障降级顺序，同层内才是性价比竞争。含义：本方案只需影响**最高层内**的 weight 分布，跨层降级逻辑不用管。
3. **smoothing 机制对映射的影响**：平均 weight < 10 时系统自动放大 100 倍（仅等比缩放，不改相对比例）；全层 weight=0 时所有渠道均分（各按 100 计）。结论：score→weight 的映射只需保证**相对比例正确**，绝对数值不敏感，但仍需 min_weight 保护。
4. **写回生效延迟有双保险**：除 `UpdateChannel` 触发的即时缓存刷新外，还有 `SyncChannelCache` 定时全量同步兜底（`SyncChannelCache(frequency)` 周期调用 `InitChannelCache`）。多 master 场景下 weight 写库后为秒级最终一致，第 8 章结论成立。
5. **`IsStream` 必须纳入聚合维度**：流式/非流式延迟分布完全不同（整请求耗时 vs 首字时间语义），成功率和延迟统计**必须按 `is_stream` 分开**，否则延迟分位数被污染。第 3.1 节聚合 SQL 应增加 `is_stream` 维度。
6. **延迟按 token 量加权**：`PromptTokens`/`CompletionTokens` 可用于加权平均延迟（长请求耗时天然更长，简单平均会偏差），建议聚合时输出 token 总量并在特征层加权。

### 11.3 待核实/待确认事项

| 项 | 类型 | 说明 |
|---|---|---|
| ~~**`LogConsumeEnabled` 是否开启**~~ | ~~部署确认（阻塞项）~~ ✅ **已确认开启** | `type=2` 日志受此开关控制（[log.go#L144-L146](../model/log.go#L144-L146)）。用户已确认部署开启，**方案数据基础成立，阻塞解除** |
| **失败请求是否记录 `UseTime`** | 代码待核实 | `RecordErrorLog` 调用链是否带耗时，决定"失败请求延迟"能否参与统计，还是延迟仅统计成功请求 |
| **重试导致的统计偏差** | 算法设计决策 | 同一用户请求 retry 后可能产生多条日志（失败一条 + 重试成功一条），按 `(channel, model, group)` 统计成功率时天然正确（各渠道各自计账），但若做"端到端成功率"需按 `RequestId` 去重。V1 建议按渠道独立计账即可，不去重 |

### 11.4 待讨论决策（评审时提出，待拍板）

1. **毛利维度**（文档第 9 章遗留）：需求原文为"最优价格平衡而非单纯追求最高毛利"，V1 价格分 P 建议纯用真实成本，毛利维度（`P' = 归一化(售价-成本)`）作为 V2 可选扩展。
2. **λ 覆盖粒度**（文档第 9 章遗留）：V1 建议 group 级覆盖即可（如 vip 组 λ=0.7），group+model 级粒度留给有真实需求时再加，避免配置爆炸。
3. **模块结构**：第 5 章的目录结构（collector/coststore/metrics/scoring/routing/writer/config）是否照此推进，还是调整。
4. **交付文档归档**：集成方案、算法说明、测试报告是并入本文件，还是独立成文档。

## 12. 用户视角与渠道亲和性交互（2026-08-30）

### 12.1 核心结论

- **终端 API 用户**：完全无感知、零改动，API 契约 100% 不变。
- **收益归属**：本方案优化的是**己方成本结构与毛利**，**用户账单不变**（用户侧计费走 new-api 定价体系 `ratio_setting`，与渠道真实成本无关）。用户不会因为本优化少花钱，除非主动调价。

### 12.2 终端 API 用户

**如何使用**：零改动。照常调用 `POST /v1/chat/completions`（带 model + API key），无需感知渠道存在，SDK 无需升级，请求/响应格式与错误码完全不变。

**如何感知**：用户感知不到"性价比路由"这个特性本身，只能感知到**结果层面的统计特征**：

| 感知项 | 变化 | 说明 |
|---|---|---|
| 响应延迟 | 可能变快 | 被路由到更快的渠道 |
| 成功率 | 可能变高 | 避开不稳定渠道 |
| **费用** | **完全不变** | 用户账单与渠道真实成本无关 |
| 输出质量 | 可能有细微差异 | 不同上游的输出风格略有差异 |

> 这不是一个"用户可见功能"，而是后台优化。用户的主观感受是"这个 API 好像更稳/更快了"。

### 12.3 运营方（本方案使用者）

**如何使用**：

1. 部署 sidecar（配置 ClickHouse 只读 DSN + new-api admin token）
2. 维护 `channel_cost` 表（录入各渠道各模型的真实成本）
3. 调参：λ（质量 vs 价格）、T（分流温度）、window / interval
4. 观察：评估日志、渠道流量分布、开关前后 A/B 对比

**如何感知**：通过自身评估日志与报表——每轮评估的 score/weight 明细、渠道流量分布随时间的变化、整体成本与质量趋势对比。

### 12.4 渠道亲和性交互机制（关键发现）

new-api 内置一套完整的**渠道亲和性（channel affinity）**机制，用于提升 prompt cache 命中率。其执行顺序决定了它对性价比路由的直接影响：

```go
// middleware/distributor.go:105-142（节选）
if preferredChannelID, found := service.GetPreferredChannelByAffinity(c, modelRequest.Model, usingGroup); found {
    affinityUsable := false
    preferred, err := model.CacheGetChannel(preferredChannelID)
    if err == nil && preferred != nil && preferred.Status == common.ChannelStatusEnabled && ... {
        ...
        channel = preferred          // ← 亲和命中：直接指定渠道，weight 完全不生效
        affinityUsable = true
        service.MarkChannelAffinityUsed(c, g, preferred.Id)
        ...
    }
    if !affinityUsable && !service.ShouldKeepChannelAffinityOnChannelDisabled() {
        service.ClearCurrentChannelAffinityCache(c)
    }
}

if channel == nil {
    channel, selectGroup, err = service.CacheGetRandomSatisfiedChannel(...)  // ← 仅亲和未命中才走 weight 加权随机
}
```

该机制的启用状态由 `ChannelAffinitySetting.Enabled` 控制。**2026-09-01 源码复核更正：代码默认值为 `Enabled: true`**（`setting/operation_setting/channel_affinity_setting.go:113`），下述判断仅在显式关闭时生效，并不构成"默认关闭"：

```go
// service/channel_affinity.go:550-554
func GetPreferredChannelByAffinity(c *gin.Context, modelName string, usingGroup string) (int, bool) {
    setting := operation_setting.GetChannelAffinitySetting()
    if setting == nil || !setting.Enabled {
        return 0, false          // ← 仅在显式关闭时生效（代码默认 Enabled: true）
    }
```

**影响分两种情况**：

| 亲和性状态 | 性价比路由的实际作用范围 |
|---|---|
| **关闭（须显式设置）** | 对**所有请求**完整生效 |
| 开启（为 prompt cache） | 仅对**亲和未命中**流量生效（新会话、TTL 过期、亲和渠道被禁用） |

**潜在目标冲突**：亲和性追求"sticky 在同一渠道"以保 prompt cache；性价比路由追求"切换到当前最优渠道"。若用户被 sticky 在质量下降的渠道 A，二者直接冲突。

**本项目状态（2026-09-01 源码复核更正）**：代码默认 `Enabled: true`，"渠道亲和性关闭"须以部署实测为准。若未显式关闭（`channel_affinity_setting.enabled=false`），weight 优化仅对亲和未命中流量生效，且存在上述目标冲突。V1 启动前必须核实此项（详见 `profit-max-verification.md` §3.1）。

> 若开启亲和性，需重新评估，可选调和方案：① 接受亲和优先，性价比路由仅作用于非亲和流量；② 调短亲和 TTL（默认 3600s）；③ 将 prompt cache 命中带来的成本节省纳入价格分 P。

### 12.5 其他使用侧影响

1. **请求间渠道跳变**：weight 为概率性且每 5 分钟重算，同一用户连续请求可能命中不同渠道。单轮对话无碍；多轮对话可能导致输出风格不一致、上游 cache 失效——这正是 new-api 引入亲和性机制的根本原因。V1 通过 `explore_ratio` 与温度 T 控制跳变幅度。
2. **收益归属再澄清**：本方案优化的是己方毛利空间；若希望部分让利给用户以形成价格竞争力，属**定价策略**范畴，不在本方案范围内。

## 13. priority / weight / model 三者关系（源码级澄清）

本节基于源码澄清 priority、weight、model 的真实关系，并纠正一个此前的关键认知偏差。

### 13.1 三者的核心定位

| 概念 | 作用 | 性质 | 生效范围 |
|---|---|---|---|
| **priority** | 硬性分层，决定"哪些渠道有资格被优先选" | 硬约束 | 全局（所有 model 共享） |
| **weight** | 层内软权重，决定"同层内谁被选中的概率大" | 软概率 | 见 13.3（**关键分歧点**） |
| **model** | 路由表的索引维度之一 | 索引 | —— |

### 13.2 路由表的构建：model 来自 channel 字段，而非 ability 表

`InitChannelCache` 构建内存路由表时，**直接用 `channel.Models` / `channel.Group` 字符串拆分**，而非从 `abilities` 表读取：

```go
// model/channel_cache.go:53-67
for _, channel := range channels {
    if channel.Status != common.ChannelStatusEnabled {
        continue
    }
    groups := strings.Split(channel.Group, ",")      // ← 渠道的分组字段
    for _, group := range groups {
        models := strings.Split(channel.Models, ",") // ← 渠道的模型字段
        for _, model := range models {
            newGroup2model2channels[group][model] = append(
                newGroup2model2channels[group][model], channel.Id)
        }
    }
}
```

其中 `DB.Find(&abilities)` 加载的 abilities **仅用于枚举 group 列表**（`groups[ability.Group] = true`），**权重与优先级并不取用 ability 表的值**。

### 13.3 关键发现：weight 有「渠道级」与「三元组级」两份，两条路径取值不同 ⚠️

这是本节最重要的发现。

**(1) `Ability` 表本身支持三元组级 weight/priority**

```go
// model/ability.go:18-26
type Ability struct {
	Group     string  `gorm:"type:varchar(64);primaryKey"`
	Model     string  `gorm:"type:varchar(255);primaryKey"`
	ChannelId int     `gorm:"primaryKey"`
	Enabled   bool
	Priority  *int64  // ← 三元组级 priority
	Weight    uint    // ← 三元组级 weight
	Tag       *string
}
```

主键为 `(Group, Model, ChannelId)`，**结构上完全支持"同一渠道在不同 model 上有不同 weight"**。

但 `AddAbilities` 创建时是从 channel 复制同值：

```go
// model/ability.go:208-216
ability := Ability{
    Group: group, Model: model, ChannelId: channel.Id,
    Enabled:  channel.Status == common.ChannelStatusEnabled,
    Priority: channel.Priority,            // ← 复制自 channel
    Weight:   uint(channel.GetWeight()),   // ← 复制自 channel
    Tag:      channel.Tag,
}
```

**(2) 两条选择路径取值来源不同**

| 路径 | 条件 | weight 取值 | 粒度 |
|---|---|---|---|
| **内存缓存路径** `GetRandomSatisfiedChannel` | `MemoryCacheEnabled = true`（默认） | `channel.GetWeight()`（`channelsIDM[channelId]`，**Channel 表**） | **渠道级**，所有 model 共享 |
| **DB 路径** `GetChannel` | `MemoryCacheEnabled = false` | `ability_.Weight`（**Ability 表**） | **三元组级**，per-model 独立 |

内存缓存路径证据：

```go
// model/channel_cache.go:114-118, 165-169
func GetRandomSatisfiedChannel(group, model string, retry int, requestPath string) (*Channel, error) {
	if !common.MemoryCacheEnabled {
		return GetChannel(group, model, retry, requestPath)   // ← 走 DB 路径
	}
	...
	for _, channelId := range channels {
		if channel, ok := channelsIDM[channelId]; ok {
			if channel.GetPriority() == targetPriority {      // ← Channel 级 priority
				sumWeight += channel.GetWeight()              // ← Channel 级 weight
				targetChannels = append(targetChannels, channel)
```

DB 路径证据（`Ability` 级 weight + `+10` 平滑）：

```go
// model/ability.go:128-141
weightSum := uint(0)
for _, ability_ := range abilities {
    weightSum += ability_.Weight + 10        // ← 用 Ability.weight，且 +10 基础权重
}
weight := common.GetRandomInt(int(weightSum))
for _, ability_ := range abilities {
    weight -= int(ability_.Weight) + 10
    if weight <= 0 {
        channel.Id = ability_.ChannelId
        break
    }
}
```

### 13.4 对本方案的直接影响（重要）

此前在 §11 提出的"一个 channel 只有一个 weight，无法对不同 model 设不同权重"这一**结构性矛盾**，需按路径重新判定：

| `MemoryCacheEnabled` | weight 粒度 | 本方案能力 | 代价 |
|---|---|---|---|
| **true（默认）** | 渠道级 | 只能对**每个渠道设一个综合 weight**，该渠道下所有 model 共享；无法做 per-model 差异化 | 无（默认路径，性能最好） |
| **false** | 三元组级 | **可实现 per-(group,model,channel) 差异化权重**，能力更强 | 每请求查 DB，性能显著下降 |

**关键推论**：

1. **默认路径下，本方案的 weight 是"渠道级"的**——当一个渠道挂多个 model 且各 model 性价比不同时，只能写入一个"综合 weight"（可用加权平均或取主模型分数）。
2. **`Ability` 表本身具备三元组级能力**，这是 new-api 已预留的结构，但默认内存缓存路径未使用它。
3. 若确需 per-model 精度，可选路径：
   - **A（推荐，零代价）**：默认路径，接受渠道级粒度，用"按流量加权的综合分数"计算 weight；
   - **B（能力更强）**：关闭内存缓存走 DB 路径，直接写 `Ability.Weight` 实现 per-model 权重——但**需直写 ability 表，违背 §2.1 的 API 优先原则，且性能下降**，不建议；
   - **C（折中）**：保持默认路径，但对"一渠道多 model"的场景，按主流量模型计算 weight。

> **待决策**：你的部署中，渠道是"一渠道一 model"还是"一渠道多 model"？若为后者且需要 per-model 差异化，需显式接受渠道级粒度（方案 A/C）。

### 13.5 补充：weight 的平滑机制

两条路径都为基础权重做了平滑，使 weight=0 的渠道仍保留最小曝光：

- **DB 路径**：`Ability.Weight + 10`（硬编码 +10）
- **内存缓存路径**：`GetWeight()*smoothingFactor + smoothingAdjustment`（平滑因子与调整量）

含义：**即使把某渠道 weight 设为 0，它也不会被完全排除**，仍保留兜底能力。这与 §6 配置的 `min_weight: 1` 目的（保留兜底）一致，设计上是安全的。

### 13.6 部署实况确认：本项目的渠道为「一渠道多 model」（已确认）

用户已确认：**实际部署中，每个渠道挂载多个 model**。因此 §13.4 的渠道级 weight 粒度问题必须正面处理，而非可选讨论。

#### 问题重述

默认内存缓存路径下，`weight` 是**渠道级**的：一个渠道只有一个 `Weight` 字段（`Channel.Weight`，经 `GetWeight()` 读取），该渠道下**所有 model 共享同一个值**。

```go
// model/channel.go:500-505
func (channel *Channel) GetWeight() int {
	if channel.Weight == nil {
		return 0
	}
	return int(*channel.Weight)
}
```

而本方案的性价比分数是按 `(group, model, channel)` 三元组计算的。当一渠道挂 N 个 model 时，N 个分数必须**压缩成一个 weight**，信息有损。

#### 解决方案：按流量加权的综合分数（推荐，方案 A/C 合并）

对渠道 C 下的所有 model，用**各 model 的实际流量占比**作为权重，对分数做加权平均：

```
Score(C) = Σ_model [ traffic_share(model) × Score(group, model, C) ]
weight(C) = exp(Score(C) / T)   →   映射至 [min_weight, max_weight]
```

- `traffic_share(model)`：该 model 在评估窗口内的请求数占比（ClickHouse 日志可得）
- 高流量 model 的性价比主导最终 weight，低流量 model 影响小——符合"优化主要成本"的直觉
- 无流量 model 的 `traffic_share=0`，自然被排除，不产生噪声

**补充策略（可选，按重要性兜底）**：若某些低流量 model 属于高价值/高单价场景，可引入 `model_priority` 显式权重覆盖纯流量加权，避免长尾高价值 model 被完全忽略。

#### 精度损失的接受与缓解

| 损失 | 缓解 |
|---|---|
| 同一渠道下不同 model 的性价比差异被抹平 | 流量加权使主流量 model 主导，损失集中在长尾 |
| 某渠道在 model A 上性价比差、在 model B 上好，只能取折中 | 若差异极大且需精确控制，考虑**拆分渠道**（把 model A 与 model B 配成两个渠道实例），使每个渠道的 model 集合性价比趋同 |

> **架构建议**：若条件允许，按"性价比特征相近"的原则**拆分渠道**，是从根本上提升路由精度的手段，且不需要 new-api 任何改动。这比关闭内存缓存走 Ability 路径（违背 API 优先原则 + 性能损失）更优。

### 13.7 渠道拆分建议（针对一渠道多 model）

拆分维度参考：

1. **按性价比特征**：把高质量高成本 model 与低质量低成本 model 分到不同渠道实例
2. **按分组隔离**：不同 group 的服务等级差异大时，拆成独立渠道
3. **按上游账号**：多 Key 本身就是天然拆分依据

拆分后每个渠道 model 集合更小、性价比更同质，渠道级 weight 的粒度损失随之降低。

### 13.8 渠道拆分策略：改造为「一渠道一 model」（已采纳）

用户决策：**接受配置复杂度，将"一渠道多 model"拆分为多个"一渠道一 model"的渠道实例**（如 `Channel1/(model1,model2)` → `Channel1/model1` + `Channel2/model2`），以此在不改动 new-api 的前提下，换取 **per-model 级别的精确 weight 控制**。

#### 为什么有效

拆分后，每个渠道只挂载一个 model，于是**渠道级 weight ≡ 该 model 的 weight**，`(group, model, channel)` 三元组的性价比分数可以 **1:1 映射为 weight，零信息损失**，彻底消除 §13.6 流量加权平均带来的精度损失。

#### 收益（4 项）

| 收益 | 说明 |
|---|---|
| **① 精确 per-model 控制** | 每个 model 独立 weight，性价比分数直接生效，无折中 |
| **② 故障隔离（此前未识别的重要收益）** | 一渠道多 model 时，渠道被自动禁用（`AutoBan`+`ShouldDisableChannel`）会**导致该渠道下所有 model 同时不可用**；拆分后仅影响出问题的单个 model，其余 model 不受牵连 |
| **③ 统计粒度更细** | `Channel.Balance` / `UsedQuota` / `ResponseTime` 按 model 独立统计，便于定位是哪个 model 在烧钱或变慢 |
| **④ 路由可解释性** | 每个渠道对应明确的一个 model，排查与审计直观 |

#### 代价（3 项）

| 代价 | 说明 | 缓解 |
|---|---|---|
| **① 渠道数量膨胀** | 渠道数 = 上游账号数 × model 数（如 5 账号 × 20 model = 100 渠道） | 见下方"混合策略"，不全拆 |
| **② 运维负担** | 轮换 Key、改 BaseURL 需逐个修改 | 可用 `Tag` 批量筛选；`EditChannelByTag` 支持按 tag 批量改 key 之外的字段 |
| **③ 统计分散** | 同一上游账号的总用量分散到多个渠道 | 按 `Tag` 或上游账号维度在 sidecar 侧聚合 |

#### 混合策略建议（不要全拆）

按**流量二八法则**分层，避免渠道数量爆炸：

- **主流量 model（如 Top 5，贡献 ~80% 流量与成本）→ 拆分为一渠道一 model**，获得精确控制
- **长尾 model（流量小、成本占比低）→ 保持一渠道多 model**，用 §13.6 的流量加权综合分数即可

理由：长尾 model 拆分带来的精度收益远小于其管理成本，而主流量 model 的精度直接决定优化效果。

#### 实现约束：N 次 PUT 触发 N 次全量缓存重建 ⚠️

差异化 weight **无法批量写入**，已核实原因：

```go
// model/channel.go:849（EditChannelByTag）
err := DB.Model(&Channel{}).Where("tag = ?", tag).Updates(updateData).Error
```

`EditChannelByTag` 是按 tag 批量更新，但 `Updates(updateData)` 会把**所有匹配渠道设为同一个 weight 值**，无法实现"每个渠道不同 weight"。因此差异化 weight 必须**逐个调用** `PUT /api/channel/`。

而每次 `UpdateChannel` 都会触发一次全量缓存重建（`controller/channel.go:1091`）：

```go
go model.InitChannelCache()
```

**影响**：100 个渠道 = 100 次 PUT = 100 次 `InitChannelCache()` 全量重建（每次为毫秒级，但串行累积可达秒级）。

**缓解措施**（V1 实现要点）：

1. **写回前 diff**：weight 变化低于阈值（如相对变化 <5%）则跳过该渠道不调用 API——稳态下实际变更的渠道数远小于总数
2. **限频与串行**：控制写回速率，避免短时间内密集触发缓存重建
3. **错峰执行**：评估与写回安排在业务低峰

#### 用 Tag 标识管理范围（推荐实践）

给所有由 sidecar 管理的渠道打上统一 `Tag`（如 `cost-router`），带来三个好处：

1. sidecar 可通过 tag 识别自己管理的渠道，**避免误改管理员手工维护的渠道**
2. 可配合 `GetChannelsByTag` 按需查询
3. 拆分后的大量渠道便于批量筛选与运维

> 注：写入差异化 weight 时不能走 `EditChannelByTag`（它只能设同值），但 tag 仍可用于**识别与筛选**。

## 14. new-api 领域模型清单

本节按**领域视角**（而非数据库表列表）梳理核心模型，并标注与性价比方案的关系。

### 14.1 路由域（Supply / Routing）— 方案直接作用区

**Channel（渠道）** — 核心实体，"上游供应商凭证 + 能力声明 + 路由参数"：

| 字段 | 说明 |
|---|---|
| `Type` | 上游类型（OpenAI/Claude/Gemini...） |
| `Key` | 上游凭证（支持多 Key 模式 `ChannelInfo.IsMultiKey`） |
| `Models` / `Group` | 逗号分隔的模型列表 / 分组列表 |
| `Priority` / `Weight` | **硬分层 / 层内软权重**（本方案写 `Weight`） |
| `Status` / `AutoBan` | 启用状态 / 自动禁用开关 |
| `Tag` | 标签（可用于白名单识别本方案管理的渠道） |
| `ModelMapping` / `ParamOverride` / `HeaderOverride` | 行为覆盖（不改代码的扩展点） |
| `Balance` / `UsedQuota` | 上游余额 / 已用额度 |
| `ResponseTime` | 响应时间记录 |

**Ability（渠道能力）** — `(Group, Model, ChannelId)` 三元组投影，自带 `Priority`/`Weight` 副本（默认路径不生效，见 §13.3）。

> 关系：`Channel 1 : N Ability`（一个渠道按 group×model 展开为多条能力）。

**Vendor / PricingVendor** — 上游厂商元数据（ID、名称、图标），用于前台展示模型归属。

### 14.2 身份与访问域（Identity & Access）

| 模型 | 关键字段 | 说明 |
|---|---|---|
| **User** | `Group`, `Quota`, `UsedQuota`, `Role`, `Status`, `AffCode` | 用户主体与余额 |
| **Token** | `Key`, `UserId`, `Group`, `RemainQuota`, `UnlimitedQuota`, `ModelLimits`, `AllowIps`, `ExpiredTime`, `CrossGroupRetry` | **调用入口凭证**；`Group` 可覆盖用户分组 |

> 关系：`User 1 : N Token`。实际调 API 用 Token，其 `Group` 决定请求落入哪张分组路由表（Token 分组为空则回退用户分组）。

**Group（分组）— 不是独立表 ⚠️**

这是最易误解的一点：new-api **没有 `groups` 表**。分组是**贯穿性字符串维度**，同时存在于 `Channel.Group`、`User.Group`、`Token.Group`、`Ability.Group`、`Pricing.EnableGroup`。分组业务属性（如倍率）通过 `Option` 配置管理。

**认证授权支撑模型**：`Passkey`（WebAuthn）、`TwoFA`、`UserOAuthBinding`、`CustomOAuthProvider`、`ExternalIdentityClaim`、`UserSession`、`AuthFlow`、`CasbinRule` / `AuthzRole`（RBAC/ABAC）。

### 14.3 计量计费域（Metering & Billing）— 方案数据来源

**Pricing（定价）— 面向用户的售价**：

```go
// model/pricing.go:18-39
type Pricing struct {
	ModelName       string
	QuotaType       int       // 计费类型（按token/按次/按时长）
	ModelRatio      float64   // 模型倍率
	ModelPrice      float64
	CompletionRatio float64   // 补全倍率
	CacheRatio      *float64  // 缓存读取倍率
	CreateCacheRatio *float64
	ImageRatio / AudioRatio *float64
	EnableGroup     []string  // 对哪些分组开放
	BillingMode     string
	BillingExpr     string    // 计费表达式（动态定价）
	PricingVersion  string
}
```

> ⚠️ **关键**：这是**售价**，不含上游真实成本（见 §3.2）——这是本方案自建 `channel_cost` 表的根本原因。

**PriceData（定价计算结果）** — 运行时 DTO（`types/price_data.go:16-33`），含 `Quota`（按次计费最终额度）、`QuotaToPreConsume`（预消耗）、`GroupRatioInfo`，`otherRatios` 受 `AddOtherRatio` 安全校验保护。

**Quota（配额）— 计量单位，非独立表**：贯穿 `User.Quota`、`Token.RemainQuota`、`Log.Quota`，所有金额最终折算为 quota（int）。

**Log（日志 / 消费记录）— 质量信号源**：

```
Type(消费2/错误5/...), Quota, PromptTokens, CompletionTokens,
UseTime(延迟秒), ChannelId, ModelName, Group, UserId, TokenId,
IsStream, CreatedAt(索引)
```

可独立部署至 ClickHouse，是本 sidecar **唯一只读直连**的表。

**资金流转模型**：`Redemption`（兑换码）、`Topup`（充值）、`Checkin`（签到）、`Subscription`（订阅）、`QuotaReserve`（配额预留）。

### 14.4 异步任务域（Async Task）

| 模型 | 用途 |
|---|---|
| `Task` | 异步任务（视频生成等），含 `Platform`、`Action`、`Status`、`Progress`、`Quota`、`Data` |
| `Midjourney` | MJ 专用任务与回调 |

异步任务计费与主链路不同：先预扣，完成后按上游实际消耗结算差额（多退少补）。

### 14.5 运营配置与元数据域

| 模型 | 用途 |
|---|---|
| `Option` | **KV 配置存储**，所有 `setting/*` 的持久化来源，支持热更新 |
| `Usedata` / `UsedataFlow` / `UsedataRankings` | 用量聚合统计 |
| `ModelMeta` / `VendorMeta` / `MissingModels` | 模型与厂商元数据 |
| `PrefillGroup` | 预填分组配置 |
| `SystemTask` / `SystemInstance` | 分布式任务协调（DB 租约） |
| `PerfMetric` | 性能指标 |

### 14.6 与方案的映射

| 领域模型 | 方案中角色 | sidecar 如何使用 |
|---|---|---|
| **Channel** | 路由对象 + 写回目标 | 读 `GET /api/channel/`，写 `Weight` 经 `PUT /api/channel/` |
| **Ability** | 三元组能力投影 | 默认路径不生效，仅作粒度参考 |
| **Log** | 质量信号源 | 只读直连 ClickHouse 聚合 |
| **Pricing** | 售价（**非成本**） | 仅未来引入"毛利"维度时需要 |
| **Group** | 分组维度 | 评分聚合维度之一 |
| **User / Token** | 身份与额度 | 一般不直接涉及 |
| **`channel_cost`（自建）** | **真实成本** | new-api 无此模型，本项目自建 |

### 14.7 三个关键洞察

1. **Group 不是实体表**，是贯穿 User/Token/Channel/Ability 的字符串维度——这解释了路由表为何是 `group → model → channels` 三级索引。
2. **Pricing 是售价不是成本**：new-api 计费体系只解决"向用户收多少"，从无"上游花了多少"的概念。sidecar 填补的是 new-api 领域模型的一块**真空**。
3. **Channel 与 Ability 的双份 priority/weight** 是遗留粒度张力：结构支持 per-model，默认路径只用渠道级（§13.3），决定了方案精度上限。

## 15. 业务实例：一次 gpt-4o 调用的全景穿越

用一个端到端实例把领域模型串联（数值为示意）。

### 15.1 场景设定

**两个上游渠道**（都能提供 gpt-4o）：

| 字段 | Channel #101（OpenAI 官方） | Channel #102（第三方聚合） |
|---|---|---|
| `Type` | 1 (OpenAI) | 1 (OpenAI) |
| `Models` | `gpt-4o` | `gpt-4o` |
| `Group` | `default,vip` | `default,vip` |
| `Priority` | 10 | 10 |
| `Weight` | 100 | 100 |
| 实际表现 | 稳但贵 | 便宜但不稳 |

**用户与令牌**：`User` Alice（`id=1, group=vip, quota=1,000,000`）；`Token`（`id=5, key=sk-alice-xxx, user_id=1, group=vip`）。

**定价**：`Pricing{model_name=gpt-4o, model_ratio=2.5, completion_ratio=7.5, enable_group=[default,vip]}`。

**Ability 自动展开**：`(default,gpt-4o,101)`、`(vip,gpt-4o,101)`、`(default,gpt-4o,102)`、`(vip,gpt-4o,102)`。

### 15.2 主流程：本次请求的模型穿越

**① 身份识别** — `Token` → `User`

Alice 调 `POST /v1/chat/completions`（`Authorization: Bearer sk-alice-xxx`，`model=gpt-4o`）。`TokenAuth` 查 `Token` 表校验 `status`/`expired_time`/`allow_ips` → 经 `user_id` 查 `User` 得 Alice 与余额 → 确定分组（Token 的 `group=vip` 优先，为空则回退用户分组）。

**② 路由选择** — `Channel` + 路由表

`Distribute` 解析 `model=gpt-4o` → 亲和性已关闭跳过 → 查路由表 `(vip, gpt-4o)` 得 `[101, 102]` → priority 均为 10 落同层 → weight 均 100 各 50% → 本次选中 **#101** → 渠道信息入 context。

**③ 预扣费** — `Pricing` → `PriceData` → `User.Quota`

估算 token → `Pricing` 的 ratio 计算 → `PriceData`（含 `QuotaToPreConsume`）→ `PreConsumeBilling` 从 `User.Quota` 预扣。

> 此处算的是**向 Alice 收多少**（售价），与上游真实成本无关。

**④ 中继与结算** — `Adaptor` → `Log`

`GetAdaptor(type=1)` 取适配器 → 协议转换 → 发往 #101 → 返回 usage → `SettleBilling` 多退少补 → 写 `Log`：

```
Log{ Type:2(消费), UserId:1, TokenId:5, ChannelId:101,
     ModelName:"gpt-4o", Group:"vip", Quota:3450,
     PromptTokens:1200, CompletionTokens:380,
     UseTime:2, IsStream:true, CreatedAt:1756... }
```

> 失败路径：写 `Log{Type:5}`（错误）+ 退款 + 可能自动禁用渠道（`AutoBan` + `ShouldDisableChannel`）。

### 15.3 sidecar 闭环

**⑤ 周期性评估（每 5 分钟）**

读质量信号（ClickHouse 只读聚合）：

| channel | 成功率 | P95 延迟 |
|---|---|---|
| #101 | 98% | 2.3s |
| #102 | 91% | 5.8s |

读价格信号（自建 `channel_cost`）：#101 = \$2.5/1M tokens，#102 = \$1.2/1M tokens。

算分（λ=0.5, T=0.3）→ 温度映射 → `#101→75, #102→25` → `PUT /api/channel/` 写回 → new-api `channel.Update()` → `InitChannelCache()` 即时生效。

**⑥ 闭环效果**：Alice 下一次请求，路由表不变，但命中概率从 50/50 变为 **#101 占 75%**。**策略未变，仅概率分布改变**。

### 15.4 全景关系图

```
【配置层】
  Vendor(OpenAI) ──1:N──► Channel#101 ──┐
                          Channel#102 ──┤
                                        │ 1:N（按 group×model 展开）
                                        ▼
  Pricing(gpt-4o 售价) ──────►  Ability(default/vip, gpt-4o, 101/102)
                                        │
                                        ▼
                        ┌──────────────────────────┐
                        │  路由表 group2model2channels │
                        │  (vip,gpt-4o) → [101,102]   │
                        │  priority 分层 → weight 随机  │
                        └──────────┬───────────────┘
                                   │ 选中 #101
                                   ▼
【运行层】  User#1(Alice) ──1:N──► Token#5 ──► 请求
                    ┌──────────────┼──────────────────┐
                    ▼              ▼                  ▼
              Pricing→PriceData  Channel#101       Adaptor
              (算售价) (预消耗)   (凭证+BaseURL)     (协议转换)
                    │                                  │
                    ▼                                  ▼
              User.Quota 预扣                      上游 OpenAI
                    └──────────────┬───────────────────┘
                                   ▼
                            结算 SettleBilling
                                   ▼
                  Log{type:2, quota, tokens, use_time,
                      channel_id, model_name, group, ...}
                                   ▼
                        ┌──────────────────────┐
                        │  ClickHouse logs(只读) │
                        └──────────┬───────────┘
                                   ▼
【sidecar】  channel_cost(自建) + logs(质量)
                    → Score = λ·Q + (1-λ)·P
                    → weight = exp(score/T)
                    → PUT /api/channel/ ──► 回到路由表，闭环
```

### 15.5 三个从实例浮现的关键点

1. **Pricing 与真实成本是两条线**：Alice 被扣的 quota 由 `Pricing`（售价）决定，与上游实际花费**完全解耦**。sidecar 优化的是两条线之间的**差价空间**。
2. **`Log` 是闭环枢纽**：既是本次调用的记账凭证，也是下一次路由优化的输入。一条记录同时服务计费与评估。
3. **sidecar 处于旁路反馈位置**：不参与主链路（①②③④），只在 ⑤⑥ 周期性调参。**即使 sidecar 挂掉，new-api 仍按上次 weight 正常路由，不中断服务**——良好的故障隔离特性。

## 16. admin API 契约（骨架实现期核实，2026-08-30）

本节记录代码骨架实现阶段，对 new-api admin API 的逐项源码核实结果。它是 `internal/writer` 实现的直接依据，也是后续联调的排查手册。

### 16.1 认证方式：PAT（个人访问令牌）⚠️ 不是 API Key

这是最容易踩错的一点。

| 项 | 说明 |
|---|---|
| **传递方式** | `Authorization: Bearer <AccessToken>` |
| **令牌来源** | **管理员用户**的 `User.AccessToken` 字段（32 位系统访问令牌，在用户设置中生成） |
| **❌ 不是** | `/v1/chat/completions` 用的 API Key（`Token` 表的 `Key` 字段），二者是**完全不同**的两套凭证 |
| **角色要求** | 该用户 `Role >= admin` |
| **授权要求** | 还需被 Casbin 授予 channel **读**与**写**权限 |
| **路由注册** | 渠道接口挂载在 `ChannelAdminGroup`（`/api/channel`），要求 `AdminAuth()` |

```go
// middleware/auth.go（节选）
func authenticateDashboardRequest(c *gin.Context) (bool, authenticatedUser, bool) {
	if settings.PersonalAccessTokenEnabled {
		bearerToken := strings.TrimPrefix(c.Request.Header.Get("Authorization"), "Bearer ")
		...
		// 用 AccessToken 匹配用户
	}
}
```

> **实践提示**：若 sidecar 报 401/403，优先排查三件事——① 是否误用了 API Key；② 用户 Role 是否 ≥ admin；③ Casbin 是否授予了 channel 读/写权限。

### 16.2 读渠道：`GET /api/channel/`

| 项 | 说明 |
|---|---|
| 路径 | `/api/channel/` |
| 权限 | `ChannelRead` |
| 分页 | 支持 `size` 参数，建议 `?size=1000` 一次取全量 |
| 返回结构 | `{success, message, data}`，其中 `data` 可能是**数组**或**分页对象 `{items: [...]}`**；部分接口也可能直接用 `items` 字段 |

**为什么 sidecar 要兼容多种返回结构**：new-api 的渠道列表接口在不同版本/分页参数下，`data` 字段可能是数组或分页对象。骨架中的 `FetchChannels()` 按以下优先级解析：

1. `data.items`（分页对象）
2. `data`（直接数组）
3. 顶层 `items`

字段与 `model.Channel` 的 JSON tag 对应，sidecar 关心的核心字段：`id`、`name`、`models`、`group`、`weight`、`priority`、`tag`、`status`。

### 16.3 写渠道：`PUT /api/channel/`

| 项 | 说明 |
|---|---|
| 路径 | `/api/channel/` |
| 权限 | `ChannelWrite` |
| 请求体类型 | `PatchChannel`（**更新专用**，`status` 字段会被单独校验） |
| **请求体内容** | **只传 `id` + `weight`** |

### 16.4 五个关键约束（源码核实结论）

#### ① 请求体**禁止**包含 `status` 字段

`PatchChannel` 的校验逻辑明确：更新时若携带 `status`，new-api **直接返回 `invalid params`**。

```go
// controller/channel.go:961-964（PatchChannel 校验节选，2026-09-01 源码复核更正）
// Channel.Status 字段本身是 int（model/channel.go:29）；
// 校验按原始 JSON 请求体中 status 键的存在性判断：
if _, ok := requestData["status"]; ok {
	common.ApiErrorI18n(c, i18n.MsgInvalidParams)
	return
}
```

骨架已用 `marshalUpdate()` 抽出序列化，并由测试 `TestUpdateRequestOmitsStatus` 锁定该约束。

#### ② 只传 `id + weight` 是**安全**的：不会清空 key/models/group ✅

这是实现前最担心的风险点，核实结果为安全，原因是两重叠加：

```go
// model/channel.go（Update 节选）
// 1) 裸 Updates + struct：GORM 只更新"非零值"字段
err = DB.Model(channel).Updates(channel).Error
...
// 2) 更新后从 DB 读回完整记录，再据此重建 abilities
DB.Model(channel).First(channel, "id = ?", channel.Id)
err = channel.UpdateAbilities(nil)
```

- `Updates(struct)` **没有** `Select` 限定字段，GORM 默认跳过零值字段，故 `key`/`models`/`group` 等不会被置空
- `Weight` 是 `*uint` **指针**，即使要设为 0 也能正确写入（不会被当作零值跳过）
- 紧接着的 `First()` **读回完整记录**再 `UpdateAbilities`，所以 abilities 用的是真实值，**不会被清空**

#### ③ 每次 PUT 触发一次全量缓存重建

```go
// controller/channel.go:1091
go model.InitChannelCache()
```

#### ④ 差异化 weight **无法批量写入**

`EditChannelByTag` 虽支持按 tag 批量更新，但其实现是：

```go
// model/channel.go:849
err := DB.Model(&Channel{}).Where("tag = ?", tag).Updates(updateData).Error
```

`Updates(updateData)` 会把**所有匹配渠道设为同一个 weight 值**，做不到"每个渠道不同值"。因此差异化 weight 必须**逐个** `PUT`。

> **推论**：`Tag` 的价值在于**识别与筛选**受管渠道（防止误改手工渠道），而非批量写差异化权重。

#### ⑤ 权限是"角色 + Casbin"双重校验

仅 `Role >= admin` 不够，还需 Casbin 授予 `ChannelRead` / `ChannelWrite`。这是 new-api 的 `service/authz` RBAC/ABAC 体系。

### 16.5 骨架中的对应实现

| 约束 | 实现位置 | 做法 |
|---|---|---|
| 认证 | `writer.Client.setAuth` | `Authorization: Bearer <AccessToken>` |
| 多结构返回兼容 | `writer.Client.FetchChannels` | 按 `data.items` → `data` → `items` 三级回退解析 |
| 禁止 status | `writer.marshalUpdate` + `updateRequest` | 结构体只有 `id`/`weight` 两字段，并有测试锁定 |
| tag 白名单 | `writer.FilterManaged` | 只处理带 `managed_tag` 的渠道 |
| 缓存重建冲击 | `writer.ShouldWrite` + `Client.Apply` | diff（相对变化 <5% 跳过）+ 限频（默认 100ms） |
| 熔断保留兜底 | `routing.ApplyCircuitBreaker` | 降权后下限为 1，不归零 |

### 16.6 联调排查清单

| 现象 | 优先排查 |
|---|---|
| 401 / 403 | 是否误用 API Key（应为 AccessToken）；用户 Role 是否 ≥ admin；Casbin 是否授予 channel 读写权限 |
| 响应 `invalid params` | 请求体是否混入了 `status` 字段 |
| 拉不到渠道 | `managed_tag` 是否与实际渠道 tag 一致；接口返回的 `data` 结构是否被正确解析 |
| weight 写了但没生效 | 渠道 `priority` 是否与其他渠道不同层（见 §13.4）；是否有其他进程在改 weight |
| 写回很慢 | 单次 PUT 数与 `write.rate_limit_ms`；可抬高 `change_threshold` 减少无效写 |
| 某渠道始终无流量 | 查它的 `priority`（低优先级不会参与竞争），而非 weight |

### 16.7 骨架交付状态

- 位置：`/home/yecll/github/cost-router/`（与 new-api 平级，独立 module，零 import new-api）
- 验证：`go build` / `go vet` / `go test` 全部通过，15 个测试覆盖算法不变量与安全约束
- **尚未接真实环境验证**，建议先以 `-once` 模式在测试环境跑一轮，确认 ClickHouse 查询、admin API 认证、weight 写回三步真实可用再上生产

## 17. 方案定位：事后反馈本质与事前路由能力边界（2026-08-31）

本节澄清本方案的根本定位：**它是一个事后反馈的全局参数优化器，而非请求级路由器**。并核实 new-api 事前路由能力的真实边界。

### 17.1 当前设计是「事后反馈」闭环

本方案是 **reactive feedback loop（反应式闭环控制）**：

```
已发生的请求 → 落库 logs → 定期分析 → 调整 weight → 影响「未来」的请求
```

它优化的是**全局参数 `weight`**，而不是**单次请求的路由决策**。同一用户、同一任务，第 N 次与第 N+1 次的路由逻辑完全相同（除非期间 weight 被调整）。

**因此本方案做不到**：

- ❌ "这个用户是大客户 → 走高质量渠道"
- ❌ "这个任务很复杂 → 走强模型渠道"
- ❌ "这个请求要低延迟 → 走快渠道"

> **重要**：这是**红线约束下的必然结果，不是设计缺陷**——new-api 未给外部留"按请求实时决策"的钩子，在不改代码的前提下无法达成请求级路由。

### 17.2 new-api 事前路由能力清单（已核实）

#### ① Token 后缀硬指定渠道 —— 最精确，但**仅管理员** ⚠️

支持在 API Key 后加 `-<channel_id>` 后缀**直接指定渠道**，绕过全部选择逻辑：

```go
// middleware/auth.go:516-524
if len(parts) > 1 {
    if model.IsAdmin(token.UserId) {
        c.Set("specific_channel_id", parts[1])
    } else {
        c.Header("specific_channel_version", "701e3ae1dc3f7975556d354e0675168d004891c8")
        abortWithOpenAiMessage(c, http.StatusForbidden, "普通用户不支持指定渠道")
        return fmt.Errorf("普通用户不支持指定渠道")
    }
}
```

- **语法**：`sk-xxx-123` → 指定渠道 123
- **致命限制**：普通用户直接 **403「普通用户不支持指定渠道」**。这是管理员调试专用，非面向用户的路由策略。

> ⚠️ **此发现堵死了一条思路**：让 sidecar 用"管理员 key + 渠道后缀"转发以精确指定渠道。不可行——转发时用户身份变为管理员，**计费会算到管理员头上**，用户身份与限流全部丢失。

#### ② 渠道亲和性 —— 支持用户维度，但本质是 cache 优化而非路由策略

支持的维度比直觉更丰富：

```go
// setting/operation_setting/channel_affinity_setting.go:5-9
type ChannelAffinityKeySource struct {
	Type string `json:"type"` // context_int, context_string, request_header, gjson
	Key  string `json:"key,omitempty"`
	Path string `json:"path,omitempty"`
}
```

前端可选的维度包括 **`token_key`、`token_group`、`group`、`username`、`user_group`、`user_email`**，并可用 `gjson` 从请求体取值；规则匹配支持 `ModelRegex`、`PathRegex`、`UserAgentInclude`、`ValueRegex`。

**但它不是路由策略**：

- 首次选择**仍走 weight 随机**，之后才按维度 sticky
- 设计目的是**提升 prompt cache 命中率**，不是"按维度选最优渠道"
- ⚠️ 此功能须**显式关闭**方可使 weight 对全量请求生效（代码默认 `Enabled: true`，见 §12.4 源码复核更正）

#### ③ 分组（Group）—— 最实用的事前分层，但为静态配置

- `Token.Group` 可覆盖 `User.Group`
- 渠道按 `Channel.Group` 隔离
- 这是 new-api 中最常用的"按用户分层路由"手段
- 可选 `auto` 分组自动选择

#### ④ 其他静态手段

`Token.ModelLimits`（模型白名单）、`Token.AutoGroups`（自动分组）、`Channel.Priority`（硬分层）。

### 17.3 能力边界对照表

| 能力 | 粒度 | 动态性 | 普通用户可用 | 需改代码 |
|---|---|---|---|---|
| **优先级分层** | 渠道级 | 静态配置 | — | 否 |
| **分组隔离** | 用户/令牌级 | 静态配置 | ✅ | 否 |
| **模型限制** | 令牌级 | 静态配置 | ✅ | 否 |
| **亲和性 sticky** | 用户/令牌/请求体 | 首次随机 + 后续固定 | ✅ | 否 |
| **指定渠道** | 单请求 | 动态 | ❌ **仅管理员** | 否 |
| **weight 加权随机** | 全局参数 | **本 sidecar 动态调整** | ✅ | 否 |
| **按请求实时决策** | 单请求 | 动态 | ❌ | **需要改代码** |

**结论**：对普通用户，new-api **没有**"按请求维度动态选渠道"的能力。这解释了本方案为何只能是事后调参。

### 17.4 建议方案：「事前分组 + 事后调参」混合

纯粹的事前路由被堵死，但两者可结合，**且完全不用改代码**：

```
事前（静态分层）                    事后（动态优化）
─────────────────                  ─────────────────
VIP 用户 → vip 分组           →    sidecar 在 vip 组内
         → 只挂高质量渠道              优化各渠道 weight
                                     （λ 调高，偏质量）

普通用户 → default 分组       →    sidecar 在 default 组内
         → 挂性价比渠道                优化各渠道 weight
                                     （λ 调低，偏成本）
```

**优势**：

1. **分层是事前的**：VIP 与普通用户在请求进入时即被分到不同渠道池，这是真正的"按用户路由"
2. **组内是动态的**：每组内部仍由 sidecar 按性价比动态调 weight
3. **λ 可按组覆盖**：配置中已有 `scoring.group_overrides`（如 vip 组 λ=0.7），正好对应此用途
4. **零代码改动**：纯配置 + 现有 sidecar 即可实现

该方案把"用户分层"从事后前移到事前，把"渠道优选"留在事后，各取所长。

**若需更细的用户维度**（如按 `user_email` 区分），只能启用亲和性，但须接受其语义是 **sticky 而非优选**，且与性价比路由存在目标冲突（见 §12.4）。

## 18. 前置 Gateway 反向代理可行性分析（2026-08-31）

本节分析在保持"不改 new-api 代码"红线的前提下，通过在 new-api 前置一层 Gateway 反向代理来实现"按用户/任务自动路由"的可行性。

### 18.1 先排除：管理员 Token 方案不可行

最直觉的思路是 Gateway 用**管理员 token + `-<channel_id>` 后缀**转发以精确指定渠道。**不可行**，因为"指定渠道"与"用户身份"被绑定在同一个 token 上：

```go
// middleware/auth.go:516-524
if len(parts) > 1 {
    if model.IsAdmin(token.UserId) {
        c.Set("specific_channel_id", parts[1])
    } else {
        c.Header("specific_channel_version", "701e3ae1dc3f7975556d354e0675168d004891c8")
        abortWithOpenAiMessage(c, http.StatusForbidden, "普通用户不支持指定渠道")
        return fmt.Errorf("普通用户不支持指定渠道")
    }
}
```

一旦换成管理员 token，**用户身份即丢失**——计费算到管理员、用户配额失效、限流失效、日志无法按用户审计。这是灾难性的，必须排除。

### 18.2 推荐方案：Gateway 改写 model 名 ✅

核心洞察：**model 名本身就是 new-api 的路由键**。渠道匹配走 `Channel.Models` 字段拆分：

```go
// model/channel_cache.go:53-67（节选）
groups := strings.Split(channel.Group, ",")
for _, group := range groups {
    models := strings.Split(channel.Models, ",")
    for _, model := range models {
        newGroup2model2channels[group][model] = append(
            newGroup2model2channels[group][model], channel.Id)
    }
}
```

因此给不同渠道配置不同的 model 名，就等价于把渠道划分为**不同的路由池**。

而 new-api 提供**渠道级 `ModelMapping`**，可把改写后的名字映射回上游真实模型名（`helper.ModelMappedHelper` 在 `TextHelper` 中被调用），故上游收到的仍是正确模型名。

#### 方案结构

```
用户请求: {"model": "gpt-4o"}   （携带自己的 API Key）
      ↓
Gateway：认证 + 判断策略（用户等级 / 任务类型 / 请求内容）
      ↓  改写 model 名
    VIP      → "gpt-4o-premium"
    普通      → "gpt-4o-standard"
    长文本    → "gpt-4o-longctx"
      ↓  透传用户原始 token（不替换）
new-api：按 model 名路由到对应渠道池
      ↓  渠道 ModelMapping 映射回 "gpt-4o"
上游服务商
```

#### 成立的原因

| 维度 | 结果 |
|---|---|
| **用户身份** | ✅ **完全保留**（token 原样透传，未替换） |
| **计费 / 配额 / 限流 / 日志** | ✅ 全部正常按用户计量 |
| **路由粒度** | ✅ **渠道池级**（model 名决定渠道池） |
| **上游模型名** | ✅ 由渠道 `ModelMapping` 映射回真实名 |
| **故障隔离** | ✅ Gateway 可降级为透传（故障仅导致路由退化，非全站不可用） |

> **关键**：该方案绕开了"指定渠道需管理员权限"的限制——它根本没用那个机制，而是复用 model 名这个**本来就开放的路由键**。

#### 代价

1. **model 名规划**：需为每个路由池定义名字（`gpt-4o-premium` 等），并在各渠道的 `Models` 字段配置
2. **ModelMapping 配置**：每渠道需配映射，把池名映射回真实上游名
3. **定价配置**：每个池名都要在 `Pricing` 中配置价格，否则按默认或报错
4. **性能开销**：Gateway 需解析并改写请求体 JSON（流式 / 大请求体有额外开销，需重写 `Content-Length`）
5. **粒度限制**：路由粒度是"池"而非"单渠道"。要精确到单渠道需每渠道唯一 model 名，渠道多时名字会爆炸

> 注：本项目已采用"一渠道一 model"部署（§13.8），若进一步把池名与渠道对齐，粒度可以做到很细。

### 18.3 备选方案：多 Token 映射（身份池化）

Gateway 按场景选择不同的 new-api token 转发，各 token 归属不同 Group。

- ✅ 池级路由
- ⚠️ **身份池化**：new-api 侧看到的是共享 token，失去用户级计费与统计，需 Gateway 自行实现
- ❌ 重复造轮子：需重写用户管理、计费、限流

> 除非本就打算自建用户体系，否则不推荐。

### 18.4 方案对比

| 方案 | 路由粒度 | 用户身份 | 关键路径 | 工作量 | 结论 |
|---|---|---|---|---|---|
| **透明代理** | ❌ 无 | ✅ | 是 | 小 | 无用（无任何路由控制权） |
| **管理员 token + 后缀** | ✅ 单渠道 | ❌ **丢失** | 是 | 小 | ❌ **不可行** |
| **改写 model 名** ⭐ | ✅ 池级 | ✅ | 是 | 中 | ✅ **推荐** |
| **多 token 映射** | ✅ 池级 | ⚠️ 池化 | 是 | 大 | 可行但不推荐 |
| **Gateway 自建用户体系** | ✅ 完全 | ✅ | 是 | 巨大 | 等价于重写 new-api |

### 18.5 决策建议：优先不上 Gateway

所需能力的大部分，new-api 原生即可满足，且零额外组件：

| 需求 | new-api 原生方案 |
|---|---|
| 按用户等级分层（VIP 走高质量渠道） | **`Group` 机制**：给用户分配 vip 组 token，渠道按 Group 隔离 |
| 按任务类型路由 | **model 名区分**：不同任务用不同 model，天然路由到不同渠道池 |
| 池内优选渠道 | **本 sidecar**：池内动态调整 weight |

> 事实上，可让用户/客户端直接指定池名（如写 `gpt-4o-premium`），**连 Gateway 都不需要**。

Gateway 的**独有**价值仅两点：

1. **对用户透明**：用户只写 `gpt-4o`，Gateway 自动改写为池名
2. **实时决策**：sidecar 是 5 分钟延迟的异步调参，Gateway 是同步逐请求决策

**决策路径**：

- 若能接受用户/客户端指定池名 → **不要 Gateway**，纯配置即可，零运维负担
- 若必须对用户透明且需实时决策 → 上 Gateway，采用 **§18.2 改写 model 名**方案（唯一保留身份的可行路径）
- 若还想自建计费/用户体系 → 属另一个量级的项目，需重新评估是否仍要用 new-api

### 18.6 关键代价提醒：故障模型改变

上 Gateway 后，它会**从旁路变为关键路径**：

| | sidecar（当前） | Gateway（新增） |
|---|---|---|
| 组件挂掉的后果 | new-api 按上次 weight 继续运行，**服务不中断** | **全站不可用** |
| 高可用要求 | 低（旁路） | 高（必须 HA + 降级透传） |

这是运维复杂度的实质跃升，是引入 Gateway 时最容易被低估的成本。

## 19. 池名路由与 sidecar 的正交关系（2026-08-31）

本节回答一个关键问题：§18.2 的"指定池名"路由与 sidecar 动态调参，两者是否冲突？

**结论：不冲突，二者正交，作用在不同层级。**

### 19.1 为什么正交

关键在于：**池名本质上就是 model 名**，而 sidecar 的评估维度正是 `(group, model, channel)`。

```
用户请求 model = "gpt-4o-premium"
        ↓
① 路由表查 (group, "gpt-4o-premium") → 候选渠道集合 {A, B, C}
                                          ↑ 池名决定「谁有资格被选」
        ↓
② priority 分层 → 假设 A/B/C 同层
        ↓
③ weight 加权随机 → A:70%  B:20%  C:10%
                     ↑ sidecar 决定「集合内各渠道的命中概率」
```

**池名划定候选范围，sidecar 在范围内优化**：一个管"选谁的范围"，一个管"范围内的概率"，二者互不干扰。

### 19.2 sidecar 天然支持池名（设计使然）

骨架实现中的聚合与打分维度，已与池名机制对齐：

```go
// internal/collector：按 model_name 聚合（池名即 model_name）
GROUP BY channel_id, model_name, `group`, is_stream

// internal/scoring：按 (group, model) 归组做归一化比较
type groupKey struct {
    Group string
    Model string
}
grouped := make(map[groupKey][]domain.QualitySample)
```

因此每个池名会被**独立评估、独立归一化、独立打分**，不会跨池混淆。这不是巧合——池名就是 model 名，而 sidecar 本就按 model 维度评估。

### 19.3 唯一前提条件：一渠道一池名 ⚠️

冲突**仅**在一种情况下出现：**同一渠道挂载多个池名**。

原因在于 `weight` 是**渠道级**的（一个渠道只有一个 weight，见 §13.3 / §13.6）。若渠道 A 同时挂 `gpt-4o-premium` 与 `gpt-4o-standard`：

- sidecar 会算出两个分数（A 在 premium 池的分数、A 在 standard 池的分数）
- 但**只能写一个 weight**

于是重新落入"多个分数压成一个 weight"的精度损失问题。

> ✅ 本项目已采用"一渠道一 model"部署（§13.8）。若进一步做到**一渠道一池名**，则完全无冲突。

### 19.4 注意事项

| 项 | 说明 |
|---|---|
| **样本稀疏** | 池划分越细，单池样本越少。已由贝叶斯平滑（先验 α=β=5）+ 池内独立归一化缓解 |
| **`managed_tag`** | 新建池的渠道也要打 `cost-router` tag，否则 sidecar 不会优化它 |
| **Pricing 配置** | 每个池名都要配置售价，否则用户计费异常（不影响 sidecar，sidecar 使用自建成本表） |
| **冷启动** | 新池无历史数据时走中性先验 + 探索配额，属预期行为 |

### 19.5 组合后的三层分层体系

§17.4（分组）与 §18.2（池名）与本 sidecar 合流，形成**三层路由，全部零代码改动**：

```
① Group      → 用户分层（VIP / 普通）              ← new-api 原生（事前静态）
② 池名/model  → 任务与质量分层（premium / standard）  ← new-api 原生（事前静态）
③ weight     → 池内渠道优选                        ← sidecar 动态优化（事后反馈）
```

**三层各管一层、互不冲突**：Group 与池名是事前静态路由，sidecar 是事后动态调参。

| 层 | 决定什么 | 静态/动态 | 来源 |
|---|---|---|---|
| Group | 哪些渠道池对该用户可见 | 静态 | new-api 配置 |
| 池名（model） | 该请求落在哪个渠道池 | 静态 | new-api 配置 |
| weight | 池内各渠道的命中概率 | **动态** | 本 sidecar |

> 这也是本项目在"不改 new-api 代码"红线下的最优架构：把能静态化的路由交给 new-api 原生机制，把需要动态优化的留给旁路 sidecar。
