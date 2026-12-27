# local · 隔离与回收

[总索引](../index.md) · [公共环境与命令](../shared/environment.md) · [本机运维](../../ops/environments/local.md#预检与漂移)

允许离线契约、合成回放和获准的独占本机栈。禁止将隔离标记用于共享环境、复用个人登录态或为缺失的系统新建设备。按改动选测；合并必核离线项，使用资源时追加对应隔离与回收项。

- [自动] `python3 -B "$SKILL_DIR/scripts/runs.py" verify` 与 `python3 -B "$SKILL_DIR/scripts/validate_tests.py" --strict` 分别退出 0，隔离生效，索引、清单、脚本 0 错误、0 警告。
- [自动] `python3 -B tests/check_release_exit.py` 逐分支核 Go 测试和基准名称，`python3 tests/run.py api --list` 与 `python3 tests/run.py api --dry-run` 的 42 条编号、签名与路由一致，不能联网或落盘。
- [自动] `python3 -B -m unittest discover -s deploy -p test_contract_checks.py` 核对缺操作、路径、方法与授权漂移均被拦截；源码检查不代替容器核验。
- [自动] `(cd tests && python3 -B -m unittest shared.test_e2e_harness shared.test_selection shared.test_eval_harness chat.api.test_dev extensions.api.test_draw devices.api.test_secret_replay)` 复核隔离拒绝、四域脱敏回放与缺次反例，零跳过。
- [人工必核] 本机栈切换前后按[部署手册](../../ops/runbooks/deploy.md#合同实检)核对镜像、实际挂载合同、回环监听与单基线，计划外差异为零。按[凭据标准](../../ops/shared/standards.md#凭据与记录)核 Redis 启动与探针参数无口令；部署成功不代替业务验收。
- [人工必核] 逐项核对独占临时 PostgreSQL、Redis、端口、宿主、测试账号、浏览器 profile 和固定模拟器无共享依赖。运行前后比对资源清单，开发者会话零变动。
- [人工必核] 恢复显示参数，核实本轮临时库、卷、进程、端口与合成数据零残留，模拟器全部关机；单独保留脱敏证据，所有写入结束后再 finish。残留或无法复核不得放行。
