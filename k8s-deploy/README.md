# Kubernetes 部署说明

本机默认采用根目录的 Compose；此目录是 Kubernetes 部署模板，不是已安装的集群服务。

1. 以仓库根目录为构建上下文，使用 `--target scheduler` 和 `--target node` 构建两个镜像；推送到集群可访问的仓库，并在模板中替换镜像引用（节点的初始化容器和主容器使用同一镜像），推荐使用实际产物的 digest。不要使用上游旧镜像。
2. 在同一 namespace 准备 `gocron-scheduler-tls`、`gocron-node-tls` 两个 Secret，各含 `ca.pem`、`cert.pem`、`key.pem`。节点证书 SAN 必须匹配调度器配置的节点 DNS 名（如 `gocron-agent`）；调度器证书须允许客户端认证，节点证书须允许服务端认证。
3. 若使用示例 MySQL，先预置 `gocron-mysql` Secret，键为 `root-password` 和 `password`。也可使用外部 MySQL 或 PostgreSQL，省略示例 MySQL 清单。调度器配置及节点轮换状态均使用 PVC，需有支持 `fsGroup` 的默认 StorageClass，或在清单中指定合适的 StorageClass。
4. 先部署数据库（如适用）和调度器，以 `kubectl port-forward service/gocron 15920:5920` 从本机完成初始化。保留 **一个** 调度器副本。Database lease 是单活动实例保护，不是 HA 或自动补跑机制。
5. 管理员在主机管理中登记 `gocron-agent:5921`，保存新主机返回的正整数节点 ID 和命令签名密钥。将它们分别写入仅管理员可读的临时文件 `signing-node-id` 和 `signing-key`，再在同一 namespace 创建 Secret：`kubectl create secret generic gocron-node-signing --from-file=signing-node-id --from-file=signing-key`。按组织的凭据管理流程保管并清理临时文件；不要将密码和私钥提交进仓库。不要使用仅为 Compose 提供的 `provision-local-node` 命令，它固定登记 `node` 而非 `gocron-agent`。
6. 配置好 Secret 后再部署节点，使用主机管理的连通性测试，最后运行一条无副作用的测试任务以验证命令签名。`gocron-agent-state` PVC 保存在线密钥轮换状态；不要为了重启节点删除 PVC，也不要扩大这一节点身份的副本数。若 PVC 丢失，应重新配对该节点，而不是假定旧引导密钥仍有效。滚动变更以 `Recreate` 避免新旧 Pod 同时使用同一状态，变更期间节点会短暂不可用。
7. `gocron-agent-ingress` NetworkPolicy 需要支持 NetworkPolicy 的 CNI；节点仅用于可信调度器发来的任务。不使用 host PID、host 网络或 hostPath。

可使用 `kubeconform -strict -summary -kubernetes-version 1.31.0 k8s-deploy` 校验清单。Schema 校验不验证镜像仓库访问、PVC 权限、Secret 内容或 CNI 行为，需在目标集群的隔离测试环境中另行确认。
