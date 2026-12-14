# <img src="web/public/icon-192.png" width="40" alt=""> SingGather · 星聚

面向 Linux VPS 的轻量 sing-box 管理面板。Go 服务端内嵌 Vue 3，使用 SQLite，单容器运行。在同一处管理本机和远程服务器，配置直连、中转和落地节点，发布自定义 SRS 规则集。

## 安装

推荐 Debian 13。面板使用 Docker，支持 **amd64 / arm64**；远程 Agent 使用 systemd，支持 **amd64 / arm64**，无需 Docker。

### 1. 安装面板

在面板服务器上以 root 执行：

```bash
apt-get update && apt-get install -y curl ca-certificates
curl -fsSL https://github.com/ElanVoxx/SingGather/releases/latest/download/install.sh -o /root/sg.sh && bash /root/sg.sh
```

选择 **1 面板 → 1 完整安装**。端口和密码都可以直接回车，默认端口为 `8090`，随机生成的密码只显示一次。新安装会生成随机安全入口，请保存路径，使用 `https://你的域名/入口密钥/` 登录。忘记路径时运行安装脚本选 **1 → 5**。

### 2. 配置 HTTPS

面板默认仅监听 `127.0.0.1:8090`。新安装默认启用仅 HTTPS Cookie，请通过 HTTPS 登录。使用 Caddy 时，将下方域名换成自己的域名，反代整个站点：

```caddyfile
panel.example.com {
    reverse_proxy 127.0.0.1:8090
}
```

### 3. 接入服务器

- **面板本机**：点击「启用本机」，无需另装 Agent。
- **远程 VPS**：在「服务器 → 添加服务器」复制一次性安装命令，通过 SSH 登录目标机执行。若已有 sing-box，请先备份；接管不会导入原有线路。

更新面板选 **1 → 2**，更新远程 Agent 选 **2 → 2**。更新程序保留当前 sing-box 版本。备份与恢复见[维护说明](docs/upgrade.md)。

## 功能

- **服务器**：在概览查看本机资源、服务器心跳和中转延迟，查看同步日志，启停 sing-box，重试失败的配置。
- **节点**：管理 VLESS-REALITY 和 SS2022，按服务器分组、拖动排序，复制 Sub-Store 链接。SS2022 直连可勾选「允许作为中转出口」，绑定期间暂停直连，全部解绑后恢复。
- **中转**：保留直连，另开端口走指定落地。显示入口到落地的延迟趋势。导入 SS2022、SOCKS5 链接时可选「可直连 URL 节点」，勾选后仅用于复制配置，不作为出口。
- **规则集**：混填域名、IP 和 CIDR，自动编译为 `.srs`。新建时默认公开，任何人可通过固定链接下载；私有规则请取消勾选。
- **面板设置**：下载加密备份到本地、从本地文件恢复，调整登录有效期、登录限速、Agent 心跳和公开下载权限。新版 Agent 支持配置变更即时通知，断线重连后自动补发。

> 已启用 UFW 且满足联动条件时，安装脚本会配置节点端口自动放行与回收。若需自行管理防火墙，运行脚本时使用 `SG_UFW=off bash /root/sg.sh`。

## 截图

以下截图使用演示数据，点击图片可查看原图。

![概览：服务器在线情况、本机资源和网络速率](docs/screenshots/overview.png)

| 服务器管理 | 节点与中转 |
| :---: | :---: |
| [![服务器状态与核心控制](docs/screenshots/servers.png)](docs/screenshots/servers.png) | [![节点分组与延迟趋势](docs/screenshots/nodes.png)](docs/screenshots/nodes.png) |
| **自定义规则集** | **面板日志** |
| [![域名、IP 和 CIDR 混合编辑](docs/screenshots/rules.png)](docs/screenshots/rules.png) | [![配置同步与核心事件](docs/screenshots/logs.png)](docs/screenshots/logs.png) |

<details>
<summary>查看面板设置</summary>

![登录安全、心跳间隔和公开下载设置](docs/screenshots/settings.png)

</details>
