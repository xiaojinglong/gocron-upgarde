# MySQL 5.7 使用与验证

## 接入已有 5.7 服务

1. 使用独立空库，推荐 `utf8mb4` 和 `utf8mb4_unicode_ci`，不要用 8.0 专属的 `utf8mb4_0900_ai_ci`。保持 InnoDB、严格 SQL 模式，不需要关闭 `ONLY_FULL_GROUP_BY`。
2. 给专用账号授予该库的建表、建索引、升级表结构及日常读写权限。首次启动未安装的调度器时，在安装页选择 MySQL，填写调度器可达的数据库主机、端口、库名、用户名、密码，以及可选表前缀。容器内的 `127.0.0.1` 不是宿主机。
3. 连接与新表采用 utf8mb4；原配置中旧 `db.charset=utf8` 在 MySQL 连接时使用 utf8mb4，不重写原配置文件。建表使用 Xorm 从连接 DSN 取得的字符集，不改变库、服务器和其他业务表的默认值。
4. 进入控制台核对中文通知模板，建立一条无副作用的测试任务并核对中文日志。验证重启后仍能登录、已启用任务能继续调度。

## 已有数据

安装器不会自动改写已有列。以下只读查询仅用于盘点，请替换库名并按实际前缀核对 GoCron 表：

```sql
SELECT TABLE_NAME, COLUMN_NAME, CHARACTER_SET_NAME, COLLATION_NAME
FROM information_schema.COLUMNS
WHERE TABLE_SCHEMA = 'gocron' AND CHARACTER_SET_NAME IS NOT NULL
  AND CHARACTER_SET_NAME <> 'utf8mb4'
ORDER BY TABLE_NAME, ORDINAL_POSITION;
```

仅修改库默认字符集不会改变已经存在的列。若需要转码，请先备份、检查实际编码、索引长度和唯一键冲突，再在副本上验证，避免直接转换已经存在乱码的数据。不要删除库或重跑安装器。现有 8.4 系统如需迁移至 5.7，应另建目标库并演练逻辑迁移，不能原地替换镜像或共用数据目录。5.7 已结束常规支持，请限制网络访问并做好备份。

## 可复现测试

在 Windows 仓库根目录使用 Docker Desktop 的 Linux 容器运行，不会切换正在使用的实例版本：

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File scripts/test-restart-isolated.ps1 -MySQLVersion 5.7
powershell.exe -NoProfile -ExecutionPolicy Bypass -File scripts/local-check-cron-load.ps1 -MySQLVersion 5.7
```

实测 MySQL 5.7.44 默认 latin1 库：新安装 9 张表均为 utf8mb4；验证了中文及四字节字符读写、冷启动等待、恢复安装锁和调度。120 项同秒触发，95 成功、25 个预期失败、0 个卡住，135 次尝试，峰值并发 64，约 1.4 秒写完全部终态。gRPC 为验签测试节点，不代表真实远程命令的吞吐。事务回滚测试使用测试表上的唯一约束制造写入失败，不依赖 5.7 会忽略的 CHECK；该测试约束不会应用于业务表。
