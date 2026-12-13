# SingGather 维护说明

在对应主机以 root 运行本次发布的 `install.sh`。新装目录为 `/opt/singgather`，面板容器为 `sg-panel`，默认仅监听 `127.0.0.1:8090`，Caddy 反代整个站点。远程 Agent 使用 `sg-agent.service`，通过 WSS 主动连接，不需要对外开放管理端口。

| 菜单 | 操作 |
| --- | --- |
| 1 → 1 | 安装面板，保存首次生成的密码 |
| 1 → 2 | 更新 SQLite 面板及内置 Agent，保留 sing-box 核心版本 |
| 1 → 3 | 确认删除当前面板和 SQLite 数据，保留独立 Agent 和备份 |
| 1 → 4 | 重置管理密码，原会话失效 |
| 1 → 5 | 指定版本更新面板本机 sing-box 核心 |
| 1 → 6 | 将数据库一致性快照、端口设置和校验清单保存到 `/var/backups/singgather/snapshot-XXXXXXXX/` |
| 1 → 7 | 输入同机备份目录名，校验后恢复，保留当前核心 |
| 2 → 1 / 2 / 3 | 安装、更新或卸载远程 Agent，更新仅在该主机通过 SSH 执行 |

备份含管理密码摘要、节点密钥和规则集，不要公开。Caddy、宿主机设置及独立 Agent 文件需另行备份。更新与恢复会短暂停止面板和本机节点。切换失败时脚本尝试恢复原容器，成功后保留原数据目录供核对。若没有 `panel/singgather.sqlite`，请勿使用更新或恢复菜单覆盖现有安装。

UFW 联动由宿主机执行，未启用 UFW 或检测到其他受支持的防火墙管理器时跳过。自定义环境可在执行脚本时指定 `SG_UFW=off`。通过 `journalctl -u sg-ufw.service -n 20` 检查规则同步。

源码构建：`pnpm --dir web install --frozen-lockfile`、`pnpm --dir web build`、`go test ./...`、`go build ./cmd/singgather`。面板与 Agent 运行时都不需要 Python 或 Node.js；CI 测试和可选的宿主机 UFW 辅助程序使用 Python。
