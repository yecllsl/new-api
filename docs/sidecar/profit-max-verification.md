# 利润最大化路由方案：源码级可行性验证报告

> 验证时间：2026-09-01。针对 `profit-max-master-plan.md` 及其引用的三份前置文档（cost-routing-design / experiment-foundation / logging-reference）中的全部关键断言，逐一对照当前代码库源码核实。
>
> **总结论**：方案核心闭环（读日志 → 打分 → 写 weight → 路由生效）每一环均有源码实证，**可行**。但发现 1 处高优先级矛盾——渠道亲和性代码默认值为 `Enabled: true`，与前置文档"默认关闭"的断言不符，需部署显式关闭；另有 2 处文档措辞已同步修正。

## 目录

- [1. 验证总表](#1-验证总表)
- [2. 逐项验证详情](#2-逐项验证详情)
- [3. 发现的问题与修正](#3-发现的问题与修正)
- [4. 对实施路线的影响](#4-对实施路线的影响)

---

## 1. 验证总表

| # | 断言 | 结果 | 证据位置 |
|---|---|---|---|
| 1 | priority 分层 + 层内 weight 加权随机 | ✅ 成立 | `model/channel_cache.go:114-208` |
| 2 | retry 索引第 N 高 priority（跨层是降级顺序） | ✅ 成立 | `model/channel_cache.go:155-160` |
| 3 | weight=0 在层内被排除（有均分兜底） | ✅ 成立 | `model/channel_cache.go:184-206` |
| 4 | 平均 weight<10 时放大 100 倍 | ✅ 成立 | `model/channel_cache.go:189-192` |
| 5 | 内存缓存路径 weight 是渠道级 | ✅ 成立 | `model/channel_cache.go:168` + `model/channel.go:500` |
| 6 | DB 路径 weight 是三元组级（+10 平滑） | ✅ 成立 | `model/ability.go:128-141` |
| 7 | `Channel.Weight` 是 `*uint`，设 0 可正确写入 | ✅ 成立 | `model/channel.go:31` + `model/channel.go:500-505` |
| 8 | 请求体含 `status` 键 → 拒绝（invalid params） | ✅ 成立 | `controller/channel.go:961-964` |
| 9 | 只传 id+weight 不会清空 key/models/group | ✅ 成立 | `model/channel.go:582-587` |
| 10 | 每次 PUT 触发 `InitChannelCache` 全量重建 | ✅ 成立 | `controller/channel.go:1091` |
| 11 | 只读字段（balance 等）被强制清空防篡改 | ✅ 成立 | `controller/channel_authz.go:93-112` |
| 12 | 敏感字段变更需 `ChannelSensitiveWrite` | ✅ 成立 | `controller/channel.go:995-999` + `channel_authz.go:5-30` |
| 13 | 后台认证用 PAT（AccessToken）非 API Key | ✅ 成立 | `middleware/auth.go:166-172` |
| 14 | token 后缀指定渠道仅管理员，普通用户 403 | ✅ 成立 | `middleware/auth.go:518-524` |
| 15 | `ERROR_LOG_ENABLED` 默认 **false** | ✅ 成立（阻塞项坐实） | `common/init.go:196` |
| 16 | `LogConsumeEnabled` 默认 **true** | ✅ 成立 | `common/constants.go:93` |
| 17 | `other.frt` 是毫秒级首字延迟 | ✅ 成立 | `service/log_info_generate.go:82` |
| 18 | `other.cache_tokens` / `stream_status` 存在 | ✅ 成立 | `service/log_info_generate.go:78,152` |
| 19 | Ability 三元组结构 + 创建时复制渠道级值 | ✅ 成立 | `model/ability.go:18-26,208-216` |
| 20 | `ModelMapping` 池名映射回上游真实模型名 | ✅ 成立 | `relay/helper/model_mapped.go:13-27` |
| 21 | `GroupGroupRatio` 用户分组 × 使用分组差异化定价 | ✅ 成立 | `setting/ratio_setting/group_ratio.go:88-98` |
| 22 | 亲和命中直接指定渠道，weight 不生效 | ✅ 成立 | `middleware/distributor.go:105-136` |
| 23 | **渠道亲和性"默认关闭"** | ❌ **矛盾（代码默认 true）** | `setting/operation_setting/channel_affinity_setting.go:113` |
| 24 | EditChannelByTag 无法写差异化 weight | ✅ 成立 | `model/channel.go:816+`（批量更新为同值） |

---

## 2. 逐项验证详情

### 2.1 路由机制

priority 硬分层 + 层内 weight 加权随机（`model/channel_cache.go:114-208`）：

- `sortedUniquePriorities[retry]` 索引第 N 高优先级层（retry=0 最高层，失败重试递增降级），与 cost-routing-design §11.2 第 2 点一致。
- 层内按 `GetWeight()` 累加 `sumWeight` 后随机落点。
- **兜底平滑**：`sumWeight==0` 时 `smoothingAdjustment=100`，各渠道有效 weight 均为 100（均分）；平均 weight<10 时 `smoothingFactor=100` 等比放大——与 §11.2 第 3 点一致。
- **weight=0 排除风险**：`sumWeight>0` 且 `smoothingAdjustment==0` 时，`randomWeight -= GetWeight()*factor + adjustment` 对 weight=0 渠道永不扣减，即永远选不中。方案 `min_weight=1` 是硬性必需，非建议配置。

核心片段：

```go
// model/channel_cache.go:160-206（节选）
targetPriority := int64(sortedUniquePriorities[retry])
...
if channel.GetPriority() == targetPriority {
	sumWeight += channel.GetWeight()
	targetChannels = append(targetChannels, channel)
}
...
randomWeight -= channel.GetWeight()*smoothingFactor + smoothingAdjustment
```

### 2.2 双路径 weight 粒度

内存缓存路径（默认，`MemoryCacheEnabled=true`）用**渠道级** weight（`model/channel_cache.go:168`）：

```go
// model/channel.go:500-505
func (channel *Channel) GetWeight() int {
	if channel.Weight == nil {
		return 0
	}
	return int(*channel.Weight)
}
```

DB 路径用**三元组级** weight（Ability 表，+10 平滑，`model/ability.go:128-141`）：

```go
weightSum := uint(0)
for _, ability_ := range abilities {
	weightSum += ability_.Weight + 10
}
weight := common.GetRandomInt(int(weightSum))
for _, ability_ := range abilities {
	weight -= int(ability_.Weight) + 10
```

与 cost-routing-design §13.3 结论一致：默认路径下"一渠道多 model"需流量加权综合分或渠道拆分；`Channel.Weight` 是 `*uint` 指针（`model/channel.go:31`），设 0 也能正确写入（不被零值跳过）。

### 2.3 写回链路

`status` 键校验（**按原始 JSON 键存在性判断，非字段值判断**）：

```go
// controller/channel.go:961-964
if _, ok := requestData["status"]; ok {
	common.ApiErrorI18n(c, i18n.MsgInvalidParams)
	return
}
```

GORM 零值跳过 + 读回完整记录重建 abilities，保证只传 `id+weight` 安全：

```go
// model/channel.go:582-587
err = DB.Model(channel).Updates(channel).Error
if err != nil {
	return err
}
DB.Model(channel).First(channel, "id = ?", channel.Id)
err = channel.UpdateAbilities(nil)
```

- 每次 PUT 触发全量缓存重建：`model.InitChannelCache()`（`controller/channel.go:1091`）。
- 只读字段防篡改：`created_time` / `test_time` / `response_time` / `balance` / `balance_updated_time` / `used_quota` 在请求中出现时被 `clearChannelReadOnlyFields` 强制清零（`controller/channel_authz.go:93-112`）。
- 敏感字段（type/key/base_url/override 等）变更需 `ChannelSensitiveWrite` 权限（`controller/channel.go:995-999` + `channel_authz.go:5-30`）——sidecar 只写 weight 不触发。

### 2.4 认证与授权

- PAT 认证链路：`classifyDashboardCredential` → `model.ValidateAccessToken(raw)`（`middleware/auth.go:166-172`）。后台管理接口使用 `User.AccessToken`，与 `/v1/chat/completions` 的 API Key（Token 表）是两套凭证，与 cost-routing-design §16.1 一致。
- token 后缀指定渠道仅管理员（`middleware/auth.go:518-524`）：

```go
if model.IsAdmin(token.UserId) {
	c.Set("specific_channel_id", parts[1])
} else {
	abortWithOpenAiMessage(c, http.StatusForbidden, "普通用户不支持指定渠道")
	return fmt.Errorf("普通用户不支持指定渠道")
}
```

### 2.5 数据信号

```go
// service/log_info_generate.go:82 —— 毫秒级首字延迟
other["frt"] = float64(relayInfo.FirstResponseTime.UnixMilli() - relayInfo.StartTime.UnixMilli())

// :78 —— 缓存读取 tokens
other["cache_tokens"] = cacheTokens

// :152 —— 流中断状态
other["stream_status"] = streamInfo
```

```go
// common/init.go:196 —— 错误日志默认关闭（阻塞项坐实）
constant.ErrorLogEnabled = GetEnvOrDefaultBool("ERROR_LOG_ENABLED", false)

// common/constants.go:93 —— 消费日志默认开启
var LogConsumeEnabled = true
```

- `frt` 为毫秒级（`UnixMilli` 差值），验证了 master-plan §6 杠杆四"延迟信号升级"的数据基础。
- `ERROR_LOG_ENABLED` 默认 false 坐实：不开则无 type=5 日志，成功率分母残缺，Phase 0 必须显式开启。

### 2.6 池名映射与差异化定价

`ModelMapping` 池名映射回上游真实模型名（`relay/helper/model_mapped.go:13-27`，支持链式重定向）：

```go
modelMapping := c.GetString("model_mapping")
if modelMapping != "" && modelMapping != "{}" {
	modelMap := make(map[string]string)
	...
```

`GroupGroupRatio` 二级映射（用户分组 → 使用分组 → 倍率，`setting/ratio_setting/group_ratio.go:88-98`）：

```go
func GetGroupGroupRatio(userGroup, usingGroup string) (float64, bool) {
	gp, ok := groupGroupRatioMap.Get(userGroup)
	if !ok {
		return -1, false
	}
	ratio, ok := gp[usingGroup]
```

二者均成立，master-plan §3.3 扩展杠杆与 §6 杠杆二"池名路由"可用。

### 2.7 亲和性执行顺序（`middleware/distributor.go:105-136`）

```go
if preferredChannelID, found := service.GetPreferredChannelByAffinity(c, modelRequest.Model, usingGroup); found {
	affinityUsable := false
	... // 命中则 channel = preferred，weight 不生效
}
if channel == nil {
	channel, selectGroup, err = service.CacheGetRandomSatisfiedChannel(...) // 仅亲和未命中才走 weight
}
```

执行顺序与文档一致（但默认值有矛盾，见 §3.1）。

---

## 3. 发现的问题与修正

### 3.1 ❌ 高优先级：渠道亲和性代码默认值是 `Enabled: true`

```go
// setting/operation_setting/channel_affinity_setting.go:112-117
var channelAffinitySetting = ChannelAffinitySetting{
	Enabled:               true,
	SwitchOnSuccess:       true,
	KeepOnChannelDisabled: false,
	MaxEntries:            100_000,
	DefaultTTLSeconds:     3600,
```

- `cost-routing-design.md` §12.4 原文声称"该机制**默认关闭**"，其依据只是 `GetPreferredChannelByAffinity` 中 `if setting == nil || !setting.Enabled` 的判断分支（`service/channel_affinity.go:550-553`）——该分支仅在**显式关闭**时生效，并不构成"默认关闭"。
- **影响**：若部署未在 `options` 表显式写入 `channel_affinity_setting.enabled=false`，运行时亲和性为**开启**，此时：
  1. weight 优化仅对亲和未命中流量生效（新会话 / TTL 过期 / 亲和渠道被禁用）；
  2. 存在"用户被 sticky 在质量下降渠道"的目标冲突。
- **修正动作**：Phase 0 执行 `PUT /api/option/` 写 `channel_affinity_setting.enabled=false`，或核实部署已显式关闭。已同步修正 `cost-routing-design.md` §12.4 / §17.2 与 `profit-max-master-plan.md` §3.2 / §8 / §9 / §11。

### 3.2 ⚠️ 文档措辞修正：`status` 校验机制

`cost-routing-design.md` §16.4 原文引用的代码为 `if channel.Status != ""`（string 判断），实际代码是检查原始 JSON body 中 `requestData["status"]` 键存在性，且 `Channel.Status` 字段类型为 `int`（`model/channel.go:29`）。**结论一致**（携带 status 即被拒），代码引用已修正为实际实现。

### 3.3 ⚠️ 待部署确认（非代码矛盾）

- `CHANNEL_UPDATE_FREQUENCY` 是否开启（北极星成本口径：balance 差分 vs quota 代理）。
- 受管渠道中多 Key / Azure 渠道占比（`updateAllChannelsBalance` 跳过多 Key 渠道，影响 balance 差分覆盖度）。

---

## 4. 对实施路线的影响

| 项 | 变化 |
|---|---|
| Phase 0 新增前置动作 | 核实并显式关闭渠道亲和性（`channel_affinity_setting.enabled=false`） |
| Phase 0 既有阻塞项 | `ERROR_LOG_ENABLED=true`（环境变量，需重启） |
| 文档修正 | `cost-routing-design.md` §12.4 / §16.4 / §17.2；`profit-max-master-plan.md` §3.2 / §8 / §9 / §11 |
| 方案可行性结论 | **成立**，无致命缺陷；亲和性默认值是唯一需要立即处理的风险 |
