# SingGather · 星聚 v1.0.0

SingboxGather 更名为 SingGather。面板镜像：`ghcr.io/elanvoxx/singgather:v1.0.0`（Linux amd64）；原生 Agent 支持 Linux amd64 和 arm64。

- 新版 WSS Agent 在配置变更时立即唤醒，按各自身份同步；旧版保持定时拉取。
- Go 控制入口 `sg-server`，PostgreSQL 的服务器与节点分表，兼容旧版数据读取和写入。
- 新增面板备份、恢复菜单及统一图标。原安装目录不移动，更新不强制更换 sing-box。
- 仍使用 Python 处理页面、配置生成和本机核心；本次不包含全量 Go/Vue 重写。

**升级前**：先在面板服务器使用新版 `install.sh` 选择 `1 → 6` 备份，保存到安全位置，再执行 `1 → 2`。远程服务器逐台通过 SSH 执行 `2 → 2`。不需要重新注册。备份包含敏感配置，切勿公开。

下载对应架构的 Agent，使用 SHA256SUMS 校验。安装与升级说明见仓库 README 和 docs/upgrade.md。
