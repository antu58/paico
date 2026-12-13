# Push Platform (`push-platform`)

PaiCo 通用自建消息推送基础设施，与 `event-platform/`、`file-platform/` 并列。客户端 SDK 见 [third_party](../../third_party/)。

## 核心设计边界

- **纯官方通道直连、永久免费、零第三方商业聚合 SDK**：不引入极光、个推、友盟等任何商业聚合 SDK。
- **全量覆盖 6 大官方通道 + 桌面/Web 防打扰**：
  - Apple APNs（iOS / iPadOS / macOS，HTTP/2 + `.p8` ES256 JWT 45 分钟缓存）
  - Google FCM HTTP v1（海外 Android / Google / 三星等，Service Account RS256 OAuth2 缓存）
  - 小米 MiPush（原生支持 2026 私信通道 `channel_id` + `template_id` + 标题/正文/变量规则校验）
  - OPPO Push（SHA-256 Auth Token 自动刷新 + 私信 `channel_id`）
  - vivo Push（MD5 AuthToken 自动刷新 + `classification=1` 系统/私信分类 + 模板映射）
  - 荣耀 Honor Push（OAuth2 `client_credentials` 自动刷新 + `sendMessage` 深链动作）
  - 桌面端 / Web 原生通知与在线活跃心跳抑制（桌面在线时自动抑制手机重复打扰）
  - 暂不适配华为 HMS；内核保留插件式 `Provider` 接口（`internal/push/provider.go`），后续可零侵入扩展。
- **严格领域隔离**：只持有推送应用、加密通道凭据、私信模板映射、设备令牌注册表及投递审计记录；**绝不持有任何业务实体、聊天记录或组织权限表**。

## 目录结构

```text
push-platform/
├── cmd/push-service/         # HTTP 服务入口（默认 :18311）+ migrate up/down 子命令
├── migrations/               # PostgreSQL 16 幂等迁移（pg_advisory_xact_lock）
├── internal/
│   ├── crypto/               # AES-256-GCM 通道密文加解密 & 应用调用 Key 哈希
│   └── push/                 # 存储（PG16 + 内存回退）、鉴权、6 大官方通道、Worker 引擎、HTTP API
├── api/openapi.yaml          # OpenAPI 3.1 完整接口合同
└── Dockerfile                # 多架构无根（10001:10001）生产镜像
```

## 快速启动

### 本地开发模式（内存回退）

```bash
cd push-platform
PUSH_ALLOW_INSECURE_ANY_GATEWAY=true \
PUSH_IDENTITY_ISSUER=https://identity.local \
go run ./cmd/push-service
```

### PostgreSQL 16 正式模式

```bash
cd push-platform
export PUSH_DATABASE_URL="postgres://push:push@127.0.0.1:5432/push_platform?sslmode=disable"
export PUSH_MASTER_KEY="$(openssl rand -hex 32)"
export PUSH_TRUSTED_GATEWAY_CIDRS="192.0.2.0/25,127.0.0.1/32"
export PUSH_IDENTITY_ISSUER="https://identity.example.com"

# 显式执行数据库迁移（启动默认 PUSH_AUTO_MIGRATE=true 也会幂等自动执行）
go run ./cmd/push-service migrate up

# 启动推送服务（监听 :18311）
go run ./cmd/push-service
```

## 环境变量一览

| 变量名 | 默认值 | 说明 |
| --- | --- | --- |
| `PUSH_ADDR` | `:18311` | HTTP 监听地址（包含 `/healthz`、`/readyz` 与 `/v1/*`） |
| `PUSH_DATABASE_URL` | 空（开发内存回退） | PostgreSQL 16 连接串；设置后强制要求配置 `PUSH_MASTER_KEY` |
| `PUSH_AUTO_MIGRATE` | `true` | 启动时自动执行 `pg_advisory_xact_lock` 幂等迁移 |
| `PUSH_MASTER_KEY` | 无（生产必填） | AES-256-GCM 主密钥（64 位 hex / 32 字节 base64 / ≥16 字符口令） |
| `PUSH_TRUSTED_GATEWAY_CIDRS` | 空（默认拒绝） | 允许透传 Gateway 用户/管理员身份头的源网段 CIDR 列表 |
| `PUSH_ALLOW_INSECURE_ANY_GATEWAY` | `false` | 仅限本地开发测试：允许任意来源 IP 携带 Gateway 头 |
| `PUSH_IDENTITY_ISSUER` | 空 | 校验 `X-Gateway-Issuer` / `X-User-Issuer` 的期望 Identity Issuer |
| `PUSH_SERVICE_TOKENS` | 空 | 内部静态服务令牌映射，格式 `token1=skiff,example-app;token2=*` |
| `PUSH_K8S_TOKENREVIEW_URL` | 空 | Kubernetes TokenReview API 地址（用于 `Authorization: Kubernetes <token>`） |
| `PUSH_SERVICE_APP_BINDINGS` | 空 | K8s ServiceAccount 到允许 `app_id` 的绑定，如 `system:serviceaccount:skiff:skiff-api=skiff` |
| `PUSH_WORKERS` | `4` | 异步投递并发 Worker 协程数（基于 PostgreSQL `FOR UPDATE SKIP LOCKED`） |
| `PUSH_SUPPRESS_WINDOW` | `30s` | 默认桌面/Web 活跃抑制手机推送的时间窗口 |
| `PUSH_MAX_RETRY_ATTEMPTS` | `5` | 可重试错误（429 / 5xx / 网络波动）的最大投递尝试次数 |
| `PUSH_ALLOWED_ORIGINS` | 空 | 允许的 CORS Origin 列表（逗号分隔） |

详细接入方式与厂商申请指南见 [OpenAPI 3.1 合同](api/openapi.yaml)。
