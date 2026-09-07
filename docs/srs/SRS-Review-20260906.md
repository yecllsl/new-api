# SRS.md + SRS-TechOps.md 综合评审报告

| 项目 | 内容 |
|---|---|
| 评审对象 | `docs/srs/SRS.md` (主文档) + `docs/srs/SRS-TechOps.md` (技术附录) |
| 评审日期 | 2026-09-06 |
| 评审方式 | 双文档交叉核对 + 源码引用验证 + 需求完整性检查 |
| 评审版本 | 基于当前已拆分的两份文档（SRS.md 主文档 + SRS-TechOps.md 附录） |

---

## 一、总体评价

**双文档架构合理**：主文档聚焦需求与验收（§0–§8），附录承载技术规格/数据/部署（§9–§11），职责边界清晰。源码引用准确率极高（已逐一核对 20+ 处行号、函数名、字段，**全部命中**）。

**核心架构决策表述清晰**：
- 零代码映射路径（Channel.ModelMapping + Ability 隔离）
- 路由策略归属 LiteLLM（BR-4 核心约束）
- 计费唯一权威在 New API（BR-11）
- 两层 Quota 口径（存储层 1 USD = 500,000 vs 定价层 500）

**但存在 4 类 P0/P1 级问题**，涉及文档结构、交叉引用一致性、缺失需求、验收标准可操作性。

---

## 二、结构性问题（P0 - 架构层面）

| # | 问题 | 影响 | 建议 |
|---|---|---|---|
| **S1** | **附录 §9 路由策略规格属于技术设计/运维手册，非 SRS** | SRS-TechOps.md §9（130+ 行）含部署脚本动作、配置模板、验证断言、变更记录——这些是实施细节，不属于需求规格 | 将 §9 拆为独立 `docs/ops/routing-strategy-specs.md`；SRS-TechOps 仅保留策略清单表（§9.2）与架构决策引用 |
| **S2** | **附录 §10 可观测数据资产属于数据架构文档** | 大量 SQL、ClickHouse 约束、ETL 细节、特征工程表——超出 SRS 范畴 | 移至 `docs/architecture/data-assets.md`；SRS-TechOps 仅保留「数据架构总览表（§10.1）」与「前提开关表（§10.2.C）」 |
| **S3** | **附录 §11 生产部署方案属于运维手册** | 组件规格表、环境变量模板、监控告警规则、上线清单 | 移至 `docs/ops/deployment-guide.md`；SRS-TechOps 仅保留「总体拓扑（§11.1）」与「业务连续性表（§11.4）」 |
| **S4** | **双文档章节编号重叠但内容分离** | 主文档 §9/§10/§11 仅作「附录见 TechOps」引用，导致读者来回跳转；TechOps 章节编号沿用主文档编号但内容完全不同 | **建议**：主文档 §9/§10/§11 仅保留「参见 TechOps.md §X」一句话引用；TechOps 章节独立编号（A/B/C 或 1/2/3），避免混淆 |

---

## 三、交叉引用一致性问题（P1 - 必须修正）

| # | 不一致点 | 主文档 | 附录 | 影响 |
|---|---|---|---|---|
| **C1** | **Quota 两层口径定义不同** | BR-1：存储层 `1 USD = 500,000`（`QuotaPerUnit = 500*1000.0`）、定价层 `USD = 500` | 无直接冲突，但附录未重申两层口径，**验收时易混淆用哪层** | 附录 §10.2.A 或 §11.3 增加「对账一律以存储层（500,000）为准」显式声明 |
| **C2** | **UpstreamRequestId 行级 join 可用性** | §8.1 C7/C8 暗示可用；§1.5 Log 字段含 `UpstreamRequestId`；§7 AC-18/AC-31 当可用字段 | §10.1 明确「行级 join 不可用——全库检索确认 relay 链路无写入点，字段恒为空（A7 决策）」 | **严重矛盾**：主文档把它当可用字段写进验收标准，附录说不可用。**需在主文档标注「行级 join 待微开发项批准后启用，当前仅统计级对齐」** |
| **C3** | **Token.AutoGroups / CrossGroupRetry 状态** | §1.5 Token 表注：「`AutoGroups` / `CrossGroupRetry` 在代码中**仍是活跃功能**（`Group=auto` 时参与跨组选择，`channel_select.go:84-150`），但**本方案约定不使用 `auto` 分组**（运营禁令见 BR-13）」 | §11.7 清单项 5：「Token 分组核查：不存在 `Group=auto` + `CrossGroupRetry=true` 的 Token（运营禁令，防串组）」 | 一致，但主文档说「仍是活跃功能」易误导——建议改为「代码保留兼容，**运营层面禁止启用**」 |
| **C4** | **Free Model 预扣费开关** | §1.2.2 步骤 9、`price.go:132-149` 有 `EnableFreeModelPreConsume` 逻辑 | §11.3 无此开关配置建议 | 附录部署配置模板缺失该 env；建议在 new-api env 表中补充 `ENABLE_FREE_MODEL_PRE_CONSUME` |
| **C5** | **模型映射时机描述差异** | §1.2.2 步骤 6b：「映射发生在重试循环内 relay helper 的 `ModelMappedHelper`」 | 附录无对应描述 | 一致（源码确实如此），但主文档步骤编号跳跃（6→6b→8），建议重编号为 6/7/8… |

---

## 四、缺失需求与规格（P1/P2）

### 4.1 缺失非功能需求验收方法

| # | 指标 | 主文档 §5 要求 | 缺失项 |
|---|---|---|---|
| M1 | 转发额外延迟 ≤ 20ms P95 | ✅ 有要求 | ❌ **无基线对比对象**（mock 上游隔离变量后，如何证明 20ms 是网关开销而非网络抖动？） |
| M2 | 并发 ≥ 1000/实例 | ✅ 有要求 | ❌ 无「单实例」定义（CPU/内存规格、Go version、GC 参数） |
| M3 | 缓存热路径无 DB 查询 | ✅ 有要求 | ❌ 无代码审查清单（哪些文件、哪些函数需审查） |
| M4 | 批量对账 ≤ 2s | ✅ 有要求 | ❌ 无数据量基线（亿级行是指 CH logs 还是 SpendLogs？） |

### 4.2 缺失运维/运营需求

| # | 缺失项 | 原因 |
|---|---|---|
| M5 | **配置变更审计字段标准化** | 主文档 §1.5 Log.Other 含 `admin_info`，但未定义映射变更的具体字段结构（如 `old_mapping`/`new_mapping`） |
| M6 | **渠道健康检查与自动摘除** | §1.2.2 步骤 10 有重试，但无「渠道连续失败 N 次自动禁用」的策略（LiteLLM 有，new-api 层面无） |
| M7 | **分组映射变更的灰度/回滚机制** | §11.4 仅说「变更单标注生效时间差」，无灰度发布、金丝雀验证、一键回滚流程 |
| M8 | **Virtual Key 轮换运维流程** | §11.3 提出 virtual key 策略，但无轮换周期、轮换时的双写过渡期、废弃 key 清理 SOP |
| M9 | **容量规划阈值** | 无「单渠道/单分组 QPS 上限触发扩容告警」「Redis 内存/连接数阈值」等定量指标 |

### 4.3 缺失安全需求

| # | 缺失项 | 说明 |
|---|---|---|
| M10 | **API Key 泄露检测与自动轮换** | 仅有「加密存储、输出脱敏」，无 GitHub/GitLab 扫描集成、泄露后自动撤销 |
| M11 | **提示词注入/越狱防护** | 网关层无内容安全过滤（仅模型白名单），无 PII 脱敏、敏感词拦截 |
| M12 | **审计日志完整性保护** | BR-7 移出 UAT，但无「日志防篡改（WAL/哈希链）」「只追加存储」等技术措施 |

---

## 五、验收标准可操作性缺陷（P2 - 必须修正才能 UAT）

| AC 编号 | 问题 | 修正建议 |
|---|---|---|
| **AC-11** | 「多次采样，分布符合 LiteLLM 配置」——**验证的是配置生效，而非算法正确性** | 增加：对照源码算法（如 cost-based 排序逻辑）构造已知价格部署集，验证选中最低价 |
| **AC-12/AC-30** | 故障转移/冷却恢复验证依赖「实测观察 5xx」，**无自动化断言** | 增加：模拟 deployment 宕机（死端口），自动化验证：冷却期内无流量 → 恢复后重新命中 |
| **AC-23** | 插件加载验证依赖「启动日志无 warning」，**无运行时插件执行断言** | 已有「插件 `run()` 被实际调用（可用 `context.signals` 或插件内日志断言）」，建议改为强制：测试用例注入 spy 断言 `run()` 调用次数 |
| **AC-28** | cost-based 价格位置验证依赖「改价后 ≈9–18s 切换」，**时序不确定** | 改为：DB-config 模式下 ≤30s 收敛（附录 §11.3），验证 `SpendLogs` 中 `model_id` 变化 |
| **AC-31** | Join 键验证「两侧取值一致」，但附录 §10.1 明确 **UpstreamRequestId 恒为空** | 修正为：统计级对齐（分钟窗×分组请求计数偏差 ≤1%）作为当前可验收口径；行级 join 列为后续微开发项 |

---

## 六、术语/细节不一致（P3 - 润色）

| # | 问题 | 位置 |
|---|---|---|
| T1 | **QuotaPerUnit 常量名不一致** | 主文档 BR-1：`QuotaPerUnit = 500*1000.0`（`common/constants.go:22`）；附录 §11.3 无此常量引用 | 统一引用常量名 |
| T2 | **`model_group_alias` 类型定义** | 主文档 §1.4：`dict[str, str \| RouterModelGroupAliasItem]`；附录 §10.1 图示未体现结构体字段 | 附录跟进主文档类型定义，或主文档简化为 `dict[str, str]`（实测仅用 str） |
| T3 | **`routing_strategy` Literal 与实现不一致** | 主文档 §1.2.2 步骤 15 注：`types/router.py:79-84` 仅列 4 种，**滞后于 `Router.__init__`**，以 `__init__` 为准 | 附录 §9.3 未提此坑，建议补充 |
| T4 | **`lar1` 策略可用性** | 主文档列为第 7 种，但 §1.2.5 边界说明说「不含 `lar1`，见 `_OVERRIDABLE_ROUTING_STRATEGIES`」 | 统一：主文档步骤 15 列 7 种但注明「lar1 不可 per-key/group 指定」 |
| T5 | **new-api 是否暴露 `/metrics`** | 主文档 §5.1 无提及；附录 §11.5 明确「不暴露 Prometheus `/metrics` 端点（全库检索无匹配，已核实）」 | 主文档 §5.1 缓存指标补充「进程指标由 gin 访问日志 → CH 覆盖」 |

---

## 七、源码引用核实汇总（已验证项）

| 文件 | 引用位置 | 状态 |
|---|---|---|
| `middleware/auth.go:352 TokenAuth()` | SRS §1.2.2 #3 | ✅ |
| `middleware/auth.go:459-476` 分组解析 | SRS §1.2.2 #4 | ✅ |
| `middleware/distributor.go:33 Distribute()` | SRS §1.2.2 #6 | ✅ |
| `controller/relay.go:71 Relay()` | SRS §1.2.2 #8 | ✅ |
| `controller/relay.go:148-171` 预扣费 | SRS §1.2.2 #9 | ✅ |
| `controller/relay.go:194-244` 重试循环 | SRS §1.2.2 #10 | ✅ |
| `model/channel.go:35 BaseURL` / `:42 ModelMapping` | SRS §1.2.4 | ✅ |
| `relay/helper/model_mapped.go:13 ModelMappedHelper` | SRS C7 / §1.2.4 | ✅ |
| `model/log.go:59-81` Log 结构体 | SRS §1.5 | ✅ |
| `common/quota_math.go` 系列函数 | SRS BR-6 | ✅ |
| `service/log_info_generate.go` quota_saturation | SRS BR-6 | ✅ |
| `common/init.go:89 NODE_TYPE` | TechOps §11.2 | ✅ |
| `relay/helper/price.go:73 ModelPriceHelper` | SRS §1.2.2 #9 | ✅ |
| `relay/helper/price.go:187 ModelPriceHelperPerCall` | SRS BR-1 | ✅ |
| `litellm/router.py:428 model_group_alias` | 双文档多处 | ✅ |
| `litellm/types/router.py:45-55 routing_groups` | 双文档多处 | ✅ |
| `litellm/router_strategy/lowest_cost.py` | TechOps §9.3 | ✅（外部工作区） |

**唯一不精确处**：`relay/helper/model_mapped.go:19` 读取 `c.GetString("model_mapping")` —— 实际为 `c.GetString(constant.ContextKeyModelMapping)`，功能等价但表述不精确。

---

## 八、改进建议优先级汇总

| 优先级 | 类别 | 动作 |
|---|---|---|
| **P0** | 核心矛盾 | 修正 UpstreamRequestId 行级 join 可用性描述（主文档标注「待微开发项」） |
| **P0** | 核心矛盾 | 修正 AC-31 验收标准与 TechOps §10.1 矛盾（改为统计级对齐） |
| **P0** | 核心矛盾 | TechOps 补充 Quota 两层口径显式声明「对账一律以存储层为准」 |
| **P0** | 缺失配置 | 附录 §11.3 补充 `ENABLE_FREE_MODEL_PRE_CONSUME` env |
| **P0** | 缺失配置 | 渠道超时建议值同步至 SRS.md UC-01 前置条件 |
| **P1** | 验收标准 | AC-11/12/23/28/31 补充自动化断言、修正口径 |
| **P1** | 文档架构 | 拆分 TechOps：§9→`routing-strategy-specs.md`、§10→`data-assets.md`、§11→`deployment-guide.md` |
| **P2** | 运维流程 | 补充 virtual key 轮换 SOP、分组映射灰度/回滚、容量告警阈值 |
| **P2** | 安全需求 | 补充 API Key 泄露检测、内容安全过滤、审计日志完整性 |
| **P3** | 术语统一 | QuotaPerUnit 常量引用、model_group_alias 类型、lar1 可用性、/metrics 端点说明 |

---

## 九、执行建议顺序

```
Phase 1 (阻塞 UAT，1-2 天):
  C1/C2/C3 核心矛盾修正
  C4/C5 缺失配置补充

Phase 2 (验收标准落地，1 天):
  AC-11/12/23/28/31 自动化断言补全

Phase 3 (文档架构优化，1-2 天):
  S1/S2/S3/S4 文档拆分与章节编号重组

Phase 4 (术语/文档润色，0.5 天):
  T1-T5 术语统一

Phase 5 (后续迭代需求池):
  M5-M12 运维/安全补全
```

---

## 十、结论与后续动作

1. **文档通过源码核实**，架构决策落地可行，**可作为 UAT 基线**，但需先修复 P0 问题（C1-C5）
2. **建议先修复核心矛盾（Phase 1）**，再逐项修正验收标准（Phase 2）
3. **文档拆分（Phase 3）** 可在 UAT 后进行，不阻塞验收
4. **缺失运维/安全需求（M5-M12）** 建议纳入后续迭代需求池，不阻塞本轮 UAT
5. **行级 join（A7）** 明确列为「微开发项」，当前以统计级对齐（偏差 ≤1%）为验收口径

---

*本评审报告为独立文档，不覆盖原 SRS.md 与 SRS-TechOps.md*