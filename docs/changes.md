# GoCron 升级变更与数据库迁移说明

**比较范围**：以本仓库 Git 提交 `960fc988b11ab32a121e4448f600c5ea089962b4`（简称 `960fc98`）为基线，对照当前源码树，包括新增但基线没有的源文件。本文描述可从实现核对的差异，不按作者或提交批次归属，也不代表与某个外部发行版的全部差异。程序中的版本字符串仍为 `1.5`，不能仅凭版本号判断是否已应用下列变化。

**升级前优先处理三件事**：备份数据库及配套配置、密钥和节点状态；安排调度端和节点协同切换，给旧节点签发身份；修改依赖旧登录流程或 MD5 签名的调用方。不要把重装当作升级，也不要让旧调度器和新调度器同时派发同一批任务。

## 1. 管理界面与日常操作

| 场景 | 当前行为与使用影响 |
| --- | --- |
| 登录与导航 | 控制台使用 Vue 3、Vue Router 的 Hash 路由。登录页增加图形验证码。根页面按角色跳转：管理员进入 `#/dashboard`，普通用户进入 `#/task`。普通用户可查看任务、执行日志、主机列表和修改本人密码，不能因此访问管理员统计或节点密钥操作。 |
| 管理员概览 | 展示未软删除任务的总数、启停数、昨日去重任务数及执行次数、含今天的七个自然日趋势、最近 10 条登录记录。成功、失败、运行中、取消、其他分开统计；同一任务多次运行计多次。按日志开始时间分日，清理历史日志会影响统计。 |
| 时间与刷新 | `GOCRON_DASHBOARD_TIMEZONE` 控制统计日界，默认 `Asia/Shanghai`；无效值或 `Local` 回退到默认时区。概览按日缓存 15 秒，不等同于实时监控，也不用于修改 Cron 的执行时区。 |
| 操作审计 | 管理员可追查用户、任务、日志、主机、通知设置及签名接口的指定操作。记录操作者、动作、目标、结果及时间，不复制请求体、响应体或附件。登录记录仍单独保存。审计结果表示该次接口操作是否成功，不表示任务最终成功或附件已妥善部署。 |
| 任务与日志 | 关闭执行日志后，手动、定时和依赖执行不新增日志行，也不计入日志统计；无法从日志页停止该次 Shell 任务。签名与通知使用独立的运行标识，通知中的输出留空。关键词仍按运行结果判断；不抹除原任务配置、历史日志和操作审计。 |
| 主机 | 支持手动配置、下载节点 ZIP、下载独立可执行文件。每次生成（新增、替换、重新生成）都会保留程序记录，管理员可在「程序记录」中再次下载当前或历史版本；操作审计及日志记录生成、替换、重新生成和再次下载。可查看密钥签发、轮换及过渡状态，而非从列表取回密钥。独立节点不可直接改地址或端口；普通节点轮换未完成时也不能改这两项。 |

## 2. 调度、执行和通知

### 调度与故障恢复

- 调度器用独立数据库会话申请独占锁：MySQL `GET_LOCK`、PostgreSQL `pg_try_advisory_lock`。锁范围区分数据库和任务表（含前缀）。启动时数据库暂不可达会退避重试；明确已有持锁者时启动失败。**没有新增租约表，也不是多活负载均衡。** 数据库代理必须保留会话语义。
- 运行中失锁会取消本轮调度，等待旧工作退出，再尝试取锁、重读任务和主机关联、重建定时器并恢复通知处理。恢复时把遗留的 `Running` 日志改为 `Cancel`，记录中断说明与结束时间，不自动重放。外部操作可能已经发生，补跑前应先查业务结果。
- `concurrency.queue` 读取默认值为 500；设 `N = max(1, 配置值)`，最多同时给 `N` 个任务分配执行许可，总接纳量为 `2N`（包含等待、运行及重试中的任务）。多节点并行尝试可共享同一任务的许可，`N` 不是连接数上限。禁止多实例的任务从入队起即排重；队满、停止或重复提交会拒绝。等待队列在内存中，停机时不持久化。
- 保存任务及主机关联使用事务。开启日志时，执行前先建运行日志，写入失败不继续派发；收尾只更新仍在运行的记录，结果和待发通知同事务提交。关闭日志时跳过建行和更新，只在需要通知时写发件箱。收尾成功后处理依赖任务。请求已接纳不等于已完成，不能据此承诺业务副作用恰好发生一次。

### 执行边界

- HTTP 任务支持随调度上下文取消；以 2xx 判为成功，执行层将非正或超过 300 秒的超时归为 300 秒。响应正文最多保留前 1 MiB，超出附截断标记，后续关键词可能无法匹配。
- RPC 客户端将非正或超过 86400 秒的超时归为 86400 秒，并对有效超时签名。执行日志中的停止操作按任务 ID 和运行日志 ID 匹配本进程登记的运行中 Shell 任务。返回成功表示已请求取消，不保证远端副作用被撤销。Unix 执行器按进程组取消，不能据此推断所有平台或脱离进程组的子进程都已退出。

### 通知改为持久化投递

邮件、Slack 和 Webhook 是已有渠道；变化在于按运行日志、渠道、目标写入发件箱，后台领取再发送。发送时读取当前渠道配置和模板，变更收件人或配置会影响积压消息。待发 JSON 可能含任务输出和备注，每个文本字段取至多 8 KiB 原文再附截断提示；不要把敏感信息写入任务名称或备注。

领取租期 90 秒，单次发送超时 30 秒。可重试错误按 5、10、20、40 秒退避，总计最多 5 次尝试；不可重试错误可直接进入 `dead`。`sent` 和 `dead` 清空正文，后台定期清理超过 30 天的这两类记录。发送成功但回写失败时有重复投递可能，唯一索引只约束入库，不能替代接收方去重。

## 3. 接口与安全兼容性

以下路径含对外前缀 `/api`。普通 JSON 接口还应检查业务 `code`，不能只看 HTTP 状态；节点下载成功返回二进制附件。

| 方法、路径 | 调用变化 |
| --- | --- |
| `GET /api/user/captcha` | 安装后登录前获取 `data.id`、`image`（PNG Data URL）、`expires_in`。挑战保存在进程内，单次使用，120 秒过期；失败后重新获取。 |
| `POST /api/user/login` | 连同 `username`、`password` 提交 `captcha_id`、`captcha_code`；验证码字段只从 POST 表单读取。后续会话仍用 `Auth-Token` 请求头。 |
| `GET /api/system/dashboard` | 管理员读取 `timezone`、`tasks`、`yesterday`、`trend`、`recent_logins`。 |
| `GET /api/system/operation-log` | 管理员按 ID 倒序读取，每批最多 20 条；将 `next_before_id` 作为下次 `before_id`，为 0 时结束。 |
| `POST /api/task/store`、`GET /api/task/log` | 任务新增 `disable_execution_log`，日志新增 `details_omitted`。前者为 `true` 表示关闭详情，后者描述该次执行的实际记录策略。 |
| `GET /api/task/run/:id` | 保留原手动运行入口，不再自动注册会触发运行的 HEAD。该 GET 有副作用，不要预取、缓存或用作健康检查。 |
| `POST /api/task/log/stop` | 指定 `task_id` 和运行日志 `id`；找不到匹配的运行中 Shell 任务会返回失败。 |
| `POST /api/host/store`、`POST /api/host/rotate-key/:id` | 手动配置和旧轮换接口保持兼容；节点列表不再从这些接口签发或轮换密钥。 |
| `POST /api/host/regenerate-program/:id` | 普通节点选择 `platform` 和 `grace_minutes`（默认 60，可传 0），生成并下载单文件程序，保留节点 ID 和任务绑定。首次签发没有宽限期；存在旧待续轮换时必须传 0，以原子方式废止旧身份及待轮换密钥。 |
| `POST /api/host/create-bundle`、`POST /api/host/create-standalone` | 为新节点提交 `name`、`alias`、`port`、`platform` 和可选 `remark`；分别返回 ZIP、单文件程序。当前生成目标为 `linux-amd64`、`linux-arm64`，同一进程一次只处理一个构建。 |
| `POST /api/host/replace-standalone/:id` | 为原地址、端口和平台重新生成程序。`grace_minutes` 默认 `60`，也可传 `0` 立即停止选用旧身份；不支持任意时长。 |
| `POST /api/host/end-grace/:id` | 提交 `generation`，取自最新主机响应的 `grace_generation`，提前结束该代过渡期。旧程序仍应由运维停用和清理。 |
| `GET /api/host/programs/:id` | 管理员读取指定节点的已生成程序记录，包含格式、平台、大小、SHA-256、创建时间及是否为当前代次；不返回存储路径、密文或密钥。 |
| `GET /api/host/program/:id` | 管理员再次下载保存的程序或 ZIP。文件包含节点凭据，响应禁止缓存；下载会写入操作审计。 |

### 会话与签名 API

旧的加盐 MD5 凭据可在正确登录后升级为带 `bcrypt-sha256:` 标识的新摘要，同时清空旧盐，不要求批量读取明文密码。新会话使用 HS256、4 小时有效期，校验签发者、有效期和用户认证版本，并回查用户状态与权限。账户更新会换发认证版本；旧令牌缺少所需声明或版本不符时需重新登录。

签名接口仍为 `POST /api/v1/task/enable/:id`、`POST /api/v1/task/disable/:id`、`POST /api/v1/tasklog/remove/:id`。最后一个 `:id` 是保留月数参数（1–12），不是日志主键。**原 MD5 拼接签名不兼容**；`api.sign.enable=false` 现在拒绝访问，不是免签。启用需设置非空 `api.key` 和 `api.secret`。

```text
time = Unix 秒的十进制字符串
message = api.key + "\n" + time + "\n" + HTTP方法 + "\n" + 路由所见路径
sign = Hex(HMAC-SHA256(key=api.secret, message=message))
```

例如外部请求 `POST /api/v1/task/enable/17`，签名路径为 `/v1/task/enable/17`（路由层去掉 `/api`），不含域名和查询串，末尾不追加换行。传入 `time`、`sign`；时间范围为服务端当前秒数减 300 至加 30。签名不覆盖请求体，也没有节点 RPC 的一次性随机数机制，仍需 HTTPS、时钟同步和访问控制。

### 节点信任与交付

- 调度端用持久化的 `auth_secret` 派生密钥，以 AES-GCM 保存节点密钥。临时生成的会话密钥不能替代该配置。旧主机新增列为空，不自动生成可用身份；需首次签发并在节点配置对应 ID 和密钥。丢失或随意更换原密钥会导致已有密文不可用。
- 通用节点从 `GOCRON_NODE_ID` 或 `GOCRON_NODE_ID_FILE` 二选一读取 ID，使用 `GOCRON_NODE_KEY_FILE` 提供密钥；编译内置密钥的节点不能再混用该文件。在线轮换要持久化 `GOCRON_NODE_ROTATION_STATE_FILE` 所指状态，保留未完成轮换并重试。独立程序改用重新生成和替换，不走普通在线轮换。
- RPC 在原 gRPC 通道上增加按节点的 HMAC-SHA256 校验，绑定节点、运行 ID、命令和有效超时，含 60 秒时间窗及一次性随机数。无 TLS 的通用服务端仅允许绑定字面量回环地址；跨机部署使用双向 TLS。调度端设置 `GOCRON_RPC_TLS_DIR` 会启用 TLS 并从该目录读取 `ca.pem`、`cert.pem`、`key.pem`。换 HMAC 密钥不等于续签证书。
- 在线生成附件需配置可信构建器绝对路径 `GOCRON_NODE_BUNDLE_BUILDER`、TLS 和签发材料 `GOCRON_NODE_BUNDLE_CA_CERT`、`GOCRON_NODE_BUNDLE_CA_KEY`、`GOCRON_NODE_BUNDLE_CLIENT_CA`。下载物含敏感身份，不能公开分发。独立节点有指纹时按已验证连接的证书选择当前或过渡期密钥，而不是用不同密钥重复试跑；过渡到期即停止选用旧身份，后台另行清理旧值。
- 成功生成节点程序后，程序密文保存在 `conf/node-programs/<节点ID>/`，可用 `GOCRON_NODE_PROGRAM_DIR` 指定绝对路径覆盖；元数据保存于 `host_program` 表。文件使用从 `auth_secret` 派生的独立密钥以 AES-GCM 加密，并绑定节点、代次、格式、平台、文件名和 SHA-256。备份配置时需同时保留该目录和 `auth_secret`；丢失 `auth_secret` 将无法解密已保存程序。

## 4. 数据库结构差异

以下均为**不含 `db.prefix` 的逻辑表名**。与基线相比，4 张已有表合计新增 11 列、修改 1 列，另新增 3 张表共 29 列（`notification_outbox`、`operation_audit`、`host_program`）。类型采用 XORM 标签或迁移 DDL 的逻辑写法，实际物理类型、自增方式和索引名称按数据库方言生成，例如 PostgreSQL 的文本和时间类型不必与 MySQL 同名。下列字段均非空；`—` 表示未声明数据库默认值，应用写入的零值不等于数据库 `DEFAULT`。

### 已有表：新增、修改的列与索引

| 表 | 字段 | 变化与类型 | 默认值 | 含义 |
| --- | --- | --- | --- | --- |
| `user` | `password` | 修改 `CHAR(32)` → `VARCHAR(128)` | — | 容纳新版密码摘要；旧 `salt CHAR(6)` 列保留。 |
| `user` | `auth_version` | 新增 `VARCHAR(32)` | `''` | 认证版本，空值不是有效的新会话版本。 |
| `task` | `disable_execution_log` | 新增 `BOOLEAN` | `FALSE` | 默认沿用记录执行详情的行为。 |
| `task_log` | `details_omitted` | 新增 `BOOLEAN` | `FALSE` | 该次执行是否省略详情。 |
| `host` | `standalone_platform` | 新增 `VARCHAR(16)` | `''` | 独立程序目标平台，空值表示非独立模式。 |
| `host` | `node_key_ciphertext` | 新增 `VARCHAR(160)` | `''` | 当前节点密钥密文。 |
| `host` | `pending_node_key_ciphertext` | 新增 `VARCHAR(160)` | `''` | 在线轮换暂存的密文。 |
| `host` | `node_key_rotation_generation` | 新增 `BIGINT` | `0` | 轮换代次，也供过渡期操作校验。 |
| `host` | `node_cert_fingerprint` | 新增 `VARCHAR(64)` | `''` | 当前独立节点叶证书 SHA-256 十六进制指纹。 |
| `host` | `previous_node_key_ciphertext` | 新增 `VARCHAR(160)` | `''` | 过渡期保留的前代密钥密文。 |
| `host` | `previous_node_cert_fingerprint` | 新增 `VARCHAR(64)` | `''` | 前代叶证书指纹。 |
| `host` | `grace_until` | 新增 `BIGINT` | `0` | 过渡截止 Unix 秒，0 表示无过渡期。 |

- `task_log` 新增普通索引 `(start_time)`，名称为 `gocron_task_log_start_time_` 加实际表名 SHA-256 前 8 字节的十六进制文本。MySQL 已有以该列开头的索引则复用，否则要求 `ALGORITHM=INPLACE, LOCK=NONE`；PostgreSQL 用 `CREATE INDEX CONCURRENTLY`，同名无效索引会先并发删除再重建。该索引不属于新增列。
- `has_node_key`、`has_pending_node_key_rotation` 是响应状态，不是数据库列；`grace_generation` 是代次列的 JSON 名。`setting`、`login_log`、`task_host` 在此基线下没有新增业务列。历史迁移中的 `tag`、`retry_interval`、`http_method` 和 `notify_keyword` 也已存在于基线。

### 新表 `notification_outbox`：通知发件箱

| 字段 | 类型 | 默认值 | 用途 |
| --- | --- | --- | --- |
| `id` | `BIGINT` | 自增 | 主键。 |
| `task_log_id` | `BIGINT` | — | 对应运行日志 ID。 |
| `transport` | `SMALLINT` | — | 1 邮件、2 Slack、3 Webhook。 |
| `destination` | `INT` | — | 邮件收件人或 Slack 频道配置 ID；Webhook 写 0。 |
| `task_id` | `INT` | — | 原任务 ID。 |
| `payload` | `MEDIUMTEXT` | — | JSON 消息快照，终态清空。 |
| `state` | `VARCHAR(12)` | — | `pending`、`leased`、`sent`、`dead`。 |
| `attempts` | `INT` | — | 领取次数，用于防止过期处理者覆盖新结果。 |
| `ready_at` | `BIGINT` | — | 可再次领取或终态结算时间，Unix 毫秒。 |
| `lease_until` | `BIGINT` | — | 领取租期截止 Unix 毫秒，无租约时写 0。 |
| `last_error` | `VARCHAR(64)` | — | 最近失败原因标识。 |

索引按模型分组：主键 `(id)`；联合唯一 `notification_event(task_log_id, transport, destination)`；普通联合 `ready(state, ready_at)` 与 `expires(state, lease_until)`。分组名不是完整物理索引名；模型没有声明外键级联删除。

### 新表 `operation_audit`：操作审计

| 字段 | 类型 | 默认值 | 用途 |
| --- | --- | --- | --- |
| `id` | `BIGINT` | 自增 | 主键，也是倒序翻页游标。 |
| `actor_id` | `INT` | `0` | 用户 ID，签名 API 不绑定用户时为 0。 |
| `actor` | `VARCHAR(32)` | — | 操作用户名或 `signed_api`。 |
| `action` | `VARCHAR(32)` | — | 路由指定的动作，如 `save`、`run`。 |
| `resource` | `VARCHAR(32)` | — | 资源类型，如 `task`、`host`。 |
| `resource_id` | `BIGINT` | `0` | 目标 ID，不适用或未取到时为 0。 |
| `outcome` | `VARCHAR(8)` | — | `success` 或 `failure`。 |
| `created` | `DATETIME` | — | XORM `created` 自动写入，不是数据库时间默认值。 |

仅声明主键 `(id)`，无其他模型索引。若已有中间版本使用 `i_d`、`actor_i_d`、`resource_i_d`，启动检查会原地重命名为对应规范列；同一对新旧列同时存在则报错，需先核对数据。

### 新表 `host_program`：节点程序记录

| 字段 | 类型 | 默认值 | 用途 |
| --- | --- | --- | --- |
| `id` | `BIGINT` | 自增 | 主键，也是再次下载的路径 ID。 |
| `host_id` | `SMALLINT` | — | 所属节点 ID；模型声明普通索引。 |
| `generation` | `BIGINT` | `0` | 生成时的节点密钥代次。与 `host` 当前代次一致时标记为当前版本。 |
| `format` | `VARCHAR(16)` | — | `standalone`（单文件程序）或 `zip`（ZIP 安装包）。 |
| `platform` | `VARCHAR(16)` | — | 目标平台（如 `linux-amd64`、`linux-arm64`）。 |
| `filename` | `VARCHAR(128)` | — | 下载文件名。 |
| `size` | `BIGINT` | — | 原始程序字节数。 |
| `sha256` | `VARCHAR(64)` | — | 原始程序 SHA-256 十六进制。 |
| `storage_name` | `VARCHAR(64)` | — | 随机密文文件名，不通过 API 返回。 |
| `created` | `DATETIME` | — | XORM `created` 自动写入。 |

程序密文不在数据库中，默认位于 `conf/node-programs/<host_id>/<storage_name>`；记录按 `host_id` 和 `id` 倒序查询。删除节点会同时删除记录和程序目录。

## 5. 安装、升级与回退

1. **准备环境。** 源码构建声明由 Go 1.12 改为 Go 1.27.0；前端由 Vue 2、Webpack 和 Yarn 锁文件改为 Vue 3、Vite 8 和 npm 锁文件，要求 Node.js ≥ 24。更新前端后要重新构建静态资源并嵌入调度端。运行预编译程序或采用 [Docker 单机安装](install-docker.md) 不要求在宿主机安装这些构建工具。
2. **区分新装和升级。** 新装只支持安装表单列出的 MySQL、PostgreSQL；先建数据库，确认表前缀下没有冲突。安装端检查同名表，创建或同步模型、初始化通知设置和管理员。已有系统沿用原库和前缀，先停旧调度端并备份数据库、配置目录（含 `app.ini`、`.version`、`install.lock`）、TLS 与节点状态。MySQL 连接使用 `utf8mb4`，不代表旧表或列已自动转码。
3. **先在副本演练。** 已安装实例取得锁后，对大于 0 且低于当前版本的标记按顺序执行适用的历史迁移（110、122、130、140、150）。版本 ID `120` 明确不支持自动升级。缺失或为 0 的标记不触发这组历史步骤，不应伪造版本号跳过旧库修复。若安装锁丢失，恢复还要求原配置、有效版本、持久密钥、核心表和管理员记录等条件成立。
4. **检查启动迁移。** 即使版本号未变，仍依次检查账户、发件箱、执行详情列、时间索引、操作审计、节点密钥、在线轮换、独立节点和节点程序记录结构，再启动调度。需要数据库读写、建表、修改表及索引等权限。MySQL DDL 可能隐式提交，PostgreSQL 并发建索引不能放在普通事务内；不存在覆盖整个升级的原子回滚。大表预留时间、磁盘和维护窗口；在线索引不代表其他改表无锁。`Sync2` 可能移除模型未声明的索引，升级前核对自定义索引。
5. **核验后放量。** 对照上表检查实际列、默认值和索引；确认旧账户能登录、新会话有效，签名调用通过且禁用后被拒绝；逐个核对节点身份、连接和低风险测试任务，再核查执行详情开关、通知状态、审计及统计日界。旧运行的外部结果要单独确认，不能只根据中断日志重跑。
6. **故障与回退。** 启动失败先保留现场，确认数据库权限、连接、前缀、版本和已完成的 DDL。旧程序未必识别新密码摘要、节点身份或通知状态；确需回退时先停新实例，成套恢复同一时点的数据、配置、节点程序与密钥状态。先核对快照之后的任务副作用和已发通知，避免重复执行或重复通知。

### 核对入口

- [HTTP 路由及签名](../internal/routers/routers.go)、[前端路由](../web/vue/src/router/index.js)、[概览查询](../internal/models/dashboard.go)
- [调度器生命周期](../internal/service/lifecycle.go)、[执行队列](../internal/service/scheduler_queue.go)、[结果提交](../internal/service/finalize.go)、[通知投递](../internal/modules/notify/outbox.go)
- [启动顺序](../cmd/gocron/gocron.go)、[迁移实现](../internal/models/migration.go)、[时间索引](../internal/models/dashboard_index.go)、[主机字段](../internal/models/host.go)、[发件箱模型](../internal/models/notification_outbox.go)、[审计模型](../internal/models/operation_audit.go)
- [节点签名与交付说明](node-request-signing.md)、[部署手册](deployment-runbook.md)、[MySQL 5.7 说明](mysql57.md)
