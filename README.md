# SingboxGather

单管理员、单面板、多 Linux VPS。每台 VPS 一个 Agent，管理独立的 sing-box 进程，不修改宿主机已有的配置或 systemd 服务。支持同一台机器上多个入站分别直出或指定一个落地。不含计费、订阅服务或 SSH 终端。

## Debian 13 快速安装

用 root 在面板和每台 Agent 上分别执行。以下命令需要先把代码推送到 GitHub，把 OWNER/SingboxGather 替换为实际仓库。已有本地源码时直接在源码目录执行 `bash install.sh`。

```bash
apt-get update && apt-get install -y git ca-certificates
git clone https://github.com/OWNER/SingboxGather.git /opt/sg-src && bash /opt/sg-src/install.sh
```

选择服务（1 面板 / 2 Agent），再选 1 安装。缺少 Docker 时脚本尝试通过 apt 安装 docker.io。其他 Linux 需预装 Docker 和 Bash。默认本地构建，首次需要访问 Docker Hub、GHCR、Alpine 与 PyPI。再次执行 `bash /opt/sg-src/install.sh` 选择 2 拉取源码并更新、3 删除该服务容器与全部数据、4 重设面板密码并使旧登录失效。卸载不删除源码、Docker 本身或其他主机上的服务。

### 使用 GitHub 构建的镜像

main 推送触发 Actions 测试并发布 linux/amd64 镜像（latest 和提交 SHA）。需允许 Actions 写入 Packages。公开镜像或已登录 GHCR 的机器可以只下载菜单脚本，免本机构建。仓库名和用户名在镜像地址中用小写。安装和更新都用以下命令：

```bash
curl -fsSL https://raw.githubusercontent.com/OWNER/SingboxGather/main/install.sh -o /root/sg.sh && SG_IMAGE=ghcr.io/owner/singboxgather:latest bash /root/sg.sh
```

## 连接面板

面板使用 Linux host 网络，只监听 `127.0.0.1:8090`（端口可改），没有 Docker `-p` 映射。推荐仅通过 SSH 本地转发访问管理页面：在电脑执行 `ssh -N -L 8090:127.0.0.1:8090 root@面板主机`，再访问 `http://127.0.0.1:8090`。远程 Agent 需要可达的 HTTPS 域名与可信证书。可在面板宿主机配置 Caddy，仅对外转发同步路径：

```caddyfile
sync.example.com {
    reverse_proxy /sync 127.0.0.1:8090
    respond 404
}
```

1. 在面板创建服务器，复制仅展示一次的令牌。每台 Agent 使用不同令牌。安装 Agent 时填 `https://sync.example.com`（不带 /sync）和令牌。刷新面板查看同步情况。每 10 秒轮询，超过 45 秒无心跳显示离线。同步成功不代表线路对外可达。
2. 先建落地：选择 Agent、落地、协议和实际绑定在本机网卡上的地址；也可直接导入单条 `ss://BASE64URL(method:password)@host:port#name`、`socks5://user:password@host:port` 或 `socks5://BASE64(user:password)@host:port`。IPv6 链接地址加方括号。不是订阅、插件或 YAML 导入。SS2022 仅单密钥。
3. 再建入口：IPv4 仅 VLESS-REALITY，IPv6 可用两种协议。落地不限制地址族。选择本机直出或其他落地。REALITY 填可达、支持 TLS 1.3 的握手域名，握手端口 443。展开线路复制 sing-box 客户端出站 JSON。当前按公网 IP 直接绑定设计，未支持 NAT 地址转换。修改线路需删除重建，会生成新密钥。
4. Agent 用 host 网络，按需在宿主机放行实际业务端口（VLESS TCP，SS2022 TCP/UDP）。建议落地只允许中转服务器来源。排错用 `docker logs --tail 50 sg-agent` 或 `docker logs --tail 50 sg-panel`。日志可能含敏感信息，分享前脱敏。

## 数据和恢复

- 面板 `/opt/singboxgather/panel`，Agent `/opt/singboxgather/agent`。仅管理员密码和面板侧令牌使用哈希，代理密钥、Agent 本机令牌等为明文。限制 root 和 Docker 权限，备份须加密。不要把数据目录或私人样例加入版本库。
- 变更先执行 `sing-box check`，再重启进程，短暂断流。新进程启动失败尝试恢复上次配置。面板离线、令牌失效时继续运行最后配置。因此先删线路并确认下发，再卸载远端 Agent，最后删除面板记录。删除面板本身不会停用其他 VPS。
- 部署前建议在测试机验证：安装两个 Agent、创建落地和中转、确认两端同步与实际出口、测试端口冲突回退、更新与卸载。

## 开发

Python 3.13：`pip install -r requirements.txt` 后 `python -m unittest -v`。PATH 存在 sing-box 时额外执行真实配置检查。Docker 构建包含该检查。单进程运行面板，不要启动多个写入同一数据目录的实例。
