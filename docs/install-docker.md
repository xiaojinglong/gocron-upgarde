# Docker Compose 单机安装

适用于 Linux 和 macOS。本方案从当前源码构建调度器（含 Web UI）和执行节点，启动独立的 MySQL 8.4。不需要在宿主机安装 Go、Node.js 或 MySQL。首次构建需能下载基础镜像和依赖；调度器镜像包含生成节点安装包所需的 Go 工具链和缓存，请预留数 GB 空间。

## 启动

安装 Docker Engine + Compose v2（支持 `up --wait`）或 Docker Desktop，以及 Bash、OpenSSL 和 curl。使用能连接**本机** Docker 的普通用户，在源码根目录执行：

```bash
bash scripts/docker-up.sh
```

脚本等待数据库就绪，完成首次安装，检查页面、JS 和验证码接口，再为 `node:5921` 签发独立的命令签名密钥并启动节点。Web 只绑定 [127.0.0.1:15920](http://127.0.0.1:15920/)，数据库和节点不映射宿主端口。远程服务器建议使用 SSH 隧道，例如 `ssh -L 15920:127.0.0.1:15920 user@server`，然后在本机打开上述地址。

用户名 `admin`。在本机私下查看 `.local/admin-password.txt` 获取随机初始密码，按页面提示输入验证码；登录后及时修改密码。脚本不会打印密码，也不会重置已修改的密码。节点启动后有约 60 秒防重放保护期，此时签名任务可能暂时失败。等待保护期结束后，可在主机列表测试 `node` 连通性；创建一个 HTTP GET 任务，请求 `http://scheduler:5920/api/install/status`，在执行日志中确认返回 `data: true`。

## 日常操作

```bash
docker compose --env-file .local/compose.env ps
docker compose --env-file .local/compose.env stop
bash scripts/docker-up.sh  # 再次启动或更新源码后重新构建
```

- 端口冲突可在启动前设置 `export GOCRON_WEB_PORT=25920`。以后管理或重建同一实例时保持设置一致。
- 多实例须同时更换项目名、端口和状态目录，例如 `export COMPOSE_PROJECT_NAME=gocron2 GOCRON_WEB_PORT=25920 GOCRON_STATE_DIR="$HOME/.gocron2"`。使用全新专用目录，放在源码树外并确保 Docker 可以挂载；上面命令和密码路径中的 `.local` 也换成该目录。不要让两个安装复用密钥、卷或数据库。
- 升级前先备份。`db`、`scheduler-config`、`scheduler-logs` 和 `node-state` 为项目独立的 Docker 命名卷。停机后将这些卷和 `.local` 一起安全备份、成套恢复。**不要执行 `down -v`，不要删除 `.local` 后重装来修复已有实例。** 状态目录包含密码、CA 私钥及节点签名材料，不要提交、公开或分享完整的 `docker compose config` 输出。
- mTLS 仅用于调度器与节点通信，不是 Web HTTPS。初始节点与调度器证书有效期 180 天，CA 有效期 365 天，重复启动不会自动续签。到期前安排续签和备份。宿主机的 `pki` 父目录限制为 `0700`；挂载的子目录需允许容器内 UID 10001 读取，不要放宽父目录权限。
- 若初始化中断，先检查 `ps` 及 `docker compose --env-file .local/compose.env logs --tail 50 scheduler node`，核对挂载权限、端口及剩余磁盘空间，再用相同配置重试。如果已有数据库卷但缺少状态目录、证书标记、节点 ID 或签名密钥，脚本会停止，不自动补发密钥。若本地节点身份存在但数据库卷丢失，也会停止。请核对项目名和状态目录，恢复匹配的备份，不要强行覆盖。
