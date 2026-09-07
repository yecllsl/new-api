# SRS.md 评审报告

| 项目 | 内容 |
|---|---|
| 评审对象 | `docs/srs/SRS.md`（v1.0 UAT 验收稿） |
| 评审方式 | 对照两侧源码逐条抽查（约 40 处 `file:line` 级引用），覆盖 new-api 与 litellm 两个工作区 |
| 评审日期 | 2026-09-06 |
| 总体结论 | 文档质量高，源码断言抽查准确率约 95%；核心架构结论（零代码映射、计费口径、插件坑位、cost-based 语义）全部成立。存在 4 个 P1、4 个 P2、3 个 P3 问题，详见下文 |

---

## 1. 核实通过的关键断言（抽样）

- **C6 计费口径**：`Relay()`（[relay.go:148-171](file:///home/yecll/github/new-api/controller/relay.go#L148-L171)）中 `EstimateRequestToken` → `ModelPriceHelper` → `PreConsumeBilling` 确实发生在 relay helper（`ModelMappedHelper`）之前；消费日志 `ModelName` 取 `relayInfo.OriginModelName`（[text_quota.go:233](file:///home/yecll/github/new-api/service/text_quota.go#L233)、[quota.go:324](file:///home/yecll/github/new-api/service/quota.go#L324)）——AC-26 成立。
- **C7 零代码映射**：`Distribute()` 经 `SetupContextForSelectedChannel` 写入 `model_mapping`（context key 即 `"model_mapping"`，[context_key.go:36](file:///home/yecll/github/new-api/constant/context_key.go#L36)；distributor.go:463），`ModelMappedHelper` 读取并链式改写为 `UpstreamModelName`（[model_mapped.go:13-63](file:///home/yecll/github/new-api/relay/helper/model_mapped.go#L13-L63)）。
- **C3 分组解析**：[auth.go:459-476](file:///home/yecll/github/new-api/middleware/auth.go#L459-L476) 的 `GetUserUsableGroups` + `ContainsGroupRatio` 双重校验、403 文案与 AC-29 一致。
- **C8/C10 插件接口**：`RoutingContext` 五字段、无 `model` 字段、`candidate_models` 为 `litellm_params.model` 字符串列表、过滤到空 raise `ValueError`、`iscoroutinefunction` 启动校验、`routing_plugins` 键静默 warning——均与 `router.py:11563-11631`、`proxy_server.py:4025-4055, 5499-5517` 吻合。
- **§9.3 cost-based 算法**：价格只读 `litellm_params`、缺省回落 `model_cost` 再回落 **5.0/5.0**、`item_cost = input + output`、稳定排序平局取第一个健康部署、头部过期注释「picks based on response time」——`lowest_cost.py` 逐行属实。
- **§10.2/§10.3 数据字段**：`frt` / `is_model_mapped` / `upstream_model_name` / `admin_info.use_channel` / `quota_saturation`（[log_info_generate.go:82-97](file:///home/yecll/github/new-api/service/log_info_generate.go#L82-L97)）、CH 建表 SQL（[main.go:486-513](file:///home/yecll/github/new-api/model/main.go#L486-L513)）、`ERROR_LOG_ENABLED` 默认 false（[init.go:196](file:///home/yecll/github/new-api/common/init.go#L196)）、`LiteLLM_SpendLogs` schema 位置（schema.prisma:611）均核实无误。
- **日志类型常量**（0–7）、`Log` 结构体字段、`QuotaPerUnit`/`USD2RMB` 常量位置、`_OVERRIDABLE_ROUTING_STRATEGIES` 闭集为 6 种不含 `lar1`（router.py:1199 + :919-925）——属实。

---

## 2. 发现的问题

### P1 — 与实现不符，建议修正

#### P1-1 §1.4 术语表「配额（Quota）」定义有误导性

> 文档原文：「`1 USD = 500 Quota`（`USD2RMB = 7.3`）」

代码是 `QuotaPerUnit = 500 * 1000.0`（[constants.go:22](file:///home/yecll/github/new-api/common/constants.go#L22)），即 **1 USD = 500,000 quota 内部单位**；「$0.002 / 1K tokens」是 $1=500 的**展示层 Quota 单位**，与内部整型单位相差 1000 倍。BR-1 同样只写 `1 USD = 500 Quota`。

**影响**：UAT 对账（AC-05「换算值一致」）若按字面执行会差三个数量级。

**建议**：明确「展示 Quota（$1=500）↔ 内部单位（×1000）」两层口径。另外括号里 `USD2RMB=7.3` 只用于 RMB 换算，与 500 无推导关系，放在此处易误读为因果，建议拆开表述。

#### P1-2 §1.4 `model_group_alias` 类型描述不完整

文档写「类型 `dict[str, str]`」。实际 `Router.__init__` 签名是 `dict[str, str | RouterModelGroupAliasItem]`（[router.py:428](file:///home/yecll/github/litellm/litellm/router.py#L428)），别名项可携带权重等结构。

**影响**：零代码路径不受影响，但作为「源码级」文档应写准。

#### P1-3 §1.5 `Token` 字段处置与 BR-13/AC-24 存在逻辑张力

文档称 `AutoGroups` / `CrossGroupRetry`「为历史字段，**融合架构中不再参与路由**」。但代码中两者**仍是活跃功能**：`TokenGroup == "auto"` 时 `CacheGetRandomSatisfiedChannel`（[channel_select.go:84-150](file:///home/yecll/github/new-api/service/channel_select.go#L84-L150)）会遍历 autoGroups 并可跨组切换（受 `CrossGroupRetry` 控制）；`AutoGroups` 亦有完整的设置项与缓存链路（[token.go:30-55](file:///home/yecll/github/new-api/model/token.go#L30-L55)）。

**准确表述**应是「**本方案约定不使用 `auto` 分组**」，而非「字段不再参与路由」。

**影响**：AC-24 的防串组前提（BR-13）在用户误配 `Group=auto` + `CrossGroupRetry=true` 时被架空，且这是**产品允许的配置**，不是配置事故。

**建议**：在 BR-13 补一句运营禁令——「融合架构下禁止给 Token 设 `Group=auto`」，并加入 §11.7 上线检查清单。

#### P1-4 §11.5「new-api 是否暴露 `/metrics` 未验证（待办）」——现已可闭环

全库检索 `promhttp|/metrics`：**无匹配**。结论可直接落定：new-api **不暴露 Prometheus 指标端点**。

**建议**：§11.5 的「待办」改为确定性表述，避免 UAT 时验收人重复验证。

### P2 — 表述不精确，建议澄清

#### P2-5 §1.2.2 步骤 1/2 行号偏移

中间件链在 [relay-router.go:13-16](file:///home/yecll/github/new-api/router/relay-router.go#L13-L16)（`SetRelayRouter` 起于 L12）；文档写 14-17，整体偏移 1 行。步骤 2 写 70-72，实际 `/v1` 组在 L70-74（`ModelRequestRateLimit` 在 L74，文档步骤 5 写 73）。

**影响**：小问题，但文档自称「源码级」，行号应精确或改用函数名定位。

#### P2-6 §1.2.2 步骤 15 与 §1.2.5 的「闭集 6 种」表述需补充说明

`_OVERRIDABLE_ROUTING_STRATEGIES` = `{simple-shuffle} ∪ _DEFAULT_SELECTOR_ATTR_BY_STRATEGY`（[router.py:1199](file:///home/yecll/github/litellm/litellm/router.py#L1199)，后者定义于 :919-925 含 5 种），合计确为 6 种、不含 `lar1`——**结论正确**。

但注意 `types/router.py:79-84` 的 `RouterConfig.routing_strategy` Literal 只列 4 种（连 `cost-based-routing` 都没有），与 `Router.__init__` 的 7 种（[router.py:441-449](file:///home/yecll/github/litellm/litellm/router.py#L441-L449)，文档引用一致）不同步。

**建议**：加一句「`RouterConfig` 校验模型的 Literal 滞后于 `__init__`，以 `__init__` 为准」，防止 UAT 依据 `types/router.py` 得出错误结论。

#### P2-7 §1.2.4「ModelMappedHelper 按该渠道 model_mapping 改写」的时序不精确

严格说改写发生在 `controller/relay.go` 重试循环内的 `relay.TextHelper()` 中（每轮重试对**当轮选中渠道**的 mapping 生效）。文档步骤 7 表述为 Distribute 之后的静态动作，与 BR-13「重试换渠道 → mapping 可能变化」的机制是同一件事的两面。

**建议**：步骤 7 明确标注「实际执行点在 relay helper（重试循环内）」，与 §1.2.2 步骤 10 呼应。

#### P2-8 AC-31 前提的源码侧风险比文档描述更高

new-api 的 `UpstreamRequestId` 字段存在且有索引（[log.go:79](file:///home/yecll/github/new-api/model/log.go#L79)），但**未检索到 relay 链路中写入该字段的赋值点**（现有引用仅为 DB 建表与查询过滤）。这与 §10.6 缺口 1「未实测」一致，但意味着 AC-31 可能不是「验证一下」而是「**需要开发**」，会触碰零代码约束。

**建议**：把 AC-31 从「上线前必须先验」升级为「先做源码定位确认写入点存在，再进 UAT」；并核实文档已提的兜底方案（new-api 捕获上游 `x-request-id` / litellm 响应头）本身是否零代码——若也需改代码，应在 §8.2 新增一条显式决策记录。

### P3 — 编辑性问题

#### P3-9 §9.3 变更记录表头格式

`| 日期 |变更 | 依据 |` —— 第二列表头缺空格，部分渲染器会破表。

#### P3-10 §1.2.2 引言重复

「下表函数名、常量名、配置字段名取自两侧源码实际实现」同段出现两次。

#### P3-11 版本锚点缺失

文档标注 new-api `v1.0.0-rc.30` + litellm `v1.99.1`。当前工作区 litellm 源码与文档所有行号引用吻合，但建议 §8.1 补注「行号基于 commit/branch X」，因为两侧均在活跃演进（如 `enable_weighted_failover`、`ClassifierPlugin` 等新特性文档未提及，属可接受的滞后）。

---

## 3. 结构性建议（非缺陷）

1. **AC 验收方缺位**：AC-11/12/13/28/30 全是「LiteLLM 侧验收」——本轮 UAT 若只有 new-api 团队参与，这 5 条无明确验收责任人。建议在 §7 加「验收方」列。
2. **BR-5 与 BR-13 的关系标注**：两者是同一约束的两个层面（逻辑独占 vs 物理隔离）。建议在 §7 把 AC-01/AC-24/AC-29 标注为「BR-13 三件套」，UAT 按序执行（先注册 → 再隔离 → 再验映射），并显式标注依赖关系。
3. **§11.3 virtual key 方案的副作用**：收益论证充分，但遗漏一点——每分组 virtual key 意味着 LiteLLM 侧 key 级 `tpm/rpm` 限额与 `routing_groups` 交互时，per-key 策略覆盖（`_get_request_routing_strategy_override`，[router.py:1203](file:///home/yecll/github/litellm/litellm/router.py#L1203)）可能成为**第二个策略入口**，与 BR-4「策略只由 model_group 决定」形成微妙重叠。建议在 §11.3 加一句「virtual key 上不得配置 per-key `routing_strategy` 覆盖」。

---

## 4. 总结

| 级别 | 数量 | 核心风险 |
|---|---|---|
| P1 | 4 | Quota 单位口径（影响 AC-05 判定）、`auto` 分组禁令缺失（架空 BR-13）、`/metrics` 待办可闭环 |
| P2 | 4 | 行号偏移、策略闭集双源不一致、映射时序、AC-31 写入点可能不存在（或击穿零代码约束） |
| P3 | 3 | 表格格式、段落重复、版本锚点 |

最需要修的三处：**P1-1（Quota 口径）**、**P1-3（auto 分组禁令）**、**P2-8（AC-31 写入点）**——前两个影响 UAT 判定正确性，第三个可能把「验证项」变成「开发项」。
