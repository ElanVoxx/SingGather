# SingboxGather

## 安装方式

在面板服务器上以 root 执行（推荐 Debian 13，Docker 镜像支持 Linux amd64）：

```bash
apt-get update && apt-get install -y curl ca-certificates
curl -fsSL https://raw.githubusercontent.com/ElanVoxx/SingboxGather/main/install.sh -o /root/sg.sh && SG_IMAGE=ghcr.io/elanvoxx/singboxgather:latest bash /root/sg.sh
```

1. 选择 **1 面板 → 1 完整安装**。连续回车使用默认端口 `8090` 和随机密码，保存终端显示的密码。
2. 面板仅监听 `127.0.0.1:8090`。用 Caddy 将你的 HTTPS 域名反代到本机地址，例如：

   ```caddyfile
   panel.example.com {
       reverse_proxy 127.0.0.1:8090
   }
   ```

3. 登录后，在 **服务器** 中选择 **启用本机**，或点击 **添加服务器**，复制一次性命令到远程 VPS 执行。远端需安装 `curl`。如果检测到旧 sing-box，请先备份，确认接管后原服务会被替换。

再次运行 `bash /root/sg.sh` 可更新、卸载或重置面板密码。更新面板会同时更新内置 Agent；独立 Agent 需登录对应 VPS 更新。普通更新保留 sing-box 版本。

## 功能介绍

- **概览**：查看服务器在线情况、节点数量、本机 CPU、内存、磁盘占用和网络速率。
- **服务器**：管理本机和远程 Agent，查看配置同步状态，暂停、启动、重启 sing-box，手动检测版本。
- **面板日志**：按服务器筛选最近 300 条同步与核心事件，查看失败原因、重新下发配置。服务器页可对比上次确认和面板目标的脱敏 JSON。
- **节点**：按服务器分组，支持拖动排序、备注、编辑密钥和复制 Sub-Store 单节点链接。
- **直连**：支持 VLESS-REALITY 和 IPv6 SS2022。REALITY 提供五个预置握手域名，也可手动填写。
- **落地**：落地和落地（可直连）仅支持 SS2022，默认 AES-128-GCM。新建落地（可直连）时默认填入 IPv6，可手动修改。可直连落地在绑定为出口后仅供中转使用。
- **出口解析**：服务器 → sing-box → 出口解析。按服务器选择仅 IPv4（默认）、优先 IPv4、优先 IPv6 或仅 IPv6，作用于本机直出的域名解析，不改写目标 IP。旧远程 Agent 需更新后生效。
- **出口**：可选择其他服务器的落地，或导入 SS2022、SOCKS5 单节点 URL。通过 sing-box 出站路由实现中转，不做端口转发。

## 截图

以下为使用演示数据的面板截图。

### 概览

![本机资源和网络速率](docs/screenshots/overview.png)

### 服务器

![服务器状态与 sing-box 管理](docs/screenshots/servers.png)

### 节点

![节点分组与出口设置](docs/screenshots/nodes.png)
