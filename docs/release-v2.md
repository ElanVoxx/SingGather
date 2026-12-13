# SingGather · 星聚 v2.0.0

正式切换到 Go 服务端、Vue 3 + TypeScript 和 SQLite。单个面板容器内置网页和本机 Agent，远程 Agent 仍然只通过 SSH 安装和升级。

- 保留现有面板端口、Agent 协议、分享链接及公开的 `/share/*.srs` 路径。
- 支持 Linux amd64 / arm64，发布管理脚本、原生二进制、离线 Docker 镜像和 SHA256SUMS。
- 旧版 PostgreSQL 面板使用新版脚本选择 **1 → 2**。脚本停写、备份、只读导入并校验 SQLite，健康检查成功后才停用旧数据库容器。不会删除旧数据库。
- 首次安装选择 **1 → 1**；远程 Agent 可随后逐台选择 **2 → 2**。常规升级沿用已安装的 sing-box 版本。

升级期间面板及本机节点短暂中断，升级后重新登录。旧登录会话、一次性接入码和内存中的日志/延迟记录不迁移。备份含密钥，务必限制读取。旧版备份需用对应版本恢复。

镜像：`ghcr.io/elanvoxx/singgather:v2.0.0`。迁移步骤与回退限制见仓库 `docs/upgrade.md`。
