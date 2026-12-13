---
type: Platform
title: File Platform
description: 面向多业务项目复用的受控文件对象存储基础服务（控制面与数据面分离、PostgreSQL 正式元数据、双态保留生命周期与防 XSS 数据面）。
tags: [files, storage, integration, platform]
timestamp: 2026-11-29T00:00:00+08:00
status: implemented
---

# File Platform

File Platform 是 PaiCo 提供的通用受控文件存储基础服务（类似企业内部 OSS），统一托管图片、视频、航线、点云、文档与模型产物等文件字节及其技术生命周期。它不持有任何业务实体、组织结构或业务权限表：

> **核心边界**：业务实体、业务关系与业务权限属于各业务服务；文件字节、稳定 `fileId`/`batchId`、完整性校验、分片传输与保留锁属于 File Platform。

## 三项接入架构规则

所有接入 File Platform 的业务项目须遵循以下三条架构规则：

1. **规则一：业务服务代理控制面 + 数据面直连**
   - 业务前端永不直接调用 File Platform 控制面（`/v1/batches`、`/v1/files` 等）。
   - 业务后端完成业务鉴权后，使用 Kubernetes Projected ServiceAccount Token（`Authorization: Kubernetes <token>`）向控制面申请上传会话或短期数据面读取/下载凭证；浏览器持短期能力凭证直连数据面（`/file-data`）执行并发分片上传与 Range 断点下载。
   - 平台管理后台仅保留超管运维入口，且仅接受来自 `FILE_TRUSTED_GATEWAY_CIDRS` 的已认证用户上下文。
2. **规则二：双态生命周期（草稿自动过期 + 正式文件持久绑定）**
   - 未完成的上传草稿按 `FILE_UPLOAD_IDLE_TTL` / `FILE_UPLOAD_ABSOLUTE_TTL` 自动过期清理；已完成但未被绑定的孤儿草稿可配置 `FILE_UNBOUND_DRAFT_TTL` 自动回收。
   - 业务服务归档落库时调用 `POST /v1/files/{fileId}/retain`（`{"permanent": true, "holder": "<业务引用标识>"}`）执行一次**持久绑定**，服务端持久化保留直至业务显式调用 `release` 后再 `delete`，彻底消除高频轮询续签风暴。
3. **规则三：正式存储与同源防 XSS 安全边界**
   - 生产环境通过 `FILE_DATABASE_URL` 启用 PostgreSQL 元数据存储（支持多实例并发与独立迁移子命令 `file-service migrate up`，自带 advisory lock）；大文件（`>= 16 MiB`，同时支持 SHA-256 与 MD5）统一走 Packed 偏移直写与无全局锁并发校验路径。
   - 数据面全部内容响应强制附加 `X-Content-Type-Options: nosniff` 与 `Content-Security-Policy: sandbox`；仅安全白名单 MIME 允许 `inline`，HTML/SVG/XHTML/JS/XML 等全部强制 `Content-Disposition: attachment`，并推荐生产环境使用独立静态域名承载数据面。

## 目录结构

| 路径 | 说明 |
| --- | --- |
| [cmd/file-service/](cmd/file-service/main.go) | 控制面（默认 `:18301`）与数据面（默认 `:18302`）入口，支持 `file-service migrate up/down/import-local` |
| [internal/files/](internal/files/) | 核心领域逻辑、PostgreSQL/本地回退存储、细粒度锁、Packed 大文件通道与安全鉴权 |
| [migrations/](migrations/001_init.up.sql) | 全新 PostgreSQL 基线迁移 SQL（含 `pg_advisory_xact_lock` 与完整索引） |
| [api/openapi.yaml](api/openapi.yaml) | 控制面 OpenAPI 3.1 合同 |
| [api/data-plane.openapi.yaml](api/data-plane.openapi.yaml) | 数据面 OpenAPI 3.1 合同 |
| [Dockerfile](Dockerfile) | 多架构无根（`10001:10001`）精简运行镜像构建定义 |

## 快速启动

### 1. 本地轻量开发（本地回退存储，无需 PostgreSQL）

```bash
cd file-platform
FILE_STORAGE_ROOT=/tmp/file-platform-dev \
FILE_DATA_PUBLIC_BASE_URL=http://127.0.0.1:18302 \
FILE_IDENTITY_ISSUER=https://identity.local \
FILE_ALLOW_INSECURE_ANY_GATEWAY=true \
go run ./cmd/file-service
```

### 2. PostgreSQL 正式模式

```bash
# 可选：作为独立 K8s Pre-Upgrade Job 执行幂等迁移（内置 advisory lock）
FILE_DATABASE_URL="postgres://fileuser:filepass@127.0.0.1:5432/fileplatform?sslmode=disable" \
  go run ./cmd/file-service migrate up

# 启动服务（默认 FILE_AUTO_MIGRATE=true，启动时也会幂等校验并应用基线迁移）
FILE_DATABASE_URL="postgres://fileuser:filepass@127.0.0.1:5432/fileplatform?sslmode=disable" \
FILE_STORAGE_ROOT=/var/lib/file-platform/files \
FILE_DATA_PUBLIC_BASE_URL=https://files-data.example.com \
ORGANIZATION_INTERNAL_URL=http://organization-service:18201 \
SERVICE_IDENTITY_TOKEN_FILE=/var/run/secrets/file-platform/token \
FILE_IDENTITY_ISSUER=https://identity.example.com \
FILE_TRUSTED_GATEWAY_CIDRS=192.0.2.0/24 \
  go run ./cmd/file-service
```


## 核心环境变量

| 环境变量 | 默认值 | 说明 |
| --- | --- | --- |
| `FILE_DATABASE_URL` | 空（回退本地） | PostgreSQL 连接串；生产环境**强烈要求**配置以支持多实例与高并发 |
| `FILE_AUTO_MIGRATE` | `true` | 启动时是否自动幂等执行内置 `001_init.up.sql`（带 advisory lock） |
| `FILE_STORAGE_ROOT` | `/var/lib/file-platform/files` | 文件字节持久化卷挂载根目录 |
| `FILE_CONTROL_ADDR` | `:18301` | 控制面监听地址 |
| `FILE_DATA_ADDR` | `:18302` | 数据面监听地址（无绝对读写总时长限制，适配几十 GiB 长流） |
| `FILE_DATA_PUBLIC_BASE_URL` | `http://gateway.localhost:18080/file-data` | 签发给客户端的数据面公网基址（生产推荐独立静态域名） |
| `FILE_DATA_ALLOWED_ORIGINS` | 空 | 数据面 CORS 允许的前端 Origin 逗号分隔列表 |
| `ORGANIZATION_INTERNAL_URL` | 空 | 权限校验与 K8s TokenReview 代理服务基址 |
| `SERVICE_IDENTITY_TOKEN_FILE` | 空 | 本服务自身的 K8s Projected Token 文件路径（优先发送 `Authorization: Kubernetes <token>`，自动感知 kubelet 轮换） |
| `ORG_INTERNAL_TOKEN` | 空 | 未配置 `SERVICE_IDENTITY_TOKEN_FILE` 时的兼容静态内部令牌（≥32 字节） |
| `FILE_IDENTITY_ISSUER` | 空 | 平台 Identity 签发者（`iss`），Gateway 用户上下文与 OAuth2 Introspection 强校验 |
| `FILE_GATEWAY_ADDR` | 空 | 配置为 `:18303` 后，独立 Gateway 控制面只接受可信用户上下文，`FILE_CONTROL_ADDR` 只接受显式工作负载凭据。用网络策略分别限制两个端口的来源 |
| `FILE_GATEWAY_ADMIN_ONLY` | `false` | 为 `true` 时，所有可信 Gateway 用户控制面请求（含枚举、读取、代签）均要求 Identity 运维管理员声明 `X-User-Is-Admin=true`。写入仍检查相应的 Organization 权限 |
| `FILE_GATEWAY_SERVICE` | `file-service` | Gateway 转发上下文 `X-Gateway-Service` 预期值 |
| `FILE_TRUSTED_GATEWAY_CIDRS` | 空（默认拒绝） | 可信 Gateway 网段白名单（逗号分隔 CIDR）；为空时默认拒绝所有 Gateway 用户头 |
| `FILE_ALLOW_INSECURE_ANY_GATEWAY` | `false` | 仅限本地测试：允许在 `FILE_TRUSTED_GATEWAY_CIDRS` 为空时放行 Gateway 头 |
| `FILE_UNBOUND_DRAFT_TTL` | `0`（关闭） | 未绑定持久保留的已完成草稿文件自动回收周期（生产推荐 `24h`） |
| `FILE_RETENTION_TTL` | `5m` | 短期兼容模式（`permanent=false` 且未指定 `ttlSeconds`）默认保留时长 |
| `FILE_CAPABILITY_TTL` | `5m` | 数据面短期上传/读取/签名下载能力凭证有效期 |
| `FILE_UPLOAD_IDLE_TTL` | `24h` | 上传会话空闲过期时长 |
| `FILE_UPLOAD_ABSOLUTE_TTL` | `168h` | 上传会话绝对过期时长 |
| `FILE_IDEMPOTENCY_TTL` | `168h` | 批次创建幂等键保留时长 |
| `FILE_DELETED_TOMBSTONE_TTL` | `720h` | 已完成物理删除的文件/批次墓碑元数据清理周期 |
| `FILE_MAX_CONCURRENT_WRITERS` | `16` | 数据面并发分片写入上限 |
| `FILE_MAX_CONCURRENT_VERIFIERS` | `2` | 后台并发完整性校验协程上限 |
| `FILE_SHUTDOWN_TIMEOUT` | `30s` | 优雅关机等待活跃校验协程及关闭数据库连接超时 |
