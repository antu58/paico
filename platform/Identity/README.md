# Identity

Identity 是可独立部署的标准 OpenID Connect Provider，为用户、业务网页、服务间调用和自动化工具提供统一身份、会话和 Token。任何标准 OIDC/OAuth 客户端都可以直接接入，调用方不需要使用特定网关或业务框架。

## 运行与验证

[本机部署](../../deploy/local/README.md)使用同一镜像依次执行迁移、引导和服务启动。
[统一登录与账号中心](../../apps/web/)经 [Gateway](../gateway/) 访问 Identity。

运行 `go test ./...` 验证独立用例。完整集成测试须显式指定一次性 PostgreSQL 数据库
`IDENTITY_TEST_DATABASE_URL`、隔离 Redis 的 `IDENTITY_TEST_REDIS_ADDR` 与 `IDENTITY_TEST_REDIS_PASSWORD`。

## 第一方应用内嵌账号中心
