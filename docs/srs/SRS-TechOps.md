# SRS 技术与运维附录（Strategy / Data / Ops）

| 项目 | 内容 |
|---|---|
| 文档定位 | `SRS.md`（主文档，§0–§8 需求与验收）的**技术附录**：路由策略规格、可观测数据资产、生产部署方案 |
| 配套主文档 | `docs/srs/SRS.md` |
| **文档状态** | ✅ **已冻结 · UAT 技术基线**（**v1.1**，2026-09-06）——与主文档同步冻结；冻结后变更须走变更单并升版本<br>**v1.1 例外补充**：§9.2 扩展为全量策略目录（三类划分、作用域与优先级矩阵、6 种闭集、配置示例、坑位清单），均为既有能力梳理，无功能变更 |
| 章节编号 | **沿用主文档编号（§9 / §10 / §11）**，便于两份文档间交叉引用；主文档中的「附录 §9.3」即本文 §9.3 |
| 版本锚点 | 行号基于实测环境 **new-api `v1.0.0-rc.30`** 与 **litellm `v1.99.1`**（litellm 源码位于外部工作区 `/home/yecll/github/litellm`，非本仓库）；两侧均在活跃演进，行号以该版本为准 |
| 阅读对象 | 运维 / 后端开发 / 数据分析；UAT 验收者只需主文档 §0–§8 与 §7 |

> **零代码约束定义**（与主文档 §1.2.6 一致）：不修改 new-api 与 LiteLLM 的**产品源码**；**允许的新增代码仅两处**——
> ① **策略计算 sidecar**（**Go**，独立进程，读历史数据产出规则快照）；
> ② **策略执行插件**（**Python** `.py`，受 LiteLLM `RoutingPlugin` 接口限制，读快照过滤候选）。
> 其余一律通过配置文件（config.yaml / env）、镜像与部署清单、DB-config 数据完成。

---

## 9. 上线路由策略规格（Strategy Specs）

> 本章是**路由策略上线的唯一规格来源**。每个上线路由策略必须按 §9.1 模板建立一节，描述粒度以「可直接改写为 Python 部署脚本」为准——脚本动作 = 写配置 → reload/重启 → 就绪检查 → 执行验证断言。
> 新增策略追加 §9.5、§9.6 …，**不得修改模板结构**；策略清单见 §9.2。

### 9.1 策略规格模板（后续策略必须沿用）

| 字段 | 说明 |
|---|---|
| **策略 ID** | LiteLLM `routing_strategy` 字面量（硬编码闭集之一，见主文档 §1.2.5 边界说明）或插件实例名 |
| **内部实现** | 实现类与源码位置 |
| **生效范围** | 全局（`router_settings.routing_strategy`）或按分组（`routing_groups[].routing_strategy`）或插件内按组放行 |
| **目标与语义** | 一句话说明该策略解决什么问题 |
| **选路算法** | 源码级描述：输入 → 过滤 → 打分 → 选择，标注 `file:line` |
| **输入依赖** | 静态配置字段 + 运行时状态（缓存 / 计数器） |
| **配置模板** | 可直接部署的 YAML 片段 |
| **部署脚本动作** | 上线的原子步骤（写配置 → reload/重启 → 就绪检查） |
| **验证断言** | 可自动执行的验证与预期结果（对应主文档 §7 AC 场景） |
| **已知边界与坑** | 实测 / 源码发现的行为陷阱 |
| **变更记录** | 上线 / 改价 / 回滚历史 |
| **策略计算（Go sidecar）** | 计算逻辑入口、触发周期、输入数据源（CH `logs` / SpendLogs **只读**）、计算耗时预算 |
| **规则快照** | 快照介质与 key（推荐 Redis）、**TTL**、**schema 版本**、字段结构、降级默认值 |
| **策略执行（Python 插件）** | 插件实例路径（`router_settings.plugins`）、读快照超时（≤5ms）、降级行为（BR-17） |

### 9.2 策略清单

| 策略 ID | 名称 | 生效范围 | 策略计算（Go sidecar） | 策略执行（Python 插件） | 状态 | 规格 |
|---|---|---|---|---|---|---|
| `cost-based-routing` | 最低成本路由 | 全局默认（当前服务 `g-cost` 分组） | 无（内置策略，价格由配置直接给出） | 无（内置策略） | 无 | 无 | **已上线**（实测验证） | §9.3 |
| `my_quality_plugin.quality_plugin` | 分组候选过滤插件 | Router 全局挂载，仅对 `g-quality` 生效 | 当前：规则内置于插件常量<br>后续：**迁移至 Go sidecar 产出快照** | `my_quality_plugin.quality_plugin`（读快照后过滤候选） | **已上线**（实测验证） | §9.4 |

> **演进方向**：所有需要「读历史数据」的策略，计算逻辑一律下沉到 **Go sidecar**（§1.2.6 / BR-16），Python 插件只保留「读快照 + 收窄候选」的薄执行层。

#### 9.2.1 策略全景：三类

LiteLLM 的路由能力分三类，理解分类是正确配置的前提（`litellm/router_strategy/` 全目录源码核实）：

| 类别 | 成员 | 作用位置 | 能否按模型组配置 |
|---|---|---|---|
| **① 选择器策略**（selector） | `simple-shuffle`、`least-busy`、`usage-based-routing`、`usage-based-routing-v2`、`latency-based-routing`、`cost-based-routing` | 从**健康部署**中选一个 | ✅ |
| **② 过滤器**（filter，非选择器） | `tag_based_routing`、`budget_limiter` | **先过滤**健康部署集，再交给 ① | 部署级（tags / provider） |
| **③ 自定义 / 高级路由器** | `lar1`、complexity_router、quality_router、adaptive_router、auto_router | 替换或增强决策逻辑 | ❌（`set_custom_routing_strategy` 为 Router **全局替换**） |

> `savings_baseline.py` 不是路由器，是 complexity router 的**成本节省反事实基线**。

#### 9.2.2 作用域与优先级（源码确认）

解析入口 `_get_routing_context`（`router.py:1247-1286`），**优先级从高到低**：

```
① 请求级覆盖  request_kwargs["routing_strategy"]
   （由 proxy 从 key / team 的 router_settings 转发）——仅闭集内生效
        ↓
② 模型所属路由组  router_settings.routing_groups
   （group_name 可就是 model 名，或 model 是其成员）
        ↓
③ 隐式 default 组  = router_settings.routing_strategy（+ routing_strategy_args）
```

| 规则 | 源码 | 说明 |
|---|---|---|
| 请求级**闭集** | `router.py:1199` `_OVERRIDABLE_ROUTING_STRATEGIES` | **恰好 6 种**：`simple-shuffle` + 5 个 selector |
| 闭集外处理 | `router.py:1217-1223` | `lar1`、`provider-budget-routing`、未知值 → **warning 后忽略**，坏值不会打挂流量 |
| 组级字段类型 | `types/router.py:52` `routing_strategy: str` | 组级为 `str`，比 `RouterConfig` 的 Literal 宽松 |
| 自定义策略 | `set_custom_routing_strategy` | **全局替换**，不与 `routing_groups` 叠加，不能按组配置 |
| 过滤器 | 作用于健康部署集 | 与 ① 组合使用，不参与上述优先级竞争 |

> **对本方案的意义**：`model_name`（`g-cost` / `g-quality`）与 new-api 分组是 **1:1 映射**（主文档 BR-5 严格独占），因此 **`routing_groups` 就是「按分组指定策略」的原生实现，零代码**——进一步印证主文档 §1.2.3「LiteLLM 侧无需改造」。

#### 9.2.3 全量策略目录

| 策略 | 类型 | 实现逻辑 | 适用场景 | 全局 | 组级 | 请求级 |
|---|---|---|---|:--:|:--:|:--:|
| **simple-shuffle** | 选择器（默认） | 权重加权随机（权重 0 平滑为 100） | 无状态均分、基线 | ✅ | ✅ | ✅ |
| **least-busy** | 选择器 | 选**在途请求数最少**的部署 | 长请求、防堆积 | ✅ | ✅ | ✅ |
| **usage-based-routing** | 选择器 | 窗口内 **TPM/RPM 最低**（`lowest_tpm_rpm.py`） | 配额均衡、防限流 | ✅ | ✅ | ✅ |
| **usage-based-routing-v2** | 选择器 | 同上，但**按单个 model 缓存**（非 model_group），`ttl=60s` → **跨实例可用** | **多副本**部署 | ✅ | ✅ | ✅ |
| **latency-based-routing** | 选择器 | 最低时延（流式取 **TTFT**）；`RoutingArgs: ttl=1h / lowest_latency_buffer=0 / max_latency_list_size=10` | 时延敏感 | ✅ | ✅ | ✅ |
| **cost-based-routing** | 选择器 | `input+output` 单价最低 + TPM/RPM 超限剔除；稳定排序平局取首个健康部署（详见 §9.3） | 成本优先 | ✅ | ✅ | ✅ |
| **lar1** | 自定义（全局替换） | 读请求 `metadata["lar1"]` 的**置信度**，按阈值分级；默认 `low/medium/high = 0.3/0.5/0.7`（须 `0<low<medium<high<1`） | Agent 按置信度分级 | ✅ **仅全局** | ❌ | ❌ |

**过滤器（与任意选择器组合）**

| 过滤器 | 实现逻辑 | 适用场景 | 配置层级 |
|---|---|---|---|
| **tag-based routing** | 请求 tags 与部署 tags 匹配；`!tag` 排除、`&tag` 必需；默认 tags 部署兜底 | 多团队 / 租户隔离 | 全局 `enable_tag_filtering` + `tag_routing_prefix`；部署级 `litellm_params.tags`；请求 `metadata.tags` |
| **provider budget limiter** | 按 provider 设 `budget_limit` + `time_period`，超限部署被剔除 | 供应商成本控制 | 全局 `provider_budget_config` |

**高级路由器（CustomLogger，部署或全局挂载）**

| 路由器 | 实现逻辑 | 适用场景 | 作用域 |
|---|---|---|---|
| **complexity router** | 请求分类为 `SIMPLE/MEDIUM/COMPLEX/REASONING` 四档 + `RequestType` 九分类 → 按档选模型 | 按难度降本 | `auto_router/*` 部署或全局 |
| **quality router** | 复用 complexity 分类 → 经 `complexity_to_quality` 映射质量档；候选在 `model_info.litellm_routing_preferences.quality_tier` 声明 | 质量档位路由 | 全局；部署级声明档位；header `min_quality_tier` |
| **adaptive router**（v0） | 7 类 `RequestType` → 每个 `(request_type, model)` 单元 **Thompson Beta 采样**；`quality×0.7 + cost×0.3` 加权取 argmax；后置 regex / 工具调用信号回写，落库 `LiteLLM_AdaptiveRouterState` | **自学习最优**（与 §10.5 ML / 实验平台意图最贴近） | `auto_router/adaptive_router` 部署（**每 Router 仅一个**）；header `x-litellm-min-quality-tier` |
| **auto router** | AutoRouter 模型与编码（`auto_router.py` + `litellm_encoder.py`），会话落 `LiteLLM_AutoRouterSession` | 自动强弱模型分派 | 部署级 |

#### 9.2.4 配置示例

```yaml
# ① 全局默认
router_settings:
  routing_strategy: cost-based-routing
  routing_strategy_args: { ttl: 3600 }

# ② 模型组级（★ 即「按分组 / 按单个模型独立设置」）
router_settings:
  routing_groups:
    - group_name: g-quality              # 可以是 model_name 本身
      models: ["g-quality"]               # 也可以是一组 model
      routing_strategy: latency-based-routing
      routing_strategy_args: { ttl: 3600, lowest_latency_buffer: 0.1 }
    - group_name: g-cost
      models: ["g-cost"]
      routing_strategy: cost-based-routing

# ③ 请求级：在 virtual key / team 的 router_settings.routing_strategy 上配置
#    （由 proxy 转发；必须是 6 种闭集之一，否则 warning 后忽略）

# 过滤器（与任意选择器组合）
router_settings:
  enable_tag_filtering: true
  tag_routing_prefix: "deployment-"
  provider_budget_config:
    openai:    { budget_limit: 100, time_period: 7d }
    anthropic: { budget_limit: 50,  time_period: 1d }

# 高级路由器（部署形态）
model_list:
  - model_name: smart-router
    litellm_params:
      model: auto_router/adaptive_router
      adaptive_router_default_model: gpt-4o-mini
      adaptive_router_config:
        available_models: ["gpt-4o", "gpt-4o-mini"]
        weights: { quality: 0.7, cost: 0.3 }
```

#### 9.2.5 已知坑位

| 策略 | 坑 |
|---|---|
| cost-based | 价格必须放 `litellm_params`，放 `model_info` 静默失效（C9 / §9.3 坑 1） |
| latency-based | 流式看 TTFT；`lowest_latency_buffer` 可设"容忍带"避免抖动切换 |
| usage-based-routing | **v1 按 model_group 缓存，多副本必须用 v2** |
| lar1 | 阈值必须满足 `0 < low < medium < high < 1`，否则构造即抛错；且**只能全局** |
| adaptive router（v0） | 无时延维度；`α+β > 200` 后增量静默丢弃；信号仅 regex 且偏英文；**每 Router 仅限一个** |
| 请求级覆盖 | 超出 6 种闭集一律被忽略——配置后务必看启动/请求日志确认生效 |

### 9.3 策略一：cost-based-routing（最低成本路由）

| 字段 | 内容 |
|---|---|
| **策略 ID** | `cost-based-routing`（LiteLLM 硬编码闭集成员，见主文档 §1.2.5 边界说明） |
| **内部实现** | `LowestCostLoggingHandler`（`litellm/router_strategy/lowest_cost.py`），经 `router.py:924` 映射为 `"lowestcost_logger"` |
| **生效范围** | 当前作为**全局默认**（`router_settings.routing_strategy`）服务 `g-cost` 分组；`g-quality` 由插件接管（§9.4）。如需按分组指定，用 `routing_groups` |
| **目标与语义** | 在同组健康部署中**始终选择静态单价最低**者；最低价档宕机进冷却后自动落到次低价档，恢复后回切 |
| **输入依赖（静态）** | 每部署 `litellm_params.input_cost_per_token` / `output_cost_per_token`（**必需**，见坑 1）；可选 `tpm` / `rpm` 配额上限 |
| **输入依赖（运行时）** | 分钟级 TPM/RPM 计数缓存，key = `{model_group}_map`，由 `async_log_success_event` 写入（`lowest_cost.py:98-167`） |

**选路算法**（源码级，`lowest_cost.py:177-305 async_get_available_deployments`）

1. 读取该 model group 的分钟级用量缓存 `{model_group}_map`（:190）。
2. 遍历健康部署，逐一计算：
   - **单价**：优先取 `litellm_params.input_cost_per_token` / `output_cost_per_token`（:253-257）；缺省回落 LiteLLM 内置 `model_cost` 表（:248、:260-263）；仍缺省则**各取 5.0**（:260、:263）。
   - `item_cost = input_cost + output_cost`（:267）。
   - **配额过滤**：若 `当分钟 tpm + input_tokens > tpm 上限` 或 `rpm + 1 > rpm 上限` 则剔除（:292-295）；上限从部署顶层 / `litellm_params` / `model_info` 读取，缺省无穷大（:234-246）。
3. 候选按 `item_cost` **升序排序取第一个**（:302-304）。`sorted` 为稳定排序 → **同价时保持健康列表原顺序，即「第一个健康部署」**（实测已验证）。
4. 无候选 → 返回 `None`（:299-300），交由上层重试 / fallback 处理。

**已知边界与坑（源码 + 实测）**

| # | 坑 | 依据 |
|---|---|---|
| 1 | **价格必须放 `litellm_params`，放 `model_info` 被静默忽略** → 全部署同价 → 平局取第一个健康部署，**看似按价路由实则不是** | :253-257 只读 `litellm_params`；实测报告 |
| 2 | 未配置价格时回落内置表、再回落 **5.0 / 5.0**——mock 或自定义模型名极易触发「全部同价」 | :259-263 |
| 3 | 单价 = `input + output` **直接相加**，不按请求 token 配比加权——输入/输出价格结构差异大的模型间比较会失真 | :267 |
| 4 | 用量计数只影响 **TPM/RPM 过滤**，不影响单价排序（单价是静态的） | :292-297 |
| 5 | 切换非瞬时：最优档进冷却期间返回 5xx（见主文档 C11 / §5.3）；不允许丢请求 → `least-busy` + 显式 `fallbacks` 或 `enable_health_check_routing` | 实测三档切换 |
| 6 | 源文件头部注释写「picks based on response time」为**过期注释**，勿据此理解策略语义 | `lowest_cost.py:1-2` |
| 7 | `routing_strategy` 闭集与 Literal 不一致 | **见主文档 §1.2.2 步骤 15 注**；`lar1` 在 7 种之内但**不在** per-key/per-group 可指定闭集内 |

**配置模板**（可直接部署，取自实测基线 `configs/baseline_groups.yaml`）

```yaml
model_list:
  - model_name: g-cost                  # ← new-api 分组经渠道 model_mapping 映射到此名
    litellm_params:
      model: openai/gpt-4o-mini
      api_key: mock-key
      mock_response: "RoutedTo=cheap"
      input_cost_per_token: 0.0001      # ← 价格必须放 litellm_params（坑 1）
      output_cost_per_token: 0.0003
    model_info: {id: cost-cheap}
  - model_name: g-cost
    litellm_params:
      model: openai/gpt-4o-mini
      api_key: mock-key
      mock_response: "RoutedTo=mid"
      input_cost_per_token: 0.01
      output_cost_per_token: 0.03
    model_info: {id: cost-mid}
  - model_name: g-cost
    litellm_params:
      model: openai/gpt-4o-mini
      api_key: mock-key
      mock_response: "RoutedTo=high"
      input_cost_per_token: 5
      output_cost_per_token: 15
    model_info: {id: cost-high}

router_settings:
  routing_strategy: cost-based-routing    # 全局默认
```

**部署脚本动作**

1. 生成 / 替换目标 `config.yaml`（保留其他 model group 配置不变）。
2. 生效：测试环境 `docker restart litellm-proxy`；**生产多副本改走 DB-config（≤30s，见 §11.3）**；单实例改价可走 `--reload` 热加载（≈9–18s，见主文档 BR-12）。
3. 就绪检查（健康探活或首个成功请求）。
4. 执行验证断言。

**验证断言（对应主文档 §7 与实测用例 `run.sh`）**

| 断言 | 期望 | 对应 AC / 用例 |
|---|---|---|
| 全健康发 5~10 请求 | 全部落 cheapest 档（`RoutedTo=cheap`） | AC-11 / `groups-verify` |
| cheapest 档宕机（死端口 `:9`） | 冷却期若干 5xx 后落 mid 档 | AC-12 / `gcost-failover` |
| cheapest + mid 档宕机 | 落 high 档 | AC-12 |
| 恢复 | 回切 cheap | AC-12 |
| 在线改价使 mid 最便宜 | 收敛后切 mid，且 `g-quality` 不受影响 | AC-28 / `price-change` |
| 价格误放 `model_info`（反向） | 改价无效果 | AC-28 |

**变更记录**

| 日期 | 变更 | 依据 |
|---|---|---|
| — | 首次上线（g-cost 三档 cost-based），实测通过 | `litellm-test` 实测报告 |

### 9.4 策略二：my_quality_plugin（分组候选过滤插件）

| 字段 | 内容 |
|---|---|
| **策略 ID** | 插件实例 `my_quality_plugin.quality_plugin`（实现 `RoutingPlugin`，**不是** `routing_strategy` 闭集成员） |
| **内部实现** | `plugins/my_quality_plugin.py` 的 `MyQualityPlugin.run()` |
| **生效范围** | Router 全局挂载；插件内部按 `context.metadata["model_group"] == "g-quality"` 判断，非目标组**原样放行**（见主文档 C10） |
| **目标与语义** | 表达内置 `routing_strategy` 无法覆盖的业务规则（本例：质量分组剔除低价候选）——**收窄候选集，选路仍交回 Router** |
| **选路算法** | `run(context)` 内过滤 `context.candidate_models`（元素为 `litellm_params.model` 字符串）；接口与易错点见主文档 §1.2.5 |
| **输入依赖（静态）** | `router_settings.plugins` 指向模块级实例；被剔除的 model 字符串清单 |
| **输入依赖（运行时）** | `context.metadata["model_group"]`（Router 自动填充，`router.py:3851` 等） |
| **配置模板** | `router_settings: { routing_strategy: cost-based-routing, plugins: [my_quality_plugin.quality_plugin] }` |
| **部署脚本动作** | 1. 将 `my_quality_plugin.py` 放入 litellm 配置目录（或 `PYTHONPATH`）；2. config.yaml 增 / 改 `router_settings.plugins`；3. 重启；4. 就绪检查；5. 断言 |
| **验证断言** | `g-quality` 全部落 premium 档；`g-cost` 不受影响（AC-02 / AC-23 / `groups-verify`）；指向类时请求报 `run() missing 'context'`（AC-27 反向） |
| **已知边界与坑** | 全部见主文档 §1.2.5（签名 / 实例非类 / `metadata["model_group"]` / 配置键 / 字典格式 / 过滤到空 raise） |
| **变更记录** | 首次上线（g-quality 两档，剔除 `openai/openrouter-gpt-3.5-turbo`），实测通过 |
| **策略计算（Go sidecar）** | 当前：无（规则为插件内常量）；后续：由 sidecar 统计近期部署质量/时延，产出「需剔除的 model 清单」 |
| **规则快照** | 后续：Redis `strategy:rules:g-quality`，TTL 300s，schema `v1`，字段 `{exclude_models: [...], schema: "v1", updated_at: <unix>}` |
| **降级行为（BR-17）** | 快照缺失 / 读取超时（>5ms）/ 已过期 → 按默认规则放行（不收窄候选），并计一次降级事件 |

---

## 10. 可观测数据资产与策略 / ML / 实验平台支撑

> 本章是 §9 路由策略的**数据字典与数据支撑**，面向三个下游用途：**策略规则计算**（§10.5.1）、**机器学习分析**（§10.5.2）、**实验平台**（§10.5.3）。
> ClickHouse 的建表 SQL、`JSONExtract*` 全量提取式、典型分析 SQL 与性能坑**以 `docs/sidecar/logging-reference.md` 为准**，本章只记录架构角色、join 关系、开关前提与用途映射，避免双处维护同一事实。

### 10.1 数据架构总览

| 存储 | 角色 | 表 |
|---|---|---|
| **ClickHouse**（`LOG_SQL_DSN`） | **分析主战场**：请求级事实表，月分区 + TTL 自动过期 | 仅 `logs` 一张（`model/main.go:486-513`） |
| **主库**（`SQL_DSN`） | 维表：join 维度与原始内容 | `users` / `tokens` / `channels` / `tasks`（唯一存原始输入输出）/ `quota_data` |
| **LiteLLM PostgreSQL**（`DATABASE_URL`） | 部署级归因 + 内容 + 聚合 | `LiteLLM_SpendLogs` / `LiteLLM_ErrorLogs` / `Daily*` / `AuditLog` / `ShadowEval*` |

**跨库关联机制（A7 决策后）**

```
new-api CH logs                    主库维表                LiteLLM PG
├─ request_id（网关自生成）         channel_id ──► channels.model_mapping
├─ group（= 策略档位）                              ├─ model_group（= LiteLLM model_name）
├─ other.upstream_model_name ◄─────────────────────┤ model_id（部署 id）
└─ other.admin_info.use_channel（重试链）            └─ api_base / custom_llm_provider

统计级对齐（A7 当前口径，零代码）：
  CH logs（按分钟窗 × group 聚合消费数/错误数/frt 分位）
    ↔ SpendLogs（同窗按 model_group 聚合请求数/失败率/时延分位）
  对账口径：两侧请求计数偏差 ≤1%
行级 join（upstream_request_id ↔ SpendLogs.request_id）：
  【不可用】—— 全库检索确认 relay 链路无 UpstreamRequestId 写入点，
  字段恒为空（见主文档 §8.2 A7）；启用需批准微开发项，未批准前不做。
```

### 10.2 new-api 侧数据资产

**A. `logs` 结构化字段**（`model/log.go:59-81`，字段清单见主文档 §1.5）——分析重点：`user_id`/`token_id`（用户归因）、`group`（策略档位/实验臂）、`model_name`（计费口径原始名）、`channel_id`、`type`（成败/退款/错误标签）、`use_time`（**整秒精度，仅粗粒度；毫秒级时延用 `other.frt`**）、`quota`、`is_stream`。

> ⚠️ **Quota 两层口径（全文统一）**  
> **对账/验收一律以存储层为准：`QuotaPerUnit = 500_000`（即 1 USD = 500,000 内部单位，`common/constants.go:22`）。**  
> 定价层 `USD = 500`（$0.002=1，`model_ratio.go:14`）仅用于倍率计算，**两层相差 1000 倍**，严禁混用。

**B. `other` JSON**（`service/log_info_generate.go`）——按用途分类：

| 用途 | 字段 |
|---|---|
| **路由归因** | `is_model_mapped`、`upstream_model_name`、`request_conversion`、`request_path` |
| **时延** | **`frt`（首字节延迟 ms，`:82`）** —— ML 时延特征主来源，比 `use_time` 精细 1000 倍 |
| **定价因子** | `model_ratio` / `group_ratio` / `completion_ratio` / `cache_ratio` / `model_price` / `user_group_ratio` / `tool_surcharges` |
| **模态与缓存** | `image` / `image_ratio` / `audio_input` / `audio_output` / `cache_tokens` / `cache_creation_tokens_5m` / `_1h` / `reasoning_effort` |
| **计费机制** | `billing_source` / `billing_mode: tiered_expr` / `matched_tier` / `request_rules` / `subscription_*` 全套 |
| **异常** | `stream_status`（中断原因/错误计数）、`reject_reason`、`admin_info.quota_saturation` |
| **管理侧** | `admin_info.use_channel`（重试链）、`is_multi_key` / `multi_key_index`、渠道亲和信息 |
| **改写审计** | `is_system_prompt_overwritten`、`po`、`op.action`（type=3 审计，语言无关标识） |

**C. 前提开关**（不开则对应数据缺失）：

| 开关 | 默认 | 影响 |
|---|---|---|
| `ERROR_LOG_ENABLED` | **false** | type=5 错误日志不落库 → **算不出失败率**，实验平台必须开启 |
| `LogConsumeEnabled` | true | 关闭后 type=2 完全不写，一切消耗分析失效 |
| `record_ip_log`（用户级） | 各用户自设 | `ip` 字段可能大面积缺失 |
| `LOG_SQL_DSN` + `LOG_SQL_CLICKHOUSE_TTL_DAYS` | 空 / 0 | 指向 CH 才有分析库；TTL 解决长期留存（BR-7 的零代码替代） |

**D. ClickHouse 专属约束**（详见 `logging-reference.md` §11）：`id` 恒为 0（无游标分页）；**无二级索引**，一切查询必须带 `created_at` 范围；`other` 用 `JSONExtract*` 解析；错误日志需 `ERROR_LOG_ENABLED=true`。

**E. 唯一的原始内容**：`tasks.properties.input` / `tasks.data`（异步任务，仅主库）——文本对话的请求体/响应体**全链路不落 new-api 库**。

### 10.3 LiteLLM 侧数据资产

**A. `LiteLLM_SpendLogs`**（`schema.prisma:611-641`，每请求一行，**当前部署已在写**）：

| 字段族 | 字段 |
|---|---|
| 归因 | `request_id`、`session_id`、**`model_id`（部署 id）**、`model_group`、`model`、`custom_llm_provider`、`api_base` |
| 时延 | `startTime` / `endTime` / `request_duration_ms` / **`completionStartTime`**（TTFT = 其与 startTime 差值） |
| 用量成本 | `prompt_tokens` / `completion_tokens` / `total_tokens` / `spend` / `cache_hit` / `cache_key` |
| 内容 | `messages` / `response`（**JSON 全文，注意 PII**） |
| 元数据 | `metadata` JSON（**含 `model_group`、`routing_plugin_signals`**）、`request_tags`、`status`(success/failure)、`team_id` / `end_user` / `requester_ip_address` |

**B. 其他表**：`LiteLLM_ErrorLogs`（失败明细，成功率需与 SpendLogs 联合计算，见 §10.4 口径）；`DailyUserSpend` / `DailyTagSpend` / `DailyGatewayRequests`（免聚合日表）；`LiteLLM_AuditLog`（配置变更 before/after，与 new-api `LogTypeManage` 互补）；**`LiteLLM_ShadowEvalJob/Attempt`**（影子评测基建）与 **`LiteLLM_AdaptiveRouterState`**（ML 策略状态）已预置。

**C. 实时指标（零代码，config.yaml 挂 Prometheus callback）**——自带部署级标签：`litellm_deployment_success_responses` / `failure_responses` / `total_requests`、`litellm_deployment_latency_per_output_token`、`litellm_deployment_cooled_down` / `state`、`litellm_deployment_successful_fallbacks` / `failed_fallbacks`（`types/integrations/prometheus.py:220-239`）。

**D. 请求内实时上下文 `RoutingContext`**（`types/router.py:937-957`，插件可用）：`metadata["model_group"]`、请求自定义 metadata、`candidate_models`、`raw_messages` / `structured_messages`、`signals`（可写，自动持久化到 `SpendLogs.metadata.routing_plugin_signals`，`router.py:11597`）。

### 10.4 部署级质量追踪（上游渠道 × model）

**概念映射**：LiteLLM 的 **deployment**（`model_list` 一项，`model_info.id` + `api_base`）= 真实的「上游渠道 × 模型」；new-api 的 channel 在本方案下只是映射载体。**一个 model group 内的多个上游账号（多 deployment）质量分别可追**。

**路径 1 · 离线聚合（零动作，数据已在写）**

```sql
-- PG / LiteLLM_SpendLogs：按部署聚合质量
SELECT model_id, model_group, api_base,
       count(*)                                                       AS total,
       countIf(status = 'failure')                                    AS failures,
       round(countIf(status = 'failure') / count(), 4)                AS error_rate,
       quantile(0.5)(request_duration_ms)                             AS dur_p50,
       quantile(0.95)(dateDiff('ms', startTime, completionStartTime)) AS ttft_p95_ms,
       sum(cache_hit != '')                                           AS cache_hits
FROM "LiteLLM_SpendLogs"
WHERE startTime > now() - INTERVAL 1 DAY
GROUP BY model_id, model_group, api_base
```

**路径 2 · 实时监控（加一段 config）**：Prometheus callback 的部署级指标（§10.3.C），可接告警。

**路径 3 · 用户侧体验对齐（A7 口径：统计级）**：new-api CH `logs` 按分钟窗 × `group` 聚合（消费数、错误数、`frt` 分位、重试链分布）↔ SpendLogs 同窗按 `model_group` 聚合，两侧对账（偏差 ≤1%）。**不做行级 join**——`UpstreamRequestId` 无写入点（主文档 §8.2 A7）；行级「网关侧失败 vs 上游侧失败」的精确归因需批准微开发项后方可启用。

**两个口径坑**

1. `status="failure"` 由 `metadata.status` 判定（`spend_tracking_utils.py:1236-1244`），且部分失败请求走 `LiteLLM_ErrorLogs` 而非 SpendLogs——**成功率 = success / (success + error_logs)**，或直接用 Prometheus 的 deployment 计数器。
2. 测试环境全是 `mock_response`，质量指标接真实上游前无意义。

### 10.5 用途映射

#### 10.5.1 策略计算（Go sidecar）与策略执行（Python 插件）

三层数据流（对应主文档 §1.2.6）：

```
① 计算  Go sidecar ──读──► CH logs（业务/时延特征）+ SpendLogs（部署质量，只读）
                     ──写──► Redis 快照（key + TTL + schema 版本）
② 执行  Python 插件 ──读──► 快照（≤5ms）+ RoutingContext ──► 收窄 candidate_models ──► Router
③ 分析  SQL 直查 CH / PG（离线规则挖掘，§10.5.2）──► 反哺 ① 的计算逻辑与参数
```

**执行侧可用信号（请求内）**

| 信号 | 来源 | 用途 |
|---|---|---|
| **规则快照** | Go sidecar 产出（Redis） | 主要规则来源：阈值、剔除清单、分组策略参数 |
| `metadata["model_group"]` | Router 自动填充 | 按分组选取快照分片 |
| `candidate_models` | RoutingContext | 可选集约束与收窄目标 |
| `structured_messages` | RoutingContext | 内容感知规则（长度 / 轮次 / 任务类型 / 模态） |
| TPM/RPM 实时计数、冷却集合 | Router 缓存 / 内部状态 | 配额感知、避开不健康档 |
| 请求 metadata | 请求体透传 | 分流桶号 / 特征标记 |

**边界（BR-4 / BR-16 / BR-17）**

- 插件**不得直接查询** CH / SpendLogs——历史数据一律由 sidecar 预计算成快照（BR-16）。
- 快照读取 **≤5ms 超时**；缺失 / 超时 / 过期即**放行**（BR-17），不阻断请求，降级事件可观测。
- 插件内**拿不到** new-api 侧用户身份、余额、配额；用户级规则只能固化进分组定义或快照分片。

#### 10.5.2 机器学习分析（离线特征 / 标签）

**特征表（A7 口径）**：行级 join 未启用前，特征分两条聚合视图构建——① new-api 侧（CH `logs`，用户/计费/时延特征，按请求粒度可用）；② LiteLLM 侧（SpendLogs，部署归因/TTFT/内容特征，按请求粒度可用）；③ 两侧按「分钟窗 × 分组」统计对齐后合并为训练样本（粒度=窗口×分组，非单请求）。若后续批准 A7 微开发项，可升级为单请求粒度行级样本。

| 特征族 | 字段 |
|---|---|
| 用户/租户 | `user_id`、`token_id`、`group`、`ip`（受开关） |
| 请求 | 原始 model、`upstream_model_name`、`model_id`、`custom_llm_provider`、`api_base`、`is_stream`、`request_path`、`reasoning_effort`、模态标记 |
| 内容 | `SpendLogs.messages`（长度/轮次/任务分类；LiteLLM 自带 `RequestType` 九分类枚举可作标注参考） |
| 时延 | `frt`（毫秒）、`request_duration_ms`、TTFT（completionStartTime 差值）、`use_time`（仅秒级，粗特征） |
| 成本 | `quota`、`spend`、各 ratio、cache 命中 |
| 结果 | `type`（成败/退款）、`status`、`stream_status`、重试链 `use_channel`、`quota_saturation` |

**标签候选**：失败/退款、TTFT 超阈值、档位回退事件、成本 vs 质量（需下游反馈）。**可参考的落地形态**：LiteLLM 内置 complexity router 的 `RequestType` 分类器与 `AdaptiveRouterWeights`（quality/cost 加权，`types/router.py:994-1004`）、`ShadowEvalJob` 影子评测。

#### 10.5.3 实验平台

| 环节 | 零代码方案 |
|---|---|
| **分流** | ① 组级：`cost` vs `quality` 分组即天然实验臂；② 请求级：**插件内 hash 分桶**（对 model_group + 请求特征 hash），桶号写入 `context.signals` |
| **分配留痕** | `signals` → `SpendLogs.metadata.routing_plugin_signals` 自动持久化，无需额外采集 |
| **粘性** | 会话级用 `deployment_affinity_ttl_seconds`（`SpendLogs.session_id` 关联） |
| **度量** | 每臂 frt / 错误率 / spend / 档位回退率 / cache 命中——两侧聚合视图（§10.5.2）对齐后计算 |
| **留存** | CH 月分区 + TTL（`LOG_SQL_CLICKHOUSE_TTL_DAYS`） |
| **护栏** | 策略内 TPM/RPM 过滤 + 冷却机制（C11：切换期 5xx 必须计入实验指标） |

### 10.6 前提与已知缺口

| # | 项 | 说明 | 动作 |
|---|---|---|---|
| 1 | **行级 join 不可用（A7 已决策）** | 全库检索确认 relay 链路无 `UpstreamRequestId` 写入点，字段恒为空；行级 join 需微开发项 | 当前用**统计级对齐**（分钟窗×分组，偏差 ≤1%，见 AC-31）；行级 join 列为后续可选微开发项，批准前不排期 |
| 2 | 错误日志默认关闭 | `ERROR_LOG_ENABLED=false` → 无失败率数据 | 实验平台开启前检查 |
| 3 | `other` 需 ETL 拍平 | CH 侧用 `JSONExtract*` 即可，无需 ETL；主库/PG 侧进分析库需拍平 | 分析管道设计 |
| 4 | **内容 PII** | `SpendLogs.messages` / `response` 为全文；new-api 侧全链路不落内容 | 按比例采样落库；审计保留策略（BR-7）已移出本轮 |
| 5 | **用户级实时特征进不了插件** | 架构边界（§10.5.1）；「按用户余额/身份实时分流」是唯一需要动 new-api 代码的场景 | 与零代码约束冲突，需业务方知悉 |
| 6 | LiteLLM 侧用户粒度缺失 | new-api → LiteLLM 用单一渠道 key，`api_key`/`end_user` 无用户区分 | 用户级归因一律走 new-api 侧（分组聚合） |
| 7 | Prometheus / OTel 未接 | 实时质量监控与告警需加 callback 配置（零代码） | 上线质量看板时开启 |

---

## 11. 生产环境部署方案

> 本章给出融合方案的最合理生产部署形态，覆盖**业务连续性**、**分析管道**、**监控告警**三个维度，并新增 **strategy-sidecar（Go 策略计算）** 这一组件的部署规格。全部决策保持零代码约束（新增代码仅限：§1.2.6 的 Go sidecar + Python 插件）；关键事实均标注源码 / 实测依据。

### 11.1 总体拓扑

```
                          ┌─── 监控/分析平面 ──────────────────────────┐
                          │  Prometheus + Grafana + Alertmanager       │
                          │  ClickHouse（logs 分析库，TTL 见 §11.3）     │
                          └──────────────┬─────────────────────────────┘
Client ──► LB/Ingress(TLS) ──► new-api ×N ──┼──► LB(内部) ──► LiteLLM ×M ──► 40+ 上游
              （唯一公网入口）    │         │        （不对外暴露）      │
                                │         │                            │
              MySQL/PG 主库 ◄───┘         │              PostgreSQL ◄──┘
              Redis（共享：缓存+Lua 限流） │              Redis（Router 状态共享）
              ClickHouse（LOG_SQL_DSN）◄──┘
```

**网络原则**：new-api 是唯一公网入口（TLS + WAF）；LiteLLM 端口**不对外发布**，仅内网可达——上游密钥与路由配置的攻击面收敛到内网。

### 11.2 组件规格

| 组件 | 副本 | 角色 / 要点 | 扩缩容依据 |
|---|---|---|---|
| **new-api** | 1 master + ≥2 slave | slave 设 `NODE_TYPE=slave`（`common/init.go:89`）；**后台任务只在 master 跑**（订阅重置 / 系统任务 / auth 清理 / authz 等 8 类，`service/*` 各任务的 `!IsMasterNode` 分支）；模型限流是 Redis Lua 计数（`middleware/rate-limit.go:23`），多副本**必须共享 Redis** | P95 网关开销 ≤20ms（主文档 §5.1）与并发数 |
| **LiteLLM** | ≥2，前置内部 LB | 固定 v1.99.1（显式 tag 升级）；**必须配 `REDIS_URL`**——deployment 的 TPM/RPM 计数与冷却是 DualCache，多副本不共享 Redis 会导致 cost-based 计数失真与重复冷却 | 部署级 5xx 率 / 队列 |
| **主库 MySQL/PG** | HA（主从） | 业务表 + `channels`（映射载体）+ `tasks` | — |
| **LiteLLM PG** | HA | SpendLogs / ErrorLogs / 日聚合 / AuditLog | 磁盘（`messages`/`response` JSON 增长快） |
| **Redis ×2** | 各自独立实例 | new-api 与 litellm **不共用**（键空间 / 淘汰策略互相干扰） | — |
| **ClickHouse** | 单节点起步 | 仅 `logs` 一张表，TTL 见 §11.3 | 查询负载（列存，单机可扛很久） |
| **strategy-sidecar**（策略计算） | 1（**单实例**，多实例会重复计算） | **Go** 独立进程：周期读 CH `logs` + SpendLogs **只读副本** → 产出规则快照写 Redis（TTL + schema 版本）。与 litellm 同机/同网络，不参与请求链路 | 计算耗时、快照产出间隔 |
| **Prometheus + Grafana + Alertmanager** | 1+ | 三层监控（§11.5） | — |

### 11.3 关键配置决策

**new-api（每副本 env）**

```yaml
SQL_DSN: <主库>
LOG_SQL_DSN: clickhouse://...@clickhouse:9000/new_api_logs   # 分析库
LOG_SQL_CLICKHOUSE_TTL_DAYS: 90   # 示例值：实际保留期随 BR-7 后续迭代由管理员配置
ERROR_LOG_ENABLED: "true"        # §10.6 缺口2：否则无失败率数据
REDIS_ENABLED: "true"            # 共享 Redis（限流 Lua + 缓存）
NODE_TYPE: ""(master) / "slave"
DataExportEnabled: "true"        # quota_data 看板数据
```

> 配额对账口径见主文档 BR-1（`QuotaPerUnit = 500_000`，`common/constants.go:22`，即 1 USD = 500_000 存储单位；定价层 `USD = 500` 差 1000 倍）。

**系统设置项（非 env——评审建议的 `ENABLE_FREE_MODEL_PRE_CONSUME` 环境变量不存在，实际为 WebUI 可配的系统设置）**

| 设置 | 默认 | 说明 |
|---|---|---|
| `quota_setting.enable_free_model_pre_consume` | `true` | 是否对**免费模型**启用预扣费（`setting/operation_setting/quota_setting.go:6,11`；`relay/helper/price.go:133,222,236,302` 四处判断）。关闭后免费模型跳过预扣费（`controller/relay.go:164-171`），仅记 0 配额消费 |

**请求超时（需求级定义，两侧都要配）**

| 侧 | 配置 | 建议值 |
|---|---|---|
| new-api | 渠道 `TimeoutMs`（每条映射渠道） | 流式 300s / 非流式 120s，按上游 P99 时延 ×2 设定 |
| LiteLLM | deployment `litellm_params.timeout` | ≤ new-api 渠道超时（让 new-api 侧先感知失败并重试/退款，保证 BR-10 生效） |

**LiteLLM：多副本下弃用 `--reload`，改 DB-config 模式**

实测报告结论：「DB-config 模式 + `PROXY_CONFIG_RELOAD_INTERVAL_SECONDS`（默认 30s）是**多副本/规模化路径**」。`--reload` 是 uvicorn 单进程行为，多副本同时热加载会出现**窗口期不一致**——不同副本持有不同路由配置，主文档 BR-4 的「策略归属」出现副本间漂移。

| 项 | 生产做法 |
|---|---|
| 基础配置（model_list / 路由策略 / fallbacks） | DB-config，改一次全副本 ≤30s 收敛（BR-12） |
| 插件 `.py` | 打进镜像或只读共享卷（**代码变更仍走发版**，与零代码约束一致） |
| 改价 | DB-config 改 `litellm_params` 价格，≤30s 收敛（比 `--reload` 的 9–18s 慢但全副本一致） |

**Key 策略：master key 不进 new-api 渠道，改用 virtual key（零代码）**

每分组一个 virtual key（`cost-key` / `quality-key`），new-api 渠道 `Key` 换成对应 virtual key，`model_mapping` 机制不变。收益：

1. LiteLLM 侧按 key 做二级限额 / 预算（BR-11 的「二次保护」落到实处）；
2. SpendLogs 按 key 区分分组流量（弥补 §10.6 缺口 6 的单 key 归因缺失）；
3. 泄露爆炸半径小，可独立轮换。

> ⚠️ **禁令**：virtual key 上**不得配置 per-key `routing_strategy` 覆盖**（LiteLLM 支持 key 级策略覆盖，`router.py:1203`）——否则会形成 BR-4 之外的**第二个策略入口**，破坏「策略只由 model_group 决定」的架构约束。

**策略计算 sidecar（Go）与快照通道**

| 项 | 生产要求 |
|---|---|
| 部署形态 | 独立容器/进程，**单实例**；与 litellm 共享网络，不进入请求链路 |
| 数据源 | CH `logs` + SpendLogs —— **必须只读副本/只读账号，禁止打生产主库** |
| 快照介质 | Redis（推荐，键名 `strategy:rules:<group>`，TTL 300s，schema 版本字段）；备选共享文件（需 tmp+rename 原子写） |
| 命名空间 | 若复用 litellm-redis，键必须 `strategy:` 前缀隔离，避免与 Router 缓存冲突 |
| 快照 schema | 必须带 `schema`（版本）与 `updated_at`；插件校验版本不匹配时降级放行（BR-17） |
| 时长预算 | 单次计算不影响请求路径；插件读快照 ≤5ms |

### 11.4 业务连续性

| 场景 | 方案 | 依据 |
|---|---|---|
| **分组 / 映射变更** | new-api 侧即时生效（BR-12）；litellm 侧 DB-config ≤30s 收敛——**变更单必须标注两侧生效时间差** | BR-12 / 实测 |
| **并发变更冲突** | 同一分组映射被多个管理员并发修改：最后写入生效 + 双方变更均留审计（`LogTypeManage`）；敏感变更前由变更单流程串行化（审批流属后续迭代，当前用变更单约定） | 主文档 BR-14 |
| **改价** | DB-config 改 `litellm_params` 价格，≤30s 收敛 | BR-12 |
| **上游宕机** | 冷却 + 降档自动处理（C11）；**不允许丢请求的业务**：该分组策略换 `least-busy` + 显式 `fallbacks`，或开 `enable_health_check_routing` | 主文档 §5.3 / AC-30 |
| **网络分区（new-api ↔ LiteLLM 不可达）** | **不降级直连**（A2 已否决兜底直连）：快速失败 + 全额退款（BR-10 / UC-01 E5）+ 接入点告警；分区期间该分组服务不可用 | UC-01 E5 / BR-15 |
| **LiteLLM 整体不可用** | 同上：渠道失败 → 重试 → 全失败退款；接入点多实例 + 健康检查 | UC-01 E5 / §5.3 |
| **升级** | litellm 显式改 tag + 滚动（先 slave 后 master）；new-api 同样滚动；**升级前后跑 §9.3 / §9.4 验证断言作回归** | 实测报告 |
| **策略执行插件（Python）发布** | 替换 `.py` + **重启 litellm 容器**（插件解析发生在配置加载期，`proxy_server.py:5504`；多副本滚动重启避免中断）。**发布顺序：先确认 sidecar 已产出新版快照，再重启插件** |
| **策略计算 sidecar（Go）发布** | 独立发版、滚动/单实例替换；发布后**先验证快照已产出且 schema 版本正确**，再发布/重启插件侧（AC-32） |
| **数据容灾** | PG 主从；CH 为 TTL 分析库可定期 backup（不强一致）；Redis 可丢（计数器自愈） | — |

### 11.5 监控体系（三层）

| 层 | 数据源 | 看板 | 告警（Alertmanager） |
|---|---|---|---|
| **路由质量**（最关键） | LiteLLM Prometheus 部署级指标（§10.3.C） | 每 deployment 的成功率 / 时延 / 冷却 / 回退计数 | `failure_responses / total > 5%` 持续 5min；`cooled_down > 0`；`latency_per_output_token` 突增；`failed_fallbacks` 增长 |
| **业务计费** | ClickHouse `logs`（Grafana 直连 CH，`JSONExtract`） | 分组用量 / 费用、错误率（type=5）、frt P95、退款率、`quota_saturation` 事件数、`use_channel` 重试链分布 | 退款率突增；单分组错误率超阈；饱和事件 > 0（BR-6） |
| **数据管道** | CH 行数增长 / SpendLogs 写入延迟 / 统计对账偏差率 / **快照新鲜度与降级次数** | 分组×分钟窗两侧请求计数对账看板（§10.4 路径 3）；sidecar 上次成功时间、快照 `updated_at`、降级计数 | 对账偏差 > 1%；**快照过期（>2×TTL 未更新）**；降级次数突增（BR-17 被频繁触发 → 说明 sidecar 或 Redis 异常） |

> new-api 自身进程指标：**不暴露 Prometheus `/metrics` 端点**（全库检索 `promhttp` / `/metrics` 无匹配，已核实）；QPS / 延迟观测短期由 gin 访问日志 → CH 覆盖。

### 11.6 分析体系

1. **CH 为主战场**：TTL + 月分区；Grafana-ClickHouse 插件直接出运营 / 质量看板，`JSONExtract` 挖 `other`（frt / 重试链 / 倍率 / 流状态），分析 SQL 直接复用 `logging-reference.md` §11.4。
2. **SpendLogs 留在 PG**：部署级质量聚合（§10.4 SQL）；`messages` / `response` **采样落档**（PII，§10.6 缺口 4），正文建议 7 天后剥离只留元数据。
3. **统一分析视图（A7 口径）**：按**统计级对齐**（分钟窗 × 分组）建对账与联合看板，覆盖「用户侧体验 + 部署侧质量」；行级物化视图需待 A7 微开发项批准。
4. **ML / 实验**：特征表（§10.5.2）从 CH + PG 双读（窗口×分组粒度）；实验桶号已在 `SpendLogs.metadata.routing_plugin_signals`，无需新采集。

### 11.7 上线检查清单（按依赖顺序）

| # | 项 | 关联 |
|---|---|---|
| 1 | 基础设施：MySQL/PG、双 Redis、ClickHouse、Prometheus/Grafana/Alertmanager | §11.2 |
| 2 | LiteLLM：DB-config 模式、**virtual key per 分组**（且未配 per-key routing_strategy 覆盖）、Prometheus callback、移除 `--reload`、固定 tag | §11.3 |
| 3 | new-api：env 按 §11.3、`NODE_TYPE` 区分、渠道 + `model_mapping`、`Ability` 隔离分组 | BR-13 |
| 4 | 分组注册：`UserUsableGroups` / `GroupRatio` / `TopupGroupRatio` | AC-29 |
| 5 | **Token 分组核查：不存在 `Group=auto` + `CrossGroupRetry=true` 的 Token（运营禁令，防串组）** | BR-13 |
| 6 | 开关：`ERROR_LOG_ENABLED=true`、CH TTL、`DataExportEnabled` | §10.2.C |
| 7 | 验证：统计级对账（AC-31）→ §9.3 / §9.4 全部断言 → AC-01~20、AC-23~30 | 主文档 §7 |
| 8 | 告警：§11.5 三层规则全部配置 | §11.5 |
| 9 | 变更流程：标注两侧生效时间差（BR-12）+ 并发变更串行化约定（BR-14） | BR-12 / BR-14 |
| 10 | **strategy-sidecar 部署**：单实例、只读数据源账号、快照 key/TTL/schema 版本配置 | §11.2 / §11.3 |
| 11 | **策略链路验收**：AC-32（sidecar 产出快照）+ AC-33（快照缺失/超时/过期三种降级均不阻断请求） | §1.2.6 / BR-16 / BR-17 |

---

## 12. 后续迭代需求池（不阻塞本轮 UAT）

> 以下条目源自评审发现的运维 / 安全缺口，**均不在本轮零代码 UAT 范围**，留档供后续迭代立项。部分条目含对评审的事实修正（标注 ⚠️）。
> **业务确认（2026-09-06）**：M10（Key 泄露检测轮换）、M12（审计日志防篡改）虽需开发、触碰零代码约束，经确认**维持后续迭代**，不提升本轮范围；单实例基准规格 **4 vCPU / 8GB** 作为文档假设值（§5.1 并发指标的测量前提），容量规划时修正。

| # | 条目 | 现状核实（⚠️ = 修正评审认知） | 优先级建议 |
|---|---|---|---|
| M5 | 映射变更审计字段标准化 | `LogTypeManage` 已记变更前后值；缺 `old_mapping`/`new_mapping` 结构化定义 | 中 |
| M6 | 渠道健康检查与自动摘除 | ⚠️ **两侧均已具备**：new-api 有 `AutoBan`（`processChannelError` / `Channel.GetAutoBan()`，但融合架构下渠道是映射载体，职责弱化）；上游部署健康由 **LiteLLM `allowed_fails` + `cooldown_time`** 承担（BR-5）。缺的只是跨层告警联动 | 低 |
| M7 | 分组映射变更灰度 / 金丝雀 / 一键回滚 | 现状仅变更单 + 审计；灰度需插件层或双映射过渡，涉及方案设计 | 中 |
| M8 | Virtual Key 轮换 SOP | 轮换周期、双写过渡期、废弃 key 清理 | 中 |
| M9 | 容量规划阈值 | 单分组 QPS 上限告警、Redis 内存/连接数阈值——依赖容量压测数据（§11.2 扩缩容依据） | 中 |
| M10 | API Key 泄露检测与自动轮换 | 需外部扫描集成（GitHub/GitLab secret scanning webhook）+ 撤销自动化 | 中 |
| M11 | 内容安全增强 | ⚠️ **敏感词过滤已存在**：`ShouldCheckPromptSensitive()`（`setting/sensitive.go:37`）+ `CheckSensitiveText()`（`service/sensitive.go:35`），在 relay 路径强制执行（`controller/relay.go:129-146`），可配置开关。缺的是：PII 脱敏、越狱防护、注入检测 | 中 |
| M12 | 审计日志完整性保护 | 哈希链 / 只追加存储；与 BR-7（保留策略，已移出本轮）同属后续迭代 | 低 |
| M13 | new-api Prometheus `/metrics` | 已核实**不暴露**（§11.5）；如需进程级指标需开发（触碰零代码约束） | 低（gin 日志→CH 可替代） |
| M14 | 行级 join（A7 微开发项） | relay 响应处理处写入 `UpstreamRequestId`（数行代码）；批准后 AC-31 升级为行级断言 | 待业务批准 |

---

## 13. 测试环境部署方案（单机 Docker Compose，复刻生产拓扑）

> **定位**：在一台机器上用 docker compose 复刻 **§11.1 生产总体拓扑的全貌**——包括监控 / 分析平面（Prometheus / Grafana / Alertmanager / ClickHouse）与双 Redis 双 PG 的隔离结构，用于策略验证与 §7 AC 验收。
> **仅去除**：负载均衡、多副本、高可用（HA / 备份 / 容灾）、TLS / WAF。全部组件单副本，组件间关系（双 Redis 不共用、双 PG 分离、唯一公网入口）**与生产一致**。
> **实测硬件**：i7-7700K（4C8T）/ 15GB 内存 / NVMe 233G 系统盘（镜像与容器，余 198G）+ SATA 1.8T 数据盘（`/mnt/disk2t`，数据与日志）。内存预算：全栈 12 容器约 4–5GB（PG×2 各 ~256M、CH ~1.5G、Prometheus ~512M、应用层 ~1.5G），15GB 充足；CPU 4C8T 满足测试流量，**并发压测上限受其限制**（§13.7）。上游 `mock_response`，零真实费用。

### 13.1 拓扑（对齐 §11.1，仅去 LB / 多副本 / HA）

```
                            ┌─── 监控/分析平面（单机内）──────────────────┐
   Prometheus :9090 ──scrape──► litellm /metrics（Bearer master key）
   Grafana :3001 ◄─ 数据源：Prometheus + ClickHouse + litellm-PG
   Alertmanager :9093 ◄─ Prometheus 告警规则
                            └───────────────┬────────────────────────────┘
Client ──► new-api ×1（唯一对外 :3000）      │
              │  ├─ new-api-PG（主库）        │
              │  ├─ new-api-Redis（限流 Lua/缓存）
              │  └─ ClickHouse（LOG_SQL_DSN）◄─ new-api 写 logs
              ▼
        litellm ×1（内网 :4000）─► 40+ 上游（mock_response）
              ├─ litellm-PG（SpendLogs/ErrorLogs）
              └─ litellm-Redis（Router TPM/RPM 计数 + 冷却）
```

与 §11.1 的**全部差异**：去掉 2 个 LB、副本数 1×、无 TLS/WAF/备份/容灾。双 Redis 不共用、双 PG 分离、CH 独立——**隔离结构与生产完全一致**。

### 13.2 组件清单（对齐 §11.2，全部单副本）

| 组件 | 镜像 | 生产对应 | 说明 |
|---|---|---|---|
| new-api | `new-api:test`（仓库 `Dockerfile` 构建，`v1.0.0-rc.30`） | §11.2 ×N → ×1 | 主库 PG、日志 CH、Redis 三件全接（与生产同构） |
| litellm-proxy | `ghcr.io/berriai/litellm:v1.99.1`（固定 tag） | §11.2 ×M → ×1 | config + 插件挂载；callbacks 挂 prometheus |
| new-api-pg | `postgres:16` | 主库 MySQL/PG | new-api 主库（`SQL_DSN`） |
| litellm-pg | `postgres:16` | LiteLLM PG | SpendLogs / ErrorLogs（`DATABASE_URL`） |
| new-api-redis | `redis:7` | new-api Redis | 限流 Lua + 缓存（`REDIS_ENABLED=true`） |
| litellm-redis | `redis:7` | LiteLLM Redis | Router TPM/RPM 计数 + 冷却（`REDIS_URL`）——**与 new-api-redis 不共用（§11.2）** |
| clickhouse | `clickhouse/clickhouse-server:24` | ClickHouse | `logs` 分析库（`LOG_SQL_DSN` + TTL） |
| prometheus | `prom/prometheus:v2.53` | 监控平面 | 抓 litellm `/metrics` + 自身 |
| grafana | `grafana/grafana:11` | 监控平面 | 数据源自动 provisioning（Prometheus + ClickHouse） |
| alertmanager | `prom/alertmanager:v0.27` | 监控平面 | 接收 Prometheus 告警（测试用最小 receiver） |
| strategy-sidecar | `strategy-sidecar:test`（Go 服务自行构建） | §11.2 strategy-sidecar（**单实例**） | 读本机 CH `logs` + litellm-pg（只读）→ 写规则快照到 litellm-redis（`strategy:` 前缀）；不进请求链路 |

> 单实例下 new-api 限流走 Redis Lua、litellm Router 状态进 Redis——**生产的数据路径全部可测**；不可测的只有多副本一致性与横向扩容（§13.7）。

**端口与磁盘布局**

- **端口**：仅 new-api `3000` 对外；litellm `4000` 只绑 `127.0.0.1`（调试用）。
- **磁盘布局（NVMe 系统盘 vs `/mnt/disk2t` 数据盘）**：

| 数据 | 位置 | 理由 |
|---|---|---|
| 镜像、容器读写层 | NVMe（Docker 默认） | 随机 IO 敏感、总量小（余 198G 足够） |
| new-api-pg（主库）、Redis×2、Grafana / Prometheus | NVMe（named volumes） | 体量小、随机 IO 密集 |
| **ClickHouse 数据**（`logs` 事实表，增长最大） | **`/mnt/disk2t`**（bind mount） | 大体量、顺序读写为主 |
| **litellm-pg**（SpendLogs，每请求一行持续增长） | **`/mnt/disk2t`**（bind mount） | 大体量；测试流量低所以 IO 压力可控 |
| new-api-pg（主库业务表） | NVMe | 业务表小（日志已分离到 CH） |
| 备份 / 导出（pg_dump、配置快照） | **`/mnt/disk2t/test-env/backups`** | 大文件顺序写 |
| 容器 stdout 日志（json-file） | NVMe + **上限强制**（compose `logging.max-size`） | json-file 默认无上限，不限制会写满系统盘 |

> ⚠️ 若 `/mnt/disk2t` 为**机械盘（HDD）**：PG / CH 随机 IO 性能明显下降——日常功能验证与 §9 断言不受影响，跑 §5.1 延迟类压测时建议把 litellm-pg 临时迁回 NVMe；若是 SATA SSD 则无此顾虑。

### 13.3 `docker-compose.test.yml` 模板

```yaml
services:
  # ── 数据层（双 PG 双 Redis，隔离结构与生产一致）──
  new-api-pg:
    image: postgres:16
    environment: { POSTGRES_USER: newapi, POSTGRES_PASSWORD: newapi-test, POSTGRES_DB: new-api }
    volumes: [new_api_pg:/var/lib/postgresql/data]
    healthcheck: { test: ["CMD-SHELL", "pg_isready -U newapi"], interval: 5s, retries: 10 }

  litellm-pg:
    image: postgres:16
    environment: { POSTGRES_USER: litellm, POSTGRES_PASSWORD: litellm-test, POSTGRES_DB: litellm }
    volumes:
      - /mnt/disk2t/test-env/litellm-pg:/var/lib/postgresql/data   # SpendLogs 持续增长 → 数据盘
    healthcheck: { test: ["CMD-SHELL", "pg_isready -U litellm"], interval: 5s, retries: 10 }

  new-api-redis:
    image: redis:7
    healthcheck: { test: ["CMD", "redis-cli", "ping"], interval: 5s, retries: 10 }

  litellm-redis:
    image: redis:7
    healthcheck: { test: ["CMD", "redis-cli", "ping"], interval: 5s, retries: 10 }

  clickhouse:
    image: clickhouse/clickhouse-server:24
    environment: { CLICKHOUSE_USER: default, CLICKHOUSE_PASSWORD: clickhouse-test }
    volumes:
      - /mnt/disk2t/test-env/clickhouse:/var/lib/clickhouse        # logs 事实表，增长最大 → 数据盘
    healthcheck: { test: ["CMD", "wget -qO- http://localhost:8123/ping"], interval: 5s, retries: 10 }

  # ── 应用层 ──
  litellm-proxy:
    image: ghcr.io/berriai/litellm:v1.99.1
    ports: ["127.0.0.1:4000:4000"]              # 仅本机调试可达，不对外
    logging:                                     # 防 json-file 无上限写满 NVMe
      driver: json-file
      options: { max-size: "50m", max-file: "3" }
    volumes:
      - ./litellm/config.yaml:/app/config/config.yaml:ro
      - ./litellm/my_quality_plugin.py:/app/config/my_quality_plugin.py:ro
    environment:
      LITELLM_MASTER_KEY: sk-litellm-test-master
      DATABASE_URL: postgresql://litellm:litellm-test@litellm-pg:5432/litellm
      REDIS_URL: redis://litellm-redis:6379     # Router 计数/冷却 → 生产同构
      TZ: Asia/Shanghai
    command: ["--config", "/app/config/config.yaml", "--port", "4000"]
    depends_on:
      litellm-pg: { condition: service_healthy }
      litellm-redis: { condition: service_healthy }
    healthcheck:
      test: ["CMD", "curl", "-sf", "http://localhost:4000/health/liveliness"]
      interval: 10s
      retries: 12

  new-api:
    image: new-api:test                          # 仓库 Dockerfile 构建，v1.0.0-rc.30
    ports: ["3000:3000"]                         # 唯一对外入口
    logging:
      driver: json-file
      options: { max-size: "50m", max-file: "3" }
    volumes: [new_api_data:/data]
    environment:
      SQL_DSN: postgresql://newapi:newapi-test@new-api-pg:5432/new-api
      LOG_SQL_DSN: clickhouse://default:clickhouse-test@clickhouse:9000/new_api_logs
      LOG_SQL_CLICKHOUSE_TTL_DAYS: "30"          # 测试短保留即可
      ERROR_LOG_ENABLED: "true"                  # 无失败率数据（§10.2.C）
      REDIS_ENABLED: "true"
      REDIS_CONN_STRING: redis://new-api-redis:6379
      SESSION_SECRET: test-secret-change-me
      DataExportEnabled: "true"
      TZ: Asia/Shanghai
    depends_on:
      new-api-pg: { condition: service_healthy }
      new-api-redis: { condition: service_healthy }
      clickhouse: { condition: service_healthy }
      litellm-proxy: { condition: service_healthy }
    healthcheck:
      test: ["CMD", "curl", "-sf", "http://localhost:3000/api/status"]
      interval: 10s
      retries: 12

  # ── 策略计算（Go sidecar，§1.2.6；单实例，不进请求链路）──
  strategy-sidecar:
    image: strategy-sidecar:test                  # 仓库内 Go 服务自行构建
    environment:
      CH_DSN: clickhouse://default:clickhouse-test@clickhouse:9000/new_api_logs   # 只读
      SPENDS_DSN: postgresql://litellm:litellm-test@litellm-pg:5432/litellm       # 只读（生产用只读副本）
      REDIS_URL: redis://litellm-redis:6379       # 快照写入，键前缀 strategy:
      SNAPSHOT_TTL: "300"                         # 秒；过期 → 插件降级放行（BR-17）
      SNAPSHOT_SCHEMA: "v1"
      INTERVAL: "60s"
    logging:
      driver: json-file
      options: { max-size: "50m", max-file: "3" }
    depends_on:
      clickhouse: { condition: service_healthy }
      litellm-pg: { condition: service_healthy }
      litellm-redis: { condition: service_healthy }

  # ── 监控/分析平面（对齐 §11.5 三层）──
  prometheus:
    image: prom/prometheus:v2.53
    ports: ["9090:9090"]
    volumes:
      - ./monitoring/prometheus.yml:/etc/prometheus/prometheus.yml:ro
      - ./monitoring/alert_rules.yml:/etc/prometheus/alert_rules.yml:ro
    depends_on: [litellm-proxy]

  grafana:
    image: grafana/grafana:11
    ports: ["3001:3000"]                         # new-api 已占 3000，Grafana → 3001
    environment: { GF_SECURITY_ADMIN_PASSWORD: grafana-test }
    volumes:
      - ./monitoring/grafana/provisioning:/etc/grafana/provisioning:ro
    depends_on: [prometheus, clickhouse]

  alertmanager:
    image: prom/alertmanager:v0.27
    ports: ["9093:9093"]
    volumes: [./monitoring/alertmanager.yml:/etc/alertmanager/alertmanager.yml:ro]

volumes:
  new_api_pg:          # 主库业务表，小 → NVMe
  new_api_data:        # new-api /data，小 → NVMe
  # litellm-pg 与 clickhouse 已改为 /mnt/disk2t bind mount，不再使用 named volume
```

**目录结构**（`deploy-test/`）：

```
deploy-test/
├── docker-compose.test.yml
├── litellm/
│   ├── config.yaml              # §9.3 + §9.4 配置模板合成 + callbacks: ["prometheus"]
│   └── my_quality_plugin.py     # §9.4 插件
└── monitoring/
    ├── prometheus.yml           # 13.4.1
    ├── alert_rules.yml          # 13.4.2
    ├── alertmanager.yml         # 13.4.3
    └── grafana/provisioning/    # 13.4.4（数据源自动注入）
```

**数据盘初始化（`/mnt/disk2t`，首次启动前执行一次）**：

```bash
mkdir -p /mnt/disk2t/test-env/{litellm-pg,clickhouse,backups}
# 官方镜像对数据目录属主有要求：PG uid=999，ClickHouse uid=101
chown -R 999:999 /mnt/disk2t/test-env/litellm-pg
chown -R 101:101 /mnt/disk2t/test-env/clickhouse
```

> bind mount 的目录属主是首次启动最常见的坑（PG / CH 起不来时先查这里）。容器 stdout 日志已在 compose 中限速（`max-size=50m × 3`），NVMe 不会被日志写满——litellm / new-api 两个高频服务已显式配置，其余服务建议同样追加。

**litellm `config.yaml` 增量**（在 §9.3/§9.4 模板基础上加一行，激活 `/metrics`，`proxy_server.py:5043-5050`）：

```yaml
litellm_settings:
  callbacks: ["prometheus"]      # 挂载 /metrics + 部署级指标（§10.3.C）
```

### 13.4 监控平面配置文件

#### 13.4.1 `monitoring/prometheus.yml`

```yaml
global:
  scrape_interval: 15s
scrape_configs:
  - job_name: litellm
    metrics_path: /metrics
    authorization:
      credentials: sk-litellm-test-master   # /metrics 受 PrometheusAuthMiddleware 保护，需 master key
    static_configs:
      - targets: ["litellm-proxy:4000"]
  - job_name: prometheus
    static_configs:
      - targets: ["localhost:9090"]
rule_files:
  - /etc/prometheus/alert_rules.yml
alerting:
  alertmanagers:
    - static_configs:
        - targets: ["alertmanager:9093"]
```

#### 13.4.2 `monitoring/alert_rules.yml`（对齐 §11.5 路由质量层）

```yaml
groups:
  - name: routing-quality
    rules:
      - alert: DeploymentHighFailureRate
        expr: |
          sum by (litellm_model_name) (rate(litellm_deployment_failure_responses[5m]))
          / clamp_min(sum by (litellm_model_name) (rate(litellm_deployment_total_requests[5m])), 0.001) > 0.05
        for: 5m
      - alert: DeploymentCooledDown
        expr: litellm_deployment_cooled_down > 0
      - alert: LatencyPerOutputTokenSpike
        expr: |
          rate(litellm_deployment_latency_per_output_token_sum[10m])
          / clamp_min(rate(litellm_deployment_latency_per_output_token_count[10m]), 0.001) > <基线值 × 3>
```

> 指标名为 Counter/Histogram（`types/integrations/prometheus.py:220-239`）；**label 名与指标类型以 `/metrics` 实际输出为准**，告警表达式上线前先 `curl /metrics` 核对。

#### 13.4.3 `monitoring/alertmanager.yml`（测试最小配置）

```yaml
route:
  receiver: test-null
receivers:
  - name: test-null     # 测试环境无外部通知渠道，告警仅入 Alertmanager UI（localhost:9093）
                        # 生产接 webhook / 钉钉 / Slack（§11.5）
```

#### 13.4.4 Grafana 数据源自动 provisioning

`monitoring/grafana/provisioning/datasources/` 下两份 YAML：

```yaml
# prometheus.yml
apiVersion: 1
datasources:
  - { name: Prometheus, type: prometheus, url: "http://prometheus:9090", isDefault: true, access: proxy }
```

```yaml
# clickhouse.yml
apiVersion: 1
datasources:
  - name: ClickHouse
    type: grafana-clickhouse-datasource
    url: clickhouse
    jsonData: { port: 9000, username: default, protocol: http }
    secureJsonData: { password: clickhouse-test }
```

> ClickHouse 数据源需要插件：compose 中 grafana 服务追加环境变量 `GF_INSTALL_PLUGINS: grafana-clickhouse-datasource`。看板导入：把 `logging-reference.md` §11.4 的 SQL 建为 CH 数据源上的表格/时序面板即可。

### 13.5 启动与初始化

```bash
# 构建 new-api 镜像（仓库根目录）
docker build -t new-api:test .
# 一键启动全部 10 个容器（healthcheck 链保证启动顺序）
docker compose -f deploy-test/docker-compose.test.yml up -d
# 就绪确认（四点探活）
curl -sf http://localhost:9090/-/healthy                 # Prometheus
curl -sf http://localhost:4000/health/liveliness         # litellm
curl -sf http://localhost:3000/api/status                # new-api
curl -s  http://localhost:4000/metrics \
     -H "Authorization: Bearer sk-litellm-test-master" | head   # 部署级指标已产出
```

**初始化顺序**（= §11.7 清单 3–6 的测试版）：

1. 登录 new-api（`http://localhost:3000`，首次启动自动创建管理员 `root` / `123456`，`model/main.go:61`——**登录后立即改密**）。
2. 系统设置：确认 `quota_setting.enable_free_model_pre_consume`（§11.3）；标准档开启敏感词过滤；确认 CH 日志已写入（`logs` 表建表由启动迁移自动完成）。
3. 建分组 `cost` / `quality` 并注册进 `UserUsableGroups` / `GroupRatio` / `TopupGroupRatio`（AC-29）。
4. 每分组建一条渠道：`Type=OpenAI`、`BaseURL=http://litellm-proxy:4000`、Key 用 master key（测试从简；生产换 virtual key，§11.3）、`Models=echo-test`、`model_mapping={"echo-test":"g-cost"|"g-quality"}`。
5. `Ability` 隔离：每分组只绑自己的渠道（BR-13）。
6. 建 2 个 Token 分别选 `cost` / `quality` 分组（**勿用 auto**，BR-13 禁令）。
7. **监控验收**：Grafana（`localhost:3001`）确认 Prometheus 部署级指标有数据、CH 数据源连通；Alertmanager UI 可访问。
8. 跑 §9.3 / §9.4 验证断言 → AC-01~20、AC-23~30 抽测 → AC-31 统计对账（两侧都有数据了）。

### 13.6 日常管理

| 操作 | 命令 / 说明 |
|---|---|
| 改价 / 改路由配置 | 编辑 `config.yaml` 后 `docker restart litellm-proxy`（测试单实例可加 `--reload`，9~18s）；new-api 侧映射变更即时生效（BR-12） |
| 看部署级指标 | Grafana（`localhost:3001`）或 `curl /metrics`（带 master key） |
| 看应用日志 | `docker compose logs -f litellm-proxy new-api` |
| 查 SpendLogs / ErrorLogs | `docker compose exec litellm-pg psql -U litellm -d litellm -c '...'`（§10.4 SQL） |
| 查 CH 分析 | `docker compose exec clickhouse clickhouse-client`（`logging-reference.md` §11.4 SQL） |
| 监控平面独立启停 | `docker compose stop prometheus grafana alertmanager`——**应用层不受影响**（生产同理，监控故障不阻断业务） |
| **完全重置** | `docker compose down -v` 只清 **named volumes**（new-api 主库 / Redis 数据）；⚠️ **litellm-pg 与 ClickHouse 在数据盘 bind mount 上，`-v` 不会清除**——需手动 `rm -rf /mnt/disk2t/test-env/{litellm-pg,clickhouse}/*` 后再重启 |
| litellm 升级 | 显式改 tag + `up -d`；升级前后跑 §9.3 断言回归 |
| 备份 / 导出 | `pg_dump` litellm-pg（SpendLogs 等）与 `clickhouse-backup`/SQL 导出 → `/mnt/disk2t/test-env/backups/`；config.yaml 与 provisioning 快照同目录（数据盘空间充裕，可留多份） |

### 13.7 测试环境 vs 生产差异对照（防结论误外推）

| 项 | 测试环境（本文） | 生产（§11） | 对 UAT 结论的影响 |
|---|---|---|---|
| 副本数 | 全部 ×1 | new-api ×N / LiteLLM ×M | **并发 / 扩缩容结论（§5.1）不可外推** |
| 负载均衡 | 无（直连） | 2 个 LB | — |
| Redis 双实例 | ✅ 与生产同构（不共用） | ✅ | 限流 / Router 状态路径**可测**；多副本一致性不可测 |
| 主库 | PG 单实例 | MySQL/PG HA | 高并发下 DB 行为不同 |
| ClickHouse | ✅ TTL 30 天 | ✅ TTL 90 天 | AC-31 统计对账**可测** |
| 监控平面 | ✅ 与生产同构 | ✅ | 告警 receiver 无外部通知通道 |
| 上游 | `mock_response` | 真实供应商 | **质量 / 时延指标无意义**，仅验路由行为 |
| TLS / WAF / 备份 / 容灾 | 无 | 全套 | — |
| 资源 | 单机 8GB+ | 集群 | — |

**可外推的结论**：路由策略行为（§9 全部断言）、分组隔离（BR-13 三件套）、计费口径与退款（BR-1/6/10/11）、插件机制（§1.2.5）、统计对账（AC-31）。
**不可外推的结论**：并发容量、多副本一致性、真实质量指标、HA 行为。

