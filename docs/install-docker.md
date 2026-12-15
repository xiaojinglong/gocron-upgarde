# Docker 安装

## 单容器（已有数据库时推荐）

目标平台 Linux AMD64。仅需 Docker 和现成的空数据库，调度器本身不安装数据库、不创建默认管理员，不会自动启动 Shell 节点。公开完整版镜像约 1.34 GB（解压后，含工具链与缓存）。使用固定版本启动：

```sh
docker run -d --name gocron --restart unless-stopped \
  -p 127.0.0.1:5920:5920 \
  -v gocron-conf:/app/conf -v gocron-log:/app/log \
  ghcr.io/xiaojinglong/gocron-upgarde:v1.5.1
```

1. 打开 `http://127.0.0.1:5920/`。远端可用 `ssh -L 5920:127.0.0.1:5920 user@server`。不要公开未初始化的安装页；Web HTTPS 另配反代。`healthy` 表示 Web 可访问，安装成功还要确认 `/api/install/status` 返回 `data: true`。
2. 填写已有数据库的主机、端口、库名、专用账号、表前缀与管理员信息。容器内 `127.0.0.1` 是容器自己。数据库在其他服务器时用其可达地址；在 Docker Desktop 宿主机可用 `host.docker.internal`；在 Linux 宿主机可给启动命令加 `--add-host=host.docker.internal:host-gateway`；数据库在另一容器时加 `--network 已有网络名` 并填数据库服务名。按最小权限开放数据库网络，不要把密码放进命令行。见 [MySQL 5.7](mysql57.md)。
3. 登录后可直接创建 HTTP 任务。Shell 任务在「任务节点」填写可达的节点地址，下载单文件或 ZIP，在目标机以专用低权限账号启动。等待 60 秒再测试连接。不要将下载件上传公开仓库。见[节点身份与换钥](node-request-signing.md)。
4. `docker logs --tail 50 gocron` 查看启动信息，`docker restart gocron` 日常重启。升级前先备份数据库和两个卷，记录原镜像 ID，停掉旧容器后用同一对卷和同一网络创建新版容器。不要并行启动两个调度器共享卷，不要删除卷；异常时先恢复同一时点的完整备份。

**身份与兼容**：单容器在空配置卷的 `identity/` 下原子生成两套独立 CA 信任链，目录 0700、文件 0600，运行 UID 10001。客户端 CA 私钥不落盘；调度器客户端身份、节点签发私钥、`app.ini`（含密钥和数据库凭据）必须一起备份。根证书与客户端证书有效期 10 年，不自动续签；到期前规划整套换证与节点重新签发。缺失、损坏、过期或只读时启动失败，切勿删除配置强制重置。旧版未含自动身份的非空卷不要直接启用自动模式；保留原外部证书配置或显式 `-e GOCRON_DOCKER_AUTO_TLS=0` 沿用旧模式。Compose 已提供完整外部证书时不覆盖。构建优先使用内存挂载的临时目录，否则使用 `/dev/shm`；不要使用 `--ipc=host`。标准 Docker 默认 64 MiB 已验证，受限环境空间不足可加 `--shm-size=256m`。

**镜像发布**：`latest` 和 `v1.5.1` 已验证匿名拉取。生产建议固定版本或 digest。若无法访问 GHCR，从 [正式版](https://github.com/xiaojinglong/gocron-upgarde/releases/tag/v1.5.1) 下载离线镜像与 SHA256SUMS，校验后执行 `docker load -i gocron-full-v1.5.1-linux-amd64.docker.tar.gz`，将上面命令最后的镜像名替换为 `gocron-run:v1.5.1`。同页 `alpine-sources.tar.gz` 提供对应 Alpine 源码、补丁和构建说明。见[验收及发布检查](docker-run-verification.md)。

## Compose 整套安装（备用）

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
