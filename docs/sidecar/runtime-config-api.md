# 运行时可动态调整的配置（API 视角）

本文档梳理在系统运行过程中，**不重启进程**即可通过 HTTP API 修改的配置项，以及它们的生效机制与边界。

适用版本：当前 `main` 分支代码。行号引用以仓库根目录为基准。

---

## 1. 总览：配置写入链路

项目**没有** `controller/setting.go` 之类的分散设置接口，系统级配置几乎全部收敛到一个通用接口：

```
PUT /api/option/   {"key": "xxx", "value": "..."}
  │
  └─ controller.UpdateOption            controller/option.go:124
       ├─ 服务端校验（仅部分 key，见 §6）
       └─ model.UpdateOption            model/option.go:221
            ├─ 写入 options 表（持久化，Option{Key, Value}）
            └─ updateOptionMap          model/option.go:278
                 ├─ common.OptionMap[key] = value        ← 内存镜像
                 ├─ handleConfigUpdate   model/option.go:610
                 │    └─ 按 "模块名.字段名" 前缀定位 config.GlobalConfig 中的注册对象
                 │       通过 config.UpdateConfigFromMap 反射写结构体字段
                 └─ 传统 switch-case    model/option.go:294-605
                      └─ 写 common.* / setting/* / setting/*_setting.* 包级全局变量
```

### 存储位置

| 存储 | 用途 | 是否存系统设置 |
|---|---|---|
| 数据库 `options` 表 | 全部系统设置的持久层 | ✅ |
| 内存 `common.OptionMap` | 全量镜像，`InitOptionMap` 构建 + `SyncOptions` 定期拉取 | ✅ |
| 内存包级变量 / 注册结构体 | **实际生效**的运行时值 | ✅ |
| Redis | 令牌/用户缓存、限流、channel affinity 混合缓存 | ❌ 不存系统设置 |
| 环境变量 / 配置文件 | 启动期一次性读取，**需重启** | ❌ |

### 多实例生效延迟

`main.go:109` 启动 `go model.SyncOptions(common.SyncFrequency)`，默认 `SYNC_FREQUENCY=60` 秒（`common/init.go:109`）。

> **A 节点改配置，B 节点最多 60 秒后才生效。**

同类延迟也存在于 `model.SyncChannelCache`（`main.go:101`）与 `authz.StartPolicySync`（`main.go:112`）。

### 读取回显

`GET /api/option/`（`controller/option.go:79`）会：

- 跳过 `theme.frontend`；
- **过滤所有后缀为 `Token` / `Secret` / `Key` / `secret` / `api_key` 的敏感键**——能写不能读；
- 额外注入派生键 `CompletionRatioMeta`（由 `ModelPrice`、`ModelRatio`、`CompletionRatio`、`CacheRatio`、`CreateCacheRatio`、`ImageRatio`、`AudioRatio`、`AudioCompletionRatio` 聚合计算）。

---

## 2. 分层配置模块（key 形如 `模块名.字段名`）

这些模块通过 `config.GlobalConfig.Register("模块名", &struct)` 注册，写入时由反射直接改内存结构体，**立即生效**。

| 模块前缀 | 可调整字段 | 备注 |
|---|---|---|
| `general_setting` | `docs_link`、`ping_interval_enabled`、`ping_interval_seconds`、`quota_display_type`（USD/CNY/TOKENS/CUSTOM）、`custom_currency_symbol`、`custom_currency_exchange_rate` | `setting/operation_setting/general_setting.go` |
| `group_ratio_setting` | `group_ratio`、`group_group_ratio`、`group_special_usable_group` | `setting/ratio_setting/group_ratio.go` |
| `billing_setting` | `billing_mode`、`billing_expr` | 改后自动 `InvalidatePricingCache()` + `InvalidateExposedDataCache()`（`model/option.go:639-641`） |
| `quota_setting` | `enable_free_model_pre_consume` | |
| `checkin_setting` | `enabled`、`min_quota`、`max_quota` | |
| `token_setting` | `max_user_tokens` | |
| `payment_setting` | `amount_options`、`amount_discount` | `compliance_*` 五字段**禁止**走通用接口 |
| `monitor_setting` | `auto_test_channel_enabled`、`auto_test_channel_minutes`、`channel_test_mode`、`channel_test_concurrency`（1–32） | 并发值有独立校验 `ValidateChannelTestConcurrency` |
| `tool_price_setting` | `prices`（常量 key `tool_price_setting.prices`） | 改后重建价格索引 |
| `channel_affinity_setting` | `enabled`、`switch_on_success`、`keep_on_channel_disabled`、`max_entries`、`default_ttl_seconds`、`rules` | 会话粘滞规则 |
| `performance_setting` | `disk_cache_enabled`、`disk_cache_threshold_mb`、`disk_cache_max_size_mb`、`disk_cache_path`、`monitor_enabled`、`monitor_cpu_threshold`、`monitor_memory_threshold`、`monitor_disk_threshold` | 改后自动 `UpdateAndSync()` 同步到 `common`（`model/option.go:637-638`） |
| `console_setting` | `api_info`、`uptime_kuma_groups`、`announcements`、`faq` 及各自 `*_enabled` | 四个字符串字段有 JSON 校验 |
| `perf_metrics_setting` | `enabled`、`flush_interval`、`bucket_time`、`retention_days` | |
| `global` | `pass_through_request_enabled`、`thinking_model_blacklist`、`chat_completions_to_responses_policy` | `setting/model_setting/global.go` |
| `gemini` | `safety_settings`、`version_settings`、`supported_imagine_models`、`thinking_adapter_enabled`、`thinking_adapter_budget_tokens_percentage`、`function_call_thought_signature_enabled`、`remove_function_response_id_enabled` | |
| `claude` | `model_headers_settings`、`default_max_tokens`、`thinking_adapter_enabled`、`thinking_adapter_budget_tokens_percentage` | |
| `grok` | `violation_deduction_enabled`、`violation_deduction_amount` | |
| `qwen` | `sync_image_models` | |
| `discord` | `enabled`、`client_id`、`client_secret` | |
| `oidc` | `enabled`、`display_name`、`client_id`、`client_secret`、`well_known`、`authorization_endpoint`、`token_endpoint`、`user_info_endpoint` | |
| `passkey` | `enabled`、`rp_display_name`、`rp_id`、`origins`、`allow_insecure_origin`、`user_verification`、`attachment_preference` | |
| `legal` | `user_agreement`、`privacy_policy` | |
| `fetch_setting` | `enable_ssrf_protection`、`allow_private_ip`、`domain_filter_mode`、`ip_filter_mode`、`domain_list`、`ip_list`、`allowed_ports`、`apply_ip_filter_for_domain` | SSRF 防护 |

---

## 3. 传统扁平 key（无 `.` 前缀）

走 `updateOptionMap` 的 switch-case（`model/option.go:294-605`），直接写内存全局变量，同样**立即生效**。

| 分组 | 可调整 key |
|---|---|
| 注册/登录开关 | `RegisterEnabled`、`PasswordRegisterEnabled`、`PasswordLoginEnabled`、`EmailVerificationEnabled`、`GitHubOAuthEnabled`、`LinuxDOOAuthEnabled`、`WeChatAuthEnabled`、`TelegramOAuthEnabled`、`TurnstileCheckEnabled`、`EmailDomainRestrictionEnabled`、`EmailAliasRestrictionEnabled`、`DefaultCollapseSidebar`、`DefaultUseAutoGroup` |
| OAuth / 第三方凭据 | `GitHubClientId/Secret`、`LinuxDOClientId/Secret`、`LinuxDOMinimumTrustLevel`、`WeChatServerAddress/ServerToken/AccountQRCodeImageURL`、`TelegramBotToken/BotName`、`TurnstileSiteKey/SecretKey` |
| 邮件 | `SMTPServer`、`SMTPPort`、`SMTPAccount`、`SMTPFrom`、`SMTPToken`、`SMTPSSLEnabled`、`SMTPStartTLSEnabled`、`SMTPInsecureSkipVerify`、`SMTPForceAuthLogin`、`EmailDomainWhitelist` |
| **计费倍率** | `ModelRatio`、`ModelPrice`、`CompletionRatio`、`CacheRatio`、`CreateCacheRatio`、`ImageRatio`、`AudioRatio`、`AudioCompletionRatio`、`GroupRatio`、`GroupGroupRatio`、`TopupGroupRatio`、`QuotaPerUnit`、`ExposeRatioEnabled` |
| 额度与结算 | `QuotaForNewUser`、`QuotaForInviter`、`QuotaForInvitee`、`QuotaRemindThreshold`、`PreConsumedQuota`、`DisplayInCurrencyEnabled`（兼容，映射到 `general_setting.quota_display_type`）、`DisplayTokenStatEnabled` |
| 通道运维 | `AutomaticDisableChannelEnabled`、`AutomaticEnableChannelEnabled`、`ChannelDisableThreshold`、`AutomaticDisableKeywords`、`AutomaticDisableStatusCodes`、`AutomaticRetryStatusCodes`、`RetryTimes` |
| 限流 | `ModelRequestRateLimitEnabled`、`ModelRequestRateLimitCount`、`ModelRequestRateLimitDurationMinutes`、`ModelRequestRateLimitSuccessCount`、`ModelRequestRateLimitGroup` |
| 内容安全 | `CheckSensitiveEnabled`、`CheckSensitiveOnPromptEnabled`、`StopOnSensitiveEnabled`、`SensitiveWords` |
| 支付/充值 | `PayAddress`、`CustomCallbackAddress`、`EpayId`、`EpayKey`、`Price`、`USDExchangeRate`、`MinTopUp`、`TopUpLink`、`PayMethods`；Stripe（`StripeApiSecret`/`WebhookSecret`/`PriceId`/`UnitPrice`/`MinTopUp`/`PromotionCodesEnabled`）；Creem（`CreemApiKey`/`Products`/`TestMode`/`WebhookSecret`）；Waffo（`WaffoEnabled`/`ApiKey`/`PrivateKey`/`PublicCert`/`Sandbox*`/`MerchantId`/`NotifyUrl`/`ReturnUrl`/`Currency`/`UnitPrice`/`MinTopUp`/`PayMethods`）；Waffo Pancake（`WaffoPancakeMerchantID`/`PrivateKey`/`ReturnURL`/`StoreID`/`ProductID`/`UnitPrice`/`MinTopUp`） |
| Midjourney | `MjNotifyEnabled`、`MjAccountFilterEnabled`、`MjModeClearEnabled`、`MjForwardUrlEnabled`、`MjActionCheckSuccessEnabled` |
| 功能开关 | `DrawingEnabled`、`TaskEnabled`、`DataExportEnabled`、`LogConsumeEnabled`、`DemoSiteEnabled`、`SelfUseModeEnabled`、`WorkerAllowHttpImageRequestEnabled` |
| 权限位 | `FileUploadPermission`、`FileDownloadPermission`、`ImageUploadPermission`、`ImageDownloadPermission` |
| 外观/品牌 | `SystemName`、`Logo`、`Footer`、`StreamCacheQueueLength` |
| 其他 | `ServerAddress`、`WorkerUrl`、`WorkerValidKey`、`Chats`、`AutoGroups`、`MaxTokenAutoGroups`、`UserUsableGroups`、`DataExportInterval`、`DataExportDefaultTime` |

---

## 4. 专用配置类接口

| 接口 | 权限 | 作用 |
|---|---|---|
| `GET /api/option/` | Root | 读取全部非敏感配置 |
| `PUT /api/option/` | Root | 通用配置写入（§2 + §3） |
| `POST /api/option/payment_compliance` | Root | **唯一**可写 `payment_setting.compliance_confirmed/_terms_version/_confirmed_at/_by/_ip` 的入口，5 键事务原子写 |
| `POST /api/option/rest_model_ratio` | Root | 将 `ModelRatio` 重置为内置默认值 |
| `GET /api/option/channel_affinity_cache` | Root | 粘滞缓存统计 |
| `DELETE /api/option/channel_affinity_cache` | Root | 立即清空粘滞缓存（`?all=true` 或 `?rule_name=`，内存 + Redis） |
| `GET/POST /api/option/waffo-pancake/{catalog,pair,save,subscription-product,...}` | Root | Pancake 支付绑定；`save` 走 `model.UpdateOptionsBulk` 事务批量写 |
| `/api/custom-oauth-provider/*` | Root | 自定义 OAuth 提供商 CRUD（含 discovery 探测） |
| `/api/ratio_sync/{channels,fetch}` | Root | 从上游拉取并同步模型倍率 |
| `/api/performance/{disk_cache,reset_stats,gc,logs}` | Root | 清磁盘缓存、重置统计、强制 GC、清理日志 |
| `/api/subscription/admin/plans/*` | Admin | 订阅套餐 CRUD + 上下架 |
| `/api/channel/*` | Admin + 细粒度权限 | 通道增删改、启停、批量打标签、测速、拉上游模型、Codex 凭据刷新、Ollama 拉模型等（见 `router/channel-router.go`） |
| `/api/token/*`、`/api/user/*` | User / Admin | 令牌与用户额度/分组/角色 |
| `PUT /api/user/self/setting` | User | 用户自身设置 |

权限常量：`RootAuth()` = `role >= 100`（`middleware/auth.go`，`common/constants.go`）。

路由定义集中在 `router/api-router.go:191-205`（option 组）与 `router/channel-router.go`。

---

## 5. 不可通过 API 调整（改环境变量后需重启）

来源 `common/init.go`、`constant` 包，启动期一次性读取：

- 存储/连接：`SQL_DSN`、`SQLITE_PATH`、`REDIS_CONN_STRING`
- 安全：`SESSION_SECRET`、`CRYPTO_SECRET`、`TLS_INSECURE_SKIP_VERIFY`
- 运行模式：`DEBUG`、`MEMORY_CACHE_ENABLED`、`NODE_TYPE`
- 同步/超时：`SYNC_FREQUENCY`、`BATCH_UPDATE_INTERVAL`、`POLLING_INTERVAL`、`RELAY_TIMEOUT`、`RELAY_IDLE_CONN_TIMEOUT`、`RELAY_MAX_IDLE_CONNS`、`RELAY_MAX_IDLE_CONNS_PER_HOST`
- 默认安全设置：`GEMINI_SAFETY_SETTING`、`COHERE_SAFETY_SETTING`
- 全局限流：`GLOBAL_API_RATE_LIMIT*`、`GLOBAL_WEB_RATE_LIMIT*`、`CRITICAL_RATE_LIMIT*`、`SEARCH_RATE_LIMIT*`
- `constant` 包：`STREAMING_TIMEOUT`、`MAX_REQUEST_BODY_MB`、`MAX_FILE_DOWNLOAD_MB`、`STREAM_SCANNER_MAX_BUFFER_MB`、`FORCE_STREAM_OPTION`、`CountToken`、`GET_MEDIA_TOKEN`、`TASK_QUERY_LIMIT`、`TASK_TIMEOUT_MINUTES`、`NOTIFY_LIMIT_COUNT`、`AZURE_DEFAULT_API_VERSION` 等

---

## 6. 实操注意事项

1. **无白名单校验**：`PUT /api/option/` 对未知 key 也会落库并写入 `OptionMap`，但没有任何代码消费它——不会报错也不会生效，等于写入死配置。
2. **仅约 20 个 key 有服务端校验**（`controller/option.go:156-365`）：`GroupRatio`、`gemini.safety_settings`、`claude.default_max_tokens`、`ImageRatio`、`AudioRatio`、`AudioCompletionRatio`、`CreateCacheRatio`、`ModelRequestRateLimitGroup`、`AutomaticDisableStatusCodes`、`AutomaticRetryStatusCodes`、`console_setting.{api_info,announcements,faq,uptime_kuma_groups}`、`tool_price_setting.prices`；另有 `model/option.go:208-219` 的 `validateOptionValue` 覆盖 `tool_price_setting.prices`、`monitor_setting.channel_test_concurrency`、`MaxTokenAutoGroups`。其余 key 靠调用方自证格式。
3. **邀请额度前置条件**：`QuotaForInviter` / `QuotaForInvitee` 设为正值前必须先完成支付合规确认，否则直接拒绝（`controller/option.go:145-149`）。
4. **OAuth 开启有前置依赖**：GitHub / Discord / OIDC / LinuxDO / 微信 / Telegram / Turnstile 启用时，对应 `client_id` / `bot_token` / `site_key` 为空会被拒绝。
5. **`theme.frontend` 已废弃**，只允许设为 `default`（`controller/option.go:222-229`）。
6. **敏感值写入不可逆读**：`TurnstileSecretKey`、`EpayKey` 等一旦写入，无法再通过 API 回读，只能直查 `options` 表。
7. **多实例部署**：务必考虑 60 秒同步窗口；改完关键配置（倍率、通道开关）若需全节点立即生效，需等待一个同步周期或逐节点处理。
8. **审计**：`PUT /api/option/` 会通过 `recordManageAudit` 记录 `option.update` 事件，**只记 key 不记 value**（避免泄露密钥）。
