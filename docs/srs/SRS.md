# 统一 AI 模型中转站系统软件需求规格说明书（SRS）

| 项目 | 内容 |
|---|---|
| 文档版本 | v1.0（UAT 验收稿） |
| 系统定位 | New API（对外网关层）与 LiteLLM（内部路由与模型编排层）融合的完整中转站系统 |
| 生成方式 | 反向生成（依据现有实现）+ 本次确认的增强需求 |
| 适用范围 | UAT 用户验收测试 |
| **文档状态** | ✅ **已冻结 · UAT 需求基线**（**v1.1**，2026-09-06）——冻结后变更须走变更单并升版本<br>**v1.1 例外补充**：§1.2.3 增补「策略作用域与优先级」并指向附录 §9.2（业务方批准的例外，无功能变更） |
| **基线版本锚点** | new-api `v1.0.0-rc.30` + LiteLLM `v1.99.1`——全文所有 `file:line` 引用以此为准，任一升级后需复核行号（§8.1） |

> 说明：本 SRS 以「反向生成」方式贴合现有实现。原确认的「审计日志保留策略」「敏感操作审批流」两项需开发 new-api 功能，与零代码约束冲突，已**移出本轮 UAT 范围**、降级为后续迭代（详见 §1.1 范围外与下方决策表）。
> **零代码约束定义**：除**策略计算 sidecar（Go）**与**策略执行插件（Python）**这两处新增代码外，不修改 new-api 与 LiteLLM 产品源码；其余全部通过配置（config.yaml / env / DB-config）、部署清单与数据变更完成（详见 §1.2.6）。

## 已确认的关键决策

| 确认项 | 结论 | 依据 |
|---|---|---|
| 租户体系 | 以**用户组 `Group`** 为唯一隔离单元，**不引入独立 tenant 实体** | new-api 无 tenant 后端实体，仅 i18n 文案出现；`User/Token/Channel/Ability` 均通过 `Group` 字段对齐 |
| 计费单位 | **按 token + 按请求**（按 token 计费，可叠加每次调用固定费用） | 现有 `ModelPriceHelper`（按 token）与 `ModelPriceHelperPerCall`（按次）并存 |
| 审计/日志保留 | **可配置保留期**（管理员设置，到期归档或清理） | 【移出本轮 UAT】需开发，降级为后续迭代 |
| 管理员审批流程 | **敏感操作需审批**（充值/提额/供应商变更等） | 【移出本轮 UAT】需开发，降级为后续迭代 |
| 分组 → LiteLLM 模型映射实现 | **零代码路径**（`Channel.ModelMapping` + 分组隔离渠道）；新增代码仅限策略计算 sidecar 与策略执行插件（见下条） | 源码核实 **C7** + 实测；详见 §1.2.4 |
| 映射独占性 | **一组一映射，严格独占**——一个 LiteLLM Model 名只能被一个组引用 | 业务决策（原 A5）；已落入 BR-5 |
| LiteLLM budget / RPM 参与计费 | **不参与**——New API 是配额与计费的唯一权威，LiteLLM 侧限制仅作二次保护 | 业务决策（原 A6）；已落入 BR-11 |
| **代码产物边界** | **仅两处新增代码**：① 策略计算 sidecar（**Go**，独立进程，查历史数据产出规则快照）；② 策略执行插件（**Python**，受 LiteLLM 限制，读快照过滤候选）。其余一律零代码/配置化 | 架构决策；详见 **§1.2.6**，已落入 BR-16 / BR-17 |

> ✅ **已决策（移出本轮 UAT）**：「审计/日志保留」（BR-7 / AC-21）与「管理员审批流程」（BR-8 / AC-22 / US-A8）需开发 new-api 功能才能满足，与「除插件外零代码」约束冲突。二者已**移出本轮 UAT 范围**、降级为后续迭代——**本轮验收不覆盖此两项**，文档保留其需求描述仅供后续迭代参考。

---

## 1. 系统概述

### 1.1 目标与范围

本系统是统一 AI 模型中转站：**New API 作为对外网关层**，负责鉴权、密钥/配额/计费、用户与管理员 WebUI、请求分发；**LiteLLM 作为内部路由与模型编排层**，负责多供应商模型映射、负载均衡、故障转移与优先级路由。二者融合后对外提供统一 OpenAI 兼容 API，对内聚合 40+ 上游供应商（OpenAI、Claude、Gemini、Azure、AWS Bedrock 等）。

**范围内（In Scope）**

- 模型路由（多供应商映射、负载均衡、故障转移、优先级、差异化路由）
- 计费（按 token、按请求、差异化定价、配额与余额、计费记录与对账）
- 密钥管理（创建、权限绑定、额度绑定、过期与禁用）
- 上游供应商管理（密钥配置、模型列表同步、可用性探测、熔断与恢复）
- 请求转发链路端到端
- WebUI（用户侧 + 管理员侧）
- 审计日志查看（现有功能）

**范围外（Out of Scope）**

- **审计日志保留策略与敏感操作审批流**【已决策移出本轮 UAT，降级为后续迭代——需开发 new-api 功能，与零代码约束冲突】
- 上游供应商自身服务能力
- 大模型训练/微调
- 支付渠道资金清算（仅做充值/扣费记录，资金由第三方支付完成）

### 1.2 系统架构分层

#### 1.2.1 部署形态

```
Client ──POST /v1/chat/completions──▶  New API（Gin 网关）
                                            │
                                            │  唯一上游：OpenAI 兼容端点
                                            ▼
                                       LiteLLM Router
                                            │
                                            ▼
                      40+ 上游供应商（OpenAI/Anthropic/Gemini/Azure/Bedrock…）
```

#### 1.2.2 真实调用链（源码级）

> **两侧源码均无需改造**（见 §1.2.3 / §1.2.4）：new-api 侧全部由现有配置能力承载，LiteLLM 侧仅配置 + 可选插件文件。
> 下表函数名、常量名、配置字段名与行号取自两侧源码实际实现（版本锚点：new-api `v1.0.0-rc.30`、litellm `v1.99.1`，行号以该版本为准，见 §8.1）。

**阶段一 · New API 网关**

| # | 位置 | 实际动作 |
|---|---|---|
| 1 | `router/relay-router.go:13-16` | 全局中间件：`CORS()` → `DecompressRequestMiddleware()` → `BodyStorageCleanup()` → `StatsMiddleware()` |
| 2 | `router/relay-router.go:70-74` | `/v1` 路由组：`RouteTag("relay")` → `SystemPerformanceCheck()` → `TokenAuth()` |
| 3 | `middleware/auth.go:352 TokenAuth()` | 提取 Key（`Authorization: Bearer` / `Sec-WebSocket-Protocol` / `x-api-key` / `key=` 查询参数 / `mj-api-secret`）→ `model.ValidateUserToken()` → `token.GetIpLimits()` + `common.IsIpInCIDRList()` 校验 IP → `model.GetUserCache()` 校验用户 `Status` |
| 4 | `middleware/auth.go:459-476` | **解析生效分组**：`userGroup := userCache.Group`；若 `token.Group != ""`，经 `service.GetUserUsableGroups()` 与 `ratio_setting.ContainsGroupRatio()` 校验后取 `tokenGroup`；最终 `common.SetContextKey(c, constant.ContextKeyUsingGroup, userGroup)` |
| 5 | `router/relay-router.go:74` | `ModelRequestRateLimit()` 模型级限流 |
| 6 | `middleware/distributor.go:33 Distribute()` | `getModelRequest()` 解析请求 model 名 → Token 模型白名单校验（`ContextKeyTokenModelLimit` + `ratio_setting.FormatMatchingModelName()`） |
| 7 | 「组 → LiteLLM 模型名」映射（非独立流水线步骤） | **零代码**：`Distribute()` 按 `Ability` 选定分组专属渠道（步骤 6）后，**改写实际发生在重试循环内 relay helper 的 `ModelMappedHelper`**（步骤 10）——按**当轮选中渠道**的 `model_mapping` 将 `OriginModelName` 改写为 `UpstreamModelName`（见 §1.2.4；重试换渠道则 mapping 随之变化） |
| 8 | `controller/relay.go:71 Relay()` | `helper.GetAndValidateRequest()` → `relaycommon.GenRelayInfo()` |
| 9 | `controller/relay.go:148-171` | `service.EstimateRequestToken()` → `helper.ModelPriceHelper()` → **`service.PreConsumeBilling(priceData.QuotaToPreConsume)`** 预扣费 |
| 10 | `controller/relay.go:194-244` | 重试循环（`retryParam.GetRetry() <= common.RetryTimes`）：`getChannel()` → `relay.TextHelper()`（OpenAI 适配器）→ 向 LiteLLM 端点发出 HTTP 请求；失败则 `processChannelError()` / `shouldRetry()` |
| 11 | `controller/relay.go:173-182` | `defer`：失败时 `relayInfo.Billing.Refund(c)` 退还预扣 + `service.ChargeViolationFeeIfNeeded()` |

**阶段二 · LiteLLM 路由**

| # | 位置 | 实际动作 |
|---|---|---|
| 12 | `litellm/router.py:2122 Router.acompletion()` | 入口，入参即 OpenAI 兼容请求（含步骤 6b 改写后的 `model`） |
| 13 | `litellm/router.py:6555 async_function_with_fallbacks()` | 取 `model_group = kwargs["model"]`；先走 `async_function_with_retries()`，失败后交由 `async_function_with_fallbacks_common_utils()`（:6302）执行跨组 fallback |
| 14 | model group 解析 | 在 `model_list` 中按 `model_name` 聚合同名 deployment 为一个 model group；**`model_group_alias`（`router.py:428`）可将别名映射到真实 model group** |
| 15 | deployment 选取 | 按 `routing_strategy`（`router.py:441-449`）选取：`simple-shuffle`（**默认**，加权随机）/ `least-busy` / `usage-based-routing` / `usage-based-routing-v2` / `latency-based-routing` / `cost-based-routing` / `lar1`。**可 per-key / per-group 指定的是硬编码闭集 6 种（不含 `lar1`，`lar1` 仅全局默认可用）**，自定义策略只能全局替换（见 §1.2.5 边界说明）；**`routing_groups`（`types/router.py:45-55`）可按 model 集合为每组单独指定 `routing_strategy`**。注：`types/router.py:79-84` 的 `RouterConfig.routing_strategy` Literal 仅列 4 种，**滞后于 `Router.__init__`，以 `__init__` 为准** |
| 16 | 过滤 | `enable_pre_call_checks`（上下文窗口预检）、`enable_tag_filtering` + `tag_routing_prefix`（标签路由）、冷却中的 deployment（`allowed_fails` + `cooldown_time`，见 `deployment_callback_on_failure()` `router.py:7192`） |
| 17 | 故障转移 | `num_retries` / `retry_policy`（`types/router.py:90-103`，按异常类型定制重试次数）→ `fallbacks` / `context_window_fallbacks` / `content_policy_fallbacks` / `default_fallbacks` |
| 18 | 亲和性 | `deployment_affinity_ttl_seconds`（默认 3600）+ `model_group_affinity_config` 提供会话级粘性 |
| 19 | 转发上游 | 协议适配后调用真实供应商 |

**阶段三 · 回程与记账**

| # | 位置 | 实际动作 |
|---|---|---|
| 20 | LiteLLM → New API | 返回 OpenAI 兼容响应，含 `usage`（prompt/completion tokens）与 `litellm_call_id` |
| 21 | New API | 解析 `usage` → **结算（多退少补）** → 写 `Log`（`LogTypeConsume`）→ 返回客户端 |

#### 1.2.3 为什么 LiteLLM 侧无需改造

「管理员定义组 → 应用一套自定义路由策略」这一诉求，在 LiteLLM 中**已有原生对应物**，因此本方案不需要修改 LiteLLM 源码，只需配置：

| 诉求 | LiteLLM 原生机制 | 源码位置 |
|---|---|---|
| 一个可被外部引用的「模型名」 | `model_list[].model_name`（model group） | `types/router.py:58-68 RouterConfig.model_list` |
| 给外部用的**别名** | `model_group_alias: dict[str, str]` | `router.py:428` |
| **按组指定不同路由策略** | `routing_groups: list[RoutingGroup]`，每项含 `group_name` / `models` / `routing_strategy` / `routing_strategy_args` | `types/router.py:45-55`；`router.py:452` |
| 路由策略取值 | `routing_strategy` 字面量（见步骤 15 的 7 种） | `router.py:441-449` |
| 故障转移与重试 | `fallbacks` / `context_window_fallbacks` / `content_policy_fallbacks` / `default_fallbacks` / `num_retries` / `retry_policy` | `router.py:424-436`；`types/router.py:90-103` |
| 熔断与冷却 | `allowed_fails` / `allowed_fails_policy` / `cooldown_time` / `disable_cooldowns` | `router.py:437-440` |
| 优先级/标签/预算 | `enable_tag_filtering` / `tag_routing_prefix` / `provider_budget_config` | `router.py:430-432, 453` |
| 健康检查路由 | `enable_health_check_routing` / `health_check_staleness_threshold` | `router.py:459-461` |
| **自定义候选集过滤**（超出内置策略的业务规则） | `router_settings.plugins` + 自定义 `RoutingPlugin`（实现 `async def run(context)`） | `types/router.py:937-964`；`router.py:11563-11631`；`proxy/proxy_server.py:5499-5517` |

> **结论**：new-api 的「组」应映射到 LiteLLM 的 `model_group_alias` 键（或直接的 `model_name`）；策略差异由 **`routing_groups`**（选哪个路由算法）与 **`router_settings.plugins`**（候选集怎么筛）共同表达。**LiteLLM 源码无需改造**，仅需配置 + 可选挂载自定义插件文件。
>
> **策略作用域与优先级**：LiteLLM 支持「请求级（key/team）> 模型组级（`routing_groups`）> 全局默认」三级覆盖，其中**请求级仅接受 6 种闭集**（`simple-shuffle` + 5 个 selector），`lar1` 与自定义策略**只能全局**。由于 `model_name` 与分组是 1:1 映射（BR-5），**`routing_groups` 即「按分组指定策略」的原生零代码实现**。完整策略目录、作用域矩阵与配置示例见**附录 §9.2**。

#### 1.2.4「组 → LiteLLM 模型名」映射机制（零代码）

> **硬约束**：本方案**仅允许两处新增代码**——① **策略计算 sidecar**（**Go**，独立进程）、② **策略执行插件**（**Python**，受 LiteLLM 接口限制）；**不允许修改 new-api 与 LiteLLM 的产品源码**（代码边界见 §1.2.6）。所有「分组 → 模型」映射均由两侧现有配置能力承载，且已经实测端到端打通（见 §8.1 实测佐证）。

| 要素 | 承载方式 | 说明 |
|---|---|---|
| 分组定义与注册 | new-api 用户组 + `UserUsableGroups` / `GroupRatio` / `TopupGroupRatio` | 分组未注册会导致 `TokenAuth()` 403（`middleware/auth.go:463, 468`） |
| 分组 → 渠道 | `Ability`（`Group` × `Model` → `ChannelId`） | 每个分组**只**绑定自己的渠道（**BR-13**） |
| 渠道 → LiteLLM | 渠道 `Type=OpenAI` + `BaseURL` 指向 LiteLLM | 每分组一条渠道 |
| 模型名改写 | 渠道级 `model_mapping`（如 `echo-test`→`g-cost` / `g-quality`） | 由 `ModelMappedHelper` 生效（C7：`model/channel.go:42`；`relay/helper/model_mapped.go:13`） |
| 路由策略差异 | LiteLLM `model_name`（model group）+ `routing_groups` / `routing_strategy` | 「不同组 → 不同 model_name → 不同策略」 |
| 自定义过滤规则 | LiteLLM 自定义路由插件（`router_settings.plugins`） | **本方案唯一的新增代码**，接口规范见 §1.2.5 |

**关键前提（已由 C6 核实）**：`ModelMappedHelper` 把 `info.OriginModelName` 按映射链改写为 `info.UpstreamModelName` 并调用 `request.SetModelName()`；而计费走 `OriginModelName`，发生在 relay helper 之前——**映射不影响计费口径**。

**代价与边界**：每个分组需一条专属渠道（分组数多时渠道数线性增长）；`Ability` 必须严格隔离分组，否则重试会串组（**BR-13** / AC-24）。

#### 1.2.5 自定义路由插件接口规范（易错点）

> 以下为源码核实的**强约束**。违反时最危险的情况是**静默失败**（插件不加载），会导致验收出现假阳性。
> 本接口即 §1.2.6 中的**「策略执行」侧**——受 LiteLLM 限制**仅支持 Python**；「策略计算」侧由 Go sidecar 承担（§1.2.6）。

| 项 | 正确写法 | 常见错误与后果 | 源码 / 实测依据 |
|---|---|---|---|
| 方法签名 | `async def run(self, context: RoutingContext) -> RoutingContext` | 写成 `async_transform_request`（不存在）；或同步 `def run`（启动时 `ValueError`） | `types/router.py:960-964`；`proxy_server.py:4048-4055` 用 `inspect.iscoroutinefunction` 校验 |
| 上下文类型 | `RoutingContext`，字段仅 `raw_messages` / `structured_messages` / `candidate_models` / `metadata` / `signals` | 访问 `context.model`——**该字段不存在**，运行时 `AttributeError` | `types/router.py:937-957` |
| **识别当前分组** | `context.metadata["model_group"]`——由 Router **自动填充**（`kwargs["metadata"].update({"model_group": model})`） | 试图用 `context.model` → `AttributeError` | `router.py:3851, 4272, 4405`；实测端到端确认 |
| `candidate_models` 类型 | `list[str]`，元素为 `litellm_params.model` 的字符串 | 当作 deployment 对象；或按 `model_info.id` 过滤（该 id 不可见） | `router.py:11580-11582` |
| 同组内区分部署 | 同一 model group 内待插件区分的 deployment 必须配**不同**的 `litellm_params.model` | 同组多个 deployment 写同一 model 字符串 → 候选元素相同，**无法单独剔除**（同组纯靠策略权重区分则无妨） | `router.py:11580-11582`；实测 `g-quality` 两部署用不同 model 字符串 |
| 配置键 | `router_settings.plugins` | `router_settings.routing_plugins` → 不在 `Router.get_valid_args()`，仅打 warning 后**静默忽略**，插件永不加载 | `proxy_server.py:5499-5517` |
| **列表项指向实例** | 指向**模块级实例**：`- my_quality_plugin.quality_plugin`（文件末尾 `quality_plugin = MyQualityPlugin()`） | ① 指向**类** `- my_plugin.QualityPlugin`：启动校验通过（类有 `run` 属性），但请求时报 `run() missing 'context'`——`get_instance_fn` 只 `getattr` 不实例化；② `{name, path}` 字典 → 启动即 `ValueError` | 实测踩中；`proxy_server.py:4038 get_instance_fn`、`:4043-4055` |
| 过滤到空的行为 | 抛 `ValueError("No deployments left after routing-plugin filtering")`，**不静默降级** | 期望回退到默认策略（实际不会） | `router.py:11628-11629` |
| **「只对某分组生效」** | 插件是 **Router 全局实例**，会对**所有** model group 执行——候选虽按组收敛，但过滤动作会作用到任何组。必须用 `context.metadata["model_group"]` 判断，非目标组**原样放行** | 不判断分组直接过滤 → 波及所有分组（把 cost 组也筛了） | 实测端到端确认；`router.py:11703` 对每个请求调用 `_run_routing_plugins` |
| **cost-based 价格位置** | 价格放 **`litellm_params.input_cost_per_token` / `output_cost_per_token`** | 放 `model_info` 被**静默忽略** → 全部署同价 → 平局取「第一个健康部署」，**看似按价路由实则不是** | 实测 + `router_strategy/lowest_cost.py` |

> **策略能力边界**（源码核实 + 实测）：可 per-key / per-routing-group 指定的策略是**硬编码闭集**——`simple-shuffle`、`least-busy`、`usage-based-routing`、`usage-based-routing-v2`、`latency-based-routing`、`cost-based-routing`（**不含** `lar1`，见 `router.py:1199 _OVERRIDABLE_ROUTING_STRATEGIES`）。自定义策略 `set_custom_routing_strategy` 是 **Router 全局替换**，**无法**按 routing_group 配置；需要"某分组专用自定义逻辑"时，正确做法是**全局插件 + 插件内按 `metadata["model_group"]` 放行**（即本节方案）。

**正确示例**（取自实测通过的最小配置）

```yaml
# config.yaml
router_settings:
  routing_strategy: cost-based-routing      # 兜底策略
  plugins:                                  # ← 不是 routing_plugins
    - my_quality_plugin.quality_plugin      # ← 模块级"实例"，不是类，也不是 {name, path}
```

```python
# my_quality_plugin.py
class MyQualityPlugin:
    async def run(self, context):                       # ← run，不是 async_transform_request
        group = (context.metadata or {}).get("model_group")   # ← Router 自动填充
        if group == "g-quality":                        # ← 必须判断分组，否则波及所有组
            context.candidate_models = [
                m for m in context.candidate_models if m != "openai/openrouter-gpt-3.5-turbo"
            ]
        # 其它 model_group 原样放行
        return context

# get_instance_fn 只取模块属性并直接当实例用，因此必须暴露"实例"而非类
quality_plugin = MyQualityPlugin()
```

**核心设计原则**

1. **New API 不做部署级路由决策。** 上游 deployment 的选取、重试、冷却、故障转移全部由 LiteLLM 的 `Router` 完成；new-api 侧对路由的唯一参与是**决定把哪个 `model` 名发给 LiteLLM**。
2. **映射落在 LiteLLM 原生原语上。** new-api 的「组」映射到 LiteLLM 的 `model_name`（model group）或 `model_group_alias` 键；策略差异通过 `routing_groups`（per-group `routing_strategy`）表达，无需改造 LiteLLM。
3. **计费与配额以 New API 为唯一权威。** LiteLLM 返回 `usage`，new-api 负责 `PreConsumeBilling` / 结算 / `Refund` 与 `Log`。

#### 1.2.6 策略计算（Go sidecar）与策略执行（Python 插件）分离

> **本方案仅有的两处新增代码，形态与语言均不同**，这是后续所有策略实现的基线。

| | **策略计算**（Strategy Computation） | **策略执行**（Strategy Execution） |
|---|---|---|
| 形态 | **独立 sidecar 进程**（与 litellm 并列部署） | LiteLLM **自定义路由插件** |
| 语言 | **Go**（自主选择，不受限） | **必须 Python**——受 LiteLLM `RoutingPlugin` 接口限制（§1.2.5） |
| 触发 | 定时 / 常驻，周期产出 | 每请求（`async def run(context)`） |
| 输入 | 历史真实数据：CH `logs`（业务与延迟特征）+ SpendLogs（部署质量） | 规则快照 + `RoutingContext`（`model_group`、`candidate_models`、`structured_messages`） |
| 输出 | **规则快照** → 共享介质（Redis，带 **TTL** 与 **schema 版本**） | 收窄 `candidate_models` 后交回 Router |
| 时效 | 分钟~小时级 | 毫秒级（读快照 ≈1ms） |
| 失败影响 | 快照不更新 → 插件按过期快照或默认规则放行 | 读快照超时/失败 → 放行（BR-17） |

```
历史数据（CH logs + SpendLogs，只读）
      │ 周期计算
      ▼
[Go sidecar · 策略计算] ──► Redis 快照（key + TTL + schema 版本）
                                    │ ≈1ms 读取
                    [Python 插件 · 策略执行] ◄──┘
                                    │ 收窄 candidate_models
                                    ▼
                                 Router 选路
```

**代码边界**

| 代码产物 | 允许 | 说明 |
|---|---|---|
| ① Go sidecar（策略计算） | ✅ | 唯一自主选择语言的新增代码；独立进程、独立发版 |
| ② Python 插件（策略执行） | ✅ | 受 LiteLLM 接口限制，只能是 `.py` 文件 |
| ③ new-api / LiteLLM 产品源码修改 | ❌ | 零代码约束 |
| ④ 其余一切 | 配置 / DB-config / 部署清单 | 零代码 |

> 两条由此确立的硬约束见 **BR-16（计算与执行分离）** 与 **BR-17（快照降级不阻断）**。

### 1.3 职责边界矩阵（New API vs LiteLLM）

> 本表是本 SRS 的**核心约束**：任何验收项若要求 New API 承担「路由决策」职责，即为不符合本架构。

| 能力域 | New API（网关层） | LiteLLM（路由与编排层） |
|---|---|---|
| 用户 / 组管理（定义组的名称与成员） | ✅ **主责** | ❌ 不涉及 |
| 鉴权（API Key / OAuth / Passkey） | ✅ **主责** | ❌ 不涉及 |
| API Key 生命周期（创建 / 额度 / 过期 / 禁用） | ✅ **主责** | ❌ 不涉及 |
| 配额与余额 | ✅ **主责** | ❌ 不涉及 |
| 计费与对账 | ✅ **主责**（用量取自 LiteLLM 响应） | 提供用量数据（token 数、时延） |
| **组 → LiteLLM Model 映射** | ✅ **主责**（渠道级 `model_mapping` + `Ability` 隔离，零代码） | 定义「可被识别的 model 名」 |
| **策略计算**（历史数据 → 规则快照） | ⚠️ 仅提供**只读数据源**（CH `logs` / SpendLogs 只读副本） | ❌ 不涉及——由独立 **Go sidecar** 承担（§1.2.6） |
| **策略执行**（请求内过滤候选部署） | ❌ 不涉及 | ✅ 受 LiteLLM `RoutingPlugin` 接口限制，**仅支持 Python 插件**（§1.2.5 / §1.2.6） |
| 模型路由策略（负载均衡 / 故障转移 / 优先级） | ❌ **不参与** | ✅ **主责** |
| 重试 / 超时 / 冷却 / 熔断 | ❌ **不参与** | ✅ **主责** |
| 自定义路由策略（预算 / 标签 / 区域 / 时延） | ❌ **不参与** | ✅ **主责** |
| 上游供应商配置与密钥管理 | ❌ **不参与** | ✅ **主责** |
| 上游模型列表同步 | 渠道 `Models` 由管理员**手工维护**（零代码）；自动拉取需开发，超出零代码边界 | ✅ **主责**（暴露 `/v1/models` 供人工核对） |
| 上游健康探测 / 熔断恢复 | ❌ **不参与** | ✅ **主责** |
| 请求日志 / 审计 | ✅ **主责** | 提供 request id 便于关联 |
| WebUI（用户侧 + 管理员侧） | ✅ **主责** | ❌ 不涉及 |

### 1.4 关键术语表

| 术语 | 定义 |
|---|---|
| **用户组（Group）** | 管理员在 New API 定义的分组单元。用户在 WebUI / API Key 上**只选择组**；组是**路由策略的选择器**——每个组映射为一个 LiteLLM 可识别的 model 名。 |
| **组 → LiteLLM Model 映射** | 管理员在 New API 侧维护的映射关系：`ContextKeyUsingGroup` → LiteLLM 的 `model_name`（model group）或 `model_group_alias` 键。这是本系统路由决策的**唯一入口**。 |
| **model group** | LiteLLM `model_list` 中 `model_name` 相同的所有 deployment 构成一个 model group。请求携带的 `model` 即在指定 model group。 |
| **model_group_alias** | LiteLLM 配置项（`router.py:428`，类型 `dict[str, str]`）：把对外暴露的**别名**映射到真实 model group。new-api 的「组」推荐映射到此键。 |
| **routing_groups** | LiteLLM 配置项（`types/router.py:45-55`）：`{group_name, models, routing_strategy, routing_strategy_args}`，为**一组 model 单独指定路由策略**。策略差异即由此表达。 |
| **routing_strategy** | LiteLLM 的路由算法字面量取值（`router.py:441-449`）：`simple-shuffle`（默认，加权随机）、`least-busy`、`usage-based-routing`、`usage-based-routing-v2`、`latency-based-routing`、`cost-based-routing`、`lar1`。 |
| **上游部署（Deployment）** | `model_list` 中的一项，含 `model_name`、`litellm_params`（model / api_key / api_base / weight / tpm / rpm / timeout）、`model_info`。**由 LiteLLM 全权管理，New API 不感知其明细**。 |
| **冷却（Cooldown）** | LiteLLM 侧行为：某 deployment 失败次数超过 `allowed_fails` 后被移出可用池 `cooldown_time` 秒（`deployment_callback_on_failure()`），期满自动恢复。New API 不参与。 |
| **Token / API Key** | 网关层调用凭证，绑定用户、**所属组**、额度、有效期、模型限制、IP 白名单。 |
| **配额（Quota）** | 计费单位。**两层口径，相差 1000 倍**：① 配额存储层 `1 USD = 500_000 内部单位`（`QuotaPerUnit = 500_000`，`common/constants.go:22`）——余额、扣费、日志 `quota` 字段、对账均用此层；② 定价层 `USD = 500`（$0.002=1，`model_ratio.go:14`）——模型倍率计算用。`USD2RMB = 7.3` 为独立汇率，与前两者无推导关系。 |
| **倍率（Ratio）** | 模型/组/补全/缓存/图片/音频的相对计费系数。 |
| **预扣费 / 结算** | 请求前按估算预扣配额，请求后按 LiteLLM 返回的真实 token 用量结算差额（多退少补）。 |
| **熔断 / 冷却** | **LiteLLM 侧**行为：某上游部署连续失败后被临时移出可用池，冷却期满自动恢复并重新探测。 |

### 1.5 核心数据实体（用于验收校验字段）

| 实体 | 关键字段 |
|---|---|
| `User` | `Id`、`Username`、`Role`(admin/common)、`Status`、`Group`、`Quota`、`UsedQuota`、`RequestCount`、`AdminPermissions` |
| `Token` | `Id`、`UserId`、`Key`、`Status`、`Name`、`ExpiredTime`(-1=永不过期)、`RemainQuota`、`UnlimitedQuota`、`ModelLimitsEnabled`、`ModelLimits`、`AllowIps`、**`Group`（路由策略选择器）**。`AutoGroups` / `CrossGroupRetry`：代码保留兼容字段，**融合架构下已弃用**——`Group=auto` 触发跨组选择会违反 BR-13 隔离，**运营禁令 + 上线检查（§11.7 清单 5）双重拦截** |
| **LiteLLM 接入渠道** | 每分组一条 `Type=OpenAI` 渠道，`BaseURL` 指向 LiteLLM，`ModelMapping` 承载该分组的模型名改写（C7） |
| `Channel` | `Id`、`Type`、`Key`、`BaseURL`、`Status`、`Group`、`Models`、`Priority`、`Weight`、**`ModelMapping`**…。**不再承担部署级路由决策**（部署选取在 LiteLLM）；它同时是**映射载体**——`ModelMapping` 的生效位置（`relay/helper/model_mapped.go:19` 读取 `c.GetString(constant.ContextKeyModelMapping)`） |
| `Ability` | `Group`+`Model`+`ChannelId`、`Enabled`、`Priority`、`Weight`。**仍用于「分组 → 渠道」选择**，且必须隔离分组（**BR-13**）；**不再用于部署级路由**——同组多渠道的优先级 / 权重在融合架构中已无意义 |
| `Log` | `Id`、`UserId`、`CreatedAt`、`Type`、`Username`、`TokenName`、`ModelName`、`Quota`、`PromptTokens`、`CompletionTokens`、`UseTime`、`IsStream`、`ChannelId`、`Group`、`Ip`、`RequestId`、`UpstreamRequestId`（**当前无写入点、恒为空**——行级 join 见 §8.2 A7）、`Other`（JSON 明细，见附录 §10.2） |

日志类型（用于审计追溯）：

| 常量 | 值 | 含义 |
|---|---|---|
| `LogTypeUnknown` | 0 | 未知 |
| `LogTypeTopup` | 1 | 充值 |
| `LogTypeConsume` | 2 | 消费 |
| `LogTypeManage` | 3 | 管理操作 |
| `LogTypeSystem` | 4 | 系统事件 |
| `LogTypeError` | 5 | 错误 |
| `LogTypeRefund` | 6 | 退款/差额退回 |
| `LogTypeLogin` | 7 | 登录 |

---

## 2. 角色定义

| 角色 | 权限与职责 | 备注 |
|---|---|---|
| **普通用户（User，Role=1）** | 登录/注册、查看余额与用量、创建与管理自己的 API Key、查看模型列表与价格、查看自己的请求日志、充值/兑换/订阅。 | 仅能访问本用户资源。 |
| **管理员（Admin，Role>1）** | 用户管理、**定义组并配置「组 → LiteLLM Model」映射**、配置 LiteLLM 接入渠道、计费/倍率规则设置、全局统计与审计日志查看。 | 支持**细粒度管理员权限**（如「仅管理映射」「仅查看日志」）。**不负责**上游供应商与路由策略配置（该职责在 LiteLLM 侧完成）。敏感操作审批属后续迭代，本轮不涉及。 |
| **LiteLLM 运维（Router Operator）** | 在 LiteLLM 中定义 model 别名、上游部署、路由策略（负载均衡 / 故障转移 / 优先级 / 重试 / 熔断）、健康探测。 | 可与管理员为同一自然人，但操作**发生在 LiteLLM 控制台/配置**，不在 New API。 |
| **系统（System）** | 定时任务（缓存与映射刷新）、自动结算。 | 非人类角色，动作记为 `LogTypeSystem`。上游健康探测与熔断由 LiteLLM 侧完成；日志保留策略属后续迭代（BR-7）。 |

### 2.1 租户/隔离体系结论

按现有实现：**以用户组 `Group` 为唯一隔离单元，不引入独立 tenant 实体**。

- **组既是配额与权限边界，也是路由策略选择器**：每个组映射为一个 LiteLLM 可识别的 model 名（`model_name` 或 `model_group_alias` 键）。映射为**零代码**的渠道级 `model_mapping`，见 **§1.2.4**。
- **用户只能选择管理员预定义的组**，不能直接指定上游供应商、路由策略或上游模型。
- 组间隔离体现为：不同组 → 不同 LiteLLM Model 名 → LiteLLM 应用不同的路由策略与上游部署池。
- 组的可用范围由用户所属组与 Key 绑定组共同决定（`GetUserUsableGroups`，支持 `+:group` / `-:group` 覆盖）。

---

## 3. 核心用例

### UC-01 组 → LiteLLM 模型映射路由（核心用例）

> **职责归属**：New API 只负责「组 → LiteLLM Model」的映射与转发；**所有路由决策（负载均衡、故障转移、优先级、重试、熔断）由 LiteLLM 完成**。

**参与者**：普通用户、管理员。

**前置条件**

1. 管理员已按 **§1.2.4** 完成「组 → LiteLLM Model」映射配置（分组注册 + 分组专属渠道 + 渠道级 `model_mapping`），且为启用状态。
2. LiteLLM 中已存在该 model 名（配置于 `model_list` 的 `model_name`，或 `model_group_alias` 指向的别名），并已定义其路由策略与上游部署。
3. 请求方持有有效 API Key，且该 Key / 用户归属于该组。
4. New API 已配置可用的 LiteLLM 接入点（每条映射渠道的 `BaseURL` 指向 LiteLLM），且**请求超时已配置**（渠道 `TimeoutMs`；LiteLLM 侧 deployment `timeout` ≤ 渠道超时，保证 new-api 侧先感知失败以执行 BR-10 退款——配置建议见附录 §11.3）。

**主流程**

1. 客户端携带 API Key 与客户端 model 名请求 New API。
2. New API 鉴权：校验 Key 有效性、过期时间、IP 白名单、模型限制（`ModelLimits`）。
3. New API 解析该 Key / 用户**所属的组 `Group`**，并校验用户是否有权使用该组。
4. New API **将组映射为 LiteLLM 可识别的 model 名**（零代码，见 §1.2.4）：分组经 `Ability` 选中自己的渠道后，由 `ModelMappedHelper` 按该渠道的 `model_mapping` 把 `OriginModelName` 改写为 `UpstreamModelName`；**计费仍用 `OriginModelName`**（C6），映射不影响计费口径。
5. New API 将请求（携带映射后的 model 名）转发至 LiteLLM 接入点。
6. **LiteLLM 的 `Router` 执行全部路由决策**（`litellm/router.py`）：
   - `Router.acompletion(model=<litellm_model_name>)` 进入 `async_function_with_fallbacks()`；
   - 按 `model_name`（或经 `model_group_alias` 解析）聚合出该 model group 的 deployment 集合；
   - 按该组生效的 `routing_strategy`（取自 `routing_groups` 或全局默认值）选取 deployment；
   - 过滤：冷却中的 deployment（`allowed_fails` / `cooldown_time`）、上下文窗口预检（`enable_pre_call_checks`）、标签过滤（`enable_tag_filtering` / `tag_routing_prefix`）；
   - 失败时按 `num_retries` / `retry_policy` 重试，再按 `fallbacks` 系列做故障转移，并冷却失败 deployment；
   - 协议适配后转发至具体上游供应商。
7. LiteLLM 返回响应与用量数据（prompt / completion tokens、时延、request id）。
8. New API 记录用量、结算计费（多退少补）、写日志，将结果返回客户端。

**异常流程**

| 编号 | 场景 | 处理 |
|---|---|---|
| E1 | 组未配置映射或映射已禁用 | New API 直接拒绝，返回配置错误（4xx），不转发、不扣费。 |
| E2 | 用户无权使用该组 | 鉴权阶段拒绝（403），不转发、不扣费。 |
| E3 | LiteLLM 中不存在该 model 名 | 透传 LiteLLM 错误，记 `LogTypeError`，**退还预扣配额**（不收费）。 |
| E4 | LiteLLM 故障转移耗尽（所有上游均失败） | 透传 LiteLLM 错误，**退还预扣配额**（不收费），记 `LogTypeError`。 |
| E5 | LiteLLM 接入点不可达 / 超时 | New API 返回 502/503，**退还预扣配额**，记 `LogTypeError` 并触发接入点告警。 |
| E6 | 预扣费阶段余额 / 配额不足 | 直接拒绝（4xx），不转发至 LiteLLM。 |

**后置条件**：日志记录完整链路要素——客户端原始 model 名、**所属组**、**映射后的 LiteLLM Model 名**、LiteLLM request id、上游用量、配额、时延。

---

### UC-02 计费（按 token + 按请求，差异化定价，配额/余额，对账）

**参与者**：普通用户、管理员、系统。

**前置条件**：模型倍率/价格已在 `setting/ratio_setting` 配置；用户/组配额与倍率已配置。

**主流程**

1. **预扣费**：请求前按估算用量扣减配额。
   - 按 token：`modelRatio × groupRatio`（支持 `completionRatio`、`cacheRatio`、`imageRatio`、`audioRatio` 等差异化倍率）。
   - 按价格：`modelPrice × QuotaPerUnit × groupRatio`（`QuotaPerUnit = 500_000`）。
   - 按请求（PerCall）：图片/任务类按次计费（`ModelPriceHelperPerCall`）。
2. **转发并记录真实用量**：请求经 LiteLLM 路由至上游后，**由 LiteLLM 返回用量数据**，New API 记录 `PromptTokens`、`CompletionTokens`、`UseTime`、`Quota`。
3. **结算/差额**：按真实用量多退少补（退款记为 `LogTypeRefund`，消费记为 `LogTypeConsume`）。
4. **余额/配额更新**：用户 `Quota`/`UsedQuota`、Token `RemainQuota`/`UsedQuota`、渠道 `UsedQuota` 同步更新。
5. **对账**：生成消费流水（含用户、Token、模型、渠道、token 数、配额、RequestId），支持按用户/渠道/模型维度汇总。

**异常流程**

| 编号 | 场景 | 处理 |
|---|---|---|
| E1 | 余额/配额不足 | 预扣费阶段直接失败，返回「额度不足」，不产生上游请求。 |
| E2 | 用量异常/溢出 | 上游声称的 token 数/Duration 做**饱和截断**，禁止负数扣费或 int 溢出（见 §6 BR-6）。 |
| E3 | 结算失败 | 记录异常日志（`LogTypeError`），保留 RequestId 供追溯。 |

**后置条件**：用户、Token 的配额账实一致；每笔消费/退款可追溯至 RequestId；日志记录**客户端原始 model 名、所属组、映射后的 LiteLLM Model 名**——其中**定价以客户端请求的原始 model 名为准**（客户视角），组与映射后的 model 名用于成本归因与对账（口径已核实，见 §8.1 C6）。

---

### UC-03 密钥管理（网关层 API Key）

**参与者**：普通用户、管理员。

**前置条件**：用户已登录；管理员可为他人创建/管理 Key。

**主流程**

1. 创建 Key：生成 `sk-` 前缀唯一 Key，绑定 `UserId`。
2. 绑定属性：`Name`、**`Group`（所属组，即路由策略选择器）**、`RemainQuota`/`UnlimitedQuota`（额度）、`ExpiredTime`（-1=永不过期）、`ModelLimits`（允许/禁用的模型集合）、`AllowIps`（IP 白名单）。
3. **路由绑定（关键）**：Key 绑定的 `Group` 即为其**路由策略选择器**——该组经「组 → LiteLLM Model」映射后，决定请求被 LiteLLM 以哪套策略路由到哪批上游。用户通过切换 Key 的组来切换路由策略。
4. 状态管理：启用（`Status=1`）/ 禁用（`Status=0`）、过期（`ExpiredTime` 到期后拒绝鉴权）。
5. 使用追踪：记录 `AccessedTime`、`UsedQuota`。

**异常流程**

| 编号 | 场景 | 处理 |
|---|---|---|
| E1 | 禁用/过期 Key 调用 | 鉴权失败，返回 401，不进入分发。 |
| E2 | 超出 Token 额度 | `RemainQuota` 耗尽即拒绝，与用户总配额独立限制。 |
| E3 | 越权模型访问 | 模型不在 `ModelLimits` 白名单内时拒绝。 |

**后置条件**：Key 即时生效/失效；鉴权结果写入审计日志。

---

### UC-04 上游供应商管理（**在 LiteLLM 中完成**）

> **职责归属**：上游供应商的密钥、模型列表、健康探测、熔断恢复**全部在 LiteLLM 侧完成**，New API 不参与决策。new-api 渠道的 `Models` 由管理员**手工维护**，并用 LiteLLM 的 `/v1/models` 人工核对（自动同步需开发，超出零代码边界）。

**参与者**：LiteLLM 运维、系统（LiteLLM 侧）。（对应用户故事 **US-A4**）

**前置条件**：运维具有 LiteLLM 配置权限。

**主流程**（LiteLLM 侧）

1. 配置上游 deployment（`model_list` 中的一项）：`model_name`、`litellm_params`（`model` / `api_key` / `api_base` / `weight` / `tpm` / `rpm` / `timeout`）、`model_info`（`id` / `mode` / `base_model`）。
2. 定义 model group：`model_list` 中 `model_name` 相同的 deployment 自动聚合为一个 model group；需要对外暴露易记名称时用 `model_group_alias` 配置别名供 New API 的「组」引用。配置完成后用 `/v1/models` 核对该 model 名可被外部引用。
3. 配置路由策略：全局 `routing_strategy`；或按 model 集合用 `routing_groups`（`group_name` / `models` / `routing_strategy` / `routing_strategy_args`）分别指定——**「不同组走不同策略」即在此表达**。已上线路由策略的规格、部署与验证脚本动作见**附录 §9**。
4. 配置可靠性：`num_retries`、`retry_policy`（按异常类型定制）、`allowed_fails` / `allowed_fails_policy`、`cooldown_time`、`fallbacks` / `context_window_fallbacks` / `content_policy_fallbacks` / `default_fallbacks`。
5. 可选增强：`enable_tag_filtering` + `tag_routing_prefix`（标签路由）、`provider_budget_config`（供应商预算）、`enable_pre_call_checks`（上下文窗口预检）、`enable_health_check_routing`、`model_group_affinity_config` + `deployment_affinity_ttl_seconds`（会话粘性）。
6. 健康探测与冷却：失败 deployment 经 `deployment_callback_on_failure()` 进入冷却，`cooldown_time` 期满自动恢复。
7. **（可选）自定义候选集过滤**：当业务规则超出内置 `routing_strategy` 的表达能力时，挂载自定义路由插件——`router_settings.plugins` 指向点路径字符串，插件实现 `async def run(context: RoutingContext) -> RoutingContext`，通过收窄 `context.candidate_models` 过滤候选部署。接口规范与易错点见 **§1.2.5**。

**异常流程**

| 编号 | 场景 | 处理 |
|---|---|---|
| E1 | 上游部署探测失败 | LiteLLM 将其移出可用池，保留配置；其余部署继续服务，对 New API 与客户端透明。 |
| E2 | 某别名下所有部署均不可用 | LiteLLM 返回错误；New API 透传并**退还预扣配额**（见 UC-01 E4）。 |
| E3 | 上游余额耗尽 / 配额超限 | LiteLLM 按策略降权或摘除该部署，并触发告警。 |
| E4 | New API 组映射引用了 LiteLLM 中不存在的 model 名 | 请求失败并记 `LogTypeError`（见 UC-01 E3）；需在任一侧修正配置。 |

**后置条件**：LiteLLM 路由配置生效；New API 侧感知到的可用 model 名列表同步更新。

---

### UC-05 请求转发链路（端到端）

**参与者**：普通用户。

**前置条件**：客户端持有有效 Key；该 Key 所属组已配置映射；LiteLLM 接入点可用。

**主流程**（串联 UC-01 / UC-02 / UC-03 / UC-04 / UC-06）

| 步骤 | 执行方 | 动作 |
|---|---|---|
| 1 | New API | **鉴权**：校验 Key 有效性、过期、IP 白名单、模型限制。 |
| 2 | New API | **解析组**：取得 Key / 用户所属 `Group`，校验使用权。 |
| 3 | New API | **组 → 模型映射**（§1.2.4）：经分组选中渠道后由该渠道 `model_mapping` 改写。计费仍用原始 model 名（C6）。 |
| 4 | New API | **预扣费**：按估算用量预扣配额（见 UC-02）。 |
| 5 | New API → LiteLLM | **转发**：携带映射后的 model 名转发至 LiteLLM 接入点。 |
| 6 | LiteLLM | **路由决策与上游转发**：解析别名 → 负载均衡 → 优先级/自定义策略 → 失败重试与故障转移 → 协议适配 → 转发至上游供应商。 |
| 7 | LiteLLM → New API | **返回用量**：返回响应、token 用量、时延、request id。 |
| 8 | New API | **结算与记账**：按真实用量多退少补，更新用户/Token 配额，写消费日志。 |
| 9 | New API → Client | **返回结果**：统一 OpenAI 兼容格式，携带 `request_id`，并关联 LiteLLM 的 `UpstreamRequestId`。 |

**异常流程**：任一环节失败按对应用例异常流程处理；**所有失败路径均退还预扣配额**，保证「不产生无来源扣费、可追溯」。

**后置条件**：一条完整日志记录覆盖「鉴权 → 组 → 映射后 model 名 → LiteLLM 路由 → 用量 → 计费 → 时延」，支持按 `RequestId` 全链路检索。

---

### UC-06 组与「组 → LiteLLM Model」映射配置（管理员，New API 侧）

**参与者**：管理员。

**前置条件**：管理员具有组管理（与渠道管理）权限；LiteLLM 中已定义待映射的 model 名。

**主流程**（零代码，见 §1.2.4）

1. 创建 / 编辑用户组（组名、备注、启用状态）。
2. **将分组注册进 `UserUsableGroups` / `GroupRatio` / `TopupGroupRatio`**——否则 `TokenAuth()` 的 `GetUserUsableGroups` 与 `ContainsGroupRatio` 校验会直接 403（`middleware/auth.go:463, 468`）。**实测遗漏此步会导致分组用户全部无法调用。**
3. 为该分组创建专属渠道：`Type=OpenAI`、`BaseURL` 指向 LiteLLM 接入点。
4. 在该渠道配置 `model_mapping`，把对外模型名（如 `echo-test`）改写为该组的 LiteLLM 模型名（如 `g-cost` / `g-quality`）。
5. 用 `Ability` 把该分组**只**绑定到自己的渠道（满足 **BR-13** 的隔离要求）。
6. 用 LiteLLM 的 `/v1/models`（或 `/model/info`）**人工核对**映射的 model 名存在——零代码边界内无自动校验。
7. 为用户 / Key 分配该分组。

**异常流程**

| 编号 | 场景 | 处理 |
|---|---|---|
| E1 | 映射的 model 名在 LiteLLM 中不存在 | 零代码边界内**无自动校验**，靠步骤 6 人工核对；若漏配，后续请求将命中 UC-01 E3（报错并退还预扣配额）。 |
| E2 | 组被删除但仍有用户 / Key 引用 | 阻止删除或要求先迁移用户，避免出现无映射的孤儿请求。 |
| E3 | 映射被禁用 / 该分组的渠道被禁用 | 该组请求立即按 UC-01 E1 拒绝，不转发、不扣费。 |
| E4 | 同分组被绑定到多条映射渠道 | 违反 **BR-13**；配置时应人工核查，否则重试可能串组（见 AC-24）。 |

**后置条件**：映射配置生效并刷新缓存；变更记 `LogTypeManage`。

---

## 4. 用户故事（含验收标准）

### 4.1 用户侧

| 编号 | 用户故事 | 验收标准（Acceptance Criteria） |
|---|---|---|
| US-U1 | 作为用户，我希望登录系统，以便访问我的控制台。 | 支持密码登录 + OAuth（GitHub/Discord/OIDC/Telegram 等）+ Passkey；登录成功跳转控制台，失败给出明确错误；登录动作记 `LogTypeLogin`。 |
| US-U2 | 作为用户，我希望查看余额，以便了解剩余可用额度。 | 余额页展示「余额 / 已用 / 赠送额度」；充值、订阅、返利、兑换、转账入口可用；金额与后端 `Quota` 换算一致（$1 = 500 Quota）。 |
| US-U3 | 作为用户，我希望查看用量，以便分析消费分布。 | 仪表盘展示汇总卡、模型调用分析、消费分布图；数据与消费日志一致，可按时段筛选。 |
| US-U4 | 作为用户，我希望创建与管理 API Key，以便调用 API。 | 可创建/编辑/删除/批量删除 Key；可设置名称、额度、有效期、模型限制、IP 白名单、**所属组**；禁用/过期 Key 立即失效。 |
| US-U5 | 作为用户，我希望查看模型列表与价格，以便选型。 | 公开价格页展示模型卡片与价格表；支持搜索/筛选；展示计费模式（按 token / 按次）与倍率。 |
| US-U6 | 作为用户，我希望查看请求日志，以便排查问题。 | 展示自己的请求日志（时间、客户端模型名、**所属组**、**映射后的 LiteLLM 模型名**、token 用量、配额、状态、时延、RequestId）；仅可见本人数据。 |
| US-U7 | 作为用户，我希望在创建 API Key 时**选择管理员定义的组**，以便使用对应的路由策略。 | Key 创建/编辑时可下拉选择本人有权的组；切换组后请求改走该组映射的 LiteLLM 策略；无权的组不可选；组未启用映射时给出提示。 |

### 4.2 管理员侧

| 编号 | 用户故事 | 验收标准 |
|---|---|---|
| US-A1 | 作为管理员，我希望管理用户与用户组，以便控制访问与路由策略归属。 | 可增删改查用户、设置角色/状态/所属组/配额；可创建/编辑/删除用户组；支持按用户查看用量与日志。 |
| US-A2 | 作为管理员，我希望**定义组并配置「组 → LiteLLM Model」映射**，以便把路由策略的选择权交给 LiteLLM。 | 通过「建分组 + 分组注册进 `UserUsableGroups`/`GroupRatio` + 分组专属渠道 + 渠道 `model_mapping`」完成映射（零代码）；用 LiteLLM `/v1/models` 人工核对 model 名存在；变更留审计痕迹（`LogTypeManage`）。 |
| US-A3 | 作为管理员，我希望配置 LiteLLM 接入渠道，以便网关能连通路由层。 | 每个分组的渠道 `BaseURL` 指向 LiteLLM 并配置鉴权 Key；支持连通性检测；不可达时告警并按 UC-01 E5 处理。 |
| US-A4 | 作为 **LiteLLM 运维**，我希望在 LiteLLM 中配置上游供应商与路由策略，以便实现负载均衡与故障转移。 | 可配置上游部署（Key/BaseURL/模型/权重/优先级/超时）、定义 model 别名、配置负载均衡/故障转移/重试冷却/预算/标签等自定义策略。**New API 不参与这些配置，也不提供对应 UI。** |
| US-A5 | 作为管理员，我希望设置计费规则，以便差异化定价。 | 可配置模型倍率/价格、组倍率、补全/缓存/图片/音频倍率、按次计费；支持分层表达式计费；变更后新请求按新价计费。 |
| US-A6 | 作为管理员，我希望查看全局统计，以便掌握运营状况。 | 全局仪表盘展示用户、组、模型、流量、性能等维度统计（含按「组 / 映射模型」维度的用量分布）；数据与日志汇总一致。 |
| US-A7 | 作为管理员，我希望查看审计日志，以便合规追溯。 | 可查看管理操作审计（`LogTypeManage`，含映射变更）、系统事件（`LogTypeSystem`）、错误（`LogTypeError`）；支持按操作人/时间/类型筛选。 |
| US-A8【移出本轮 UAT】 | 作为管理员，我希望对敏感操作发起审批，以便风险可控。 | **本轮不验收**（需开发，降级为后续迭代）。目标行为：充值/提额/组与映射变更等敏感操作需审批后才生效；审批人可同意/驳回；全程留痕。 |

---

## 5. 非功能需求

### 5.1 性能

| 指标 | 要求 | 测量方法 |
|---|---|---|
| 转发额外延迟 | 网关 + 路由选择额外开销 ≤ 20ms（P95，不含上游耗时）。 | **基线对比**：同一压测流量分别直压 LiteLLM（绕过网关）与经 new-api 转发，两组 P95 差值即网关开销（消除网络抖动变量）；辅以 mock 上游隔离上游处理时间；样本 ≥ 10,000 请求，混合流式/非流式。 |
| 并发 | 单实例支持 ≥ 1,000 并发请求；水平扩容后线性提升。 | k6 阶梯加压至错误率拐点；对比 1/2/4 副本吞吐线性度。单实例基准规格：**4 vCPU / 8GB**（文档假设值，经业务确认，容量规划时修正；UAT 验收以测试环境实测规格（附录 §13「实测硬件」）为准；见附录 §12）。 |
| 缓存 | 渠道/能力选择走内存缓存（Redis + LRU 混合），避免每次请求查询 DB。 | 代码审查清单：`middleware/distributor.go`、`model/channel_cache.go`、`service/channel_select.go` 热路径无同步 DB 查询；GORM 慢查询日志（`SQL_SLOW_THRESHOLD_MS=200`）无热路径命中。**进程级指标不暴露 `/metrics`，QPS/延迟由 gin 访问日志 → CH 覆盖。** |
| 批量对账 | 大日志量下汇总查询（按用户/渠道/模型）响应 ≤ 2s（需索引）。 | ClickHouse `logs` 表（**亿级行基线指 CH，非 SpendLogs**）运行附录 §10.4 聚合 SQL，带 `created_at` 范围实测。 |

### 5.2 安全

| 指标 | 要求 |
|---|---|
| 密钥存储 | 上游渠道 Key、API Key 均加密存储，日志/接口输出脱敏，不落明文。 |
| 鉴权 | JWT / OAuth / Passkey / WebAuthn；敏感操作二次验证（Secure Verification）。 |
| 权限 | 细粒度管理员权限（`AdminPermissions`），普通用户仅见本人数据；日志 `admin_info` 字段仅管理员可见。 |
| 审计 | 关键操作全程审计，含操作人、时间、对象、变更前后。 |
| 输入校验 | 所有用户可控数量（图片张数、时长、max_tokens）做上界校验，拒绝越界值。 |

### 5.3 可用性

| 指标 | 要求 |
|---|---|
| 故障转移 | **由 LiteLLM 负责**：上游部署失败时自动重试并切换至同 model 别名下的其他部署；New API 侧不感知具体切换过程。**实测注意：切换非瞬时**——最优档进入冷却期间会返回若干 5xx；生产不允许丢请求时应改用 `least-busy` + 显式 `fallbacks`，或启用 `enable_health_check_routing`。 |
| 熔断恢复 | **由 LiteLLM 负责**：失败部署被移出可用池，冷却期满自动恢复；New API 侧不感知。 |
| 接入点高可用 | New API → LiteLLM 接入点应支持多实例与健康检查；不可达时快速失败并**退还预扣配额**（见 UC-01 E5）。 |
| 数据一致性 | 预扣/结算保证账实一致；**所有失败路径均退还预扣配额**，不产生负数扣费或账目漂移。 |

### 5.4 可扩展性

| 指标 | 要求 |
|---|---|
| 多租户 | **以用户组为隔离单元**：新增「一个组 + 一条组→LiteLLM Model 映射」即完成新租户/新策略档位接入，不改动网关主链路，也不影响既有组。 |
| 多供应商 | 新增供应商在 **LiteLLM** 中完成（新增部署 + 加入 model 别名），**New API 无需改动**；支持 40+ 供应商。 |
| 路由策略可扩展 | 新增路由策略（负载均衡算法、故障转移规则、预算/标签策略）在 LiteLLM 中完成；New API 通过新增组映射即可消费，**网关零改动**。 |
| 数据库 | SQLite / MySQL / PostgreSQL 三库兼容。 |
| 国际化 | 前端 i18n 支持多语言（en / zh / zh-TW / fr / ru / ja / vi）。 |

---

## 6. 业务规则

| 编号 | 规则 | 说明 |
|---|---|---|
| **BR-1** | **计费单位** | 采用「按 token + 按请求」混合计费。文本/对话类按 token（输入/输出分开定价，支持补全、缓存、图片、音频差异化倍率）；图片/任务/视频类按次/按量计费（PerCall），可叠加按 token 计费。统一换算（**两层口径，相差 1000 倍**）：配额存储层 `1 USD = 500_000 内部单位`（`QuotaPerUnit = 500_000`）；定价层 `USD = 500`（$0.002=1）；汇率 `1 USD = 7.3 RMB`（`USD2RMB`）。**对账与验收一律以存储层为准**。 |
| **BR-2** | **差异化定价** | 最终费率 = 模型倍率/价格 × 组倍率 × 计费单位倍率；支持分层表达式计费（`billingexpr`）。 |
| **BR-3** | **配额层级** | 三层独立约束——用户总配额（`User.Quota`）→ Token 额度（`Token.RemainQuota`/`UnlimitedQuota`）→ 模型限制（`ModelLimits`）。任一不满足即拒绝。 |
| **BR-4** | **路由策略归属（核心约束）** | **所有路由策略——负载均衡、故障转移、优先级、重试、超时、冷却、熔断——均由 LiteLLM 定义与执行。New API 不做任何部署级选择。** New API 对路由的唯一影响方式：为「组」配置映射的 `LiteLLMModelName`。<br>注：new-api 会按分组选择渠道，但该渠道仅是**映射载体**（各渠道 `BaseURL` 相同，均指向 LiteLLM），不构成部署级路由决策——真正的部署选取仍在 LiteLLM。 |
| **BR-5** | **组 → 模型映射规则** | 一个组在任一时刻**有且仅有一个生效的**「组 → LiteLLM Model」映射；且**一组一映射、严格独占**——一个 LiteLLM Model 名只能被一个组引用（原 A5 业务决策）。组未配置映射或映射禁用时，该组请求**一律拒绝（不转发、不扣费）**。 |
| **BR-6** | **计费安全不变式** | ① 任何作为计费乘数的用户可控量（图片张数、视频时长、批次数量、max_tokens）必须先做上界校验（400 拒绝）。② 媒体元数据时长、上游扣减数值等不可信输入做饱和截断。③ 禁止裸 `int()` 强转配额/额度；统一走 `common.QuotaFromFloat` / `QuotaRound` / `QuotaFromDecimal` 等集中转换。④ 禁止产生负数扣费（信用）；越界值记 `QuotaClamp` 并埋 `admin_info.quota_saturation` 告警。⑤ 预扣费阶段额度不足即失败，不允许静默回绕。 |
| **BR-7** | **审计保留**【移出本轮 UAT】 | 请求/消费/审计日志保留期由管理员配置，到期归档或清理；清理动作记 `LogTypeSystem`。**本轮不验收**（需开发，降级为后续迭代）。 |
| **BR-8** | **审批**【移出本轮 UAT】 | 充值、提额、供应商（渠道）变更等敏感操作须经审批后生效；审批通过/驳回全程留痕，未审批不生效。**本轮不验收**（需开发，降级为后续迭代）。 |
| **BR-9** | **隔离边界** | 用户仅能访问其所属组；组决定映射到哪个 LiteLLM Model、进而决定可用上游池。用户**不能越组访问**，也不能直接指定上游供应商或路由策略。 |
| **BR-10** | **失败不收费** | 任何未成功返回上游结果的路径（组无映射、LiteLLM 无此 model、故障转移耗尽、接入点不可达、预扣失败），**必须退还预扣配额，不得计入消费**。 |
| **BR-11** | **用量口径** | 最终结算用量以 **LiteLLM 返回的用量数据**为准；New API 可用估算值做预扣，但**结算必须用真实返回用量**，不得用估算值计费。LiteLLM 侧的 budget / RPM 限制仅作**二次保护**，**不作为计费依据**（原 A6 业务决策）。 |
| **BR-12** | **映射变更即时生效** | new-api 侧映射的启用/禁用/修改须**即时生效**（刷新缓存），无需重启；变更记 `LogTypeManage` 并保留变更前后值。**注意：LiteLLM 侧配置变更不是即时的**（实测：`--reload` ≈9–18s、重启容器 ≈22–32s、DB-config 轮询默认 30s）——涉及上游价格 / 部署调整时按此预估生效时间。 |
| **BR-13** | **分组渠道隔离（必守）** | `Ability`（`Group` × `Model` → `ChannelId`）**必须保证每个分组只能选中自己的那条渠道**。若某分组可同时选中多条映射渠道，`Relay()` 的重试循环（`controller/relay.go:194-244`）再次 `getChannel()` 时可能选到另一分组的渠道，导致该用户被映射成另一个 `model_name`，从而**串入其他分组的上游池**。**运营禁令：禁止给任何 Token 设置 `Group=auto` + `CrossGroupRetry=true`**——auto 分组下 `CacheGetRandomSatisfiedChannel`（`channel_select.go:84-150`）会跨组选择，架空本条隔离；该配置组合是产品允许的合法配置，必须靠运营规范与上线检查（附录 §11.7）杜绝。 |
| **BR-14** | **并发配置变更** | 同一分组映射被多个管理员并发修改时：**最后写入生效**；双方变更均记 `LogTypeManage`（含变更前后值），可追溯；敏感变更通过变更单流程串行化（审批流属后续迭代，当前为运营约定）。 |
| **BR-15** | **网络分区** | new-api ↔ LiteLLM 网络不可达时**不降级直连**（A2 已否决兜底直连，见 §8.2）：快速失败 + 全额退款（BR-10）+ 接入点告警；分区期间该分组服务不可用，恢复后自动恢复。 |
| **BR-16** | **计算与执行分离** | 请求热路径（Python 插件）**不得直接查询历史数据源**（CH / SpendLogs）；只能读取 **Go sidecar 产出的规则快照**（§1.2.6）。插件内只允许：读快照 + 读 `RoutingContext` 上下文。 |
| **BR-17** | **快照降级不阻断** | 插件读快照必须设**超时（≤5ms）**与**失败/过期放行**：快照缺失、读取超时或已过期时，按默认规则放行（不收窄候选），**不得阻塞或失败请求**。降级事件需可观测（计数/日志）。 |

---

## 7. 验收测试场景映射

> **验收方分配**：AC-01~10、14~22、24、26、29、31 —— new-api 团队；AC-11~13、23、25、27~28 —— **LiteLLM 运维团队**（需参与 UAT，验证断言见附录 §9.3 / §9.4）；AC-20、30 —— 两方联合；**AC-32、33 —— 策略开发团队**（Go sidecar + Python 插件，§1.2.6），**随 sidecar 实现完成后验收**。
> **BR-13 三件套按序执行**：AC-29（分组注册）→ AC-24（渠道隔离）→ AC-01（映射生效），存在依赖关系。

| 场景 ID | 验收场景 | 关联用例/用户故事 | 预期结果 | 通过标准 |
|---|---|---|---|---|
| AC-01 | **组 → LiteLLM 模型映射生效** | UC-01 / US-A2 / BR-5 | 携带组 A 的请求在转发时被替换为组 A 映射的 LiteLLM Model 名 | 日志「映射后 model 名」= 该分组渠道的 `model_mapping` 配置值 |
| AC-02 | **不同组命中不同 LiteLLM 策略** | UC-01 / BR-5 | 组 A、组 B 分别映射到不同 LiteLLM Model，请求落到不同上游池 | 两组日志「映射后 model 名」不同，且上游命中不同池 |
| AC-03 | **组未配置映射时拒绝** | UC-01 E1 / BR-5 / BR-10 | 该组请求被拒绝，不转发、不扣费 | 返回 4xx；LiteLLM 无调用记录；无消费日志 |
| AC-04 | **映射禁用即时生效** | UC-06 E3 / BR-12 | 禁用映射后该组请求立即被拒绝 | 无需重启，下一条请求即拒绝；变更记 `LogTypeManage` |
| AC-05 | 按 token 计费结算（用量取自 LiteLLM） | UC-02 / US-U3 / BR-11 | 按 LiteLLM 返回的真实用量结算，多退少补 | 结算后 `UsedQuota` 与 LiteLLM 返回用量换算值一致（**按存储层 `QuotaPerUnit = 500_000/USD` 换算，勿用 ratio 层 `USD=500`**，见 §1.4） |
| AC-06 | 按次计费（图片/任务） | UC-02 / US-U5 | 按请求次数计费，与 token 无关 | 账单配额 = 次数 × 单价 |
| AC-07 | 余额不足拒绝 | UC-02 / BR-6 | 预扣失败返回额度不足，不转发至 LiteLLM | LiteLLM 侧无此请求记录 |
| AC-08 | 溢出不产生负数扣费 | UC-02 / BR-6 | 异常大 token 数被饱和截断并告警 | 无负数余额，日志含 quota_saturation |
| AC-09 | 禁用/过期 Key 拒绝 | UC-03 / US-U4 | 返回 401，不进入分发 | 日志记录鉴权失败 |
| AC-10 | Token 模型限制生效 | UC-03 / BR-3 | 白名单外模型被拒绝 | 越权请求失败 |
| AC-11 | LiteLLM 负载均衡（**LiteLLM 侧验收**） | UC-04 / US-A4 | 同 model 别名下多部署按配置算法分布；**算法正确性**：构造已知价格部署集，验证选中最低价（cost-based 语义，见附录 §9.3 选路算法） | 多次采样，分布符合 LiteLLM 配置；已知价格集下命中预期部署 |
| AC-12 | LiteLLM 故障转移（**LiteLLM 侧验收**） | UC-04 / 5.3 | 主部署失败后自动切至备用部署，客户端无感 | 请求成功；LiteLLM 侧日志显示发生切换。**自动化断言**：死端口模拟宕机，冷却期内该部署无流量、恢复后重新命中（可脚本化，见附录 §9.3 验证断言） |
| AC-13 | LiteLLM 熔断恢复（**LiteLLM 侧验收**） | UC-04 / 5.3 | 失败部署被移出可用池，冷却期满自动恢复 | 冷却期内该部署无流量；冷却后可再次命中 |
| AC-14 | LiteLLM 无此 model 名时退款 | UC-01 E3 / BR-10 | 映射引用不存在的 model 名 → 报错并退还预扣 | 无消费记录，余额不变 |
| AC-15 | 故障转移耗尽时退款 | UC-01 E4 / BR-10 | 全部上游失败 → 透传错误并退还预扣 | 无消费记录，余额不变 |
| AC-16 | 接入点不可达时退款 | UC-01 E5 / BR-10 | LiteLLM 接入点不可达 → 502/503 并退还预扣 | 无消费记录，余额不变 |
| AC-17 | 用户切换组即切换路由策略 | UC-03 / US-U7 | 修改 Key 所属组后，请求改走新组映射的 LiteLLM Model | 日志「映射后 model 名」随之变化；无权的组不可选 |
| AC-18 | 端到端全链路可追溯 | UC-05 / US-U6 | new-api 侧单条日志含：鉴权 → 组 → 映射后 model 名 → 用量 → 计费 → 时延；跨系统归因按 §8.2 A7 走**统计级对齐**（分钟 × 分组） | 按 `RequestId` 检索到 new-api 侧完整链路；行级跨库追溯依赖 A7 微开发项（未批准） |
| AC-19 | 用户仅见本人数据 | US-U6 / BR-9 | 普通用户看不到他人日志/用量 | 越权访问返回 403 或无数据 |
| AC-20 | 管理员全局统计准确（含组/映射维度） | US-A6 | 统计值与日志汇总一致，且能按组 / 映射模型下钻 | 抽查一致 |
| AC-21 | 审计日志保留策略 | BR-7 | **本轮不适用**（已移出 UAT 范围，降级为后续迭代） | — |
| AC-22 | 敏感操作审批流（含映射变更） | US-A8 / BR-8 | **本轮不适用**（已移出 UAT 范围，降级为后续迭代） | — |
| AC-23 | **路由插件确实被加载**（防静默忽略） | §1.2.5 / UC-04 步骤 7 | 用 `router_settings.plugins`（点路径字符串）配置时插件被加载并执行 | ① 代理启动日志**无** "not a valid argument for Router.__init__()… Ignoring this key" 警告；② **强制**：测试用例注入 spy（或插件内计数日志）断言 `run()` 调用次数 ≥ 1。**反向验证**：误用 `routing_plugins` 时插件不执行，此场景必须判不通过 |
| AC-24 | **分组渠道隔离（防重试串组）** | BR-13 / §1.2.4 | 令 `cost` 分组的渠道失败触发重试，重试**不得**选中 `quality` 分组的渠道 | 重试后日志中 `UpstreamModelName` 仍为 `g-cost`；`use_channel` 列表只含 cost 分组的渠道；前置：不存在 `Group=auto` 的 Token（BR-13 禁令） |
| AC-25 | **同 model group 内部署可区分** | §1.2.5 | 同一 model group 内各 deployment 配置**不同**的 `litellm_params.model` 时，插件可按字符串单独剔除某一部署 | `candidate_models` 各元素互不相同；剔除一个后另一部署仍可用（不抛 "No deployments left"） |
| AC-26 | **映射不影响计费口径** | C6 / BR-1 | 客户端请求 `echo-test`、被映射为 `g-cost` 时，计费按 `echo-test` 的倍率计算 | 消费日志 `ModelName` = `echo-test`；配额与 `echo-test` 定价一致，与 `g-cost` 在 new-api 侧的价格配置无关 |
| AC-27 | **插件配置为模块级实例** | §1.2.5 / C10 | `plugins` 列表项指向**实例**（`my_quality_plugin.quality_plugin`）；指向**类**时启动通过但请求报 `run() missing 'context'` | 用实例 → 请求正常且插件日志输出；用类 → 请求报错（反向验证） |
| AC-28 | **cost-based 价格位置正确性** | §1.2.5 / C9 | 价格放 `litellm_params` 时按价路由生效；放 `model_info` 时不生效（全同价取第一个健康部署） | **生产 DB-config 模式 ≤30s 收敛后**（附录 §11.3）路由切换，断言 `SpendLogs.model_id` 变化；测试环境 `--reload` ≈9–18s。价格误放 `model_info` 时改价无效果 |
| AC-29 | **分组未注册时的鉴权拦截** | UC-06 路径 A 步骤 2 | 分组未注册进 `GroupRatio` / `UserUsableGroups` 时，该组 Token 调用被 403 | 未注册 → 403「无权访问 xx 分组」；注册后 → 正常放行并命中该组渠道 |
| AC-30 | **故障切换期间的部分失败可观测** | C11 / §5.3 | 最优档宕机 → 冷却期出现 5xx，随后流量落次优档；恢复后回切 | 实测形态复现：前 N 个 5xx（冷却）→ 次优档成功；恢复后回最优档。**自动化断言**：死端口模拟 + 冷却期/恢复期流量断言（可脚本化，见附录 §9.3） |
| AC-31 | **跨库统计级对账成立**（A7 口径） | 附录 §10.1 / §10.4 / §8.2 A7 | 同一时间窗（分钟 × 分组）内，CH `logs` 与 LiteLLM `SpendLogs` 对账一致 | **对账字段**：消费计数、错误计数、frt 分位、重试链分布；偏差 ≤ 1%。行级 join 需 A7 微开发项（**未批准**，见 §8.2），不在本轮验收范围 |
| AC-32 | **策略计算 sidecar 产出快照** | BR-16 / §1.2.6 / 附录 §9.1 | Go sidecar 周期性读取历史数据并写入规则快照（Redis，带 TTL 与 schema 版本） | 快照按时产出、key/TTL/schema 版本符合规格；sidecar 重启后快照自动重建 |
| AC-33 | **快照降级不阻断请求** | BR-17 / §1.2.6 | 快照缺失 / 读取超时 / 已过期时，插件按默认规则放行 | 三种故障注入下请求均成功（不 5xx、不挂起）；观测到降级事件计数 |

---

## 8. 假设闭环与技术前提（源码核实 + 业务决策记录）

### 8.1 已通过源码核实的技术前提（非假设，可作为设计依据）

> **实测佐证**：以下 C1–C11 已在测试环境（new-api `v1.0.0-rc.30` + litellm `v1.99.1`，全 `mock_response` 零真实费用）完成端到端验证，测试套件与报告见**外部测试环境目录 `litellm-test/`**（本机 `/mnt/d/yecll/Documents/LocalCode/zzz/litellm-test`，随项目交付、不在本仓库内；`README.md` 含实测记录，`run.sh` 提供 `groups-verify` / `gcost-failover` / `price-change` 可复跑用例）。**本文所有行号引用以该版本为准**（版本锚点）；两侧代码活跃演进，升级后行号需复核。

| # | 结论 | 源码依据 |
|---|---|---|
| C1 | **LiteLLM 无需改造**——「组 → 策略」在 LiteLLM 有原生对应物（`model_group_alias` + `routing_groups`）。 | `litellm/router.py:428, 441-449, 452`；`litellm/types/router.py:45-55, 58-68` |
| C2 | **LiteLLM 可作为 new-api 的 OpenAI 兼容上游**——`Channel.BaseURL` 可配置为任意端点，OpenAI 适配器用它拼请求 URL。 | `model/channel.go:35 BaseURL`；`relay/channel/openai/adaptor.go:105-116 GetRequestURL` 使用 `info.ChannelBaseUrl` |
| C3 | **new-api 已具备「分组」解析能力**——`TokenAuth()` 解析出 `ContextKeyUsingGroup` 并完成分组使用权校验，是「分组 → 渠道」选择的输入。 | `middleware/auth.go:459-476` |
| C4 | **new-api 侧零改造点**——「分组 → 模型」映射由现有配置能力（分组注册 + 分组专属渠道 + 渠道 `model_mapping` + `Ability`）承载，**无需改动任何 Go 代码**；预估→预扣→重试→退款→日志链路全部复用。已实测端到端打通。 | `relay/helper/model_mapped.go:13`；`controller/relay.go:71-256`；实测报告 |
| C5 | **两侧均原生支持会话粘性**——new-api 有渠道亲和性，LiteLLM 有 `deployment_affinity_ttl_seconds` / `model_group_affinity_config`。 | `service/channel_affinity.go`；`litellm/router.py:456-457` |
| **C6** | **`model_mapping` 改写上游 model 但不影响计费口径**——`ModelMappedHelper` 把 `OriginModelName` 按映射链改写为 `UpstreamModelName` 并 `request.SetModelName()`；而计费发生在 relay helper **之前**，用 `OriginModelName`。 | `relay/helper/model_mapped.go:13-63`；`controller/relay.go:156 ModelPriceHelper` |
| **C7** | **new-api 侧可实现「零代码」分组→模型映射**——利用现有 `Channel.ModelMapping` + 分组隔离渠道（`Ability`）即可，无需改动 `Distribute()`。`ModelMappedHelper` 经 context key `"model_mapping"` 读取（`constant/context_key.go:36`，常量值即该字符串）。 | `model/channel.go:42 ModelMapping`；`relay/helper/model_mapped.go:13-63`；`constant/context_key.go:36` |
| **C8** | **路由插件接口已核实**——`async def run(context: RoutingContext)`；`RoutingContext` **无 `model` 字段**；`candidate_models` 为 `list[str]`（取 `litellm_params.model`）；配置键是 `router_settings.plugins`（点路径字符串）。 | `types/router.py:937-964`；`router.py:11563-11631`；`proxy/proxy_server.py:5499-5517, 4037-4055` |
| **C9** | **cost-based-routing 的价格必须放 `litellm_params`**（`input_cost_per_token` / `output_cost_per_token`）；放 `model_info` 被**静默忽略** → 全部署同价 → 平局取「第一个健康部署」，看似按价路由实则不是。 | 实测报告；`router_strategy/lowest_cost.py` |
| **C10** | **路由插件必须配置为模块级实例**（非类，`get_instance_fn` 只 `getattr` 不实例化）；Router 自动填充 `metadata["model_group"]`，插件靠它实现「仅对某分组生效」——插件是全局实例，**必须**在内部判断分组后放行。 | 实测报告；`proxy_server.py:4038`；`router.py:3851, 4272, 4405` |
| **C11** | **故障切换非瞬时**——最优档进入冷却期间会返回 5xx（实测三档切换各阶段均有 500）；恢复后自动回切。 | 实测报告（三档故障切换，10 请求/阶段） |

### 8.2 假设闭环记录（全部已关闭）

原「待确认假设」已全部闭环，处理结果留档备查：

| 编号 | 原假设 | 处理结果 |
|---|---|---|
| A1 | 模型名替换时机 | **关闭**：由渠道级 `model_mapping` 改写（`ModelMappedHelper`），见 §1.2.4 / C6 |
| A2 | New API 上游形态 | **关闭**：每分组一条 `Type=OpenAI` 渠道指向 LiteLLM；`Channel` / `Ability` 承担「分组 → 渠道」选择，不做部署级路由（见 §1.2.4；兜底直连方案与 BR-4 冲突，已否决） |
| A3 | 计费定价口径 | **关闭**：以客户端原始 model 名定价（源码核实，移入 §8.1 C6） |
| A4 | 映射校验强度 | **关闭**：零代码边界内无自动校验，靠 `/v1/models` 人工核对（见 UC-06） |
| A5 | 多组共享策略 | **关闭（业务决策）**：**一组一映射，严格独占**——一个 LiteLLM Model 名只能被一个组引用；已落入 BR-5 |
| A6 | LiteLLM budget 是否参与计费 | **关闭（业务决策）**：**不参与**——New API 是配额与计费的唯一权威，LiteLLM 的 budget / RPM 限制仅作二次保护、不作计费依据；已落入 BR-11 |
| A7 | 跨库行级 join 可行性 | **关闭（零代码决策）**：全库检索确认 relay 链路**无 `UpstreamRequestId` 写入点**（字段/索引存在但恒为空），行级 join 需微开发项（relay 响应处理处写入该字段），**未批准**；跨库分析降级为**统计级对齐**（分钟窗 × 分组聚合，偏差 ≤1%，零代码），见附录 §10.1 / §10.4；行级 join 列为后续可选微开发项 |

---

## 附录：技术设计与运维文档（SRS-TechOps.md）

> 原 §9（路由策略规格）、§10（可观测数据资产）、§11（生产部署方案）已拆分至独立文档 **`docs/srs/SRS-TechOps.md`**，**章节编号沿用本文档**（主文档中的「附录 §9.3」即该文档 §9.3）。

| 附录章节 | 内容 | 主要读者 |
|---|---|---|
| 附录 §9 | 上线路由策略规格（模板 + 已上线策略 `cost-based-routing` / `my_quality_plugin`） | 运维 / 后端开发 |
| 附录 §10 | 可观测数据资产与策略 / ML / 实验平台支撑 | 数据分析 / 算法 |
| 附录 §11 | 生产环境部署方案（拓扑 / 配置 / 连续性 / 监控 / 上线清单） | 运维 |
| 附录 §12 | 后续迭代需求池（M5–M14，不阻塞本轮 UAT） | 产品 / 运维 |
| 附录 §13 | 测试环境部署方案（单机 Docker Compose，复刻生产拓扑含监控/分析平面） | UAT 验收者 / 开发 |

**阅读指南**：UAT 验收者只需本文 §0–§8 与 §7 验收场景；验收断言的执行细节见附录 §9.3 / §9.4。
