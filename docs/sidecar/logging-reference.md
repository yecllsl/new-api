# new-api 日志体系参考手册

> 本文档基于对当前代码库（Go 后端 + React 前端）的阅读整理而成，完整记录 new-api 的日志分类、落库字段、`other` JSON 明细、配置开关、查询与展示、清理机制，以及 ClickHouse 作为独立日志库时的能力边界。
>
> 生成时间：2026-09-01。代码随项目演进，如与最新代码不一致，请以代码为准。

## 目录

- [1. 总览：四类日志](#1-总览四类日志)
- [2. 业务日志 `logs` 表](#2-业务日志-logs-表)
  - [2.1 结构化字段清单](#21-结构化字段清单)
  - [2.2 八种日志类型](#22-八种日志类型)
  - [2.3 写入入口与时机](#23-写入入口与时机)
  - [2.4 `content` 字段记录了什么](#24-content-字段记录了什么)
- [3. `other` JSON 字段详解](#3-other-json-字段详解)
  - [3.1 消费日志通用字段](#31-消费日志通用字段)
  - [3.2 按格式追加的字段](#32-按格式追加的字段)
  - [3.3 `admin_info`：仅管理员可见](#33-admin_info仅管理员可见)
  - [3.4 错误日志的 `other`](#34-错误日志的-other)
  - [3.5 审计日志的 `other`](#35-审计日志的-other)
- [4. 异步任务 `tasks` 表](#4-异步任务-tasks-表)
- [5. 服务端本地日志](#5-服务端本地日志)
- [6. HTTP 访问日志](#6-http-访问日志)
- [7. 配置开关](#7-配置开关)
- [8. 查询接口与前端展示](#8-查询接口与前端展示)
- [9. 权限隔离机制](#9-权限隔离机制)
- [10. 日志清理](#10-日志清理)
- [11. ClickHouse 日志库](#11-clickhouse-日志库)
  - [11.1 定位：只能做日志库，且只有一张表](#111-定位只能做日志库且只有一张表)
  - [11.2 表结构与 MySQL 差异](#112-表结构与-mysql-差异)
  - [11.3 从 `other` 提取信息](#113-从-other-提取信息)
  - [11.4 典型分析 SQL](#114-典型分析-sql)
  - [11.5 拿不到的信息](#115-拿不到的信息)
  - [11.6 性能特性与坑](#116-性能特性与坑)
  - [11.7 开启方式](#117-开启方式)
- [12. 关键结论速查](#12-关键结论速查)
- [13. 关键代码位置索引](#13-关键代码位置索引)

---

## 1. 总览：四类日志

| 类别 | 载体 | 位置 |
|---|---|---|
| **业务日志**（核心） | 数据库 `logs` 表（8 种 type 共用一张表） | `model/log.go` |
| **异步任务日志** | 数据库 `tasks` 表（含输入/输出原始数据） | `model/task.go:48` |
| **服务端运行日志** | 本地文件 `logs/oneapi-<时间戳>.log` | `logger/logger.go` |
| **HTTP 访问日志** | 同上文件 + stdout | `middleware/logger.go:19` |

---

## 2. 业务日志 `logs` 表

### 2.1 结构化字段清单

定义于 `model/log.go:59-81`：

```go
type Log struct {
	Id                int    `json:"id"`
	UserId            int    `json:"user_id" gorm:"index;index:idx_user_id_id,priority:1"`
	CreatedAt         int64  `json:"created_at" gorm:"bigint;index:idx_created_at_id,priority:1;index:idx_created_at_type"`
	Type              int    `json:"type" gorm:"index:idx_created_at_type"`
	Content           string `json:"content"`
	Username          string `json:"username" gorm:"index;index:index_username_model_name,priority:2;default:''"`
	TokenName         string `json:"token_name" gorm:"index;default:''"`
	ModelName         string `json:"model_name" gorm:"index;index:index_username_model_name,priority:1;default:''"`
	Quota             int    `json:"quota" gorm:"default:0"`
	PromptTokens      int    `json:"prompt_tokens" gorm:"default:0"`
	CompletionTokens  int    `json:"completion_tokens" gorm:"default:0"`
	UseTime           int    `json:"use_time" gorm:"default:0"`
	IsStream          bool   `json:"is_stream"`
	ChannelId         int    `json:"channel" gorm:"index"`
	ChannelName       string `json:"channel_name" gorm:"->"`
	TokenId           int    `json:"token_id" gorm:"default:0;index"`
	Group             string `json:"group" gorm:"index"`
	Ip                string `json:"ip" gorm:"index;default:''"`
	RequestId         string `json:"request_id,omitempty" gorm:"type:varchar(64);index:idx_logs_request_id;default:''"`
	UpstreamRequestId string `json:"upstream_request_id,omitempty" gorm:"type:varchar(128);index:idx_logs_upstream_request_id;default:''"`
	Other             string `json:"other"`
}
```

| 字段 | 类型 | 说明 |
|---|---|---|
| `id` | int | 主键。**ClickHouse 下恒为 0**，展示序号由 `assignDisplayLogIds` 伪造 |
| `user_id` | int | 用户 ID（索引） |
| `created_at` | int64 | Unix **秒**时间戳（索引） |
| `type` | int | 日志类型，见 [2.2](#22-八种日志类型) |
| `content` | string | **计费摘要文本**（不是请求体），见 [2.4](#24-content-字段记录了什么) |
| `username` | string | 用户名（索引） |
| `token_name` | string | 使用的 API 令牌名（索引） |
| `model_name` | string | 模型名（索引） |
| `quota` | int | 消耗额度（最小计量单位） |
| `prompt_tokens` | int | 输入 tokens |
| `completion_tokens` | int | 输出 tokens |
| `use_time` | int | **耗时（整秒，非毫秒）** |
| `is_stream` | bool | 是否流式（ClickHouse 下为 UInt8） |
| `channel_id` | int | 上游渠道 ID（索引） |
| `channel_name` | string | 渠道名，**不落库**（`gorm:"->"`），查询时 join 填充 |
| `token_id` | int | 令牌 ID（索引） |
| `group` | string | 分组（索引）。PostgreSQL/ClickHouse 查询需引号包裹 |
| `ip` | string | **客户端 IP，受用户级开关控制** |
| `request_id` | string | 本网关请求 ID（索引，varchar64） |
| `upstream_request_id` | string | 上游返回请求 ID（索引，varchar128） |
| `other` | string | **JSON 明细**，见 [第 3 节](#3-other-json-字段详解) |

### 2.2 八种日志类型

定义于 `model/log.go:84-93`（注释明确要求不使用 iota，避免值变更）：

| 值 | 类型 | 触发场景 |
|---|---|---|
| 0 | Unknown | 兜底；查询时 `type=0` 表示"全部" |
| 1 | **Top-up** | 在线充值（Epay/Stripe/Creem/Waffo）、兑换码、管理员补单、订阅发放 |
| 2 | **Consume** | 所有 API 消耗：文本、音频、Realtime、Claude、MJ、异步任务 |
| 3 | **Manage** | 管理/高危操作审计（API 手动埋点 + 中间件兜底） |
| 4 | **System** | 注册赠送、邀请奖励、签到、2FA 变更、安全验证 |
| 5 | **Error** | 中继失败（受 `ERROR_LOG_ENABLED` 控制，**默认关闭**） |
| 6 | **Refund** | 任务失败退款、结算差额回退 |
| 7 | **Login** | 用户登录成功 |

前端枚举定义于 `web/src/features/usage-logs/constants.ts:54-63`，与后端严格对齐。

### 2.3 写入入口与时机

| 函数 | 位置 | 类型 | 时机 |
|---|---|---|---|
| `RecordConsumeLog` | `model/log.go:343` | 2 | 文本/音频/Realtime/MJ 请求完成计费后 |
| `RecordTaskBillingLog` | `model/log.go:419` | 2/6 | 异步任务扣费与退款（可脱离 gin.Context） |
| `RecordErrorLog` | `model/log.go:282` | 5 | 中继失败，由 `controller/relay.go:373` 判断记录 |
| `RecordLog` | `model/log.go:144` | 1/4 | 通用：系统事件、签到、2FA、充值兜底 |
| `RecordLogWithAdminInfo` | `model/log.go:163` | 3 | 需携带管理员信息的通用日志 |
| `RecordLoginLog` | `model/log.go:203` | 7 | 登录成功 |
| `RecordOperationAuditLog` | `model/log.go:229` | 3 | 管理/高危操作审计 |
| `RecordTopupLog` | `model/log.go:254` | 1 | 在线充值成功 |

统一落库入口 `createLog`（`model/log.go:101-104`）会自动补齐 `request_id`：

```go
func ensureLogRequestId(log *Log) {
	if log != nil && log.RequestId == "" {
		log.RequestId = common.NewRequestId()
	}
}

func createLog(log *Log) error {
	ensureLogRequestId(log)
	return LOG_DB.Create(log).Error
}
```

`RecordConsumeLog` / `RecordTaskBillingLog` 在 `DataExportEnabled` 时还会额外导出看板数据（`model/log.go:390,449`）。

### 2.4 `content` 字段记录了什么

**关键结论：`content` 只记录计费摘要，不记录请求体/响应体。**

| 场景 | `content` 示例 | 位置 |
|---|---|---|
| 文本消耗（按倍率） | `模型倍率 1.00，补全倍率 3.00，音频倍率 1.00，音频补全倍率 1.00，分组倍率 1.00` | `service/quota.go:211` |
| 文本消耗（按价格） | `模型价格 2.50，分组倍率 1.00` | `service/quota.go:214` |
| tokens 为 0 | 上述 + `（可能是上游超时）` | `service/quota.go:222` |
| 文本消耗（新路径） | `strings.Join(extraContent, ", ")` | `service/text_quota.go:465` |
| 异步任务 | `操作 music` / `操作 music，按次计费` / `操作 video, 计算参数：duration: 1.50` | `service/task_billing.go:22-37` |
| 错误日志 | `err.MaskSensitiveErrorWithStatusCode()`（**已脱敏**） | `controller/relay.go:405` |
| 充值 | `使用在线充值成功，充值金额: $10.00，支付金额：10.00` | `model/topup.go:232` |
| 系统 | `新用户注册赠送 $1.00` / `用户签到，获得额度 $0.50` | `model/user.go:678`、`controller/checkin.go:64` |
| 审计 | `POST /api/user/:id` | `middleware/audit.go:159` |

---

## 3. `other` JSON 字段详解

### 3.1 消费日志通用字段

由 `GenerateTextOtherInfo`（`service/log_info_generate.go:72-119`）生成：

| Key | 含义 |
|---|---|
| `model_ratio` | 模型倍率 |
| `group_ratio` | 分组倍率 |
| `completion_ratio` | 补全倍率 |
| `cache_tokens` | 缓存读取 tokens |
| `cache_ratio` | 缓存倍率 |
| `model_price` | 按价格计费时的模型价格 |
| `user_group_ratio` | 用户特殊分组倍率 |
| **`frt`** | **首字节延迟（毫秒）** = `FirstResponseTime - StartTime` |
| `reasoning_effort` | 推理强度（若设置） |
| `is_model_mapped` / `upstream_model_name` | 模型映射标记 + 上游真实模型名 |
| `is_system_prompt_overwritten` | 系统提示词是否被覆盖 |
| `request_path` | 请求路径（去 query），由 `appendRequestPath` 写入 |
| `request_conversion` | 格式转换链，如 `["OpenAI Compatible", "Claude Messages"]` |
| `claude` | 最终上游格式是 Claude（供前端还原展示） |
| `billing_source` | `wallet` / `subscription` |
| `billing_preference` | 用户扣费策略 |
| `subscription_id` | 订阅 ID |
| `subscription_pre_consumed` | 订阅预扣 |
| `subscription_post_delta` | 结算差额（可为负） |
| `subscription_plan_id` / `_plan_title` | 订阅套餐 |
| `subscription_total` / `_used` / `_remain` / `_consumed` | 订阅额度全景 |
| `wallet_quota_deducted` | 订阅计费时的钱包扣减（固定 0） |
| `stream_status` | `{status, end_reason, end_error, error_count, errors[]}` |
| `po` | 参数覆盖审计 |
| `billing_mode` | `tiered_expr` 表示阶梯计费 |
| `expr_b64` | 计费表达式 Base64 |
| `matched_tier` / `request_rules` | 命中的阶梯与规则 |

`stream_status` 由 `appendStreamStatus`（`service/log_info_generate.go:128-153`）写入，仅流式请求且状态对象存在时记录：

```go
status := "ok"
if !ss.IsNormalEnd() || ss.HasErrors() {
	status = "error"
}
streamInfo := map[string]interface{}{
	"status":     status,
	"end_reason": string(ss.EndReason),
}
if ss.EndError != nil {
	streamInfo["end_error"] = ss.EndError.Error()
}
if ss.ErrorCount > 0 {
	streamInfo["error_count"] = ss.ErrorCount
	// ... errors[] 收集消息
}
```

订阅计费明细由 `appendBillingInfo`（`service/log_info_generate.go:155-207`）写入，会对 `consumed`/`usedFinal`/`remain` 做下界钳制（负值归零）。

### 3.2 按格式追加的字段

| 场景 | 生成函数 | 追加字段 |
|---|---|---|
| **音频** | `GenerateAudioOtherInfo` (`:260`) | `audio=true`, `audio_input`, `audio_output`, `text_input`, `text_output`, `audio_ratio`, `audio_completion_ratio` |
| **Realtime/WSS** | `GenerateWssOtherInfo` (`:248`) | `ws=true` + 同上音频字段 |
| **Claude** | `GenerateClaudeOtherInfo` (`:272`) | `claude=true`, `cache_creation_tokens`, `cache_creation_ratio`, `cache_creation_tokens_5m` / `_1h`, `cache_creation_ratio_5m` / `_1h` |
| **Midjourney** | `GenerateMjOtherInfo` (`:293`) | `model_price`, `group_ratio`, `user_group_ratio`, `request_path` |
| **异步任务** | `service/task_billing.go:39-54` | `is_task=true`, `request_path`, `model_price`, `model_ratio`, `group_ratio`, `user_group_ratio`, `is_model_mapped`, `upstream_model_name` |
| **任务退款** | `service/task_billing.go:187,262` | `task_id`, `reason`, `pre_consumed_quota`, `actual_quota` |
| **阶梯计费** | `InjectTieredBillingInfo` (`:307`) | `billing_mode`, `expr_b64`, `matched_tier`, `request_rules` |

### 3.3 `admin_info`：仅管理员可见

写入 `service/log_info_generate.go:96-111`；非管理员查询时由 `model/log.go:123` 剥离。

| Key | 含义 |
|---|---|
| `use_channel` | 本次请求尝试过的渠道 ID 列表（含重试链路） |
| `is_multi_key` / `multi_key_index` | 是否多 Key 渠道 + 命中的 Key 下标 |
| `local_count_tokens` | 是否本地计算 tokens |
| 渠道亲和信息 | 由 `AppendChannelAffinityAdminInfo` 写入 |
| **`quota_saturation`** | **额度溢出饱和审计**：`{op, kind, original, clamped}`，前端行标黄告警 |
| 充值日志专属（`model/log.go:256-263`） | `server_ip`, `node_name`, `caller_ip`, `payment_method`, `callback_payment_method`, `version` |

额度饱和审计链路（`service/log_info_generate.go:25-51`）：

```go
func attachQuotaSaturationToOther(other map[string]interface{}, clamp *common.QuotaClamp) {
	if clamp == nil || other == nil {
		return
	}
	adminInfo, ok := other["admin_info"].(map[string]interface{})
	if !ok || adminInfo == nil {
		adminInfo = map[string]interface{}{}
		other["admin_info"] = adminInfo
	}
	adminInfo["quota_saturation"] = clamp.AuditMap()
}
```

嵌套在 `admin_info` 下，因此自动继承"仅管理员可见"属性；同时输出一条带 requestId 的 WARN 日志。

### 3.4 错误日志的 `other`

由 `controller/relay.go:381-399` 组装：

| Key | 含义 |
|---|---|
| `request_path` | 请求路径 |
| `error_type` | 错误类型 |
| `error_code` | 错误码 |
| `status_code` | HTTP 状态码 |
| `channel_id` / `channel_name` / `channel_type` | 失败渠道信息 |
| `admin_info` | `use_channel`, `is_multi_key`, `multi_key_index`, 渠道亲和信息 |

`content` = `err.MaskSensitiveErrorWithStatusCode()`（**已脱敏**）。

### 3.5 审计日志的 `other`

`middleware/audit.go:151-176`、`model/log.go:189-247`：

```json
{
  "op": { "action": "user.topup_complete", "params": { "...": "..." } },
  "admin_info": {
    "admin_id": 1, "admin_username": "root",
    "admin_role": 100, "auth_method": "session"
  },
  "audit_info": {
    "method": "POST", "route": "/api/user/:id", "path": "...",
    "status": 200, "success": true, "params": { "...": "..." }
  }
}
```

设计要点：

- `op` 用 `action + params` 存**语言无关标识**，前端用 i18n 渲染，**不存自然语句**
- `content` 为英文兜底文本，供导出等非本地化消费者使用
- `middleware/audit.go:43-97` 内置 60+ 条路由 action 映射；未命中的写操作回退 `generic`，携带 `method`/`route`
- `beginAdminAudit` 在鉴权通过、`c.Next()` 之前包装 ResponseWriter（上限 64KB），保证"新增接口自动留痕"，无需在路由上单独挂审计中间件
- handler 内已手动埋点时设置 `ContextKeyAuditLogged`，中间件跳过兜底，避免重复

---

## 4. 异步任务 `tasks` 表

`model/task.go:48-85` —— **唯一记录原始输入/输出的地方**：

| 字段 | 说明 |
|---|---|
| `task_id` | 第三方任务 ID（Suno/Kling 等） |
| `platform` / `action` | 平台 / 任务类型 |
| `user_id` / `channel_id` / `group` | 归属与计费维度 |
| `quota` | 消耗额度 |
| `status` / `fail_reason` | 状态与失败原因 |
| `submit_time` / `start_time` / `finish_time` | 三段耗时 |
| `progress` | 进度 |
| `properties` | JSON：`input`（**原始输入/prompt**）、`upstream_model_name`、`origin_model_name` |
| `data` | JSON：**任务原始输出**（图片 URL、音频等） |
| `private_data` | JSON：计费上下文 + 上游 Key，`json:"-"`，**不返回给用户** |

> `tasks` 表只在主库，**ClickHouse 里查不到**。

---

## 5. 服务端本地日志

`logger/logger.go`。**不接入任何第三方库**（无 logrus/zap/zerolog/Sentry），仅用标准库 `log`、`fmt`、`os`。

**输出格式**（`logger/logger.go:97`）：

```
[INFO] 2026/09/01 - 10:23:45 | 01J8XYZ... | 消息内容
[ERR]  2026/09/01 - 10:23:45 | 01J8XYZ... | 消息内容
```

`id` 位取自 context 的 requestId，缺失时显示 `SYSTEM`。

| 特性 | 说明 |
|---|---|
| 级别 | `loggerINFO`（stdout）/ `loggerWarn`、`loggerError`、`loggerDebug`（stderr），定义于 `:20-25` |
| 落盘 | `io.MultiWriter` 同时写 stdout/stderr 与文件（`:67-68`） |
| 路径 | `-log-dir` 指定，默认 `./logs`，文件名 `oneapi-<20060102150405>.log`（`:55`） |
| **轮转** | **按条数**：`maxLogCount = 1000000`（`:27`），每 100 万条开新文件。**无按大小/按天轮转** |
| 级别控制 | 无全局级别开关；仅 `DEBUG=true` 环境变量控制 Debug 输出与完整错误体 |
| 长内容截断 | `common.LocalLogPreview`，限 2048 字符，附 `[truncated, original_length=N, limit=N]`（`common/str.go:15-23`） |
| GORM 慢查询 | 阈值 `SQL_SLOW_THRESHOLD_MS`（默认 200ms）；驱动错误经 `sanitizedLogWriter` 收敛为错误码脱敏（`model/gorm_logger.go:32-86`） |

相关辅助函数 `common/sys_log.go`：

```go
func SysLog(s string)   // "[SYS] %v | %s \n" → gin.DefaultWriter
func SysError(s string) // "[SYS] %v | %s \n" → gin.DefaultErrorWriter
func FatalLog(v ...any) // "[FATAL] ..." → os.Exit(1)
```

---

## 6. HTTP 访问日志

`middleware/logger.go:19-40` 使用 `gin.LoggerWithFormatter`：

```
[GIN] 2026/09/01 - 10:23:45 | web | requestId | 200 |    1.234ms |    192.168.1.1 |    POST /v1/chat/completions
```

字段：时间戳、路由 tag（默认 `web`）、requestId、状态码、延迟、客户端 IP、HTTP 方法、路径。

---

## 7. 配置开关

| 配置 | 默认值 | 作用 | 位置 |
|---|---|---|---|
| `LogConsumeEnabled` | **true** | 关闭后 type=2 消耗日志**完全不落库** | `common/constants.go:93`，系统设置 → 运维可改 |
| `ERROR_LOG_ENABLED` | **false** | 错误日志（type=5）默认**不记录** | `common/init.go:196` |
| `record_ip_log`（用户级） | 按用户设置 | 控制 `ip` 字段是否落库 | `relaykit/dto/user_settings.go:15` |
| `DEBUG` | false | 本地日志是否输出 Debug + 完整错误体 | `common/init.go:87` |
| `LOG_SQL_DSN` | 空 | 空=日志走主库；设置=独立日志库，**支持 ClickHouse** | `model/main.go:216` |
| `LOG_SQL_CLICKHOUSE_TTL_DAYS` | 0 | ClickHouse 日志保留天数，0=不过期 | `model/main.go:464` |
| `SQL_SLOW_THRESHOLD_MS` | 200 | GORM 慢查询阈值 | `model/gorm_logger.go:32` |
| `DataExportEnabled` | true | 额外导出 `quota_data` 看板数据 | `common/constants.go:28` |

> `RecordConsumeLog`、`RecordLog`、`RecordTaskBillingLog` 在 type=2 时都会检查 `LogConsumeEnabled`，关闭后**连日志都不写**，这会让所有基于消耗日志的分析失效。

---

## 8. 查询接口与前端展示

### 后端接口（`controller/log.go`）

| 接口 | 函数 | 说明 |
|---|---|---|
| `GET /api/log/` | `GetAllLogs` | 管理员全量查询 |
| `GET /api/log/self` | `GetUserLogs` | 用户自查 |
| `GET /api/log/stat` | `GetLogsStat` | 返回 `quota`、`rpm`、`tpm` 三个标量 |
| `GET /api/log/self/stat` | `GetLogsSelfStat` | 用户自查统计 |
| `GET /api/log/token` | `GetLogByKey` | 按令牌查最近记录 |
| `SearchAllLogs` / `SearchUserLogs` | — | **已废弃**，返回固定错误 |

**检索维度**（`model/log.go:468-560`）：时间范围、`type`、`model_name`（支持 `%` 模糊）、`username`、`token_name`、`channel`、`group`、`request_id`、`upstream_request_id` + 分页。

用户查询有 `logSearchCountLimit = 10000` 上限（`model/log.go:562`）。

> 注意：日志 API 面向"展示"而非"分析"——没有成功率、延迟分位数、多维聚合能力。做分析需直连日志库，见 [第 11 节](#11-clickhouse-日志库)。

### 前端展示（`web/src/features/usage-logs/`）

**列表列**（`components/columns/common-logs-columns.tsx`）：时间、渠道（管理员）、用户（管理员）、令牌、模型、流式、Tokens、费用、耗时、详情 + 可配置列显隐。

**详情抽屉**（`components/dialogs/details-dialog.tsx`）：倍率明细、token 明细（含缓存读写/5m/1h）、音频 token 拆分、订阅计费、流状态、请求路径、格式转换链、阶梯计费表达式、系统提示词覆盖标记。

**行着色**（`usage-logs-table.tsx:50-57,208-231`）：

```ts
const logTypeRowTint: Record<number, string> = {
  [LOG_TYPE_ENUM.ERROR]: 'bg-rose-50/40 dark:bg-rose-950/20',
  [LOG_TYPE_ENUM.REFUND]: 'bg-blue-50/30 dark:bg-blue-950/15',
}
// 额度饱和行标黄，优先级高于类型着色
const quotaSaturationRowTint = 'bg-amber-50/60 dark:bg-amber-950/25'
```

---

## 9. 权限隔离机制

`model/log.go:116-132` 的 `formatUserLogs` 是唯一的过滤点：

```go
func formatUserLogs(logs []*Log, startIdx int) {
	for i := range logs {
		logs[i].ChannelName = ""
		var otherMap map[string]interface{}
		otherMap, _ = common.StrToMap(logs[i].Other)
		if otherMap != nil {
			// Remove admin-only debug fields.
			delete(otherMap, "admin_info")
			// Remove operation-audit details (operator/route info), admin-only.
			delete(otherMap, "audit_info")
		}
		logs[i].Other = common.MapToJsonStr(otherMap)
	}
	assignDisplayLogIds(logs, startIdx)
}
```

非管理员视图：

1. 剥离整个 `admin_info`（含 `use_channel` 重试链、`quota_saturation`）
2. 剥离整个 `audit_info`（操作者身份、路由、方法、结果）
3. 清空 `channel_name`

`op`（action + params）**保留**，因为它被设计为不含敏感信息、供前端本地化渲染。

---

## 10. 日志清理

- **无自动定时清理**（代码中没有 cron 或后台 goroutine 自动删）
- 只能手动触发：设置 → 运维 → 日志设置 → 选择时间点（默认 30 天前）→ 启动 `log_cleanup` 系统任务

实现链路：

| 组件 | 位置 | 说明 |
|---|---|---|
| `POST /api/system-task/log-cleanup` | `controller/system_task.go:14` | 入口 |
| `StartLogCleanupTask` | `service/system_task.go:168` | 创建任务，同一时刻只允许一个活跃任务 |
| `runLogCleanupTask` | `service/system_task.go:338` | 循环批量删除，更新进度 |
| `DeleteOldLogBatch` | `model/log.go:703` | 批量删除，默认 `limit=100` |
| `logCleanupBatchSize` | `service/system_task.go:22` | 100 |

ClickHouse 分支（`model/log.go:711-730`）特殊处理：

```go
// ClickHouse DELETE is a heavy mutation that rewrites data parts, so
// per-batch mutations would be pathologically slow. Remove all matching
// rows in a single synchronous mutation regardless of limit.
```

即 ClickHouse 下忽略 batch size，一次性 `ALTER TABLE logs DELETE ... SETTINGS mutations_sync = 1`。

本地文件日志可按**条数**或**大小**清理（`/api/performance/logs`），前端在 `log-settings-section.tsx` 提供 UI。

> ClickHouse 部署推荐改用 TTL 自动过期，见 [11.7](#117-开启方式)。

---

## 11. ClickHouse 日志库

### 11.1 定位：只能做日志库，且只有一张表

```
SQL_DSN      → 主库（SQLite / MySQL / PostgreSQL），业务表全在这
LOG_SQL_DSN  → 日志库（可独立），ClickHouse 唯一合法位置
```

`model/main.go:130-133` 明确拦截主库使用 ClickHouse：

```go
if isClickHouseDSN(dsn) {
	if !isLog {
		return nil, "", fmt.Errorf("%s does not support ClickHouse; use SQLite, MySQL, or PostgreSQL for the primary database and LOG_SQL_DSN for ClickHouse logs", envName)
	}
	common.SysLog("using ClickHouse as log database")
	db, err := gorm.Open(clickhouse.Open(normalizeClickHouseDSN(dsn)), newGormConfig(false))
	return db, common.DatabaseTypeClickHouse, err
}
```

日志库迁移只建 `logs` 一张表（`model/main.go:448-452`）：

```go
func migrateLOGDB() error {
	if common.UsingLogDatabase(common.DatabaseTypeClickHouse) {
		return migrateClickHouseLogDB()
	}
	return LOG_DB.AutoMigrate(&Log{})
}
```

对比主库迁移清单（`model/main.go:310-344`）包含 30+ 个模型，ClickHouse 侧**只有 1 个**。

DSN 识别（`model/main.go:107-125`）支持 `clickhouse://`、`tcp://`、`http://`、`https://` 四种前缀；`https://` 会自动补 `secure=true`。

### 11.2 表结构与 MySQL 差异

`model/main.go:486-513`：

```sql
CREATE TABLE IF NOT EXISTS logs (
	id                  Int64  DEFAULT 0,
	user_id             Int32  DEFAULT 0,
	created_at          Int64  DEFAULT 0,
	type                Int32  DEFAULT 0,
	content             String DEFAULT '',
	username            String DEFAULT '',
	token_name          String DEFAULT '',
	model_name          String DEFAULT '',
	quota               Int32  DEFAULT 0,
	prompt_tokens       Int32  DEFAULT 0,
	completion_tokens   Int32  DEFAULT 0,
	use_time            Int32  DEFAULT 0,
	is_stream           UInt8  DEFAULT 0,
	channel_id          Int32  DEFAULT 0,
	token_id            Int32  DEFAULT 0,
	`group`             String DEFAULT '',
	ip                  String DEFAULT '',
	request_id          String DEFAULT '',
	upstream_request_id String DEFAULT '',
	other               String DEFAULT ''
)
ENGINE = MergeTree()
PARTITION BY toYYYYMM(toDateTime(created_at))
ORDER BY (created_at, request_id)
```

| 项 | ClickHouse | MySQL |
|---|---|---|
| `id` | **恒为 0**，展示序号由 `assignDisplayLogIds` 伪造（`model/log.go:110,515`） | 真实自增主键 |
| 二级索引 | **完全没有**，只有主键 `(created_at, request_id)` | 9 个索引（username/model_name/channel_id/token_id/group/ip/request_id/upstream_request_id/...） |
| 自动过期 | ✅ `LOG_SQL_CLICKHOUSE_TTL_DAYS` | ❌ 只能手动清理 |
| 分区 | ✅ `PARTITION BY toYYYYMM` | ❌ 单表 |
| 数值类型 | `quota`/`prompt_tokens` 等为 **Int32** | int |
| `other` | String（可用 `JSONExtract*` 解析） | TEXT |
| `channel_name` | 无（本来也是运行时 join 填充） | 无 |

排序键差异（`model/log.go:106-108,507-510,598-601`）：

```go
func clickHouseLogOrder(prefix string) string {
	return prefix + "created_at desc, " + prefix + "request_id desc"
}
```

### 11.3 从 `other` 提取信息

`other` 是 String，但 ClickHouse 的 `JSONExtract*` 系列函数可直接解析。这是相比 MySQL **最大的信息增量**：

| 提取式 | 含义 |
|---|---|
| `JSONExtractFloat(other, 'frt')` | **首字节延迟（毫秒）** — 比 `use_time` 精确 1000 倍 |
| `JSONExtractInt(other, 'cache_tokens')` | 缓存读取 tokens |
| `JSONExtractInt(other, 'cache_creation_tokens_5m')` | 5 分钟缓存写入 |
| `JSONExtractInt(other, 'cache_creation_tokens_1h')` | 1 小时缓存写入 |
| `JSONExtractFloat(other, 'model_ratio')` / `'group_ratio'` / `'completion_ratio'` | 各档倍率 |
| `JSONExtractString(other, 'billing_source')` | `wallet` / `subscription` |
| `JSONExtractInt(other, 'subscription_id')` | 订阅来源 |
| `JSONExtractString(other, 'request_path')` | 请求路径 |
| `JSONExtractRaw(other, 'admin_info')` | 管理员信息（use_channel 重试链、multi_key_index） |
| `JSONExtractRaw(other, 'admin_info', 'quota_saturation')` | 计费溢出异常审计 |
| `JSONExtractRaw(other, 'stream_status')` | 流中断原因、错误计数 |
| `JSONExtractRaw(other, 'op')` | 审计 action + params |
| `JSONExtractInt(other, 'audio_input')` / `'audio_output'` | 音频 token 拆分 |
| `JSONExtractString(other, 'billing_mode')` | 是否 `tiered_expr` 阶梯计费 |
| `JSONExtractInt(other, 'matched_tier')` | 命中的阶梯档位 |
| `JSONExtractString(other, 'upstream_model_name')` | 模型映射后的真实上游模型 |

### 11.4 典型分析 SQL

#### 渠道质量（成功率 + 延迟分位）

```sql
SELECT
    channel_id,
    model_name,
    `group`,
    countIf(type = 2)                                     AS success_cnt,
    countIf(type = 5)                                     AS error_cnt,
    round(countIf(type = 5) / count(), 4)                 AS error_rate,
    quantile(0.50)(toInt32(JSONExtractFloat(other, 'frt'))) AS frt_p50_ms,
    quantile(0.95)(toInt32(JSONExtractFloat(other, 'frt'))) AS frt_p95_ms,
    quantile(0.95)(use_time)                              AS total_p95_s
FROM logs
WHERE created_at >= toUnixTimestamp(now() - INTERVAL 24 HOUR)
  AND type IN (2, 5)
GROUP BY channel_id, model_name, `group`
HAVING success_cnt + error_cnt >= 20
ORDER BY error_rate DESC
```

> **前提**：type=5 需要 `ERROR_LOG_ENABLED=true`。否则只能算"成功量"分布，算不出失败率。

#### 成本与流量分布

```sql
SELECT
    model_name,
    count()                        AS requests,
    sum(quota)                     AS total_quota,
    sum(prompt_tokens)             AS in_tokens,
    sum(completion_tokens)         AS out_tokens,
    sum(JSONExtractInt(other, 'cache_tokens')) AS cached_tokens,
    round(sum(JSONExtractInt(other, 'cache_tokens'))
        / nullIf(sum(prompt_tokens), 0), 4)    AS cache_hit_rate
FROM logs
WHERE type = 2
  AND created_at >= toUnixTimestamp(now() - INTERVAL 7 DAY)
GROUP BY model_name
ORDER BY total_quota DESC
```

#### 订阅 vs 钱包计费占比

```sql
SELECT
    JSONExtractString(other, 'billing_source') AS src,
    count()      AS cnt,
    sum(quota)   AS quota
FROM logs
WHERE type = 2 AND created_at >= toUnixTimestamp(now() - INTERVAL 30 DAY)
GROUP BY src
```

#### 审计：谁在什么时候改了什么

```sql
SELECT
    created_at, username, ip, content,
    JSONExtractString(other, 'op', 'action') AS action,
    JSONExtractRaw(other, 'op', 'params')    AS params,
    JSONExtractRaw(other, 'admin_info')      AS admin_info
FROM logs
WHERE type = 3 AND created_at >= toUnixTimestamp(now() - INTERVAL 7 DAY)
ORDER BY created_at DESC
LIMIT 200
```

### 11.5 拿不到的信息（重要边界）

| 想要 | 结果 | 原因 |
|---|---|---|
| **用户请求体 / 模型响应内容** | ❌ | 全项目不落库 |
| **渠道真实上游成本** | ❌ | new-api 只有售价体系（`types/price_data.go`），无成本字段 |
| **渠道名 / 密钥 / 优先级** | ❌ | 在 `channels` 表（主库），ClickHouse 只有 `channel_id` |
| **异步任务输入输出**（prompt、图片 URL） | ❌ | 在 `tasks` 表（主库），ClickHouse 只有扣费结果 |
| **用户邮箱、角色、余额** | ❌ | 主库。只有 `user_id`、`username` |
| **精确毫秒级总耗时** | ⚠️ 部分 | `use_time` 只到秒；只有 `other.frt` 是毫秒（且仅首字节） |
| **按 `id` 精确定位 / 游标分页** | ❌ | `id` 恒为 0 |

### 11.6 性能特性与坑

**快的**：

- 所有带 `created_at` 范围的聚合 —— 命中分区 + 主键，列存扫描快
- `GROUP BY` 任意维度、`quantile()` 分位数 —— 比 MySQL 快一个量级
- 长期留存：按月分区 + TTL，千万/亿级仍可查

**慢的 / 要避坑**：

1. **按 `user_id` / `model_name` / `channel_id` 过滤 = 全表扫描**（无二级索引）。**必须带上 `created_at` 范围**。
2. **按 `request_id` 单独查也全表扫描** —— 主键是 `(created_at, request_id)`，最左前缀不匹配。查单个请求必须带时间范围。
3. `LIKE` 转义规则与 MySQL 不同（`model/log.go:33-47`）：ClickHouse 用 `\_`、`\\`，且**不支持 `ESCAPE '!'`**。自行写 SQL 时注意。
4. 删除是 `ALTER TABLE logs DELETE`（重写 data part），**不能做高频清理**。日常留存交给 TTL。
5. 无事务、无 UPDATE。只适合只读分析。

### 11.7 开启方式

`docker-compose.yml:32-33`（默认注释，需取消注释并同时启用 clickhouse 服务）：

```yaml
- LOG_SQL_DSN=clickhouse://default:123456@clickhouse:9000/new_api_logs
- LOG_SQL_CLICKHOUSE_TTL_DAYS=0   # 0 = 不自动删除；设 30 = 保留 30 天
```

TTL 在启动时自动同步（`model/main.go:515-529`）：

- `ttlDays > 0` → `ALTER TABLE logs MODIFY TTL toDateTime(created_at) + INTERVAL N DAY DELETE`
- `ttlDays <= 0` → 检测已有 TTL 则 `ALTER TABLE logs REMOVE TTL`

即：**改环境变量重启即生效，无需手工改表**。

---

## 12. 关键结论速查

| # | 结论 |
|---|---|
| 1 | **不记录请求体/响应体**。任何日志里都拿不到用户发的 prompt 或模型返回内容（除非是异步任务，存在 `tasks.properties.input` 和 `tasks.data`） |
| 2 | **错误日志默认关闭**（`ERROR_LOG_ENABLED=false`），且 `UseTime` 只精确到秒，短请求分辨力有限 |
| 3 | **IP 默认可能不记录**，取决于每个用户自己设置的 `record_ip_log` |
| 4 | **ClickHouse 只有 `logs` 一张表**，用户/渠道/任务/充值全在主库 |
| 5 | **ClickHouse 的 `id` 恒为 0**，无法用 id 做游标分页 |
| 6 | **ClickHouse 无二级索引**，非 `created_at` 维度过滤 = 全表扫描 |
| 7 | 日志 API 面向"展示"而非"分析"，无成功率/分位数/多维聚合；做分析需直连日志库 |
| 8 | 无自动清理，只有手动触发的 `log_cleanup` 系统任务（ClickHouse 下推荐改用 TTL） |

---

## 13. 关键代码位置索引

### 后端

| 关注点 | 文件:行 |
|---|---|
| `Log` 模型定义 | `model/log.go:59-81` |
| 日志类型常量 | `model/log.go:84-93` |
| 统一落库入口 | `model/log.go:101-104` |
| 权限过滤（剥离 admin_info/audit_info） | `model/log.go:116-132` |
| `RecordLog` / `RecordLogWithAdminInfo` | `model/log.go:144` / `:163` |
| `RecordLoginLog` | `model/log.go:203-221` |
| `RecordOperationAuditLog` | `model/log.go:229-252` |
| `RecordTopupLog` | `model/log.go:254-280` |
| `RecordErrorLog` | `model/log.go:282-326` |
| `RecordConsumeLog` | `model/log.go:343-404` |
| `RecordTaskBillingLog` | `model/log.go:419-466` |
| `GetAllLogs`（管理员查询） | `model/log.go:468-560` |
| `GetUserLogs`（用户自查） | `model/log.go:564-610` |
| ClickHouse LIKE 转义分支 | `model/log.go:33-47` |
| ClickHouse 排序键 | `model/log.go:106-108` |
| `DeleteOldLogBatch`（含 ClickHouse 分支） | `model/log.go:703-737` |
| `other` 通用字段生成 | `service/log_info_generate.go:72-119` |
| 流状态 | `service/log_info_generate.go:128-153` |
| 订阅计费明细 | `service/log_info_generate.go:155-207` |
| 格式转换链 | `service/log_info_generate.go:209-235` |
| 音频 / WSS / Claude / MJ 生成函数 | `service/log_info_generate.go:248` / `:260` / `:272` / `:293` |
| 阶梯计费注入 | `service/log_info_generate.go:307-323` |
| 额度饱和审计 | `service/log_info_generate.go:25-51` |
| 任务日志 other | `service/task_billing.go:39-54` / `:122-142` / `:186-189` / `:262-268` |
| 错误日志组装 | `controller/relay.go:363-408` |
| 审计中间件 | `middleware/audit.go:43-97`（路由映射）、`:106-181`（记录） |
| 本地日志实现 | `logger/logger.go:20-27`（级别/轮转）、`:42-74`（落盘）、`:97`（格式） |
| HTTP 访问日志 | `middleware/logger.go:19-40` |
| GORM 慢查询 + 脱敏 | `model/gorm_logger.go:32-86` |
| 日志内容截断 | `common/str.go:15-23` |
| ClickHouse DSN 识别 | `model/main.go:107-125` |
| 主库禁 ClickHouse | `model/main.go:130-133` |
| 日志库迁移分支 | `model/main.go:448-452` |
| ClickHouse 建表 SQL | `model/main.go:486-513` |
| TTL 同步 | `model/main.go:455-529` |
| 列名方言适配 | `model/main.go:30-51` |
| 日志清理任务 | `service/system_task.go:22` / `:168` / `:338-426` |
| 清理任务入口 | `controller/system_task.go:14` |

### 配置与部署

| 关注点 | 文件:行 |
|---|---|
| `LogConsumeEnabled` 默认值 | `common/constants.go:93` |
| `DataExportEnabled` 默认值 | `common/constants.go:28` |
| `ERROR_LOG_ENABLED` 读取 | `common/init.go:196` |
| `DEBUG` 读取 | `common/init.go:87` |
| `RecordIpLog` 定义 | `relaykit/dto/user_settings.go:15` |
| ClickHouse DSN 示例 | `docker-compose.yml:32-33` |
| ClickHouse 服务定义 | `docker-compose.yml:105-120` |

### 前端

| 关注点 | 路径 |
|---|---|
| 日志类型枚举 | `web/src/features/usage-logs/constants.ts:54-63` |
| 列表列定义 | `web/src/features/usage-logs/components/columns/common-logs-columns.tsx` |
| 详情抽屉 | `web/src/features/usage-logs/components/dialogs/details-dialog.tsx` |
| 行着色（含饱和标黄） | `web/src/features/usage-logs/components/usage-logs-table.tsx:50-57,208-231` |
| 日志设置与清理 UI | `web/src/features/system-settings/maintenance/log-settings-section.tsx` |
