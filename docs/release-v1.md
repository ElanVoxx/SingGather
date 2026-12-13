# SingGather · 星聚 v1.0.0

单容器 sing-box 管理面板，支持 Linux amd64 / arm64。

- Go 服务端内嵌 Vue 3 控制台，以 SQLite 保存节点、设置和规则集。
- 本机与远程 Agent 共享配置校验、运行管理和回退逻辑，WSS 通知配置变化。
- 支持直连、落地和双端口中转，支持域名、地址和 CIDR 混合编译的 SRS 规则集。
- 安装脚本提供面板安装、更新、备份、恢复及独立 Agent 管理。

镜像：`ghcr.io/elanvoxx/singgather:v1.0.0`。面板默认监听 `127.0.0.1:8090`。使用本次附件中的 `install.sh` 与 `SHA256SUMS`，不要混用缓存文件。更新前先备份；非 SQLite 部署请全新安装。
