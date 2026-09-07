# cost-router 设计与实现评审报告

> 评审对象：`docs/cost-routing-design.md`（设计文档，19 节）+ `/home/yecll/github/cost-router/`（实现骨架，2017 行）
>
> 评审时间：2026-08-31
> 评审方法：重新阅读全部实现代码 + 对 new-api 源码做交叉验证，重点排查"单元测试覆盖不到、只有真实环境才会暴露"的问题类型
> 关联文档：`docs/cost-routing-design.md`

## 目录

- [一、总体评价](#一总体评价)
- [二、高危问题（P0，必须修复）](#二高危问题p0必须修复)
- [三、中危问题（P1）](#三中危问题p1)
- [四、低危问题（P2）](#四低危问题p2)
- [五、文档与实现一致性核对](#五文档与实现一致性核对)
- [六、修复优先级与状态跟踪](#六修复优先级与状态跟踪)
- [七、结论](#七结论)

---

## 一、总体评价

### 优点（维持原判断）

- **红线守得干净**：独立 Go module、零 `import` new-api、仅通过 admin API 交互
- **分层清晰**：领域类型对齐 new-api 的 `Ability` 三元组 `(group, model, channel)`
- **算法不变量有测试锁定**：温度映射单调性、λ 语义、贝叶斯冷启动、熔断下限
- **文档质量高**：19 节设计文档，关键机制均有源码核实依据

### 本次评审发现

共 **5 个真实问题**，其中 **2 个会导致真实环境出错**。按严重程度分级如下。

> 关键洞察：问题 1（UInt8 扫描）与问题 4（分页拉不全）属于"单元测试覆盖不到、只有真实环境才会暴露"的类型；问题 2 是纯算法 bug，因现有测试仅覆盖"一渠道一 model 一 group"理想情况而未被拦住。

---

## 二、高危问题（P0，必须修复）

### 问题 1：`is_stream` 类型不匹配 —— collector 可能直接报错

**位置**：`internal/collector/clickhouse.go:96`、`internal/domain/types.go`（`QualitySample.IsStream bool`）

**证据**：new-api 的 ClickHouse 建表 SQL 中，`is_stream` 是 **`UInt8`，不是 `Bool`**：

```488:508:model/main.go
CREATE TABLE IF NOT EXISTS logs (
	id Int64 DEFAULT 0,
	...
	is_stream UInt8 DEFAULT 0,
	...
	`+"`group`"+` String DEFAULT '',
	...
)
```

而实现代码用 `&s.IsStream`（Go `bool`）扫描。clickhouse-go v2 对 `UInt8` 列扫描到 `*bool` 的行为**依赖版本**，存在类型转换失败风险。

**影响**：这是 collector 的第一步查询，一旦报错，**整个方案无法运行**。

**修复**：扫描到 `uint8`，再转 `bool`：

```go
var isStreamU8 uint8
// rows.Scan(..., &isStreamU8, ...)
s.IsStream = isStreamU8 != 0
```

> ⚠️ **这是最可能在真实环境翻车的点**——单元测试用的是内存数据，从未触碰真实的 `UInt8` 列。

**修复状态**：⬜ 待办

---

### 问题 2：跨组流量加权错误 —— 一渠道多 group 时分数失真

**位置**：`internal/scoring/scoring.go`（`TrafficShare` 计算）+ `internal/routing/weight.go:45-58`

**问题**：`TrafficShare` 是"该渠道在**某个 (group, model) 组内**的占比"（组内 token ÷ 组内总 token）。但 `routing.Plan` 把同一渠道在**多个组**的分数用这个"组内占比"加权：

```44:46:internal/routing/weight.go
		// 流量加权：以该 model 在其所属 (group,model) 组内的流量占比为权重
		a.weightedSum += s.FinalScore * s.TrafficShare
		a.shareSum += s.TrafficShare
```

**bug 本质**：不同组的**绝对流量规模不同**。用"组内占比"而非"绝对 token 数"加权，会使**小流量组的分数被放大**。

**举例**：渠道 C 挂在 vip 组（流量小，组内占 100%，score=0.9）与 default 组（流量大，组内占 20%，score=0.3）。
- 正确结果：应偏向 default 组的 0.3（因其绝对流量大）
- 代码结果：≈0.8（小流量组的分数被放大主导）

**影响**：在"一渠道一 model 但多 group"场景下（本文档 §13.8 的实际部署形态之一），综合分数错误，**路由优化方向可能反了**。

**修复**：改用**绝对 token 数**加权，而非组内占比：

```go
a.weightedSum += s.FinalScore * float64(s.TotalTokens())
a.tokenSum += float64(s.TotalTokens())
// finalScores[chID] = a.weightedSum / a.tokenSum
```

需在 `domain.Score` 中保留绝对 token 数（或在 scoring 阶段直接输出）。

**修复状态**：⬜ 待办

---

## 三、中危问题（P1）

### 问题 3：`λ=0` 配置被静默改写，与打分语义矛盾

**位置**：`internal/config/config.go`

```go
if c.Scoring.Lambda <= 0 {
    c.Scoring.Lambda = 0.5   // ← λ=0 被强制改为 0.5
}
```

但打分逻辑 `internal/scoring/scoring.go` 明确支持 λ=0（纯成本优化），且有测试 `TestCheaperChannelWinsWhenLambdaZero` 覆盖。

**矛盾点**：该测试通过，是因为它直接构造 `config.ScoringConfig` 绕过了 `Load()` 的校验。真实加载配置时，用户设 `lambda: 0` 会被**静默改成 0.5**，导致"纯成本优化"这一合法场景不可用。

**修复**：二选一以消除不一致
- 方案 A：改为 `if c.Scoring.Lambda < 0`（允许 λ=0），与打分语义对齐
- 方案 B：明确 λ 取值域为 `(0, 1]`，删除 λ=0 的测试用例与相关文档表述

**推荐方案 A**——λ=0（纯成本）与 λ=1（纯质量）都是合法且有用的极端配置。

**修复状态**：⬜ 待办

---

### 问题 4：渠道数 > 1000 时分页拉不全

**位置**：`internal/writer/api.go:49`（`?size=1000`）

**证据**：`GetPageQuery` 支持 `size` 参数（兜底分支），且 `GetAllChannels` 返回结构带 **`total`** 字段，但实现**忽略了 total**：

```186:192:controller/channel.go
	common.ApiSuccess(c, gin.H{
		"items":       channelData,
		"total":       total,
		"page":        pageInfo.GetPage(),
		"page_size":   pageInfo.GetPageSize(),
		"type_counts": typeCounts,
	})
```

**影响**：本项目已采用"一渠道一 model"拆分（设计文档 §13.8），渠道数可能轻松破千。超过 1000 时，后面的渠道**永远不会被管理，且无任何告警**。

**修复**：解析 `total`，若 `total > len(items)` 则循环翻页（`p=1,2,3...`）拉取全量，并在最终数量不符时告警。

**修复状态**：⬜ 待办

---

### 问题 5：`migrations/001_init.sql` 与 `AutoMigrate` 重复建表

**位置**：`migrations/001_init.sql` + `internal/coststore/cost.go` 的 `db.AutoMigrate(&CostEntry{})`

两处都在建 `channel_cost` 表，易产生字段定义不一致与认知混乱。

**修复**：二选一。建议保留 `AutoMigrate`（已验证可用），将 `migrations/001_init.sql` 降级为参考文档或删除。

**修复状态**：⬜ 待办

---

## 四、低危问题（P2）

### 问题 6：延迟未做 log 归一化，对离群值敏感

`internal/scoring/scoring.go` 中成本用了 `LogNormalize`（防长尾），但延迟用 `MinMax`。若某渠道延迟偶发飙升，会压缩其他渠道的延迟分差异。

**建议**：延迟也采用 log 归一化或分位数归一化，与成本保持一致的稳健性。

**修复状态**：⬜ 待办

---

### 问题 7：文档文件路径引用需校正

设计文档 §13.6 引用 `model/channel.go` 的 `GetWeight()`，该函数实际位于 compat 文件。**核心结论（nil → 0）正确，仅引用路径需校正**。

**修复状态**：⬜ 待办

---

## 五、文档与实现一致性核对

| 项 | 设计文档 | 实现 | 结论 |
|---|---|---|---|
| 认证方式 | §16.1 PAT（AccessToken） | `Authorization: Bearer <PAT>` | ✅ 一致 |
| 请求体禁 `status` | §16.4 ① | `updateRequest` 仅含 id + weight | ✅ 一致 |
| 分页参数 | 未明确 | `?size=1000` | ⚠️ 缺 `total` 翻页（问题 4） |
| `is_stream` 聚合维度 | §11.3 正确强调必要性 | 聚合含 `is_stream` | ⚠️ 类型扫描风险（问题 1） |
| 流量加权语义 | §13.6 "按流量占比加权" | 实现用**组内占比** | ❌ **语义偏差**（问题 2） |
| λ 取值范围 | §6 配置 `lambda: 0.5` | config 禁止 λ=0 | ⚠️ 不一致（问题 3） |
| 冷启动策略 | §4.1 贝叶斯 + 探索配额 | 贝叶斯已实现；`explore_ratio` 配置项已定义但未在打分中使用 | ⚠️ 见下方补充说明 |

> **补充说明**：`routing.explore_ratio` 与 `cold_start_samples` 配置项已在 `config.yaml` 定义并通过校验，但当前 `scoring`/`routing` 逻辑**尚未使用**这两个参数（冷启动仅由贝叶斯先验实现）。这属于"配置已预留但未接线"，非 bug，但需在实现或文档中明确。

---

## 六、修复优先级与状态跟踪

| 优先级 | 问题 | 修复理由 | 状态 |
|---|---|---|---|
| **P0** | 问题 1：`is_stream` UInt8 扫描 | 不修则联调必翻车 | ⬜ |
| **P0** | 问题 2：跨组流量加权错误 | 一渠道多 group 时路由方向错误，属正确性 bug | ⬜ |
| **P1** | 问题 4：渠道分页拉不全 | 渠道超千后静默漏管理 | ⬜ |
| **P1** | 问题 3：λ=0 语义矛盾 | 配置与打分逻辑不一致 | ⬜ |
| **P1** | 问题 5：重复建表 | 维护整洁性 | ⬜ |
| **P2** | 问题 6：延迟归一化 | 稳健性优化 | ⬜ |
| **P2** | 问题 7：文档引用校正 | 文档准确性 | ⬜ |
| — | 补充：`explore_ratio` 未接线 | 配置与实现的明确性 | ⬜ |

---

## 七、结论

**方案与文档整体质量高**，架构决策（红线遵守、旁路设计、三层路由体系）经得起推敲。

但**"从未接真实环境验证"的短板，在本次评审中被证实为真实风险**：

- 问题 1（UInt8 扫描）、问题 4（分页）都是"单元测试覆盖不到、只有真实环境才暴露"的类型
- 问题 2 是纯算法 bug，因测试仅覆盖理想场景（一渠道一 model 一 group）而漏网

**建议行动顺序**：

1. 先修复 P0 两项（问题 1、问题 2），并补对应回归测试
2. 再修复 P1 三项（问题 3、4、5）
3. 完成后再进入真实环境联调（设计文档 §16.7 标注的待办事项）

> 未经上述修复直接联调，极可能在第一步 ClickHouse 查询即失败（问题 1），或在多 group 场景下得到错误的路由结果（问题 2）。
