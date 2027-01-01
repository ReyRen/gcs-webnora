# 230 开发环境

本地 `E:\Projects\gcs-webnora` 修改源码，Mutagen 同步到
`172.18.36.230:/storage-md0/renyuan/gcs-webnora`，在服务器运行服务。

- 开发前端：`http://127.0.0.1:5174/`，仅服务器本机可访问，Vite 热更新。
- 主平台集成使用 5175 子路径构建及 HTTPS 代理，详见 [SSO 接入说明](../docs/integrations/toolchain-platform-sso.md)。
- 后端：<http://172.18.36.230:18090/health>，Air 自动编译并重启 Go 服务。
- PostgreSQL、Redis、Docreader 仅监听服务器回环地址。
- 依赖、工具链和运行缓存保存在 `/storage-md0/renyuan/.gcs-webnora-runtime`，位于同步目录之外。
- 运行配置和生成的密钥保存在根目录 `.env`，不提交 Git。

在服务器项目根目录执行：

```bash
cd /storage-md0/renyuan/gcs-webnora
docker compose --env-file .env -p gcs-webnora-dev -f deploy/dev-230.compose.yml up -d
docker compose --env-file .env -p gcs-webnora-dev -f deploy/dev-230.compose.yml ps
docker compose --env-file .env -p gcs-webnora-dev -f deploy/dev-230.compose.yml logs -f --tail=100 app frontend
```

Go 和 Vite 源码修改同步后自动生效；主平台集成的静态前端需按接入说明重新构建。
修改 `.env` 或 Compose 配置后执行 `up -d` 重新创建受影响的服务。
内网模型主机通过 `.env` 中的 `SSRF_WHITELIST_EXTRA` 放行，当前为 `172.18.127.67,172.18.36.230`；新增主机时保留已有条目。修改此项后仅重新创建 `app`，使新环境变量进入后端进程。
修改前端依赖或锁文件后执行：

```bash
docker compose --env-file .env -p gcs-webnora-dev -f deploy/dev-230.compose.yml exec frontend npm ci --no-audit --no-fund
docker compose --env-file .env -p gcs-webnora-dev -f deploy/dev-230.compose.yml restart frontend
```

Python Docreader 使用镜像提供运行依赖，并挂载当前项目源码；修改其源码后执行 `restart docreader`。
修改 Python 依赖需要重新准备对应镜像。

首次部署已在服务器独立安装 Go 1.26.0，并复用现有 Go 构建基础镜像和 Node 24 镜像。
此 Compose 文件供 230 使用，依赖 `.env` 中的 `WEBNORA_RUNTIME_DIR`、`WEBNORA_NODE_IMAGE` 和 `WEBNORA_SERVICE_STORAGE_ROOT`。

停止此项目而保留数据：

```bash
docker compose --env-file .env -p gcs-webnora-dev -f deploy/dev-230.compose.yml down
```

用户通过主平台注册和登录，SSO 验票后自动开通 WeKnora 账号。模型密钥由使用者在页面填写。

## Harness 知识库界面

此分支默认使用知识库工作区布局：移除常驻侧栏、头像和账号菜单，顶部保留知识库、共享空间、空间切换、通知与配置。
知识库创建、文档上传与解析、检索设置、共享和成员管理继续使用原有组件及权限。
模型由 Harness 原生模型设置统一管理，各知识库从当前用户的可用目录选用。解析器、向量库、存储、API / MCP 服务和系统配置按原有角色权限保留。
内置对话、智能体、产物、自动化、工具箱和助手入口不再显示；旧业务路由返回知识库列表。
后端接口保持可用，Harness 插件仍可调用检索和问答接口；统一登录流程保持不变。

iframe 继续使用 `http://172.18.36.230:5175/weknora/sso/platform`，无需改 Harness 接入地址。
在 230 构建静态页面：

```bash
docker exec -e VITE_BASE_PATH=/weknora/ gcs-webnora-frontend-dev npm run build -- --outDir /runtime/platform-dist
```

如需构建原完整界面，可在构建时增加 `-e VITE_KNOWLEDGE_WORKSPACE=false`。
此开关只控制前端布局和入口，不替代后端权限校验。

## 上游同步约定

2026-11-10 合并腾讯上游 `cbdcebabf48c5ee2d6868b370326aa8341703f62`，纳入基线后的 82 个提交。
保留统一平台专用验票、用户与空间绑定、iframe 握手及知识库工作区布局；检索、解析、分块和其他业务更新沿用上游。
上游完整覆盖同一需求时采用上游实现；同一文件发生变化不代表功能重复，不能据此整文件覆盖。

每次更新先提交现有二开，再拉取上游 `main` 并逐项核对功能。上游实现已满足相同需求时优先采用上游；
仍需保留的平台登录、身份与空间隔离、iframe 接入和知识库界面要求继续保留，并验证接口兼容性。

Mutagen 源码同步、230 服务部署与 GitHub 发布分别核对。完成发布后，确认 fork 的 `main` 提交号与本地一致；
不能把服务器已生效视为 GitHub 已提交，也不强制覆盖远端历史。

上游凭据库保留 PostgreSQL 136 / SQLite 52；本分支 SSO 改为 137 / 53。
升级会补齐旧 SSO 部署缺失的凭据库表，并保留身份映射、加密会话和本地 Token 关联；SQLite 旧版本使用事务桥接。
迁移回归覆盖全新库、上游库、旧 SSO 库，以及重复启动。

前端完整测试包含 Bash 交互测试；Alpine Node 镜像需先安装 `bash`，运行 Vite 本身不依赖它。
## 2026-11-18 上游同步

已整合 WeKnora 的 `81a03046bed16504d249bb22591492966fc9c9b9`。前端使用上游的分模块按需加载语言包，平台邀请、知识库布局和 Harness 模型入口的本地化文案保留在对应模块。

上游的 IM 会话索引与本分支已发布的 SSO 迁移同号。本分支保留原有版本，并在 PostgreSQL 140 / SQLite 56 应用上游索引。已应用上游 137 / 53 的独立数据库通过已存在的 IM 索引确认来源，在事务中补齐 SSO 后继续迁移。升级前暂停写入并一致备份 PostgreSQL。升级保持 IM 映射、平台身份、存储归属和已验证的模型授权状态。

## 用户文件存储

Harness 集成部署的用户文件、Redis 与受限账号配置见[用户存储与迁移](../docs/integrations/user-storage.md)。当前 Compose 已使用用户 JFS 目录；现有本地文件部署第一次升级时必须先停写、备份并执行迁移。
启动脚本只准备运行缓存目录，用户文件目录由存储服务按已配置的 JFS 归属创建。

## 2027-01-01 合入 WeKnora 95901b1e9

本次更新保留已发布的 PostgreSQL 145 与 SQLite 58 及之前的迁移编号。新迁移随 Go 程序嵌入，平台版本分别升至 152 和 65。平台模型配置与用量策略见[用户模型目录](../docs/integrations/user-model-catalog.md)。

1. 在隔离环境验证旧版本备份能恢复，先用原 PostgreSQL 镜像还原到基于 template0 的空库，再更换为同一 PG17 主版本的 ParadeDB 0.26.1。用新程序迁移两次并核对数据。DocReader 使用 v0.9.3 的依赖环境并挂载本次主线源码。
2. 正式升级前确认旧版队列没有待执行、执行中、定时或重试任务。新版工作器要求签名，旧任务应先由旧工作器完成。停写后再备份 PostgreSQL、用户目录中的 gcs-webnora 文件、Redis 快照、配置与旧前后端产物。保留原有加密密钥、SSO 身份和存储映射。
3. 在受限账号可读取的干净 main 上构建后端和前端。更新数据库镜像、文档解析器和应用。保持自动修复脏版本及忽略迁移错误两个开关均关闭。确认 schema_migrations 为 152 且 dirty=false，pg_search 为 0.26.1，vector 为 0.8.6。复核知识库、分块、向量、模型、共享和文件清单后开放访问。
4. 若核验失败，继续停写并保留现场。使用与备份匹配的数据库和应用版本恢复，不能仅切换旧进程或直接降级迁移。若有新增写入，先保护并核对这部分数据。

<a id="redis-x86"></a>

## x86 Redis 持久化与备份

实时 AOF 和 RDB 存放在本机 ext4 数据盘的私有目录。Redis 的 AOF 每秒刷盘，JuiceFS 后端不可用时会造成写入与健康检查持续失败。用户文件仍在 JFS，PostgreSQL 和模型配置保持原位置。不要执行 `redis-check-aof --fix` 修改唯一副本。

1. 升级前用 `docker inspect gcs-webnora-redis-dev --format '{{json .Mounts}}'` 核准当前数据目录。保留旧版部署文件及配置。确认队列和写入者已排空，停止 app，再检查 Redis 客户端和队列。旧容器保持运行直到内存快照导出成功。
2. 在受限目录用 `redis-cli --rdb` 从当前实例导出快照，使用容器已有认证配置。用 `redis-check-rdb` 验证并保留原件。将副本放入全新目录，在无网络的同版本 Redis 上以 `appendonly no` 加载，再执行 `CONFIG SET appendonly yes`。等待重写成功，停机后在副本中校验 AOF。以 `appendonly yes` 重启并逐库比对键、值和绝对过期时间。只允许已自然到期的键消失。
3. 在 230 的 `.env` 设置 `WEBNORA_SERVICE_STORAGE_ROOT=/storage-md0/renyuan/.gcs-webnora-service`。根目录和 redis 子目录均由 root 持有，权限 0700。确保数据盘已挂载。只有全新安装可以创建空 redis 子目录，已有实例必须放入验证过的数据。Compose 不自动创建目录。保留旧 JFS 数据目录，停止旧 Redis，再用新配置启动 Redis 并核验，最后启动 app。已迁移实例不能用历史 `data/redis` 目录回退。
4. 确认实际挂载、`PING`、AOF 写入、重写和 RDB 保存状态，核对应用、队列及知识库。需要回退时先停写并保留切换后的新增数据，严禁用旧快照覆盖新任务。

本机数据盘是 RAID 0。为保留独立的恢复点，230 上每 15 分钟复制最新已完成的 RDB，校验通过后原子替换 JFS 上对应的 UTC 时段文件，保留一天共 96 个位置。复制失败不影响 Redis 写入。此副本有快照和复制延迟，不能保证磁盘损坏时零损失。恢复时检查文件时间和 RDB 校验结果，先在隔离实例验证。

以 root 从已审核的 main 安装。先确认目标挂载为 JuiceFS，且目标目录为 root 私有目录。

```bash
install -d -m 0700 /storage-root-jfs/harness-system/gcs-webnora/redis-snapshots-x86
install -D -m 0755 deploy/redis-230/snapshot.sh /usr/local/libexec/gcs-webnora-redis-snapshot
install -m 0644 deploy/redis-230/gcs-webnora-redis-snapshot.{service,timer} /etc/systemd/system/
systemctl daemon-reload
systemctl start gcs-webnora-redis-snapshot.service
systemctl enable --now gcs-webnora-redis-snapshot.timer
journalctl -u gcs-webnora-redis-snapshot.service -n 10
```
