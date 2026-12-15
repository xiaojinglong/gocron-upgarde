# GoCron · 集中式定时任务管理

**本项目基于 [ouqiang/gocron](https://github.com/ouqiang/gocron) 重构升级，是独立维护的衍生版本，不代表上游官方发行版。** 上游源码来源：`github.com/ouqiang/gocron`。保留原作者 `Copyright (c) 2017 qiang.ou` 与原始 [MIT 许可证](LICENSE)。

[来源与署名](NOTICE) · [功能、架构和数据库变更](docs/changes.md) · [第三方依赖许可及发布说明](THIRD_PARTY_NOTICES.md)

GoCron 由 **调度器 `gocron`** 和 **执行节点 `gocron-node`** 组成。HTTP 任务由调度器执行；Shell 任务通过 gRPC 发送到指定节点，节点用自己的系统账号执行并回报结果。后台支持任务、日志、用户、操作审计、运行趋势和通知管理。

![本机实拍 GoCron 登录页](assets/screenshots/login.png)

> 截图来自实际运行的 GoCron 本机实例，未使用模拟页面或填写账号凭据。另见[移动端实拍](assets/screenshots/login-mobile.png)。

## 一、安装：三种方式任选其一

**已有 MySQL 5.7？推荐单容器启动。** Linux AMD64 直接运行以下命令，首次自动拉取公开镜像。无需登录 GHCR、下载源码、安装 Compose 或手工生成证书。也可[下载 v1.5.2 离线镜像、原生安装包、校验文件及基础组件源码](https://github.com/xiaojinglong/gocron-upgarde/releases/tag/v1.5.2)。

```sh
docker run -d --name gocron --restart unless-stopped -p 127.0.0.1:5920:5920 -v gocron-conf:/app/conf -v gocron-log:/app/log ghcr.io/xiaojinglong/gocron-upgarde:latest
```

访问 [安装页面](http://127.0.0.1:5920/)，填写容器可达的数据库地址和管理员信息。日常执行 `docker restart gocron`。镜像首次启动自动建立节点信任链，支持后台下载 Linux 独立节点或 ZIP。详见 [单容器部署与升级](docs/install-docker.md) 和 [验收记录](docs/docker-run-verification.md)。

| 方式 | 适合场景 | 准备工作 | 初始访问地址 |
| --- | --- | --- | --- |
| [Release 压缩包](docs/install-native.md#2a-release-压缩包) | 服务器不装编译环境 | 下载本重构版调度器包、准备数据库 | `http://127.0.0.1:5920/` |
| [源码构建](docs/install-native.md#2b-从源码安装) | 需要二次开发、自行打包 | Go 1.27、Node.js ≥ 24、npm、GNU Make、Bash | `http://127.0.0.1:5920/` |
| [Docker](docs/install-docker.md) | 单容器接已有数据库；或 Compose 部署整套 | Docker；整套另需 Compose、OpenSSL | 单容器 5920 / Compose 15920 |

单容器、压缩包和源码方式都可指定已有数据库；完整 Compose 默认另建 MySQL 8.4。详见[原有安装实测及复验方法](docs/install-verification.md)。

### 方式一：Release 解压运行

以 Linux AMD64 为例，下载本项目同一批的 `gocron-v1.5.2-linux-amd64.tar.gz` 和 `SHA256SUMS`，不要使用上游旧包替代。先准备独立 MySQL 或 PostgreSQL 库，再用非 root 账号执行：

```sh
sha256sum --check --ignore-missing SHA256SUMS
tar -xzf gocron-v1.5.2-linux-amd64.tar.gz
cd gocron-linux-amd64
./gocron web --host 127.0.0.1 -p 5920
```

### 方式二：源码构建

下载本重构版源码，在项目根目录执行。`make source` 安装锁定的前端依赖、重建并嵌入管理页面，编译调度器和通用节点。

```sh
make source
cd bin
./gocron web --host 127.0.0.1 -p 5920
```

**上述两种方式**：访问 `http://127.0.0.1:5920/`，填写连接信息、可选表前缀和管理员账号，安装成功后用自己设置的密码登录。只使用 HTTP 任务时不需要节点。运行 Shell 任务需另行部署通用节点并配置身份；[完整安装、节点配置和验证步骤](docs/install-native.md)。原生方式默认不包含后台动态编译环境。维护者可用 `make release VERSION=v1.5` 生成当前平台的调度器包、通用节点包及校验文件，输出到 `release/`。

### 方式三：Docker（单容器见上；以下仅用于 Compose 整套部署）

Linux / macOS 在仓库根目录执行 `bash scripts/docker-up.sh`，操作细节见 [Docker 安装手册](docs/install-docker.md)。Windows 使用下面的 PowerShell 入口。

#### Windows + Docker Desktop

1. 启动 Docker Desktop 并切换到 Linux 容器；确认 `docker compose version` 正常。脚本需要 OpenSSL，可使用 Git for Windows 自带的版本。
2. 在项目根目录执行：

   ```powershell
   powershell.exe -NoProfile -ExecutionPolicy Bypass -File scripts/local-up.ps1
   ```

   脚本用当前代码构建镜像，初始化 MySQL，并为本机节点设置双向 TLS 和签名身份。数据库和执行节点不公开宿主机端口，Web 只监听 `127.0.0.1:15920`。
3. 打开 [本机控制台](http://127.0.0.1:15920/)，用户名为 `admin`，初始密码见 `.local/admin-password.txt`。登录时输入图中的六位数字；点击图片可刷新。管理员默认进入仪表盘。
4. 登录后进入「任务节点」，选择名为 `node` 的本机节点，点击「测试连接」。节点刚启动时有 60 秒的防重放等待窗口，过后再测试。

日常重启不需要删除数据库，也不需要重新安装。在项目根目录使用以下两个命令之一：

```powershell
# 默认只重启调度器，不重启正在运行的数据库和节点
powershell.exe -NoProfile -ExecutionPolicy Bypass -File scripts/local-restart.ps1
# 需要整套重启时（包括数据库、节点）
powershell.exe -NoProfile -ExecutionPolicy Bypass -File scripts/local-restart.ps1 -All
```

重启脚本只操作已存在的容器，不重建、不删除卷、不执行安装；如果缺少容器或原配置会提示检查。重启会中断在途工作，请选择合适的维护窗口。完整重启后节点要等待 60 秒才能接收命令。

检查、停止及恢复：

```powershell
docker compose --env-file .local/compose.env ps
powershell.exe -NoProfile -ExecutionPolicy Bypass -File scripts/local-check.ps1 -PublicOnly
docker compose --env-file .local/compose.env stop
docker compose --env-file .local/compose.env up -d --wait
```

`down -v` 是删除容器和项目数据卷的清空操作，不是重启。`.local/` 包含数据库连接凭据、证书和节点初始身份；数据库、调度器配置和节点换钥状态各自存放在 Docker 卷中。请同时备份这些内容，勿将秘密发布到仓库。若启动后出现安装页面，请勿提交安装或删除数据库，先检查原项目目录、卷和备份。

### 接入 MySQL 5.7

已用 MySQL 5.7.44 验证。使用已有 MySQL 服务时，建议先创建独立空库，并用专用账号在安装页连接；不要用旧实例的表前缀重新安装。新建的 GoCron 表和 MySQL 连接使用 `utf8mb4`，即使库默认是 `latin1` 也不必修改其他业务表。

```sql
CREATE DATABASE gocron CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
```

已有表不会自动转码。请先检查 `information_schema.columns` 的 `CHARACTER_SET_NAME`，旧表含 `latin1` 或 `utf8` 时应先备份，在副本上验证转码。**已有 Compose 仍用 MySQL 8.4，不要让 MySQL 5.7 直接挂载 8.4 数据卷。** 详见 [MySQL 5.7 使用与验证](docs/mysql57.md)。

## 二、创建并验证任务

1. 在「任务管理 → 新增任务」填写名称和执行周期。主任务采用**六字段 Cron**，首位为秒，例如 `0 */5 * * * *` 表示每 5 分钟整秒执行。
2. 选择执行方式：
   - **HTTP**：调度器访问目标 URL，不经过节点。首次验证可以填在 Compose 内部可访问的 `http://scheduler:5920/api/install/status`。
   - **Shell**：选择节点并填写命令；首次验证可在隔离环境运行 `echo gocron-ok`。命令使用节点进程的权限及工作环境，不是调度器的权限。
3. 开启「记录执行日志」时，可从任务日志核对状态、耗时与结果。关闭后，手动、定时和依赖执行不新增任务日志，不计入执行统计，也无法从日志页停止该次 Shell 任务。历史记录和操作审计保留，已配置的通知仍发送但不含输出。
4. 备份、写入、删除等有副作用的任务应先验证幂等性，再启用重试。调度器不会自动重放结果不明的旧运行记录。

## 三、部署外部节点

以下下载功能在单容器完整版和 Compose 中均可用。原生安装可另行配置离线构建器和签发材料，或使用[手动配置的通用节点](docs/install-native.md)。

1. 从「任务节点 → 新增节点」填写调度器可访问的主机名或 IP、别名和端口（默认 `5921`）。填入的地址需要与节点 TLS 证书匹配。
2. 选择单文件 Linux AMD64 或 ARM64，下载该节点专用程序。在目标机以低权限用户运行 `chmod 700 ./gocron-node` 和 `./gocron-node`，无需外置证书、配置或状态文件。也可选择兼容 ZIP。程序及包均包含节点身份，**不可公开共享，也不要装到另一台机器**。
3. 配置防火墙仅接受调度器来源；待节点就绪后在后台测试连接，再选择该节点执行任务。
4. 已有节点统一点击「重新生成节点程序」。普通节点保留原 ID 和任务绑定并转为单文件节点；已签发且无待续轮换时默认保留 60 分钟宽限，也可立即失效。首次签发不需要宽限，旧轮换未完成时须确认立即废止旧密钥与待轮换密钥。详见[节点签名与换钥说明](docs/node-request-signing.md)。

## 四、开发与验证

源码构建需要 Go 1.27、Node.js 24 和 npm：

```text
make install-vue
make
make test
```

在 `web/vue` 目录运行 `npm ci`、`npm test` 和 `npm run test:browser`。浏览器测试需要安装 Chromium，或通过 `GOCRON_BROWSER_PATH` 指定可执行文件。

`make run` 只启动监听回环地址的开发调度器，不启动或终止任何执行节点。需要验证 Shell 派单时，请使用上面的 Compose 或另行启动配置好身份的节点。

- [部署、生产验收和回滚检查](docs/production-verification.md)
- [详细部署、升级与回滚手册](docs/deployment-runbook.md)
- [仪表盘统计口径](docs/dashboard-trend.md)
- [120 个任务的调度验证与复现步骤](docs/cron-load-validation.md)
- [Kubernetes 部署](k8s-deploy/README.md)

## 五、生产上线前

GoCron 目前以单活动调度器运行为主，不等于多副本高可用。上线前应在目标环境验证管理员登录、真实 HTTP 和 Shell 派单、网络隔离、通知投递、证书和密钥轮换、备份恢复与回滚。仅让可信管理员管理 Shell 任务；不要给执行节点 root、Docker Socket 或非必要的宿主机权限。数据库恢复时会重新取得调度租约；不会为了补跑而盲目重复外部操作。

[许可证](LICENSE)
