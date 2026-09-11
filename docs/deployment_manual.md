# RAGFlow v0.27.1 部署手册(本机运维文档)

> 本文档记录本机(2026-08-31 部署)RAGFlow 实例的部署方式、服务清单、端口与密码信息,
> 供日常运维与交接使用。**文档包含生产凭据,请妥善保管,勿提交到公开仓库。**

## 1. 部署概述

| 项目 | 内容 |
|---|---|
| 版本 | RAGFlow v0.27.1 |
| 部署方式 | Docker Compose |
| 部署目录 | `/opt/ragflow-v0.27.1` |
| 主机系统 | openEuler 24.03 (LTS-SP3) |
| 设备类型 | CPU |
| 文档引擎 | Elasticsearch |
| 元数据库 | MySQL |
| API 代理模式 | `API_PROXY_SCHEME=python`(纯 Python 服务) |
| 主镜像 | `swr.cn-north-4.myhuaweicloud.com/infiniflow/ragflow:v0.27.1` |
| 时区 | Asia/Shanghai |

启动命令(首次或重启):

```bash
cd /opt/ragflow-v0.27.1
docker compose -f docker/docker-compose.yml up -d
```

## 2. 服务架构与容器清单

| 容器名 | 镜像 | 作用 | 状态 |
|---|---|---|---|
| docker-ragflow-cpu-1 | infiniflow/ragflow:v0.27.1 | RAGFlow 主服务(Web + API + 后台任务) | Up |
| docker-mysql-1 | mysql:8.0.40 | 业务元数据库 | Up (healthy) |
| docker-es01-1 | elasticsearch:8.11.3 | 文档检索引擎 | Up (healthy) |
| docker-minio-1 | pgsty/silo (MinIO) | 对象存储(文件与分块) | Up (healthy) |
| docker-redis-1 | valkey/valkey:8 | 缓存与消息队列 | Up (healthy) |

查看状态:

```bash
cd /opt/ragflow-v0.27.1 && docker compose -f docker/docker-compose.yml ps
docker ps
```

## 3. 端口映射

| 端口 | 用途 |
|---|---|
| 80 / 443 | Web 界面(HTTP / HTTPS) |
| 9380 | RAGFlow HTTP API(`/api/v1`) |
| 9381 | 管理服务 (admin) |
| 9382 | MCP 服务 |
| 9383 / 9384 | Go 管理服务 / Go HTTP 服务 |
| 3306 | MySQL |
| 1200 (→9200) | Elasticsearch(宿主机 1200 映射容器 9200) |
| 9000 / 9001 | MinIO API / MinIO 控制台 |
| 6379 | Redis (Valkey) |

验证服务健康:

```bash
# API 版本
curl http://localhost:9380/api/v1/system/version
# 预期:{"code":0,"data":"v0.27.1","message":"success"}

# Web 界面
curl -o /dev/null -w "%{http_code}\n" http://localhost/
# 预期:200
```

## 4. 常用管理命令

```bash
# 启动 / 停止 / 重启
docker compose -f docker/docker-compose.yml up -d
docker compose -f docker/docker-compose.yml down
docker restart docker-ragflow-cpu-1

# 查看主服务日志(写入 docker/ragflow-logs/)
docker logs -f docker-ragflow-cpu-1
tail -f /opt/ragflow-v0.27.1/docker/ragflow-logs/ragflow_server.log

# 进入容器
docker exec -it docker-ragflow-cpu-1 bash

# 镜像更新后重建(先备份数据)
docker compose -f docker/docker-compose.yml up -d --force-recreate
```

## 5. 密码与凭据清单

### 5.1 Web 登录(管理后台)

| 项目 | 值 |
|---|---|
| 地址 | `http://<主机IP>/` |
| 邮箱 | `admin@ragflow.io` |
| 密码 | `admin`(**默认密码,务必尽快修改**) |

### 5.2 中间件密码(来自 `docker/.env`)

| 服务 | 用户 | 密码 |
|---|---|---|
| MySQL | root | `infini_rag_flow` |
| Elasticsearch | elastic | `infini_rag_flow` |
| MinIO | `rag_flow` | `infini_rag_flow` |
| Redis (Valkey) | - | `infini_rag_flow` |
| OpenSearch(未启用) | - | `infini_rag_flow_OS_01` |
| SereneDB(未启用) | - | `infini_rag_flow` |
| ClickHouse(未启用) | ragflow | `infini_rag_flow` |

> 修改密码时需同步修改 `docker/.env` 与 `docker/service_conf.yaml.template`
> (MinIO 的 `minio.user` / `minio.password` 等),然后重建容器。

## 6. 日志与数据位置

| 内容 | 路径 |
|---|---|
| 容器日志(挂载) | `/opt/ragflow-v0.27.1/docker/ragflow-logs/` |
| 配置文件模板 | `/opt/ragflow-v0.27.1/docker/service_conf.yaml.template` |
| 启动脚本(挂载) | `/opt/ragflow-v0.27.1/docker/entrypoint.sh` |
| 镜像内数据卷 | 由 docker volume 管理(MySQL/ES/MinIO 数据在容器数据卷中) |

## 7. 安全提醒

1. Web 登录仍为默认密码 `admin`,首次登录后请在「用户管理」中立即修改。
2. 各中间件密码均为默认值 `infini_rag_flow`,若对外网开放端口,请全部更换
   (生成随机串:`openssl rand -hex 32`),并同步修改 `.env` 与 service_conf 配置。
3. 本文档含凭据,请限制访问权限,不要提交到 Git 公共仓库。
4. 非本地环境部署请遵循 `docker/.env` 顶部 SECURITY WARNING 的说明。

## 8. 相关文档

| 文档 | 说明 |
|---|---|
| `docs/table_vision_enhance.md` | 扫描件表格识别优化记录(诊断、代码改动、三轮验证效果、部署步骤) |
| `table_vision_enhance.patch` | 上述优化的完整代码补丁(13 个文件,`git apply` 即可复现) |
