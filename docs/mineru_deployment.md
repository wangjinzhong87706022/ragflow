# MinerU 部署与 RAGFlow 集成整体方案

> 适用版本：RAGFlow v0.27.1（本仓库分支）
> 日期：2026-09-10
> 部署目标机：本机（RTX 4090 24GB / 8 核 Xeon / 22GB 内存）

## 0. 资源评估与前置结论

| 资源 | 现状 | MinerU 需求 | 结论 |
|---|---|---|---|
| GPU | RTX 4090 24GB，已用 7.9GB（bge-m3 2.6GB + bge-reranker 5.3GB），剩约 16GB | VLM 后端约 8-12GB | ✅ 可跑 VLM 模式 |
| 内存 | 22GB（可用约 8.4GB） | VLM 模式够用 | ✅ |
| 磁盘 / | 69G 已用 96%，**仅剩 2.7G** | 镜像构建需 10GB+ | ❌ 必须先清理或迁移 |
| 磁盘 /home | 115G 已用 32%，**剩 75G** | — | ✅ 部署目标位置 |

**结论：GPU/内存满足 VLM 后端要求；根分区是唯一硬瓶颈，部署前必须先腾空间。**

## 1. 第一步：磁盘准备（二选一，必做）

### 方案 A：清理回收（快，无停机，推荐先做）

```bash
# 预览可回收量后执行：悬空镜像 + 构建缓存，预计可回收 29GB+
docker image prune -f
docker builder prune -f
df -h /   # 确认可用空间恢复到 15GB+
```

### 方案 B：Docker data-root 迁到 /home（一劳永逸，需停机窗口）

根分区 63G 占用中约 58GB 是 `/var/lib/docker`（data-root 未重定向）。迁到 /home 后，
以后所有镜像都吃 /home 的 75G 空间：

```bash
sudo systemctl stop docker docker.socket
sudo rsync -aP /var/lib/docker/ /home/docker-data/
# 编辑 /etc/docker/daemon.json，在保留 registry-mirrors 的前提下加 data-root：
# { "data-root": "/home/docker-data", "registry-mirrors": [ ...保留原有... ] }
sudo systemctl start docker
docker images   # 验证镜像完整、ragflow 等容器可正常启动
# 确认无误后再删除旧目录，腾出根分区 ~58GB：
sudo rm -rf /var/lib/docker
```

> ⚠️ 迁移期间所有容器停机；named volume（`docker_mysql_data` 等）随 data-root 一起被
> rsync 带走，迁移后正常挂载。`rm -rf /var/lib/docker` 必须在新 data-root 验证通过后执行。

**建议组合：先方案 A 腾出空间，后续有窗口再做方案 B。**

## 2. 第二步：构建 MinerU 镜像

官方未推送 Docker Hub 镜像，需用官方 Dockerfile 本地构建（内置全部模型，约 10GB+）：

```bash
# 国内网络建议用 china/Dockerfile（模型从 modelscope 下载）
git clone https://github.com/opendatalab/MinerU.git /home/mineru/MinerU
cd /home/mineru/MinerU
docker build -f china/Dockerfile -t mineru:latest .   # 海外网络用 Dockerfile
```

> 构建产物约 10GB+，占用 /var/lib/docker——这就是第 1 步必须先腾空间的原因；
> 若已做方案 B（data-root 在 /home），则天然无此顾虑。

## 3. 第三步：编写并启动 docker-compose

> 说明：`docker/mineru/docker-compose.yml` 为计划中的文件，本节给出可直接落盘的完整内容。
> 基于 MinerU 官方 compose 模板，适配 RAGFlow 对接（/home 数据卷 + SSRF 旗标）。

```yaml
# docker/mineru/docker-compose.yml
services:
  mineru-api:
    image: mineru:latest
    container_name: mineru-api
    ports:
      - "8886:8886"
    environment:
      - MINERU_MODEL_SOURCE=modelscope
    volumes:
      - /home/mineru/output:/data/mineru_output
    command: >
      mineru-api --host 0.0.0.0 --port 8886
      --backend vlm-http-client
      --server-url http://${MINERU_HOST}:30000
      # 绑定 0.0.0.0 时 SSRF 防护默认禁用 vlm-http-client / server_url 透传，
      # RAGFlow 走 VLM 模式必须放开（pipeline 模式无需此旗标）：
      # --allow-public-http-client
    profiles: ["api"]
    restart: unless-stopped

  vllm:
    image: vllm/vllm-openai:latest
    container_name: mineru-vllm
    ports:
      - "30000:30000"
    volumes:
      - /home/mineru/models:/root/.cache
    command: >
      --model opendatalab/MinerU2.5-2509-1.2B
      --served-model-name mineru2.5
      --port 30000
      --gpu-memory-utilization 0.5
    profiles: ["vlm"]
    restart: unless-stopped
```

启动（模型权重缓存在 /home/mineru/models，不占根分区）：

```bash
cd /opt/ragflow-v0.27.1
# pipeline 模式（CPU 慢，无 vLLM）
docker compose -f docker/mineru/docker-compose.yml --profile api up -d
# VLM 模式（推荐；注意 --gpu-memory-utilization 0.5 ≈ 12GB，与现有 bge 模型共存）
docker compose -f docker/mineru/docker-compose.yml --profile api --profile vlm up -d
```

**硬性条件与注意事项：**

- Linux/WSL2（macOS 无 NVIDIA 加速）；GPU ≥8G 显存；驱动满足 CUDA 13.0（旧驱动换 cu129 基础镜像）；
- **同机只能跑一个 vLLM 服务**（显存预分配冲突）——本机 xinference 的 bge-m3/reranker 不是 vLLM，不冲突，但需确认 `--gpu-memory-utilization` 留出它们已占的 7.9GB；
- `MINERU_SERVER_URL` 双端可达：RAGFlow 侧会先探测连通性
  （`deepdoc/parser/mineru_parser.py` 的 `check_backends`），mineru-api 容器也要访问它，
  所以两头都填宿主机对外地址（`http://<mineru-host>:30000`），不要填容器内地址。

## 4. 第四步：RAGFlow 集成

改 `docker/.env`（或 compose 环境）后重启 ragflow 容器：

```bash
MINERU_APISERVER=http://172.17.0.1:8886    # 容器内访问宿主机
MINERU_BACKEND=vlm-http-client
MINERU_SERVER_URL=http://<宿主机对外IP>:30000
MINERU_DELETE_OUTPUT=1
```

首次使用时 `ensure_mineru_from_env`（api/db/services/tenant_llm_service.py:307）会自动
给租户注册 `mineru-from-env` 的 OCR 模型。也可走 UI：「模型提供方」→ 添加 MinerU
（注册为 OCR 类型模型）——配置了提供方，PDF 解析器下拉里才会出现 MinerU。

使用入口：知识库「PDF解析器」下拉选 MinerU；Ingestion Pipeline 的 Parser 组件；
或 API/SDK 在 `parser_config` 设 `mineru_parse_method` / `mineru_formula_enable` /
`mineru_table_enable` / `mineru_lang`（common/parser_config_utils.py:25-30）。

## 5. 第五步：验证

```bash
# 1. API 服务就绪：浏览器访问 API 文档
open http://<mineru-host>:8000/docs   # compose 内 8886 映射，按实际端口访问

# 2. 租户侧模型就绪检查
docker exec docker-ragflow-cpu-1 python3 -c "
from common.constants import MINERU_ENV_KEYS
import os
print({k: os.environ.get(k, '') for k in MINERU_ENV_KEYS})"

# 3. Python 单测（无外部服务依赖）
uv run pytest test/unit_test/deepdoc/parser/test_mineru_parser.py

# 4. 端到端：建测试知识库 → PDF 解析器切 MinerU → 导入测试报告里的 10 份问题文档
#    重点核对：矢量 PDF 乱码页、公式下标、复杂表格、竖排表
# 5. 问答端验证：公式引用 chunk 是否保留 LaTeX 原文
```

## 6. 回滚

- 停 MinerU：`docker compose -f docker/mineru/docker-compose.yml --profile api --profile vlm down`
- RAGFlow 侧：`.env` 去掉 `MINERU_*` 变量重启即可回到原解析器（MinerU 仅是解析器选项，不影响已有 chunk）

## 7. 备选：PaddleOCR（同为内置远程客户端，可与 MinerU 对比/并存）

> 完整的 PaddleOCR-VL 部署与 RAGFlow 集成步骤（含踩坑记录）已独立成文：
> **[docs/paddleocr_deployment.md](paddleocr_deployment.md)**，以该文档为准，本节保留结论性记录。

RAGFlow v0.24.0 起同样内置 PaddleOCR 远程客户端（`deepdoc/parser/paddleocr_parser.py`），
本仓库已确认支持：parser、`PADDLEOCR_ENV_KEYS`（common/constants.py:336）、
`conf/models/paddleocr.json`（云端）/ `paddleocr_local.json`（自部署 `layout-parsing` 端点）、
前端表单 `web/src/components/paddleocr-options-form-field.tsx`、`@paddleocr` 分发路由
（common/parser_config_utils.py:51）均就绪。

**两种接入方式：**

- 云端 API（数据出域到百度 AI Studio）：
  `PADDLEOCR_API_URL` + `PADDLEOCR_ACCESS_TOKEN`（AI Studio 获取）+ `PADDLEOCR_ALGORITHM=PaddleOCR-VL`
- 自部署 Serving（免 token，Apache-2.0）：官方镜像一键部署（见下方 compose），然后
  `PADDLEOCR_API_URL=http://<host>:8080/layout-parsing`

### 7.1 自部署 compose（已落盘 `docker/paddleocr/docker-compose.yml`）

镜像来自 PaddleOCR 官方文档（约 8GB）：
`ccr-2vdh3abv-pub.cnc.bj.baidubce.com/paddlepaddle/paddleocr-vl:latest-nvidia-gpu`。
模型缓存（约 5-8GB）与输出目录固定在 `/home/paddleocr/`，不占根分区。
**端口映射为 8118→8080**（宿主机 8080 已被 cadvisor 占用）。

```bash
# 0. 前置：根分区需 ≥8GB 空间容纳镜像。本轮已清理构建缓存回收约 6GB（2.7G → 6.6G 可用）；
#    若仍不足，执行方案 B（data-root 迁 /home）后再拉取。
# 1. 准备目录
mkdir -p /home/paddleocr/{models,output}
# 2. 启动（首次启动自动下载模型，需数分钟；start_period 已放宽到 300s）
docker compose -f docker/paddleocr/docker-compose.yml up -d
docker logs -f paddleocr-vl          # 观察模型下载与服务就绪
# 3. 验证
curl http://localhost:8118/layout-parsing -X POST -H "Content-Type: application/json" -d '{}'
# 4. RAGFlow 侧 docker/.env 追加后 docker compose up -d ragflow-cpu 重建容器（restart 不重读 .env）：
#    PADDLEOCR_API_URL=http://172.17.0.1:8118/layout-parsing
#    PADDLEOCR_ALGORITHM=PaddleOCR-VL-1.6
```

> 注意：compose 不覆盖 command，直接使用镜像默认入口
> `CMD=[paddlex --serve --pipeline /home/paddleocr/pipeline_config_vllm.yaml]`
> （PaddlePaddle + vLLM 推理）。容器需要 NVIDIA 运行时，若 `docker info` 的
> Runtimes 里没有 nvidia，先安装 nvidia-container-toolkit 并
> `nvidia-ctk runtime configure --runtime=docker` 后重启 docker。

**资源需求（PaddleOCR-VL-0.9B，官方 FastDeploy 指南）：** 8GB+ 显存即可，
4090 单卡 `--gpu-memory-utilization 0.7`（约 17GB）跑 16K 上下文——
比 MinerU2.5 + vLLM 组合更轻，与本机现有 bge 模型（已占 7.9GB）共存也更从容。

**与 MinerU 对比：**

| 维度 | MinerU | PaddleOCR-VL |
|---|---|---|
| 许可 | AGPL（商用分发有合规负担） | Apache-2.0（干净） |
| 中文优化 | 好 | 更深（训练数据以中文为主） |
| 显存（VLM 后端） | 8-12GB | 8GB+（0.9B 模型更小） |
| 已知坑 | 空表丢结构、仅远程客户端 | 同样存在空表丢结构问题（knowledge-base-import-guide.md:222） |
| RAGFlow 集成 | 内置客户端 ✅ | 内置客户端 ✅（同一分发机制） |

**选型建议（本机场景）：**

1. **首选自部署 PaddleOCR-VL**：Apache-2.0 无合规负担、中文水利规程类文档优化更深、
   显存占用更低，且完全规避云端数据出域；
2. **MinerU 作为对照基线**：两者并存不冲突（env keys 独立），同一批问题文档各跑一轮对比
   解析质量后再定主力；
3. 若磁盘清理后空间紧张，先部署 PaddleOCR（模型更小）快速见效，MinerU 后补。

