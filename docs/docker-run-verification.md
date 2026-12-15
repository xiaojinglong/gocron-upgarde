# 单容器完整版：验收与上线边界

**v1.5.1 正式版**：[GitHub Release](https://github.com/xiaojinglong/gocron-upgarde/releases/tag/v1.5.1) · [远端验证](https://github.com/xiaojinglong/gocron-upgarde/actions/runs/49482088095)。正式构建复验三组数据库与签名节点，已手动推送同一受测镜像。匿名拉取 `latest` 和 `v1.5.1` 并启动安装页通过，发布时两者的 GHCR digest 均为 `sha256:bb6079b7a1b1154c558404da28197da525982e38c947f06445c763d4f6998528`。Release 随附 18 个 Alpine 包对应的 11 组源码和构建材料。以下为发布前验证记录。

2026-12-15，Docker Desktop Linux AMD64，Docker 29.8.0。工作树构建的本地镜像 `gocron-run:final`，ID `sha256:27eec201fdfd84b93929ae9aeca1c83982135f2b40ca4433b9e15a793ed3ee37`。不是远端仓库 digest。完整启动方式见 [Docker 安装](install-docker.md)。

## 实测

- 原样运行 README 单行命令：仅两个持久卷，默认网络，容器 UID 10001，回环端口 5920，健康状态 healthy，首次 API 返回未安装，首页引用静态资源。镜像配置目录初始为空，无预置私钥。
- 三个全新数据库分别验证首次安装、9 张表、管理员密码摘要、验证码 PNG、前端 JS/CSS 和署名文件。每组插入一条隔离 HTTP 测试任务，分别重启和删容器复用卷，核对新成功日志、管理员、配置及六个凭据文件逐字节不变。MySQL 5.7.44（默认 latin1，建表 utf8mb4）日志 ID 1/2，MySQL 8.4.13 为 2/4，PostgreSQL 16.16 为 1/2。
- 逐库破坏签发私钥后启动失败，不重签，检查调度器日志没有测试口令、配置密钥及私钥片段。只读配置卷、缺失私钥另做容器实测。Go 测试覆盖错误 PEM 类型和头、错误 CA、过期、权限、软链接、外部配置不完整、原生模式不生成等。
- 隔离测试衍生镜像只为本机执行节点添加 Bash 及测试程序。真实安装后通过进程内管理员测试上下文调用下载处理器，不对真实实例登录或绕过验证码。普通 /tmp、默认 64 MiB /dev/shm、无外网，生成 AMD64/ARM64 ELF 和 ZIP，AMD64 单文件及 ZIP 均以非 root 启动。等待实际防重放窗口后，生产签名 mTLS echo 成功；验证过渡截止为一小时，旧节点可用、提前结束后拒绝、新程序可用、立即替换后上一代拒绝、最终程序可用。最终节点用例 192.18 秒。ARM64 仅校验 ELF，不代表 ARM 实机运行。没有等待整整一小时。
- 外部 Compose 在独立项目回归：不写自动身份，复用挂载证书；首轮和重启后均确认签名 echo 成功。启动保护期内的早期请求按预期被拒绝。Go 测试及 vet 通过。导出 Docker 镜像压缩包并实际 `docker load`，ID 一致，重新通过 MySQL 5.7 安装、重启和重建测试。

## 复验命令

```sh
docker build --target scheduler -t gocron-run:verify .
for db in mysql57 mysql84 postgres; do python3 scripts/test-docker-run.py --db "$db" || exit 1; done
python3 scripts/test-docker-node.py
```

需要本机 Linux AMD64 Docker、Python 3.9+，可拉取测试数据库与 Alpine。测试使用独立容器、临时卷和测试凭据。真实浏览器人工验证码登录、生产防火墙、长期证书续期及公有仓库匿名拉取不在本地测试结论内。

## 发布门禁

[GitHub Actions](../.github/workflows/docker.yml) 已用 actionlint 1.7.9 静态校验。手动触发只验证，不推镜像。发布前将工作流合入默认分支，在 `ghcr-release` 环境配置人工审批，核查本次发行内容，审核通过后才把 `GOCRON_DISTRIBUTION_REVIEWED` 设为精确的发布提交 SHA。仅指定仓库正式发布数字版本 Release 且审核 SHA 匹配时，测试通过后才推版本标签及 latest。不要为旧版补发而覆盖当前 latest。

现有 [依赖说明](../THIRD_PARTY_NOTICES.md) 不是完整镜像 SBOM。发行时须按实际构建结果核对 Alpine 基础层（含 BusyBox、apk-tools 等 GPL 组件）、CA 证书、Go 工具链和模块缓存，保留相应许可，并为要求提供对应源码的组件准备精确版本的源码、补丁、构建说明和可用的获取方式。不得仅凭应用 MIT 授权把镜像公开。仓库有 Actions 权限不代表包已经可匿名读取。首次发布后检查包可见性，再从未登录环境拉取、核对镜像 digest 并重复安装测试，之后才能对外标注公开命令可用。
