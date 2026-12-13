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

3. 远程 VPS：在面板的「服务器 → 添加服务器」复制一次性命令，登录目标机执行。需要 systemd、Bash、curl、CA 证书、tar 和 sha256sum，支持 Linux amd64 / arm64。**原生 Agent 本身不安装 Docker、Go 或 Python**。如果检测到旧 sing-box，请先备份。仅在输入 `MIGRATE` 后才接管标准安装，不导入原服务的线路。
4. 更新旧版：先备份，在管理服务器运行上面的新版脚本，选择 **1 → 2**。程序首次连接空的 PostgreSQL 时导入旧 `nodes.json`。Caddy 若只放行部分路径，请允许 `/install`、`/agent/ws`（WebSocket）和 `/sync`（旧版）；全站反代不必改。
5. 已安装 Docker Agent 的 VPS：下载相同的新版脚本并选择 **2 → 2**，确认迁移。旧容器保留为停止状态，不会移除 Docker。新原生 Agent 后续更新选 **2 → 2**。Agent 菜单仅保留安装、更新、卸载。更新不更换 sing-box。内置 Agent 随面板升级。

## 功能介绍

- **自定义规则集**：输入名称如 `sample`，每行填写一项，可混用 `example.org`、`192.0.2.8`、`198.51.100.0/24`、`2001:db8::/48`。域名匹配自身和子域名，IP 与 CIDR 匹配目标地址，任一命中即可。保存时合并为一个 SRS。默认私有；勾选公开后，可从 `https://你的域名/share/sample.srs` 匿名下载。仅保存当前版本，编辑重新编译，链接不变；编译失败保留旧版。公开内容可被还原，不要填写敏感域名。删除或关闭分享后不能撤回已下载的副本。
- **面板设置**：登录有效期、每分钟全站登录尝试上限、HTTPS Cookie、公开下载总开关及空闲心跳间隔。仅在 HTTPS 反代正常工作后启用安全 Cookie。设置和规则集保存在面板挂载目录的 `preferences.json` 与 `rulesets/`，请一并备份。
- **动态心跳**：新版远程 Agent 默认空闲 30 秒；管理页面打开或保存后的 2 分钟内按 5 秒同步。首次操作最多等一个空闲间隔。可固定为 5 秒。旧 Agent 维持原间隔。

- **UFW 端口联动**：面板本机和远程 VPS 分别执行安装或更新。仅在宿主机已启用 UFW、未检测到活动的 firewalld / nftables.service / netfilter-persistent，且具备 systemd、`ss` 和系统 Python 3 时启用。约每 20 秒检查已应用且正在监听的入站端口，按端口同时允许 TCP/UDP；双栈需 UFW 已开启 IPv6。暂停、改端口、删除、卸载后回收专属规则。不接管已有手工规则，不处理云安全组。日志：`journalctl -u sg-ufw.service -n 20`。如需关闭，在宿主机用 `SG_UFW=off bash /root/sg.sh` 执行对应更新。

- **架构**：管理端 Docker 运行 Go 控制入口、Python 配置与页面服务及独立 PostgreSQL。远程为 Go 原生 Agent，通过 WSS 主动连接，不开放管理端口。用 `systemctl status sg-agent` 查看运行状态，`journalctl -u sg-agent -n 50` 查看日志。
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
