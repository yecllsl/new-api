# 渠道间流量迁移机制：从 channel1/model1 到 channel2/model1

> 场景：用户调用 model1，多个渠道均可提供该模型，请求先落到 channel1。本文说明程序将任务路由到 channel2 的完整机制。
>
> 生成时间：2026-09-01。基于当前代码库源码核实，是 `profit-max-master-plan.md` 的补充说明。所有配置均为运行时热更（`PUT /api/option/`），零代码改动。

## 目录

- [1. 机制总览](#1-机制总览)
- [2. 单请求内：失败重试循环（秒级）](#2-单请求内失败重试循环秒级)
- [3. 跨请求迁移：三种机制](#3-跨请求迁移三种机制)
- [4. 影响迁移行为的可热更配置](#4-影响迁移行为的可热更配置)
- [5. 完整流程图](#5-完整流程图)
- [6. 与 sidecar 方案的衔接](#6-与-sidecar-方案的衔接)

---

## 1. 机制总览

流量迁移分**两个时间尺度**：

| 时间尺度 | 机制 | 确定性 | 延迟 |
|---|---|---|---|
| **单请求内** | 失败重试循环（换渠道重试） | 同层概率性 / 跨层确定性 | 秒级，用户无感 |
| **跨请求** | ① AutoBan 自动禁用（硬摘除） | **确定性** | 触发阈值后立即 |
| | ② sidecar 调整 weight（概率迁移） | 概率性 | 一个评估周期（默认 5 分钟） |
| | ③ 管理员指定渠道 | 确定性 | 即时（仅管理员可用） |

---

## 2. 单请求内：失败重试循环（秒级）

`controller/relay.go:194-244` 的主循环——**同一个请求失败后，程序自动换渠道重试，最多 `RetryTimes` 次**：

```go
// controller/relay.go:194-244（节选）
for ; retryParam.GetRetry() <= common.RetryTimes; retryParam.IncreaseRetry() {
	relayInfo.RetryIndex = retryParam.GetRetry()
	channel, channelErr := getChannel(c, relayInfo, retryParam)  // ← 每次重试重新选渠道
	...
	newAPIError = relay.TextHelper(c, relayInfo)
	...
	if !shouldRetry(c, newAPIError, common.RetryTimes-retryParam.GetRetry()) {
		break
	}
}
```

每次重试 `getChannel` → `CacheGetRandomSatisfiedChannel(retryParam)`，其中 **`retry` 参数索引第 N 高的 priority 层**（`model/channel_cache.go:155-160`）：

- **channel1 和 channel2 在同一 priority 层**：重试时仍在同层做 weight 加权随机——可能再次抽中 channel1，也可能抽中 channel2；channel2 的 weight 越大（sidecar 已降 channel1 的 weight），命中概率越高。
- **channel2 在更低 priority 层**：重试次数递增后 `sortedUniquePriorities[retry]` 落到下一层，**确定性地**切换到 channel2。

是否重试由 `shouldRetry`（`controller/relay.go:331-361`）决定：

| 条件 | 行为 |
|---|---|
| 渠道类错误（连接失败等） | ✅ 重试 |
| 上游返回 5xx / 可重试状态码 | ✅ 重试（由 `AutomaticRetryStatusCodes` 配置控制，可热更） |
| 上游返回 2xx（成功） | ❌ 不重试 |
| 用户用了 `sk-xxx-<channel_id>` 指定渠道 | ❌ 不重试（`shouldRetry` 显式排除，`relay.go:347-349`） |
| 重试次数耗尽 | ❌ 返回最后一次错误 |

**用户侧感知**：请求最终成功，响应正常返回；管理端日志记录重试链路（`use_channel`，如 `重试：101->102`，`relay.go:246-250`）。

---

## 3. 跨请求迁移：三种机制

### 3.1 AutoBan 自动禁用（硬摘除，最直接，确定性）

```go
// controller/relay.go:363-371
func processChannelError(c *gin.Context, channelError types.ChannelError, err *types.NewAPIError) {
	...
	if service.ShouldDisableChannel(err) && channelError.AutoBan {
		gopool.Go(func() {
			service.DisableChannel(channelError, err.ErrorWithStatusCode())
		})
	}
```

channel1 持续失败 → 满足 `ShouldDisableChannel` 条件且渠道 `AutoBan` 开启 → 渠道被自动禁用 → 从内存路由表中移除（`CacheUpdateChannelStatus` / 下次 `InitChannelCache`）→ **之后所有 model1 请求都只能选 channel2**。

这是唯一"确定性"的迁移路径。触发条件（哪些错误码/关键词触发禁用）均为运行时配置（见 §4）。

### 3.2 sidecar 调整 weight（概率性迁移，利润方案核心）

channel1 失败率升高 → ClickHouse 日志中 `type=5` 计数上升 → cost-router 下轮评估降低其性价比分数 → `exp(score/T)` 映射后 weight 下降 → **后续请求命中 channel1 的概率下降、channel2 上升**。

- 概率性而非 100% 切换（min_weight=1 兜底，channel1 保留最低曝光）。
- 评估周期默认 5 分钟，多节点经 `SyncChannelCache` 秒级最终一致。

### 3.3 管理员强制指定（即时，仅管理员）

API Key 后缀写法 `sk-xxx-<channel2_id>` 直接指定渠道，绕过全部选择逻辑。普通用户不可用（403，`middleware/auth.go:518-524`）。适用于调试与灰度验证。

---

## 4. 影响迁移行为的可热更配置

均可通过 `PUT /api/option/`（Root 权限）运行时调整，详见 `runtime-config-api.md`：

| 配置 key | 作用 |
|---|---|
| `RetryTimes` | 单请求最大重试次数 |
| `AutomaticRetryStatusCodes` | 哪些 HTTP 状态码触发重试 |
| `AutomaticDisableChannelEnabled` | AutoBan 总开关 |
| `AutomaticDisableStatusCodes` | 触发禁用的状态码范围 |
| `AutomaticDisableKeywords` | 触发禁用的错误关键词 |
| `monitor_setting.auto_test_channel_enabled` / `auto_test_channel_minutes` | 主动测速，加速发现 channel1 失联 |
| `channel_affinity_setting.enabled` | **须保持显式关闭**（代码默认 `Enabled: true`，见 `profit-max-verification.md` §3.1）——若开启，用户被 sticky 在 channel1，会阻止迁移 |

---

## 5. 完整流程图

```
用户请求 model1
    │
    ├─ 第一次：路由表 (group, model1) → [channel1, channel2]
    │            priority 同层 → weight 加权随机 → 抽中 channel1
    │            ↓
    │        channel1 失败（5xx/连接错误）
    │            ↓ shouldRetry = true
    │            ↓
    ├─ 重试：retry=1，重新选渠道
    │            同层 → 再次加权随机（channel1 weight 已被 sidecar 降 → 大概率 channel2）
    │            或 下一层 → 确定性落到 channel2
    │            ↓ 成功，用户拿到响应（日志记录"重试：101->102"）
    │
    └─ 事后（跨请求）：
         channel1 错误率持续高
           ├─ AutoBan 触发 → 渠道禁用 → 后续请求 100% 走 channel2（确定性）
           └─ sidecar 下轮评估 → channel1 weight ↓ → 命中概率持续下降（概率性）
```

---

## 6. 与 sidecar 方案的衔接

本文所述三类机制与 `profit-max-master-plan.md` 的四层杠杆关系：

| 迁移机制 | 方案中的位置 | 备注 |
|---|---|---|
| 失败重试（同层随机 / 跨层降级） | new-api 原生兜底，不受 sidecar 控制 | sidecar 只调整重试时的命中概率（通过 weight），不改变重试机制本身 |
| AutoBan | 与 sidecar 熔断**互补而非对抗**：AutoBan 是硬摘除，sidecar 是软降权；sidecar 视自动禁用事件为"质量极低"信号 | 实验期间 AutoBan 触发会导致流量分布偏离预期 → 由 SRM 检测捕获 |
| sidecar weight 调整 | 杠杆三：性价比动态路由闭环 | 本方案核心，详见 `cost-routing-design.md` |

**关键结论**：程序在单请求内通过 `RetryTimes` 循环 + priority 层降级 + weight 随机实现"失败换渠道"；跨请求靠 AutoBan（确定性摘除）和 sidecar 调 weight（概率性迁移）实现"以后不再走它"。三者全部不需要改代码。
