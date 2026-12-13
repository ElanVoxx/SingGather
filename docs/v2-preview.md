# SingGather v2 · 隔离预览

此分支不发布镜像或覆盖 v1。`install.sh`、`Dockerfile`、`cmd/sg-server` 与 Python 代码仍用于 v1 兼容回归，不用于构建 v2 服务端。请勿将 v2 与 v1 同时接入同一批 VPS，或让本机两个核心争用同一组端口。

## 结构

- `cmd/singgather`：Go HTTP / WSS、节点配置、SQLite、认证、监控、规则集、只读迁移。
- `internal/engine`：本机和远端共享的 sing-box 生命周期、配置白名单、摘要、探测。保留 `/agent/ws`、`/sync`、`/install` 和原有 Agent 消息格式。
- `web`：Vue 3 + TypeScript，Vite 构建，Go Embed 打包。运行时不需要 Node、Python 或独立 PostgreSQL 容器。
- `Dockerfile.v2`：独立构建目标。仅使用本地预览标签，不自动升级。

## 本地构建与校验

```bash
pnpm --dir web install --frozen-lockfile
pnpm --dir web build
go test ./...
go build -o ./sg-preview ./cmd/singgather
python3 ci/compat_v2.py ./sg-preview
mkdir -p dist
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o dist/sg-server-linux-amd64 ./cmd/singgather
docker build -f Dockerfile.v2 -t singgather:preview dist
```

`ci/compat_v2.py` 需安装 v1 的 `requirements.txt`，只生成临时演示数据。测试已有密码、配置版本和路由前后的一致性，不读取真实 VPS。

## 数据边界

迁移工具 `sg-server import-v1 <只读挂载的面板目录>` 仅在目标 `SG_DATA` 中不存在 `singgather.sqlite` 时工作。**PostgreSQL 必须指定 `DATABASE_URL`**；缺省仅适合原本以 `nodes.json` 为权威数据源的老版本。数据库和面板文件必须取自同一停写时间点。生产部署不要拿遗留 JSON 代替当前数据库。`verify` 打印每台服务器目标配置摘要，`backup <新文件>` 用 SQLite 一致性快照；恢复到独立目录并核验，不覆盖当前库。

迁移范围包括服务器、节点、排序、现有 Agent 绑定摘要、用户密码哈希、面板偏好、规则集和编译结果。浏览器会话、未兑换的接入码、日志与采样等内存状态不迁移。旧客户端链接无需重新生成；切换会有连接中断，本机核心可能重新启动。默认监听仍为 `127.0.0.1:8090`。预览版尚未接入正式安装菜单、生产 UFW 联动和自动回滚。实际切换前需冻结旧面板写入、做全量备份、验证双栈和旧 Agent 重连。旧版回滚只恢复切换时状态，v2 后续写入不会自动反向同步。
