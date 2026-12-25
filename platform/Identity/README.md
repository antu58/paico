# Identity

Identity 是可独立部署的标准 OpenID Connect Provider，为用户、业务网页、服务间调用和自动化工具提供统一身份、会话和 Token。任何标准 OIDC/OAuth 客户端都可以直接接入，调用方不需要使用特定网关或业务框架。

## 运行与验证

[本机部署](../../deploy/local/README.md)使用同一镜像依次执行迁移、引导和服务启动。
[统一登录与账号中心](../../apps/web/)经 [Gateway](../gateway/) 访问 Identity。

运行 `go test ./...` 验证独立用例。完整集成测试须显式指定一次性 PostgreSQL 数据库
`IDENTITY_TEST_DATABASE_URL`、隔离 Redis 的 `IDENTITY_TEST_REDIS_ADDR` 与 `IDENTITY_TEST_REDIS_PASSWORD`。

## 运维静态入口的内部探测

`IDENTITY_INTERNAL_ADDR` 默认留空（关闭）。需要门禁时，仅在私网启用独立监听，例如容器内 `:18082`，不发布宿主机端口，不向 Gateway 注册。公开 issuer 端口不挂载内部路由。

反向代理向私网发送 `GET` 或 `HEAD /internal/admin-session`，携带浏览器原有 SSO Cookie。接口只读校验 SSO、浏览器会话及实时账号状态，不续期或写 Cookie。启用的管理员返回 204；无有效会话返回 401；普通或禁用账号返回 403；存储故障返回 503。响应均禁止缓存。代理只在 204 时提供受保护资源，其余返回通用 404；管理 API 仍独立鉴权。

## 私网单会话吊销

在同一私网监听器上，`POST /internal/sessions/revoke` 只接受 workload 的 Bearer。用 `client_credentials` 申请 `resource=<issuer>/internal/sessions` 和精确 scope `identity.sessions.revoke:<client_id>:<resource>`（目标交互客户端与原始授权资源，每对单独授权）。内省权限或管理员用户令牌不能代替此授权。

JSON 必填 `subject`（该 issuer 的 `sub`）、`client_id`、`resource`、`family_id`（`sid`，不是 `browser_session_id`）。匹配后吊销这一族的刷新记录及关联访问令牌，不结束共享 SSO。记录保留期间重试仍返回 200 `{"status":"revoked"}`；请求无效 400，权限不足 403，归属不匹配或记录不存在 404。
