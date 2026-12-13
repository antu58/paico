# Event Platform 通用工具

`eventctl` 是配置驱动的交付工具，使用 NATS 原生管理 API 管理流与持久订阅。它的编译产物仅依赖通用资源结构。业务字段、事件类型及应用处理器由接入项目维护。

```bash
eventctl validate --manifest /config/project-events.json
eventctl render --manifest /config/project-events.json --output /config/nats.conf
eventctl apply --manifest /config/project-events.json
```

- `validate` 校验 namespace、主题覆盖与冲突、独立凭据引用、容量和有限重试配置。
- `render` 从清单指定的环境变量读取凭据，将 Broker 配置写入权限为 `0600` 的文件。部署方负责挂载配置、应用重载和持久卷。
- `apply` 通过 `NATS_ADMIN_URL` 连接 Broker，先核对全部现存资源，再创建缺失资源。已有合同相同则保留原消息及进度；配置差异返回明确错误。
- `apply --update` 显式调整兼容字段：增加流主题、保留与容量配置、确认等待、重试与最大待确认数量。缩短保留期可能使历史消息到期，部署评审负责确认该影响。流存储/保留类型、现有主题移除及消费过滤/起点改变进入显式迁移流程。
- `NATS_CA_FILE` 可指定管理连接使用的 CA。Broker 的 `tls` 清单字段引用部署挂载的证书、密钥和 CA 路径。

派派协作使用[事件清单](../../../deploy/events/skiff-events.json)初始化本地与 dev 环境。
