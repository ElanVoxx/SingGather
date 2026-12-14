# SingGather 维护说明

在对应主机以 root 运行本次发布的 `install.sh`。新装目录为 `/opt/singgather`，面板容器为 `sg-panel`，默认仅监听 `127.0.0.1:8090`，Caddy 反代整个站点。远程 Agent 使用 `sg-agent.service`，通过 WSS 主动连接，不需要对外开放管理端口。

| 菜单 | 操作 |
| --- | --- |
| 1 → 1 | 安装面板，保存首次生成的密码 |
| 1 → 2 | 更新 SQLite 面板及内置 Agent，保留 sing-box 核心版本 |
| 1 → 3 | 确认删除当前面板和 SQLite 数据，保留独立 Agent 和备份 |
| 1 → 4 | 重置管理密码，原会话失效 |
| 2 → 1 / 2 / 3 | 安装、更新或卸载远程 Agent，更新仅在该主机通过 SSH 执行 |

## 面板设置 → 备份与恢复

- 下载备份：验证管理员密码，另设至少 12 位的备份密码。下载的 `.sgbackup` 使用 scrypt 和 AES-256-GCM 加密。请分开保存文件和密码，丢失备份密码无法解密。
- 恢复备份：上传自己的加密文件（最大 32 MiB），输入当前管理员密码及备份密码。确认预览中的数量、时间和公开下载状态，下载并保存恢复前的备份，再输入 `RESTORE`。两份文件使用同一个备份密码。
- 恢复将替换服务器、节点、Agent 绑定、规则集与设置，保留当前管理员密码和端口。所有会话和未兑换接入码失效，需重新登录。Agent 会重新同步，如备份后重新接入过，可能需要再次接入。Caddy、宿主机文件和远端程序不在备份中。

## SSH 应急操作

当网页无法打开时，用 `bash /root/sg.sh --backup` 创建本机 SQLite 快照，用 `bash /root/sg.sh --restore` 按提示恢复 `snapshot-XXXXXXXX`。仅适用于已有安装，和网页 `.sgbackup` 不通用。应急快照含密码摘要、节点密钥和端口设置，未加密，请限制访问。面板更新时自动生成快照，切换失败时尝试回退。更新成功后保留最近 3 份带标记的自动升级快照和 1 个带标记的旧目录。手动备份、恢复前的快照和未标记的历史目录不会自动删除。

UFW 联动由宿主机执行，未启用 UFW 或检测到其他受支持的防火墙管理器时跳过。自定义环境可在执行脚本时指定 `SG_UFW=off`。通过 `journalctl -u sg-ufw.service -n 20` 检查规则同步。

源码构建：`pnpm --dir web install --frozen-lockfile`、`pnpm --dir web build`、`go test ./...`、`go build ./cmd/singgather`。面板与 Agent 运行时都不需要 Python 或 Node.js；CI 测试和可选的宿主机 UFW 辅助程序使用 Python。

## 开机启动与日志

远程 VPS 通过 `sg-agent.service` 托管 sing-box，无需再启用独立的 `sing-box.service`。安装及更新会核验开机自启。可在目标机执行 `systemctl is-enabled sg-agent.service` 和 `systemctl is-active sg-agent.service`，通常分别显示 `enabled` 与 `active`。核心是否运行以面板或 `journalctl -u sg-agent -n 30` 为准。已有有效配置时，面板暂时不可达也可恢复；手动暂停的核心重启后仍暂停。

面板日志仅在内存中保留所有服务器合计最近 300 条事件，满后逐条淘汰，不按天数或文件大小截断。面板重启或恢复备份后清空。新装或更新后，面板 Docker 日志按每个文件 5 MiB、最多 3 个文件轮换。远程 Agent 的 systemd 日志由宿主机另行管理。
