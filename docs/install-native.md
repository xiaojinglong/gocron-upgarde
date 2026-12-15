# GoCron：Release 与源码安装

本说明对应当前重构版，以下以 Linux AMD64 为例。调度器自带前端，数据库需另行准备；只跑 HTTP 任务时无需执行节点。**需要解压后直接在后台生成节点程序时，请使用[完整原生包安装指南](install-native-full.md)**。下面的 v1.5.3 轻量包不含节点编译工具链，不要将两个包混用。

## 1. 准备数据库

准备 MySQL 5.7.44 / 8.4 或 PostgreSQL 16 服务。新安装建议使用独立空库与专用账号。数据库管理员先创建库并授予该库的建表、索引、结构升级和读写权限。MySQL 示例：

```sql
CREATE DATABASE gocron CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
```

如果数据库已存在，请勿重复创建。已有业务表时可选未使用的表前缀；已有 GoCron 数据应做升级，不能以新装方式覆盖。

## 2A. Release 压缩包

从本项目维护者发布的同一批产物获取 `gocron-v1.5.3-linux-amd64.tar.gz` 及 `SHA256SUMS`，需要 Shell 时再取 `gocron-node-v1.5.3-linux-amd64.tar.gz`。不是上游仓库的同名包。解压前先用可信渠道发布的校验值核对下载文件。将运行目录交给专用非 root 账户，以下操作用该账户执行。

```sh
sha256sum -c --ignore-missing SHA256SUMS
tar -xzf gocron-v1.5.3-linux-amd64.tar.gz
cd gocron-linux-amd64
./gocron --version
./gocron web --host 127.0.0.1 -p 5920
```

运行中的终端需保持打开。默认目录应能写入 `conf/`、`log/`。已有系统升级时，不要用空 `conf/` 覆盖旧配置。Windows AMD64 使用 ZIP，解压后在 PowerShell 运行 `./gocron.exe web --host 127.0.0.1 -p 5920`，用 `Get-FileHash -Algorithm SHA256` 核对压缩包。Windows 和 macOS 不属于本次 Linux 实机验证范围。

## 2B. 从源码安装

获取本重构仓库源码（不能用上游旧版的 `go get` 命令）。在项目根目录检查 Go 1.27、Node.js 24、npm、GNU Make、Git 和 Bash。Linux 建议使用非 root 用户并确保源码目录可写，首次构建需访问 Go 和 npm 依赖源。

```sh
go version
node --version
npm --version
make source
make test
cd bin
./gocron web --host 127.0.0.1 -p 5920
```

`make source` 会执行锁定的 `npm ci`、Vite 前端构建、静态文件嵌入、编译调度器和节点。若只修改 Go 代码且已有当前版本嵌入资源，也可以使用 `go build -mod=readonly -o bin/gocron ./cmd/gocron`，它不会重建前端。不要让两种安装方式同时指向同一套启用任务。

## 3. 首次配置和使用

1. 访问 `http://127.0.0.1:5920/`。若安装在远端，保持回环监听，通过 `ssh -L 5920:127.0.0.1:5920 user@server` 转发到本机，不要把未初始化的后台直接暴露到公网。
2. 选择数据库类型、填写**从调度器可达**的地址、端口、用户名、密码、库名和可选表前缀（例如 `gc_`）。MySQL 默认 3306，PostgreSQL 默认 5432。创建自己的管理员账号、密码和邮箱，点击「安装」。
3. 访问 `/api/install/status`，确认 JSON 的 `code` 为 0、`data` 为 true。使用刚创建的管理员账号、密码与六位验证码登录，进入仪表盘。
4. 创建 HTTP GET 主任务，测试地址 `http://127.0.0.1:5920/api/install/status`，周期 `0 */5 * * * *`。先手动运行一次，查看日志是否成功并包含 `data:true` 对应的 JSON；启用后确认定时触发，再停用测试任务。若调整了 Web 端口，测试 URL 也要一起调整。
5. 重启时在原运行目录使用相同启动命令，保留原配置和数据库。调度器启动时会等待数据库，若重复出现安装页，先检查配置位置、权限和数据库连接，不要删库。查看 `log/cron.log` 诊断启动或调度故障。建议由系统服务管理进程生命周期，确保工作目录、账号与数据目录固定。
6. 生成的节点程序会加密保存在 `conf/node-programs/`（元数据在数据库 `host_program` 表），可在「任务节点 → 程序记录」再次下载。备份配置时要连同该目录和 `app.ini` 中的 `auth_secret` 一起保存；缺失或更换 `auth_secret` 会导致已保存程序无法解密。可用绝对路径环境变量 `GOCRON_NODE_PROGRAM_DIR` 覆盖默认目录并做好权限控制。

## 4. 可选：通用节点（Shell）

Release 用户解压节点包并进入 `gocron-node-linux-amd64/`；源码用户使用 `bin/gocron-node`。**通用节点没有内置身份**。单机开发可在「任务节点 → 新增节点 → 手动配置」中填 `127.0.0.1`、`5921`，保存返回的节点 ID，将一次性 Key 写入仅节点用户可读的 `signing-key`。不要把 Key 放进命令行、聊天记录或版本库。用实际节点 ID 替换下例中的 `1`：

```sh
chmod 600 ./signing-key
export GOCRON_NODE_ID=1
export GOCRON_NODE_KEY_FILE="$PWD/signing-key"
./gocron-node -s 127.0.0.1:5921 -allow-insecure
```

上述无 TLS 方式只支持同机回环开发，签名仍然强制。Linux Shell 节点需要 `/bin/bash`。跨机请配置双向 TLS，调度器设置 `GOCRON_RPC_TLS_DIR` 指向含 `ca.pem`、`cert.pem`、`key.pem` 的调度器凭据目录后重启；节点用自己的证书、私钥和验证调度器的 CA：

```sh
./gocron-node -s 0.0.0.0:5921 -enable-tls -ca-file ca.pem -cert-file cert.pem -key-file key.pem
```

防火墙仅放行调度器，证书 SAN 须匹配后台登记地址。等待 60 秒再点「测试连接」。需要持久化在线轮换时，在首次启用 TLS 节点前设置 `GOCRON_NODE_ROTATION_STATE_FILE` 指向私有、持久目录内的绝对文件路径。后台动态编译单文件和 ZIP 还需专门构建器、源码、Go 工具链、tmpfs 和签发 CA；**普通 Release 与 `make source` 不自动配置此功能**。需要在后台生成节点程序时，推荐[Docker 单机安装](install-docker.md)。

## 5. 维护者构建 Release

```sh
make release VERSION=v1.5
# 已生成嵌入资源时，可一次构建其他平台；Windows 目标还需 zip
bash package.sh -p 'linux windows' -a amd64 -v v1.5
```

产物在 `release/`，每轮生成的 `SHA256SUMS` 只列出该轮文件。在同一批次生成要发布的全部目标，并在公开发布前复核校验值、源码版本和许可证。版本号兼用于历史数据库升级判断，不能随意使用日期、任意标签或不兼容的版本。需要保留本项目 MIT、NOTICE 和第三方许可。发布包中 `./gocron --licenses` 和 `./gocron-node --licenses` 可查看内嵌的声明。
