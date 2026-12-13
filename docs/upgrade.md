# SingGather 2.0 安装与升级

面板使用单容器 Go 服务、SQLite 和内嵌 Vue。面板默认只监听 `127.0.0.1:8090`，继续使用原有 HTTPS 全站反代。远端 Agent 继续主动连接 `/agent/ws`，不需要公开管理端口。

## 从 v1.0.0 原地更新

1. 确认 `sg-panel` 和 `sg-postgres` 正常，记录旧面板镜像 ID。先运行新版脚本 **1 → 6**，把 `/var/backups/singgather/snapshot-XXXXXXXX/` 复制到安全位置。不要公开备份，里面有配置和凭证。备份期间 v1 面板短暂停写。
2. 执行 **1 → 2**。脚本自动识别 `/opt/singgather` 或历史目录 `/opt/singboxgather`，两者同时存在时退出。若旧库或挂载无法确认，停止迁移，不使用过期的 JSON 顶替数据库。
3. 脚本保留已安装的核心，停止旧面板，备份数据库及面板目录，在独立目录只读导入服务器、节点、认证摘要、设置和 SRS。验证后启动新容器；切换失败时尝试恢复原容器。成功后旧 PostgreSQL 停止并取消自动启动，旧目录在 `previous-XXXXXXXX`，原库不删除。
4. 使用原密码重新登录，检查本机和远程状态、节点数量及分享地址。远程 Agent 可逐台使用 **2 → 2** 升级。v1 的一次性接入命令、登录会话、日志和历史采样不迁移。

## v2 菜单与恢复

- **1 → 4** 重置管理密码。**1 → 5** 仅更新面板本机核心。
- **1 → 6** 导出 SQLite 一致性快照、面板端口和校验文件。**1 → 7** 输入同机 v2 备份目录名，检查校验和后输入 `RESTORE`。恢复前另做快照；保留当前核心。备份不含 Caddy、宿主机配置、独立 Agent 程序及运行文件。
- **1 → 3** 删除当前 v2 面板和当前 SQLite；独立 Agent、历史目录、快照及旧数据库保留。`SG_UFW=off` 可关闭自动规则管理。云安全组和自定义防火墙需手工管理。
- v1 回退：先停 v2，保留 v2 目录和快照；在原路径恢复迁移时的 v1 目录，恢复旧数据库的启动策略并启动它，用 v1.0.0 安装脚本和对应镜像重建旧面板。不要让两个控制端同时管理同一批 Agent。v2 新写入不会回传旧数据库，v1 备份与 v2 快照不可混用。

## 构建

`pnpm --dir web install --frozen-lockfile`、`pnpm --dir web build` 后执行 `go test ./...` 和 `go build ./cmd/singgather`。`docker build -t singgather:local .` 直接从源码构建。发布流水线使用 `Dockerfile.release` 打包已测试的二进制。`ci/` 中的 Python 只用于兼容性测试，旧版对照代码在 CI 内按固定的 v1 提交取回。可选 UFW 联动使用宿主机系统 Python，不会在面板或远端 Agent 安装 Python。
