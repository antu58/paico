# Gateway Runtime

Gateway 是面向 Kubernetes、Docker 和进程部署的统一 API 数据面。它负责 TLS 后方的 Host/Path 路由、OpenAPI Operation 级鉴权、可信用户上下文注入、Web Access/BFF 会话代理以及共享滥用防护。

本版本只有一条业务配置链路：部署系统在发布时生成版本化运行合同，并把 JSON 文件只读挂载到 Gateway。Gateway 不包含控制面、数据库、Deployment Agent、远程轮询、运行时 ACK 或在线配置写入逻辑；需要旧机制时从 Git 历史获取对应版本。

## 运行合同

`gateway.yaml` 只保存进程、Identity、安全策略和协议级系统路由。业务路由来自 `runtime_contract.file`：

```yaml
runtime_contract:
  file: /etc/gateway/runtime-contract.json
  gateway_group: integration-3060
  max_bytes: 2097152
```

合同使用 `RuntimeConfig` JSON：

```json
{
  "version": 1,
  "gateway_group": "integration-3060",
  "business_routes": [
    {
      "service": "uav-operations",
      "hosts": ["integration-3060.example.com"],
      "path_prefix": "/api/uav",
      "strip_prefix": false,
      "upstreams": ["http://uav-api:18091"],
      "preserve_host": false,
      "resource_uri": "https://integration-3060.example.com/api/uav",
      "operations": [],
      "allowed_upstream_cidrs": ["192.0.2.0/24"],
      "allowed_upstream_dns_suffixes": ["uav-api"]
    }
  ]
}
```

配置了 `runtime_contract.file` 后，文件必须存在、大小不超过限制、版本为正数、`gateway_group` 完全匹配，且每条业务路由必须声明目标网络策略。合同或 Operation 校验失败时 Gateway 拒绝启动，不会回退到未审核业务路由。

## 职责边界与服务间鉴权（Kubernetes 补全方案）

Gateway 专注于**南北向外部用户流量**（TLS 终止后路由、OpenAPI Operation 用户鉴权、Web BFF 会话、防滥用保护与可信用户上下文注入），不再承担东西向服务间（Workload）认证与权限转发：

- OpenAPI Operation 鉴权拒绝非 `"user"` 主体令牌（例如 `principal_type: "workload"`），直接返回 `403 workload_principal_not_supported`，不再注入 `X-Workload-Subject`。
- 通过内省的 Operation 从 `credential_type` 注入单值 `X-Identity-Credential-Type`（`interactive` 或 `pat`），仅交互凭据从 `sid` 注入 `X-Identity-Session-ID`。不转发原始令牌，不以缺失的会话头推断 PAT。下游只应信任来自 Gateway 的请求。
- 反向代理入口统一剥离客户端伪造的 `X-User-*`、`X-Gateway-*`、`X-Identity-*`、`X-Workload-*`、`X-Internal-*`、`X-Organization-Internal-*`、`X-Example-Internal-*` 与 `X-Service-Proof` 请求头（正常业务头如 `X-Example-Component-Session` 保持透传）。
- 业务下游信任网关注入的明文用户头，以及集群内东西向服务间鉴权，统一通过 Kubernetes `NetworkPolicy` 边界隔离与 Projected ServiceAccount Token（`TokenReview` / OIDC JWKS + 权限中心默认拒绝授权）补全。


## 本地检查

```bash
go test ./...
go build ./cmd/gateway
```
