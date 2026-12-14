# <img src="web/public/icon-192.png" width="40" alt=""> SingGather · 星聚

在一个面板管理多台 Linux VPS 上的 sing-box。面板使用 Go、Vue 和 SQLite，远程 Agent 通过 WSS 主动接入，无需开放额外的管理端口。

![概览：服务器心跳、核心状态、线路延迟和本机资源](docs/screenshots/overview.png)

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

- **运行概览**：查看本机资源与网络速率，分栏跟踪中转延迟、服务器心跳和核心状态。
- **节点与中转**：支持 VLESS-REALITY、SS2022 及 SS2022 / SOCKS5 链接导入。可保留直连并另开中转端口，内嵌列表按服务器分组，URL 出口排在最后。服务器与 URL 标签可跨行拖动，布局自动保存。
- **配置同步**：按配置变化通知相关 Agent，支持查看配置、重试下发、启停核心和重装后重新接入。
- **规则集**：混合编辑域名、IP 与 CIDR，编译为 SRS。新建默认公开下载，私有规则请关闭公开选项。
- **面板管理**：自定义入口、登录限速和会话时长，下载加密备份到本地或从本地文件恢复。

> 仅在独立 UFW 已启用且满足联动条件时自动管理节点端口。手动管理防火墙时使用 `SG_UFW=off bash /root/sg.sh`。

## 更多截图

以下均为演示数据。

| 服务器管理 | 节点与中转 |
| :---: | :---: |
| [![服务器](docs/screenshots/servers.png)](docs/screenshots/servers.png) | [![节点](docs/screenshots/nodes.png)](docs/screenshots/nodes.png) |
| **落地选择** | **自定义规则集** |
| [![落地选择](docs/screenshots/exits.png)](docs/screenshots/exits.png) | [![规则集](docs/screenshots/rules.png)](docs/screenshots/rules.png) |
| **面板日志** | **面板设置** |
| [![日志](docs/screenshots/logs.png)](docs/screenshots/logs.png) | [![设置](docs/screenshots/settings.png)](docs/screenshots/settings.png) |
