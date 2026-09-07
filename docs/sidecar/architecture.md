# new-api 架构分析

> 本文档基于对当前代码库（Go 后端 + React 前端）的深度阅读整理而成，记录整体架构设计、核心组件依赖与数据流、关键技术选型、架构优势与潜在瓶颈，以及可改进的架构优化方向。
>
> 生成时间：2026-08-29。代码随项目演进，如与最新代码不一致，请以代码为准。

## 目录

- [1. 项目概览](#1-项目概览)
- [2. 分层结构与模块划分](#2-分层结构与模块划分)
- [3. 核心组件依赖关系与数据流](#3-核心组件依赖关系与数据流)
- [4. 关键技术选型及理由](#4-关键技术选型及理由)
- [5. 架构优势](#5-架构优势)
- [6. 潜在瓶颈与架构问题](#6-潜在瓶颈与架构问题)
- [7. 扩展性与可维护性评估](#7-扩展性与可维护性评估)
- [8. 与常见最佳实践的对比](#8-与常见最佳实践的对比)
- [9. 可改进的架构优化方向](#9-可改进的架构优化方向)
- [10. 关键代码位置索引](#10-关键代码位置索引)

---

## 1. 项目概览

new-api 是一个基于 Go 构建的 AI API 网关/代理，将 40+ 上游 AI 提供方（OpenAI、Claude、Gemini、Azure、AWS Bedrock 等）聚合在统一 API 之后，并附带用户管理、计费、限流与管理后台。

技术栈：Go 1.25.1 + Gin + GORM v2；React 19 + TypeScript + Rsbuild + TanStack + Base UI + Tailwind CSS。

## 2. 分层结构与模块划分

项目采用经典的 **Router → Controller → Service → Model** 分层，外加一个高度独立的 **Relay（中继/适配）层** 与一个独立 Go module **relaykit（协议转换层）**。

| 层 | 目录 | 职责 |
|---|---|---|
| 入口编排 | `main.go` | 资源初始化、后台任务启动、HTTP Server 组装 |
| 路由层 | `router/` | 按功能域拆成 8 个文件（api/relay/channel/video/web/dashboard/authz） |
| 横切关注点 | `middleware/` | 鉴权、限流、CORS、分发（渠道选择）、日志、i18n |
| 控制器层 | `controller/` | 请求处理，`relay.go` 为核心入口 |
| 业务层 | `service/` | 渠道选择、计费、token 计数、HTTP client、任务轮询、授权 |
| 数据层 | `model/` | GORM 数据模型 + 内存渠道缓存 |
| 中继/适配层 | `relay/` | relay handler + 40+ 上游 provider 适配器 |
| 协议转换层 | `relaykit/` | **独立 Go module**：跨协议 DTO 转换（OpenAI/Claude/Gemini/Responses） |
| 配置层 | `setting/` | 倍率、模型、运营、系统、性能等配置（含 DB option 热更新） |
| 工具层 | `common/` | JSON、crypto、Redis、限流、quota 数学（溢出防护） |
| 内部包 | `pkg/` | `billingexpr`（计费表达式）、`cachex`、`ionet`、`perf_metrics` |
| 前端 | `web/` | React 19 + TS + Rsbuild + TanStack Router |

分层边界整体清晰，尤其是 `relaykit` 的独立拆分是架构上的一个亮点。

## 3. 核心组件依赖关系与数据流

### 3.1 依赖关系

```
main.go ──► router ──► controller ──► service ──► model ──► common/constant
                │            │            │
                ▼            ▼            ▼
            middleware    relay        relaykit（独立，不依赖主模块）
                              │
                              ▼
                        relay/channel（40+ adaptor）
```

关键点与耦合实况：

1. **`relaykit` 完全解耦**：只做协议数据建模与语义转换，不包含 HTTP 服务、上游请求发送、渠道调度、鉴权、计费或数据库逻辑（见 `relaykit/README.md`）。`go.mod` 通过 `replace => ./relaykit` 引入，要求 `GOWORK=off go build ./...` 独立可构建。

2. **`service ↔ relay` 存在循环依赖，用工厂注入打破**：`main.go` 中显式注入 `service.GetTaskAdaptorFunc`，将 `relay.GetTaskAdaptor` 包装成 `service.TaskPollingAdaptor` 工厂。这避免了 import cycle，但也说明模块边界本可更清晰。

3. **`relay/channel` 反向依赖 `service` 与 `middleware`**：适配器在 `DoRequest` 时调用 `service.GetHttpClientWithProxySettings`（`relay/channel/api_request.go`）；渠道选择失败时 `controller` 调用 `middleware.SetupContextForSelectedChannel`。relay 层并非完全被单向依赖。

4. **`service` 大量函数接收 `*gin.Context`**：业务逻辑与 Web 框架深度耦合（见 6.5）。

### 3.2 数据流（一次 Chat 请求的完整生命周期）

1. **路由 + 中间件链**（`router/relay-router.go`）：
   `CORS → Decompress → BodyStorageCleanup → Stats → RouteTag → TokenAuth → SystemPerformanceCheck → ModelRequestRateLimit → Distribute`。

2. **渠道选择**（`middleware/distributor.go`）：
   - 解析 `model`（用 `gjson` 从 JSON/form/multipart 中读取，避免完整反序列化）
   - 优先查**渠道亲和性缓存**（`GetPreferredChannelByAffinity`），命中则复用
   - 否则 `service.CacheGetRandomSatisfiedChannel` → `model.GetRandomSatisfiedChannel`，基于内存缓存做**优先级分层 + 权重加权随机**选择
   - 最后 `SetupContextForSelectedChannel` 把渠道信息写入 `gin.Context`（20+ 个 context key）

3. **中继执行**（`controller/relay.go` 的 `Relay()`）：
   ```
   GetAndValidateRequest → GenRelayInfo → 敏感词检查 → EstimateRequestToken
   → ModelPriceHelper（算价） → PreConsumeBilling（预扣费）
   → 重试循环 { getChannel → relayHandler → adaptor.DoRequest/DoResponse }
   → PostConsumeQuota / SettleBilling（结算差额） → 写日志
   ```
   失败路径：`Refund` 退款 + `processChannelError`（自动禁用渠道、记录错误日志）。

4. **适配器执行**（`relay/compatible_handler.go` 的 `TextHelper`）：
   ```
   adaptor.ConvertOpenAIRequest（协议转换）→ RemoveDisabledFields → ParamOverride
   → DoApiRequest（构造上游请求 + Header Override）→ DoResponse（流式/非流式转换）
   → PostTextConsumeQuota / PostAudioConsumeQuota（结算）
   ```

### 3.3 计费数据流（安全不变量落地）

本项目架构中工程化最严谨的部分，形成一条完整的计费安全链：

- 所有用户可控的数量（图片 `n`、视频 `duration`、`max_tokens`）在请求校验阶段用常量上界拦截
- 所有 quota 换算集中到 `common/quota_math.go`（`QuotaFromFloat`/`QuotaRound`/`QuotaFromDecimal`），禁止裸 `int()` cast
- 溢出/钳制通过 `*Checked` 变体捕获 `*common.QuotaClamp`，下沉到日志 `other.admin_info.quota_saturation` 供审计
- `types.PriceData.AddOtherRatio` 拒绝非正/NaN/+Inf 倍率
- 预扣费与结算对称：超饱和预扣必须失败而非回绕

这套设计对"AI 网关最容易出账务事故"的环节做了纵深防御。

## 4. 关键技术选型及理由

| 选型 | 用途 | 理由/评价 |
|---|---|---|
| Go 1.25.1 + Gin | 后端 | Gin 生态成熟、中间件机制契合网关场景；gzip 会破坏 SSE，故在 relay 路由上有意禁用 |
| GORM v2 | ORM | 三库兼容（SQLite/MySQL/PostgreSQL）+ ClickHouse 日志库独立；`model/main.go` 大量 dialect 分支 |
| 内存缓存 + Redis | 渠道缓存 | 渠道选择走内存 `model/channel_cache.go`（读锁 + 全量 map），Redis 兜底多节点 |
| Casbin v2 | 授权 | `service/authz/` 封装成 RBAC + 资源级权限，支持策略周期同步（多 master 传播） |
| JWT + WebAuthn + OAuth | 认证 | 覆盖 passkey、2FA、GitHub/Discord/OIDC/自定义 OAuth |
| relaykit 独立 module | 协议转换 | 4 协议 × 双向转换，golden tests 锁定输出，`Quality`/`Steps` 可审计 |
| `expr-lang/expr` + 自定义 `pkg/billingexpr` | 计费表达式 | 动态定价引擎，独立文档 `pkg/billingexpr/expr.md`，有版本化设计 |
| gopool（bytedance） | 协程池 | 避免流式请求海量 goroutine 泄漏 |
| Pyroscope + pprof | 可观测 | 持续 profiling |
| 前端 React 19 + Rsbuild + TanStack Router/Query/Table + Base UI + Tailwind v4 + zustand + zod | 前端 | 现代、类型安全、文件路由；Bun 作为包管理器 |

## 5. 架构优势

1. **清晰的领域分层**：router/controller/service/model 边界明确，`relay` 与业务分层隔离。
2. **relaykit 协议层独立化**：防腐层实践——协议转换与宿主解耦、可独立构建测试、可被其他网关复用。
3. **渠道选择高性能**：内存缓存 + 优先级 + 加权随机，热路径零 DB 查询；`group2model2channels` 预排序。
4. **计费安全不变量体系**：溢出防护、钳制审计、预扣/结算对称，是账务正确性的强保障。
5. **多数据库兼容的工程纪律**：`commonGroupCol`/`commonKeyCol`/`lockForUpdate` 等抽象 + 大量迁移测试，规避了 GORM v2 的 `FOR UPDATE` 静默失效等坑。
6. **完整的可观测性与运营能力**：RequestId 贯穿、自动禁用/启用渠道、跨分组 auto 重试、渠道亲和性、系统任务 runner（DB 租约去重）。
7. **前后端 i18n 全覆盖**（后端 go-i18n，前端 i18next 8 语言）。

## 6. 潜在瓶颈与架构问题

### 6.1 接口隔离原则（ISP）违反 —— Adaptor 接口过宽

`relay/channel/adapter.go` 的 `Adaptor` 接口包含 12 个方法（`Init`、`GetRequestURL`、`SetupRequestHeader`、`ConvertOpenAIRequest`、`ConvertRerankRequest`、`ConvertEmbeddingRequest`、`ConvertAudioRequest`、`ConvertImageRequest`、`ConvertOpenAIResponsesRequest`、`DoRequest`、`DoResponse`、`GetModelList`、`GetChannelName`、`ConvertClaudeRequest`、`ConvertGeminiRequest`）。

这意味着只支持文本对话的 provider 也必须实现 `ConvertRerankRequest`/`ConvertImageRequest`/`ConvertAudioRequest` 等无关方法（通常返回 `nil, error`）。**40+ 个 provider 每个都背负全套方法**，新增 provider 心智负担高，且无法通过编译期表达"该 provider 真正支持的能力"。

已有雏形：`OpenAIVideoConverter` 接口证明项目已意识到"可选能力用独立接口 + 类型断言"的方向，但尚未推广到主 Adaptor。

### 6.2 开闭原则（OCP）不足 —— 大 switch 工厂

`relay/relay_adaptor.go` 的 `GetAdaptor` 是 40+ case 的 switch，`GetTaskAdaptor` 也是 switch。每新增一个 provider 需要：① 加 `constant.ChannelType` 常量；② 加 `relay/channel/xxx` 目录；③ 改 `GetAdaptor`；④ 改 `ChannelBaseURLs`/`ChannelTypeNames`；⑤ 前端下拉列表。分散在多处的修改违反 OCP，易漏改。注册表模式（`map[int]AdaptorFactory` + `init()` 注册）是更优解。

### 6.3 gin.Context 滥用 —— 类型安全缺失

`middleware/distributor.go` 的 `SetupContextForSelectedChannel` 把渠道信息拆成 20+ 个松散 context key，下游通过 `common.GetContextKeyInt/String/Bool` 取值，遍布类型断言。代价：

- 无编译期类型检查，key 拼写错误、类型不匹配只能运行时发现
- 数据流难以静态追踪（谁 set 了哪个 key，谁 get）
- `RelayInfo` 又从 context 反查这些值（`genBaseRelayInfo` 读取 10+ 个 context key），形成"context → 结构体"的二次拷贝

### 6.4 RelayInfo 上帝对象

`relay/common/relay_info.go` 的 `RelayInfo` 内嵌 6 个 struct + 80+ 字段，同时承载：请求协议状态、渠道元数据、用户/Token 身份、计费会话、流式状态、任务状态、转换链。任何 relay handler 都要拿到整个对象，职责边界模糊。

### 6.5 service 层与 gin.Context 强耦合

`service/channel_select.go`、`service/billing.go` 等大量函数签名为 `func(..., c *gin.Context, ...)`，业务逻辑无法脱离 Web 框架复用，单元测试必须构造 `gin.Context`，加重测试成本，也模糊了 controller/service 的边界。

### 6.6 渠道内存缓存全量重建

`model/channel_cache.go` 的 `SyncChannelCache` 周期性全量 `DB.Find(&channels)` + `DB.Find(&abilities)` 重建整个 `group2model2channels` 映射：

- 无增量更新，渠道规模大时每次全量加载 + 重排序成本高
- 多节点部署下每节点各自全量同步，DB 读放大
- 虽有 `CacheUpdateChannel` 做单点更新，但整体仍以"定期全量刷新"兜底一致性

### 6.7 全局可变状态

`common` 包存在大量包级全局变量（`MemoryCacheEnabled`、`DebugEnabled`、`RedisEnabled`、`BatchUpdateEnabled` 等），`model` 包有全局 `DB`/`LOG_DB`。运行中由 `main.go` 直接改写。这导致：

- 并发读写靠约定而非机制保护
- 难以做隔离测试、难以构造不同配置的实例
- 隐含的初始化顺序依赖（`main.go` 的顺序决定正确性）

## 7. 扩展性与可维护性评估

| 维度 | 评价 | 说明 |
|---|---|---|
| 新增 provider | ⚠️ 中 | 需改工厂 switch + 常量 + 前端，但 Adaptor 模板化后可复制 |
| 新增协议格式 | ✅ 高 | relaykit 转换矩阵已抽象，加协议只需加 DTO + 转换器 |
| 水平扩展 | ✅ 高 | 无状态 + Redis + DB 租约 + 主从节点区分迁移 |
| 计费扩展 | ✅ 高 | `billingexpr` 表达式引擎，定价规则数据驱动 |
| 前端扩展 | ✅ 高 | TanStack Router 文件路由 + feature 目录化 |
| 可测试性 | ⚠️ 中 | 有大量 `*_test.go` 且质量要求高（require/assert/golden），但 gin.Context 耦合抬高了单测成本 |
| 可维护性 | ⚠️ 中 | 分层清晰，但 Adaptor 接口过宽 + context 滥用 + RelayInfo 上帝对象削弱局部可读性 |

## 8. 与常见最佳实践的对比

| 实践 | 项目现状 | 差距 |
|---|---|---|
| 分层架构 | ✅ 清晰 | — |
| 依赖倒置（DIP） | ⚠️ 有接口但过宽 | Adaptor 接口应拆分 |
| 接口隔离（ISP） | ❌ 违反 | 12 方法单接口 |
| 开闭原则（OCP） | ⚠️ 部分 | 工厂 switch 需改 |
| 单一职责（SRP） | ⚠️ 混合 | relaykit 是正面，RelayInfo 是反面 |
| 防腐层/模块化 | ✅ 优秀 | relaykit 独立 module |
| 防御式编程（账务） | ✅ 优秀 | quota_math 安全链 |
| 可观测性 | ✅ 良好 | RequestId + profiling + metrics |
| 配置管理 | ✅ 良好 | 分包 + DB option 热更新 |

## 9. 可改进的架构优化方向

按优先级排序：

1. **拆分 Adaptor 接口（高收益）**：将 12 方法的 `Adaptor` 拆成小接口（`RequestConverter`、`ResponseConverter`、`URIBuilder`、`HeaderSetter`），用组合 + 类型断言选择能力，参照已有的 `OpenAIVideoConverter` 模式。可显著降低新增 provider 成本，并让能力矩阵编译期可见。

2. **工厂改注册表（高收益）**：用 `var adaptors = map[int]func() channel.Adaptor{}` + `init()` 自注册替代 `GetAdaptor` 的大 switch，新增 provider 只增文件不改工厂，消除多处改动的遗漏风险。

3. **消除 gin.Context 滥用（中高收益，长期）**：引入类型化的请求上下文（如 `RelayContext` struct），在 `Distribute` 阶段一次性构建，替代 20+ 个松散 context key；`service` 层签名从 `*gin.Context` 改为显式参数或 context.Context + 参数对象。

4. **瘦身 RelayInfo（中收益）**：按阶段拆分——`RequestContext`（协议状态）、`BillingContext`（计费）、`ChannelContext`（渠道），避免一个对象贯穿全流程。

5. **渠道缓存增量化（中收益）**：基于 DB 变更事件（或 Redis pub/sub）做增量失效，替代定期全量重建；配合 `CacheUpdateChannel` 已有路径收敛一致性。

6. **收敛全局可变状态（中收益）**：将 `common` 的配置类全局变量收敛到不可变 `Config` 结构体（启动时构建、运行期只读），通过参数/依赖注入传递。

7. **明确 relay/service 模块边界（长期）**：当前 `service ↔ relay` 靠 `GetTaskAdaptorFunc` 工厂注入解耦，可进一步把任务平台抽象下沉到 relaykit 或独立接口层，让依赖方向单向化。

## 10. 关键代码位置索引

| 关注点 | 位置 |
|---|---|
| 启动编排 | `main.go` |
| 路由注册 | `router/main.go`、`router/api-router.go`、`router/relay-router.go` |
| 中继主流程 | `controller/relay.go` |
| 文本中继 | `relay/compatible_handler.go` |
| 适配器接口 | `relay/channel/adapter.go` |
| 适配器工厂 | `relay/relay_adaptor.go` |
| 渠道分发中间件 | `middleware/distributor.go` |
| 渠道内存缓存 | `model/channel_cache.go` |
| 渠道随机选择 | `model/channel_cache.go`（`GetRandomSatisfiedChannel`） |
| RelayInfo | `relay/common/relay_info.go` |
| 渠道选择业务 | `service/channel_select.go` |
| 计费业务 | `service/billing.go` |
| DB 初始化/迁移 | `model/main.go` |
| 协议转换模块 | `relaykit/` |
| 计费表达式引擎 | `pkg/billingexpr/`（设计文档 `expr.md`） |
| quota 安全数学 | `common/quota_math.go` |
