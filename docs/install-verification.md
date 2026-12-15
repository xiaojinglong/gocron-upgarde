# 三种安装方式验收记录

对照[上游安装说明](https://github.com/ouqiang/gocron/blob/960fc988b11ab32a121e4448f600c5ea089962b4/README.md)，验证本重构版的三个独立入口。以下为 2026-12-15 本地工作树测试，不表示已向 GitHub Releases 或镜像仓库上传。

| 方式 | 环境和操作 | 验收结果 |
| --- | --- | --- |
| [Release](install-native.md) | `make release VERSION=v1.5`，校验 SHA-256，解压两个 Linux AMD64 包。Alpine 3.24 非 root，无 Go、Node.js、npm。独立 MySQL 5.7.44。 | 安装状态 false → true；9 张 utf8mb4 表，1 个启用且密码已散列的管理员，配置、版本及安装锁落盘。两次重启后分别收到新的 HTTP 成功日志。 |
| [源码](install-native.md) | 在干净的 Linux AMD64 构建目录使用 Go 1.27.5、Node.js 26.15.0、npm 12.2.3，运行 `make source`、`make test`。仅将编译结果交给不含编译器的独立 Alpine 运行容器，用另一套空白 MySQL 5.7.44。 | Go 测试通过；安装、9 张表、管理员、配置、两次重启和真实定时 HTTP 响应均通过。 |
| [Docker](install-docker.md) | Windows Git Bash + Docker Desktop Linux 容器，Compose v5.5.1。独立项目、镜像、目录、端口和卷，内置 MySQL 8.4。首次运行 `bash scripts/docker-up.sh`，移除容器但保留卷后重新运行。 | 三个容器健康；安装状态、9 张表、管理员、注册节点和定时任务保留；HTTP 探针成功。节点启动前 60 秒签名请求可能暂时失败；等待保护期后验证双向 TLS 签名 `echo`。 |

## 验收边界

- 原生两组从正式安装表单接口提交参数；检查首页及其引用的 JS/CSS 非空、版权声明、验证码 PNG、管理员散列和启动状态。通用节点以随机测试身份在回环地址 5921 监听，未在这两组进行远端 Shell 派单。重复本地节点初始化会拒绝改写已注册身份。
- 在临时数据库写入无副作用的 HTTP 测试任务，由调度器实际执行，检查每次重启后新增的成功日志及安装状态响应。没有操作业务库、绕过验证码或自动登录真实账号。实际管理员登录、跨平台及目标网络仍需按部署环境验收。
- 普通 Release 不自带 Go 编译环境；只在需要在线构建专用节点时使用完整部署。Windows / macOS 原生包不在本轮 Linux AMD64 安装结论中。

## 复验

在 Linux AMD64 源码根目录执行 `make source` 和 `make release VERSION=v1.5`。维护者在 Windows Docker Desktop 测试机将 Linux 产物放入仓库 `release/`，将源码编译出的两个 Linux 程序放入 `.local/install-source/bin/`，然后运行：

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File scripts/verify-install.ps1 -Mode Release
powershell.exe -NoProfile -ExecutionPolicy Bypass -File scripts/verify-install.ps1 -Mode Source
```

脚本分别创建临时隔离网络、空库和非 root 容器，退出时仅移除本次创建的资源。Docker 复验使用[独立项目和状态目录](install-docker.md)；在新建的实例中自行登录，添加无副作用的 HTTP 和 Shell 任务，确认运行结果，再重建容器验证持久化。不要在已有业务项目中清空卷。
