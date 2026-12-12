# 派派协作云资源服务

`skiff-resource` 负责托管模型、用户资源策略和云存储核算。Core 调用私网接口，云端 Pi 使用限时燃料凭证，桌面 Pi 继续使用网关登录身份。两个推理入口共用模型目录、配额校验和用量记录。

## 接口

| 接口 | 调用方与用途 |
| --- | --- |
| `GET /healthz` | 容器探针，检查数据库连接。 |
| `GET /internal/catalog` | Core 读取可用模型、能力、默认模型、可用状态和目录版本。 |
| `POST /internal/fuel-tokens` | Core 传 `user_id`、`subject` 和可选 `purpose`。服务核验身份、解析策略并检查余量，返回 15 分钟有效的签名凭证、当前策略和公开目录。 |
| `GET /v1/models`、`POST /v1/chat/completions` | 执行器携带燃料 Bearer 凭证访问。网关按原契约访问 `/api/v1/llm/v1/*`。支持流式与非流式 OpenAI Chat Completions。 |
| `/api/v1/admin/llm/*` | 网关运维管理员配置供应商与模型。 |
| `GET /internal/users/{id}/policy`、`GET /internal/users/{id}/llm-usage` | 读取该用户的有效策略及 UTC 日/月实际用量。 |
| `GET /internal/storage/{id}` | 返回 `quota_bytes`、`bot_used_bytes`、`worker_used_bytes`、`used_bytes` 和 `free_bytes`。 |
| `POST /internal/storage/{id}/check` | 传入 `incoming_bytes` 进行写入预检。空间不足时返回 HTTP 413 并附当前占用。 |
| `PUT /internal/storage/{id}/reports/{bot或worker}` | 上报该源的文件总字节数 `file_bytes` 及单调递增的正整数 `revision`。相同版本、相同字节数可重试，版本过旧或同版本数值冲突时返回 409。 |
| `POST /internal/storage/{id}/lease`、`POST /internal/storage/release` | 同一用户的并发写入共用一把锁。调用方在提交前申请，复核配额、写入并上报用量后携带 `lease` 释放。等待 250 ms 仍忙返回 429 `storage_busy`，Core 限时退避重试；配额超限返回 413。 |

内部接口使用 `Authorization: Bearer <RESOURCE_SERVICE_SECRET>`。模型凭证使用 HMAC-SHA256 签名并包含 `uid`、`sub`、`exp`、`jti`。推理请求重新检查当前用户策略。标准 `/v1/messages` 入口已保留，当前返回 501。

## 配额与部署

用户命中 `default` 策略，空间默认 5 GiB，Token 默认无限额。显式的 `users.cloud_storage_quota_bytes` 和 `user_llm_quotas` 单用户设置优先。Token 以已完成请求的真实 usage 为准。

当前部署一个独立资源服务实例，与 Core 业务控制面、派派对话运行时及设备执行器解耦。默认以只读方式扫描独立的派派与任务工作区卷。设备端和派派对话端分别报告真实文件字节数。某一来源开始上报后，该来源改用最近一次报告，其余来源继续扫描。报告仅含文件字节，资源服务另行将附件和保留的技能版本计入派派。对物理独立的写入方，写入、上报和释放租约按顺序执行。

仓库根目录执行 `go build -o skiff-resource ./resource/cmd/skiff-resource` 可构建独立二进制。Compose 配置了数据库、私网身份、加密密钥和只读工作区。种子文件仅首次导入，也可显式设置 `SKIFF_FORCE_IMPORT_MODELS_FILE=true` 补充缺失项。部署变量、旧库 SQL 与换密步骤见 [dev 部署说明](../deploy/dev/README.md)。
