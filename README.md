# GoCron · 集中式定时任务管理

**本项目基于 [ouqiang/gocron](https://github.com/ouqiang/gocron) 重构升级，是独立维护的衍生版本，不代表上游官方发行版。** 上游源码来源：`github.com/ouqiang/gocron`。保留原作者 `Copyright (c) 2017 qiang.ou` 与原始 [MIT 许可证](LICENSE)。

[来源与署名](NOTICE) · [功能、架构和数据库变更](docs/changes.md) · [第三方依赖许可及发布说明](THIRD_PARTY_NOTICES.md)

GoCron 由 **调度器 `gocron`** 和 **执行节点 `gocron-node`** 组成。HTTP 任务由调度器执行；Shell 任务通过 gRPC 发送到指定节点，节点用自己的系统账号执行并回报结果。后台支持任务、日志、用户、操作审计、运行趋势和通知管理。

![本机实拍 GoCron 登录页](assets/screenshots/login.png)

> 截图来自实际运行的 GoCron 本机实例，未使用模拟页面或填写账号凭据。另见[移动端实拍](assets/screenshots/login-mobile.png)。

## 一、安装：推荐 Docker 单机部署

在一台 Linux AMD64 主机上运行一个调度器容器，连接已有的 MySQL 或 PostgreSQL。镜像自带管理页面和 Linux 节点编译器；不附带数据库，也没有默认管理员密码。

```sh
docker run -d --name gocron --restart unless-stopped -p 127.0.0.1:5920:5920 -v gocron-conf:/app/conf -v gocron-log:/app/log ghcr.io/xiaojinglong/gocron-upgarde:v1.5.3
```

打开 [本机安装页](http://127.0.0.1:5920/)，填写**从容器可达**的数据库地址，创建自己的管理员账号。远程安装请通过 SSH 转发访问，不要公开未初始化的后台。安装后访问 `/api/install/status`，确认 `data` 为 `true`。日常重启只需 `docker restart gocron`，保留配置和日志卷。

- **[Docker 单机部署手册](docs/install-docker.md)**：数据库在宿主机或其他容器时如何连接、离线导入、首次登录、任务验证、日志、升级和回退。
- [Linux AMD64 完整原生包](docs/install-native-full.md)：不使用 Docker，也不在服务器上安装 Go；解压后启动调度器，在后台离线生成节点程序。
- [轻量压缩包或源码构建](docs/install-native.md)：不需要包内编译器或需要二次开发时使用。
- [发行物及校验文件](https://github.com/xiaojinglong/gocron-upgarde/releases/tag/v1.5.3) · [单机容器验收记录](docs/docker-run-verification.md)。
- [v1.5.3-stable 上线验收记录](docs/v1.5.3-stable-verification.md)：固定镜像、停机边界、备份恢复、权限与通知渠道检查。

### 接入 MySQL 5.7

已用 MySQL 5.7.44 验证。使用已有 MySQL 服务时，建议先创建独立空库，并用专用账号在安装页连接；不要用旧实例的表前缀重新安装。新建的 GoCron 表和 MySQL 连接使用 `utf8mb4`，即使库默认是 `latin1` 也不必修改其他业务表。

```sql
CREATE DATABASE gocron CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
```

已有表不会自动转码。请先检查 `information_schema.columns` 的 `CHARACTER_SET_NAME`，旧表含 `latin1` 或 `utf8` 时应先备份，在副本上验证转码。**不要让 MySQL 5.7 直接挂载 8.4 数据卷。** 详见 [MySQL 5.7 使用与验证](docs/mysql57.md)。

## 二、创建并验证任务

1. 在「任务管理 → 新增任务」填写名称和执行周期。主任务采用**六字段 Cron**，首位为秒，例如 `0 */5 * * * *` 表示每 5 分钟整秒执行。
2. 选择执行方式：
   - **HTTP**：调度器访问目标 URL，不经过节点。首次验证可以填调度器容器内的 `http://127.0.0.1:5920/api/install/status`。
   - **Shell**：选择节点并填写命令；首次验证可在隔离环境运行 `echo gocron-ok`。命令使用节点进程的权限及工作环境，不是调度器的权限。
3. 开启「记录执行日志」时，可从任务日志核对状态、耗时与结果。关闭后，手动、定时和依赖执行不新增任务日志，不计入执行统计，也无法从日志页停止该次 Shell 任务。历史记录和操作审计保留，已配置的通知仍发送但不含输出。
4. 备份、写入、删除等有副作用的任务应先验证幂等性，再启用重试。调度器不会自动重放结果不明的旧运行记录。

## 三、部署外部节点

以下下载功能在 Docker 单机完整版中可用。原生安装可另行配置离线构建器和签发材料，或使用[手动配置的通用节点](docs/install-native.md)。

1. 从「任务节点 → 新增节点」填写调度器可访问的主机名或 IP、别名和端口（默认 `5921`）。填入的地址需要与节点 TLS 证书匹配。
2. 选择单文件 Linux AMD64 或 ARM64，下载该节点专用程序。在目标机以低权限用户运行 `chmod 700 ./gocron-node` 和 `./gocron-node`，无需外置证书、配置或状态文件。也可选择兼容 ZIP。程序及包均包含节点身份，**不可公开共享，也不要装到另一台机器**。
3. 配置防火墙仅接受调度器来源；待节点就绪后在后台测试连接，再选择该节点执行任务。
4. 已有节点统一点击「重新生成节点程序」。普通节点保留原 ID 和任务绑定并转为单文件节点；已签发且无待续轮换时默认保留 60 分钟宽限，也可立即失效。首次签发不需要宽限，旧轮换未完成时须确认立即废止旧密钥与待轮换密钥。每次生成（含新增节点时下载）都会在「程序记录」中保留，可再次下载；操作审计和日志会记录生成、替换和下载动作。详见[节点签名与换钥说明](docs/node-request-signing.md)。

## 四、开发与验证

源码构建需要 Go 1.27、Node.js 24 和 npm：

```text
make install-vue
make
make test
```

在 `web/vue` 目录运行 `npm ci`、`npm test` 和 `npm run test:browser`。浏览器测试需要安装 Chromium，或通过 `GOCRON_BROWSER_PATH` 指定可执行文件。

`make run` 只启动监听回环地址的开发调度器，不启动或终止任何执行节点。需要验证 Shell 派单时，请另行启动配置好身份的执行节点。

- [部署、生产验收和回滚检查](docs/production-verification.md)
- [详细部署、升级与回滚手册](docs/deployment-runbook.md)
- [仪表盘统计口径](docs/dashboard-trend.md)
- [120 个任务的调度验证与复现步骤](docs/cron-load-validation.md)
- [Kubernetes 部署](k8s-deploy/README.md)

## 五、生产上线前

GoCron 目前以单活动调度器运行为主，不等于多副本高可用。上线前应在目标环境验证管理员登录、真实 HTTP 和 Shell 派单、网络隔离、通知投递、证书和密钥轮换、备份恢复与回滚。仅让可信管理员管理 Shell 任务；不要给执行节点 root、Docker Socket 或非必要的宿主机权限。数据库恢复时会重新取得调度租约；不会为了补跑而盲目重复外部操作。

[许可证](LICENSE)
