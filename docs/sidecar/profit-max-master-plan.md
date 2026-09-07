# 利润最大化路由总体方案（sidecar 控制 new-api）

> 目标：在不牺牲用户质量与体验的前提下，通过 sidecar 模式控制 new-api 的渠道路由与相关运行时配置，实现利润最大化。
>
> 生成时间：2026-09-01。本方案是以下文档的**合流与顶层整合**，各机制细节以原文档为准：
> - `cost-routing-design.md` — 性价比路由 sidecar 设计（cost-router）
> - `experiment-foundation-design.md` — switchback 实验与归因基座
> - `logging-reference.md` — new-api 日志体系（数据底座）
> - `runtime-config-api.md` — 运行时可动态调整的配置全景（控制面清单）
> - `profit-max-verification.md` — 源码级可行性验证（2026-09-01，含渠道亲和性默认值更正）

---

## 目录

- [1. 目标函数与方案总纲](#1-目标函数与方案总纲)
- [2. 总体架构](#2-总体架构)
- [3. 控制面全景：sidecar 可操作的全部杠杆](#3-控制面全景sidecar-可操作的全部杠杆)
- [4. 数据面全景：信号采集与质量度量](#4-数据面全景信号采集与质量度量)
- [5. 质量与体验保障体系（红线）](#5-质量与体验保障体系红线)
- [6. 利润最大化的四层杠杆](#6-利润最大化的四层杠杆)
- [7. 实验与归因闭环](#7-实验与归因闭环)
- [8. 前提条件与部署检查清单](#8-前提条件与部署检查清单)
- [9. 实施路线图](#9-实施路线图)
- [10. 风险与边界](#10-风险与边界)
- [11. 关键决策清单](#11-关键决策清单)

---

## 1. 目标函数与方案总纲

### 1.1 目标函数

```
Profit = Σ_requests ( Revenue_i − Cost_i )
         Revenue_i = 用户计费 quota（售价体系决定，与渠道无关）
         Cost_i    = 渠道真实上游成本（channel_cost × 用量）

约束（红线）：
  成功率   ≥ 基线 − ε        （护栏，否决项）
  P95 延迟 ≤ 基线 × (1 + δ)  （护栏，否决项）
  用户账单不因路由优化而变化   （V1 承诺，可验证）
```

**核心洞察**（cost-routing-design §15.5）：new-api 的 `Pricing`（售价）与上游真实成本是**完全解耦的两条线**。售价决定 Revenue，渠道选择决定 Cost。sidecar 的本质是**在不触碰 Revenue 的前提下，压低 Cost，扩大两条线之间的差价**。

### 1.2 方案总纲：三句话

1. **结构层（事前静态）**：用 new-api 原生机制（Group 分层 + 池名/model + Priority）把"哪些渠道有资格服务哪些用户/任务"划清楚——这是零代码改动的天花板。
2. **优化层（事后动态）**：sidecar（cost-router）周期性基于质量信号（ClickHouse logs）+ 成本信号（自建 channel_cost 表）计算性价比分数，温度映射为 weight 写回，控制同层内的命中概率分布。
3. **验证层（归因闭环）**：switchback 时间片实验证明每次策略调整的真实收益，护栏指标守住质量红线——**没有测量就没有优化**。

### 1.3 不可动摇的红线

| 红线 | 来源 |
|---|---|
| 不修改 new-api 任何代码，独立进程旁路运行 | cost-routing-design §1 |
| sidecar 故障不中断服务（挂掉则按上次 weight 继续路由） | cost-routing-design §15.5 |
| 用户 API 契约 100% 不变，用户账单（V1）不变 | cost-routing-design §12.1 |
| 质量护栏是否决项，北极星改善但护栏退化 → 判负 | experiment-foundation §5.2 |

---

## 2. 总体架构

```
                              【事前静态路由层（new-api 原生）】
 用户请求 ──► Token(Group) ──► ① Group 分层（VIP/普通 → 不同渠道池）
                              ② 池名/model 路由（premium/standard → 池内渠道集）
                              ③ Priority 硬分层 + 层内 weight 加权随机 ◄────┐
                                                                        │ 写回
                                                                        │ (admin API)
┌───────────────────────────────────────────────────────────────────────┐ │
│  cost-router（sidecar，独立进程，Go）                                    │ │
│                                                                        │ │
│  ┌──────────┐  ┌──────────┐  ┌──────────┐  ┌──────────┐  ┌─────────┐ │ │
│  │collector │─►│ scoring  │─►│ routing  │─►│ writer   │─┴─┘
│  │质量信号   │  │λQ+(1-λ)P│  │exp(s/T)  │  │diff+限频 │
│  └────┬─────┘  └──────────┘  └──────────┘  └─────────┘ │
│       │              ▲                              │    │
│       │        ┌─────┴─────┐                 ┌──────┴───┐│
│       │        │experiment │（switchback 调度器）│  writer' ││ ◄─ 运行时配置杠杆
│       │        │ 时间片A/B │                 │ option API││   （可选扩展）
│       │        └───────────┘                 └──────────┘│
│  ┌────┴─────┐  ┌──────────┐                              │
│  │coststore │  │ analyze  │ 统计检验/SRM/报告              │
│  │成本表     │  └──────────┘                              │
│  └──────────┘                                            │
└──────────┬───────────────────────────────┬───────────────┘
           │ 只读                           │ 读写
           ▼                               ▼
   ClickHouse logs 表                new-api admin API
   （质量/延迟/成本信号）             PUT /api/channel/（weight）
                                    PUT /api/option/（扩展杠杆）
```

**三条数据路径纪律**（cost-routing-design §2.1）：

| 路径 | 方式 |
|---|---|
| 写渠道 weight | `PUT /api/channel/`（PAT 认证 + Casbin 权限） |
| 读渠道元数据 | `GET /api/channel/` |
| 读日志聚合 | ClickHouse **只读直连**（唯一例外：分析库只读不改变业务状态） |

---

## 3. 控制面全景：sidecar 可操作的全部杠杆

`runtime-config-api.md` 梳理的运行时配置全景，为 sidecar 提供了远超"只写 weight"的操作面。按与利润目标的关联度分三级：

### 3.1 核心杠杆（V1 直接使用）

| 杠杆 | 接口 | 作用 | 生效 |
|---|---|---|---|
| **`Channel.Weight`** | `PUT /api/channel/`（只传 `id+weight`，禁止 `status`） | 层内命中概率分布，性价比路由的核心执行器 | 即时（`InitChannelCache`） |
| **渠道 Tag** | 渠道 CRUD | `cost-router` tag 划定受管渠道白名单，防误改手工渠道 | — |
| **Priority** | 静态配置（人工） | 硬分层；sidecar 不碰，但依赖"受管渠道同层"这一前提 | — |

**写回纪律**（cost-routing-design §16）：

- 逐渠道 PUT（`EditChannelByTag` 无法写差异化 weight）
- diff 跳过（相对变化 <5% 不写）+ 限频（100ms）——每次 PUT 触发一次全量缓存重建
- 只改 weight，不碰 `priority` / `status` / `key`
- min_weight=1 硬性下限（weight=0 在层内会被完全排除，失去兜底）

### 3.2 协同杠杆（V1 人工设定 / V1.5 sidecar 监控）

这些是 new-api 运行时可热调的运维配置，与路由优化协同：

| 配置 key | 作用 | 与本方案的协同 |
|---|---|---|
| `AutomaticDisableChannelEnabled` / `AutomaticDisableKeywords` / `AutomaticDisableStatusCodes` / `AutomaticRetryStatusCodes` | 渠道自动禁用与重试 | 与 sidecar 熔断互补：sidecar 是软降权（概率），AutoBan 是硬摘除。sidecar 应视自动禁用事件为"质量极低"信号，而非对抗 |
| `monitor_setting.auto_test_channel_enabled / auto_test_channel_minutes / channel_test_mode / channel_test_concurrency` | 主动测速 | 保障冷启动渠道有质量信号；测速结果可作贝叶斯先验的补充 |
| `RetryTimes` | 失败重试次数 | 与跨层降级配合，是用户体验兜底 |
| `channel_affinity_setting.*` | 渠道粘滞 | **须显式关闭**（代码默认 `Enabled: true`，见 `profit-max-verification.md` §3.1）。若为 prompt cache 命中开启，须重估与性价比路由的目标冲突（§12.4），并考虑把 cache 节省纳入成本分 |
| `LogConsumeEnabled` | 消费日志开关 | **必须保持开启**，否则全部质量信号失效 |
| `ExposeRatioEnabled` | 对外暴露倍率 | 可选，用于向用户侧展示定价 |

### 3.3 扩展杠杆（V2+ 谨慎评估）

售价体系全部支持运行时热更（`PUT /api/option/`），这为"利润最大化"打开了 Revenue 侧，但**直接触碰用户账单，默认冻结**：

| 配置 key | 作用 | 启用前提 |
|---|---|---|
| `ModelRatio` / `ModelPrice` / `CompletionRatio` / `CacheRatio` | 模型定价 | 须与"让利换竞争力"的定价策略联动，且每次调整都应过实验护栏（流失率护栏） |
| `GroupRatio` / `GroupGroupRatio` | 分组倍率 | 分层定价（VIP 折扣/溢价）的核心；`GroupGroupRatio` 可实现"用户分组 × 使用分组"差异化定价 |
| `TopupGroupRatio` / `payment_setting.amount_discount` | 充值折扣 | 营销侧杠杆，与本方案正交 |
| `billing_setting.billing_mode / billing_expr` | 阶梯计费表达式 | 改后自动失效定价缓存，需按 `pkg/billingexpr/expr.md` 规范操作 |

> **原则**：V1 利润优化只动 Cost 侧；Revenue 侧调整（调价、分组倍率）是独立的商业决策，即便将来由 sidecar 建议驱动，也应**人审后执行**，并纳入实验体系验证（此时护栏指标需增加"请求量/流失率"防价格反弹）。

---

## 4. 数据面全景：信号采集与质量度量

### 4.1 质量信号（ClickHouse logs 只读聚合）

基础信号（`GROUP BY channel_id, model_name, group, is_stream`）：

| 信号 | 来源字段 | 备注 |
|---|---|---|
| 成功率 | `countIf(type=2)` vs `countIf(type=5)` | **前提：`ERROR_LOG_ENABLED=true`（默认 false，需部署时开启）** |
| 延迟 | `quantile(use_time)` | 整秒粒度，短请求分辨力有限 |
| **首字节延迟** | `JSONExtractFloat(other,'frt')` | **毫秒级**，比 `use_time` 精确 1000 倍，流式请求的核心体验指标 |
| 流中断 | `JSONExtractRaw(other,'stream_status')` | 流式体验的隐藏杀手：HTTP 200 但流中途断 |
| 缓存命中率 | `JSONExtractInt(other,'cache_tokens') / sum(prompt_tokens)` | 成本相关性极强的补充维度 |
| 重试链 | `JSONExtractRaw(other,'admin_info','use_channel')` | 端到端体验归因（一次请求试了几个渠道） |
| 用量结构 | `quota`, `prompt/completion_tokens` | 北极星分母、单位成本口径 |

**对 cost-routing-design §4.1 质量分 Q 的升级建议**：V1.5 起把延迟维度从 `use_time`（秒）升级为 `other.frt`（毫秒）计算流式首字 P95——`logging-reference.md` §11.3 已证明该字段可通过 ClickHouse `JSONExtract` 直接获得，无需任何 new-api 改动。

### 4.2 成本信号（自建 `channel_cost` 表）

new-api 不存真实上游成本（售价 ≠ 成本，cost-routing-design §3.2），sidecar 自维护：

```
PRIMARY KEY (channel_id, model_name)
cost_per_1k_tokens / cost_per_request / cost_per_second   -- 按计费维度
```

- V1：人工录入 + 定期核对
- V2：`Channel.Balance` 差分自动校准（前提：`CHANNEL_UPDATE_FREQUENCY` 开启且受管渠道以单 Key 为主——多 Key/Azure 渠道被 `updateAllChannelsBalance` 跳过）

### 4.3 采集纪律（ClickHouse 性能边界）

- 一切查询**必须带 `created_at` 范围**（无二级索引，非时间过滤 = 全表扫描）
- `group` 是保留字，反引号包裹
- `id` 恒为 0，不能做游标分页
- 长期留存靠 TTL（`LOG_SQL_CLICKHOUSE_TTL_DAYS`），不做高频 DELETE

---

## 5. 质量与体验保障体系（红线）

这是"不牺牲用户质量"的可执行定义，分四道防线：

### 5.1 算法层（防止优化器跑偏）

| 机制 | 作用 | 参数 |
|---|---|---|
| **λ 权衡** | `Score = λ·Q + (1-λ)·P`，λ 可按 group 覆盖（VIP 组 λ=0.7 偏质量） | `scoring.lambda`, `group_overrides` |
| **贝叶斯平滑** | 先验 (α=5, β=5)，新渠道不被"0 失败=100% 成功"骗，也不被一棒打死 | `bayes_prior` |
| **温度映射** | `weight = exp(score/T)`，T=0.3 默认；T 控制集中度，防"赢者通吃" | `routing.temperature` |
| **探索配额** | 新/低样本渠道固定 5% 流量，受控曝光 | `explore_ratio` |
| **min_weight=1** | 任何渠道不被完全排除，保留兜底 | 硬性校验 |

### 5.2 熔断层（快速故障反应）

- 短窗口（3 分钟）错误率超阈值（50%）→ weight 临时乘 0.1，不等下一评估周期
- 与 new-api `AutoBan` 互补而非对抗：渠道被自动禁用是信号不是敌人

### 5.3 实验护栏层（策略变更的否决线）

每次策略调整必须通过 switchback 实验验证（experiment-foundation §5）：

| 指标 | 方向 | 判定 |
|---|---|---|
| 北极星：单位真实成本 | 下降 | 显著改善 + 护栏全绿 → 采纳 |
| 护栏：成功率 | 不可降 | p<0.05 下降 → **否决** |
| 护栏：P95 延迟（按 is_stream 分层） | 不可升 | p<0.05 上升 → **否决** |
| 护栏：单位 quota 消耗 | 不显著变化 | 验证"用户账单不变"承诺 |

统计纪律：延迟/成本用 Bootstrap（禁 t 检验），多指标 BH 校正，SRM 检测（p<0.001 判废），A vs A 回归自检。

### 5.4 故障隔离层（sidecar 自身不成为风险）

- sidecar 挂掉 → new-api 按上次 weight 正常路由，服务不中断
- writer 失败重试 + 熔断，写回失败不影响主链路
- 实验模块 panic 不影响 scoring/writer
- abort 实验必须恢复基线策略，不允许停在实验性 weight 上

---

## 6. 利润最大化的四层杠杆

按"投入产出比 + 风险"排序，从结构到动态：

### 杠杆一：渠道结构治理（一次投入，永久收益）

**一渠道一池名**（已采纳，cost-routing-design §13.8/§19.3）：

- 主流量 model（Top 5，~80% 成本）→ 拆分为"一渠道一 model"，性价比分数 1:1 映射 weight，零信息损失
- 长尾 model → 保持一渠道多 model，流量加权综合分
- 统一打 `cost-router` tag 划定受管范围

**Priority 分层语义化**（人工设定，sidecar 不碰）：

```
priority 高层 = 质量兜底层（官方直连，贵但稳）——平时少量承接 + 全部降级承接
priority 同层 = 性价比竞争层（受管渠道，sidecar 优化区）
```

受管渠道**必须在同一 priority 层**，否则 weight 无竞争意义（跨层是降级顺序，不是竞争）。

### 杠杆二：三层路由体系（事前分层 + 事后优化）

cost-routing-design §19.5 的三层体系，全部零代码：

```
① Group      → 用户分层（vip 组 λ=0.7 偏质量 / default 组 λ=0.3 偏成本）
② 池名/model  → 任务与质量分层（gpt-4o-premium / gpt-4o-standard 两个池，
                渠道 ModelMapping 把池名映射回真实上游模型名）
③ weight     → 池内渠道优选（sidecar 动态调参）
```

**池名是隐藏的利润杠杆**：premium 池与 standard 池可以挂**不同成本档位的渠道**，配合 `Pricing` 差异化定价（Revenue 侧，V2 评估），实现"同一个 gpt-4o，对价格敏感用户走便宜池，对质量敏感用户走稳定池"。V1 不动定价，只做池化结构。

### 杠杆三：性价比动态路由（sidecar 核心闭环）

每 5 分钟：ClickHouse 质量聚合 + channel_cost 成本 → λ 加权分数 → 温度映射 → diff → 逐渠道 PUT weight。

关键执行细节（§16 契约）：

- PAT 认证（**不是 API Key**），用户 Role ≥ admin + Casbin channel 读写
- 请求体只含 `id + weight`，**绝不携带 `status`**（否则 `invalid params`）
- 写回后回读校验，防"写了没生效"

### 杠杆四：质量信号升级与算法演进（V2+）

| 演进项 | 依据 | 触发条件 |
|---|---|---|
| 延迟分升级为 `other.frt` 毫秒级 | logging-reference §11.3 | V1.5，采集层小改 |
| 缓存命中率纳入成本分（cache 命中 = 上游成本省） | `cache_tokens` 可提取 | 亲和性开启或渠道间 cache 差异显著时 |
| 流中断率纳入质量分 | `stream_status` 可提取 | V1.5 |
| 在线 bandit（Thompson Sampling）替代温度映射+探索配额 | cost-routing-design §10 | 显式规则触达天花板（实验证明） |
| Balance 差分自动校准成本表 | experiment-foundation §13.1 | `CHANNEL_UPDATE_FREQUENCY` 确认开启 |
| 毛利定价联动（售价-成本差最大化） | `runtime-config-api.md` 售价热更 | 商业决策，人审 + 实验护栏（加流失率护栏） |

---

## 7. 实验与归因闭环

**为什么必须有它**：没有测量就没有优化。前后对比无法分离"策略贡献"与"上游恰好降价"，一次坏策略可能悄悄牺牲成功率而长期不被察觉。

**范式**：switchback 时间片交替（用户级 A/B 被渠道级 weight 粒度堵死，experiment-foundation §3）。

核心参数：30 分钟片 / 5 分钟 burn-in / ≥24 对（覆盖日周期）/ 推荐 168 对（覆盖周周期）/ 区块随机 AB 顺序 / 按 `created_at` 归因。

**实验计划（建议顺序）**：

| # | 实验 | 目的 |
|---|---|---|
| 0 | A vs A 自检 | 验证统计引擎假阳性率 |
| 1 | 明显差策略（全导最贵渠道） | 验证能检出已知差异 |
| 2 | λ=0.5 vs λ=0.7 | 找质量-成本权衡点 |
| 3 | T=0.3 vs T=0.1 | 找集中度-探索平衡点 |
| 4 | 熔断开 vs 关 | 验证快速故障反应的净值 |
| 5 | frt 信号升级前后 | 验证信号升级的收益 |

**安全约束**：同一时刻一个 running 实验；实验期禁止人工改受管渠道 weight；abort 恢复基线；MDE（最小可检出效应）在实验前算出。

---

## 8. 前提条件与部署检查清单

上线前逐项确认，任何一项缺失都会破坏方案的数据基础或执行链路：

| # | 检查项 | 状态 | 影响 |
|---|---|---|---|
| 1 | `LogConsumeEnabled=true`（运行时配置） | ✅ 已确认 | type=2 消费日志，全部成本/质量信号的基础 |
| 2 | `ERROR_LOG_ENABLED=true`（**环境变量，需重启生效**） | ⚠️ **默认 false，必须显式开启** | 没有 type=5 就没有成功率分母，质量分 Q 残废 |
| 3 | `LOG_SQL_DSN` 指向 ClickHouse + TTL 设置 | 待确认 | 分析性能与留存；MySQL 也能跑但聚合性能差 |
| 4 | 管理员 PAT（`User.AccessToken`）+ Role≥admin + Casbin channel 读写 | 待配置 | sidecar 写回的认证三要素 |
| 5 | 受管渠道统一 `cost-router` tag + 同 priority 层 | 待执行 | 白名单边界 + weight 竞争前提 |
| 6 | 主流量 model 完成一渠道一 model 拆分 | 待执行 | per-model 精确控制 |
| 7 | `channel_cost` 表完成录入 | 待执行 | 价格分 P 的唯一来源 |
| 8 | `CHANNEL_UPDATE_FREQUENCY` 是否开启 | ⚠️ 待确认（阻塞北极星口径） | 决定成本口径是 balance 差分还是 quota 代理（后者须在报告中显式标注） |
| 9 | 多 Key / Azure 渠道占比 | ⚠️ 待确认 | 占比高则 balance 差分覆盖度不足 |
| 10 | 渠道亲和性显式关闭（`PUT /api/option/` 写 `channel_affinity_setting.enabled=false`） | ⚠️ **代码默认 `Enabled: true`**（源码复核更正，见 `profit-max-verification.md` §3.1） | 不关闭则 weight 优化仅对亲和未命中流量生效 |
| 11 | 各 `(group, model)` 日请求量 | 待统计 | 决定实验 MDE 与片长 |
| 12 | 多节点部署时知悉 60s option 同步 / 秒级 channel 缓存最终一致 | 知悉项 | weight 写库后秒级生效，无阻塞 |

---

## 9. 实施路线图

```
Phase 0  数据与前提（1 周）
  ├─ 开启 ERROR_LOG_ENABLED（重启）+ 确认 ClickHouse/TTL
  ├─ 核实并显式关闭渠道亲和性（channel_affinity_setting.enabled，代码默认 true）
  ├─ 配置 PAT + Casbin；channel_cost 表建表并录入
  └─ 统计各 (group,model) 流量，估算 MDE

Phase 1  渠道结构治理（1-2 周，与 Phase 0 并行）
  ├─ 主流量 model 拆分为一渠道一 model，统一打 tag
  ├─ Priority 分层语义化（兜底层 + 竞争层）
  └─ （可选）池名规划：premium / standard 双池 + ModelMapping

Phase 2  sidecar 灰度（2 周）
  ├─ cost-router 以 -once 模式跑通三步：CH 聚合 → 认证 → 写回
  ├─ shadow 模式上线：只算 weight 不写回，人工比对评估日志
  └─ 开启写回，保守参数（λ=0.5, T=0.5, explore=0.05, 熔断开）

Phase 3  实验闭环（3-4 周）
  ├─ M1-M5：实验基座（表结构/调度器/分析引擎/报告/自检）
  ├─ A vs A + 已知差异检出，统计引擎验收
  └─ 首个真实实验（λ 寻优），产出首份可信报告

Phase 4  参数铺开与信号升级（持续）
  ├─ 按组覆盖 λ（vip/default 差异化）
  ├─ frt 毫秒信号、stream_status、cache_tokens 纳入打分
  ├─ 探索配额→熔断→温度 的参数逐项实验寻优
  └─ （评估）balance 差分成本自校准；（远期）bandit / 定价联动
```

**止损规则**：任一 Phase 发现护栏退化或 SRM 异常，回退上一稳定配置（基线 weight 快照在 sidecar 本地留存）。

---

## 10. 风险与边界

| 风险 | 等级 | 缓解 |
|---|---|---|
| weight 是概率性而非确定性，无法 100% 指定渠道 | 结构性 | 接受；确定性路由需改代码，违反红线。池名路由可补足"确定性选池" |
| 一次 PUT = 一次全量缓存重建，渠道多时写回风暴 | 中 | diff 阈值 + 限频 + 错峰；100 渠道稳态下实际变更 ≪ 总数 |
| 多节点下缓存最终一致窗口 | 低 | 秒级；实验用 burn-in 覆盖 |
| sidecar 与 AutoBan 竞争（自动禁用打乱实验） | 中 | SRM 检测捕获；AutoBan 事件纳入片有效性判定 |
| 成本表失真（上游调价未同步） | 高 | 定期人工核对；V2 balance 差分校准；成本突变有日度对账报表 |
| 售价侧误操作（Revenue 杠杆） | 高 | V1 冻结；将来人审 + 实验护栏（流失率） |
| switchback 样本不足（流量小的池） | 中 | MDE 前置计算；小流量池聚合到更粗粒度或延长周期 |
| sidecar 自身故障 | 低 | 旁路设计，挂掉不中断；writer 熔断 |

**能力边界声明**（cost-routing-design §17）：本方案是**事后反馈的全局参数优化器**，不是请求级路由器。"这个用户是大客户→走高质量渠道"这类请求级决策，V1 通过事前 Group/池名分层近似实现；真正的请求级动态路由需要改 new-api 代码，超出红线。

---

## 11. 关键决策清单

以下决策已由前置文档确认或待拍板：

| # | 决策 | 状态 |
|---|---|---|
| 1 | 零侵入 sidecar（不改 new-api 代码） | ✅ 已定 |
| 2 | 一渠道一 model 拆分（主流量 model） | ✅ 已定 |
| 3 | 渠道亲和性显式关闭，weight 全量生效 | ⚠️ 待核实（代码默认开启，需部署显式关闭） |
| 4 | switchback 为主实验范式 | ✅ 已定 |
| 5 | V1 价格分 P 用真实成本，不含毛利 | ✅ 已定（毛利属 Revenue 侧，V2 评估） |
| 6 | λ 按 group 覆盖（vip=0.7 / default=0.3） | ✅ 建议已定，数值待实验校准 |
| 7 | `ERROR_LOG_ENABLED` 开启 | ⏳ 待执行（本方案新增的阻塞项） |
| 8 | `CHANNEL_UPDATE_FREQUENCY`（北极星口径） | ⏳ 待确认 |
| 9 | 多 Key / Azure 渠道占比 | ⏳ 待统计 |
| 10 | 池名双池（premium/standard）是否 V1 就做 | ⏳ 待拍板（可 V2 再做，不阻塞主线） |
| 11 | 延迟信号升级为 `other.frt` | ⏳ 建议 V1.5 采纳（本方案新增） |
| 12 | Gateway 前置代理 | ❌ 暂不引入（new-api 原生 Group+池名已覆盖主要需求，Gateway 会把旁路变关键路径） |

---

## 附：文档关系

```
runtime-config-api.md ─────► 控制面清单（§3 本方案）
        │                      支撑：weight / 协同杠杆 / 扩展杠杆
        ▼
cost-routing-design.md ───► 路由闭环与结构治理（§2/§6 杠杆一二三）
        ▼
logging-reference.md ─────► 数据信号与采集纪律（§4），frt 信号升级建议
        ▼
experiment-foundation.md ─► 验证闭环与护栏（§5/§7），前提清单合并（§8）
        ▼
本方案（profit-max-master-plan.md）── 总纲：目标函数 + 四层杠杆 + 路线图
```
