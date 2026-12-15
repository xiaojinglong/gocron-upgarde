# 安装方式验收记录

[Docker 单机安装](install-docker.md)运行一个调度器容器，连接已有数据库；环境、版本与实测结果见[单容器验收记录](docker-run-verification.md)。下表是 2026-12-15 对照[上游安装说明](https://github.com/ouqiang/gocron/blob/960fc988b11ab32a121e4448f600c5ea089962b4/README.md)所做的本地工作树测试，不表示已发布这些构建产物。

| 方式 | 环境和操作 | 验收结果 |
| --- | --- | --- |
| [Release](install-native.md) | `make release VERSION=v1.5`，校验 SHA-256，解压两个 Linux AMD64 包。Alpine 3.24 非 root，无 Go、Node.js、npm。独立 MySQL 5.7.44。 | 安装状态 false → true；9 张 utf8mb4 表，1 个启用且密码已散列的管理员，配置、版本及安装锁落盘。两次重启后分别收到新的 HTTP 成功日志。 |
| [源码](install-native.md) | 在干净的 Linux AMD64 构建目录使用 Go 1.27.5、Node.js 26.15.0、npm 12.2.3，运行 `make source`、`make test`。仅将编译结果交给不含编译器的独立 Alpine 运行容器，用另一套空白 MySQL 5.7.44。 | Go 测试通过；安装、9 张表、管理员、配置、两次重启和真实定时 HTTP 响应均通过。 |
| 历史多容器测试环境（非单容器验收） | Windows Docker Desktop，调度器、节点及 MySQL 8.4 各自运行；重建时保留卷。 | 三个容器健康；安装状态、9 张表、管理员、注册节点和定时任务保留；HTTP 探针成功；节点启动保护期后双向 TLS 签名 `echo` 成功。 |

## 验收边界

- 原生两组从正式安装表单接口提交参数；检查首页及其引用的 JS/CSS 非空、版权声明、验证码 PNG、管理员散列和启动状态。通用节点以随机测试身份在回环地址 5921 监听，未在这两组进行远端 Shell 派单。重复本地节点初始化会拒绝改写已注册身份。
- 在临时数据库写入无副作用的 HTTP 测试任务，由调度器实际执行，检查每次重启后新增的成功日志及安装状态响应。没有操作业务库、绕过验证码或自动登录真实账号。实际管理员登录、跨平台及目标网络仍需按部署环境验收。
- 普通 Release 不自带 Go 编译环境；需要在后台构建专属节点时可使用 Docker 单机调度器镜像。Windows / macOS 原生包不在本轮 Linux AMD64 安装结论中。

## 复验

在 Linux AMD64 源码根目录执行 `make source` 和 `make release VERSION=v1.5`。维护者在 Windows Docker Desktop 测试机将 Linux 产物放入仓库 `release/`，将源码编译出的两个 Linux 程序放入 `.local/install-source/bin/`，然后运行：

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File scripts/verify-install.ps1 -Mode Release
powershell.exe -NoProfile -ExecutionPolicy Bypass -File scripts/verify-install.ps1 -Mode Source
```

脚本分别创建临时隔离网络、空库和非 root 容器，退出时仅移除本次创建的资源。Docker 单机复验见[单容器验收记录的复验命令](docker-run-verification.md#复验命令)，不要对业务库和业务卷运行隔离测试。
