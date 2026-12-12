# SingboxGather

单管理员、单面板、多 Linux VPS。每台 VPS 一个 Agent，管理独立的 sing-box 进程。首次安装远程 Agent 时会检查宿主机已有的 sing-box，确认迁移后会替换旧服务。支持同一台机器上多个入站分别直出或指定一个落地。不含计费、订阅服务或 SSH 终端。

## Debian 13 快速安装

首次仅在面板 VPS 上以 root 执行。其他 VPS 使用面板生成的一次性命令。已有本地源码时直接在源码目录执行 `bash install.sh`。

```bash
apt-get update && apt-get install -y git ca-certificates
git clone https://github.com/ElanVoxx/SingboxGather.git /opt/sg-src && bash /opt/sg-src/install.sh
```

服务、操作、端口、密码连续回车即可安装面板，默认端口 8090，密码随机生成，仅在终端显示一次，请保存。操作菜单输入 0 返回。重置密码时也可回车生成。缺少 Docker 时脚本尝试通过 apt 安装 docker.io。其他 Linux 需预装 Docker 和 Bash。默认本地构建，首次需要访问 Docker Hub、GHCR、Alpine 与 PyPI。再次执行 `bash /opt/sg-src/install.sh` 选择 2 拉取源码并更新、3 删除该服务容器与全部数据、4 重设面板密码并使旧登录失效。卸载不删除源码、Docker 本身或其他主机上的服务。

### 使用 GitHub 构建的镜像

main 推送触发 Actions 测试并发布 linux/amd64 镜像（latest 和提交 SHA）。需允许 Actions 写入 Packages。公开镜像或已登录 GHCR 的机器可以只下载菜单脚本，免本机构建。仓库名和用户名在镜像地址中用小写。安装和更新都用以下命令：

```bash
curl -fsSL https://raw.githubusercontent.com/ElanVoxx/SingboxGather/main/install.sh -o /root/sg.sh && SG_IMAGE=ghcr.io/elanvoxx/singboxgather:latest bash /root/sg.sh
```

## 连接面板

面板使用 Linux host 网络，只监听 `127.0.0.1:8090`（端口可改），没有 Docker `-p` 映射。推荐仅通过 SSH 本地转发访问管理页面：在电脑执行 `ssh -N -L 8090:127.0.0.1:8090 root@面板主机`，再访问 `http://127.0.0.1:8090`。远程 Agent 需要可达的 HTTPS 域名与可信证书。可在面板宿主机配置 Caddy，仅对外转发同步路径：

```caddyfile
sync.example.com {
    @agent path /sync /install
    reverse_proxy @agent 127.0.0.1:8090
    respond 404
}
```

**从旧版升级**：先更新面板，并把 `/install` 加入 HTTPS 反代，两个路径都须允许 POST。已有 Agent 无需重装。不要开启请求正文日志。

1. 在「服务器 → 添加服务器」填写名称，浏览器会优先预填当前 HTTPS 域名和端口；可手动改为独立的同步域名。通过 HTTP 访问时回退到上次设置。复制命令在装有 curl 的新 VPS 上执行，root 直接运行，普通用户自动调用 sudo，无需再选菜单。若已有 `/opt/singboxgather/agent/settings`，命令会在兑换前停止，请用 `docker ps -a --filter name=sg-agent` 检查原容器，不要直接删除数据。需要能拉取 GHCR 镜像。安装码 10 分钟内有效，下载一次或面板重启即失效。可从服务器列表重新生成；新命令被兑换时旧令牌失效，勿在运行中的服务器上重复安装。安装失败时检查 `docker logs sg-agent`，如已有旧安装请先备份并卸载。刷新面板查看同步情况。每 10 秒轮询，超过 45 秒无心跳显示离线。同步成功不代表线路对外可达。
2. 「节点」默认展示固定在首位的「URL 节点」。粘贴单条链接自动识别协议，不填名称则使用链接备注或主机与端口。选择服务器标签后，新建节点会预选这台服务器。选择「直连」：REALITY 自动填 IPv4，SS2022 自动填 IPv6（仅支持 IPv6）。可手动修改。REALITY 填可达、支持 TLS 1.3 的握手域名，握手端口 443。地址取自对应 Agent 的默认路由源地址，不通过第三方查询公网 IP。旧 Agent 需更新才会上报，未获取到时手动填写。NAT 主机的本地地址可能不是公网地址。
3. 新建「落地」仅支持 SS2022，默认 AES-128-GCM，可用 IPv4 或 IPv6。旧版已有 REALITY 落地仍保留。也可导入 `ss://BASE64URL(method:password)@host:port#name`、`socks5://user:password@host:port` 或 `socks5://BASE64(user:password)@host:port` 单节点链接。IPv6 链接地址加方括号。SS2022 仅单密钥。要中转，在直连节点点击「设置出口」，选择其他服务器的落地或导入的 URL；「调整出口 → 本机直出」恢复直连。改变落地不更换入口密钥，重载时会短暂断流。
4. Agent 用 host 网络，按需在宿主机放行实际业务端口（VLESS TCP，SS2022 TCP/UDP）。建议落地只允许中转服务器来源。排错用 `docker logs --tail 50 sg-agent` 或 `docker logs --tail 50 sg-panel`。日志可能含敏感信息，分享前脱敏。

## 编辑与出口路由

节点行的「编辑」支持名称、监听地址、端口、握手域名、协议和加密方法。服务器与角色固定，保留原节点 ID、排序与出口引用。同协议、同加密方法保留密钥。改地址、端口、域名、协议或加密方式后，请重新复制客户端链接。修改 URL 节点后，所有引用它的入口自动收到新配置。

URL 节点只能作为出口，不生成入站。选择入口的「设置出口」绑定 URL 或其他服务器的落地。同一服务器多个入口复用同一个出口；每个入口通过 `route.rules` 按入站标签匹配 `action: route`。未选择出口的入口本机直出，不生成端口转发、DNAT 或防火墙规则。出口可达性及访问控制需自行检查。

## 更新与版本检测

点击 sing-box 版本旁的「检测更新」才会访问 GitHub 官方稳定版 API，不会自动安装。最新版安装脚本中，选择 1 面板 → 2 更新面板及内置 Agent；独立 Agent 在其 VPS 选择 2 Agent → 2 更新 Agent。这两种操作保留当前核心。要单独更新 sing-box，选择对应服务 → 5 仅更新 sing-box，保留应用镜像并检查已有配置，重建服务容器时会短暂中断。

## sing-box 服务与迁移

- 首次安装或选择 5 手动更新核心时拉取 `ghcr.io/sagernet/sing-box:latest`，验证版本并将核心只读挂载到对应容器。Dockerfile 内置固定版本用于构建测试。容器使用 `--restart always`。已启用的本机和远端默认随 Docker 启动，包含尚未添加入站的空配置。
- **首次安装独立 Agent** 检查 Debian 软件包、标准二进制及 systemd 单元。检测到旧安装时，输入 `MIGRATE` 才会接管。先在 `/root/sg-backup-*` 备份标准路径并停止旧服务，首次确认新 Agent 同步后再清理旧安装；旧节点不会自动导入。旧服务会中断，请在维护窗口操作并另行备份自定义文件。同步失败时尝试恢复原先运行中的 systemd 服务。其他 sing-box Docker 容器和非标准安装需自行迁移。普通更新、面板安装或启用内置 Agent 不执行旧服务清理。
- 服务器页显示 Agent 同步、sing-box 进程和版本。暂停仅停止该服务器核心，Agent 仍同步配置；暂停会跨重启保留。启动或重启会恢复运行。操作在下次心跳生效。新增或修改有效配置时先检查再重启对应核心，暂停期间只检查并保存。旧 Agent 请先更新。
- 本机可在服务器列表改名。自建落地可额外标记「可直连」，仅用于区分用途，不自动开放端口或验证可达性。URL 节点仍只作为落地。

## 排序、分享与同步

- 拖动服务器列表、节点页服务器标签或节点行左侧的 ⠿ 保存顺序。服务器列表和服务器标签共用顺序。「URL 节点」固定在首位。筛选时只交换可见节点的位置，排序不触发核心重载。
- 在节点的「配置」中复制单节点 URL，REALITY 为 `vless://`，SS2022 为 `ss://方法:密钥@地址:端口#名称`，IPv6 使用方括号。链接包含连接凭证，请勿公开。
- 「待下发」表示配置已改变，尚未被 Agent 拉取。「等待应用」表示已收到拉取请求，但 Agent 尚未确认运行中的配置版本与面板一致。新版 Agent 应用成功后立即回报。「已同步」只表示配置版本一致，不代表外网连通性。长时间未确认时检查 `docker logs --tail 40 sg-agent`（内置 Agent 看 `sg-panel`）。

## 面板本机和在线状态

在「服务器」点「启用本机」，即可使用面板容器内置 Agent，无需安装命令、访问公网或挂载 Docker 套接字。本机与远端共用节点创建流程，绑定宿主机真实 IP。请避开 Caddy、面板及已有独立 Agent 的监听端口。本机 sing-box 会随面板重启而短暂断流，日志看 `docker logs sg-panel`。请勿在相同端口重复部署。

页面每 5 秒刷新心跳，远端每 10 秒上报，本机每 3 秒同步。新版安装脚本等待远端成功收到面板响应且应用配置才显示成功。超时不等于容器不存在，先看 `docker logs --tail 40 sg-agent`。403 请检查反代和服务器绑定，证书或解析错误请检查 DNS、系统时间及 HTTPS 证书。不要公开 settings 文件或令牌。

## 数据和恢复

- 面板 `/opt/singboxgather/panel`，Agent `/opt/singboxgather/agent`。仅管理员密码和面板侧令牌使用哈希，代理密钥、Agent 本机令牌等为明文。限制 root 和 Docker 权限，备份须加密。不要把数据目录或私人样例加入版本库。
- 变更先执行 `sing-box check`，再重启进程，短暂断流。新进程启动失败尝试恢复上次配置。面板离线、令牌失效时继续运行最后配置。因此先删线路并确认下发，再卸载远端 Agent，最后删除面板记录。删除面板本身不会停用其他 VPS。
- 部署前建议在测试机验证：安装两个 Agent、创建落地和中转、确认两端同步与实际出口、测试端口冲突回退、更新与卸载。

## 开发

Python 3.13：`pip install -r requirements.txt` 后 `python -m unittest -v`。PATH 存在 sing-box 时额外执行真实配置检查。Docker 构建包含该检查。单进程运行面板，不要启动多个写入同一数据目录的实例。
