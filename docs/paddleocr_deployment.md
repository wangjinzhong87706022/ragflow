# PaddleOCR-VL 自部署与 RAGFlow 集成方案

本文记录 PaddleOCR-VL（自部署 GPU 服务）的安装部署步骤，以及 RAGFlow 侧的对接配置。
部署物为 `docker/paddleocr/docker-compose.yml`，RAGFlow 通过内置远程客户端
`deepdoc/parser/paddleocr_parser.py` 调用其 `layout-parsing` 端点。

## 1. 架构与资源要求

| 组件 | 镜像 | 作用 |
|---|---|---|
| `paddleocr-vlm-server` | `paddlepaddle/paddleocr-genai-vllm-server:latest-nvidia-gpu` | vLLM 推理后端，加载 PaddleOCR-VL-1.6-0.9B 模型，暴露 8080/v1 |
| `paddleocr` | `paddlepaddle/paddleocr-vl:latest-nvidia-gpu` | 完整 API 服务（PaddleX serving），暴露 `layout-parsing` 端点，内部调用上面的 vLLM 后端 |

- GPU：单卡即可。0.9B 模型 + 16K 上下文实测占约 42% 显存（≈9.9GiB）；若同卡还有
  bge-m3/reranker 等常驻模型，需用 `vllm_config.yml` 的 `gpu_memory_utilization` 协调。
- 磁盘：镜像约 8GB + 模型缓存 5~8GB。模型缓存与输出目录固定在 `/home/paddleocr/`，
  不占根分区。
- 网络：两个容器必须同网络且容器名一致（API 容器通过 `http://paddleocr-vlm-server:8080/v1`
  访问推理后端）。对外只需暴露 API 容器的端口。

## 2. 部署步骤

### 2.1 准备目录与 vLLM 配置

```bash
mkdir -p /home/paddleocr/{models,output,vlm-config}
# vllm_config.yml：按同卡显存余量调整
cat > /home/paddleocr/vlm-config/vllm_config.yml <<'EOF'
gpu_memory_utilization: 0.42
max_model_len: 16384
EOF
```

`gpu_memory_utilization` 是最容易踩坑的一项：默认 0.5 约 12GB，若同卡已有
bge-m3/reranker（约 12.4GiB）会导致 vLLM `EngineCore` 启动失败，按余量调低。

### 2.2 启动

```bash
docker compose -f docker/paddleocr/docker-compose.yml up -d
```

首次启动会从官方源下载模型（PaddleOCR-VL-1.6 + 版面分析模型，5~8GB），缓存在
`/home/paddleocr/models`，重启不重复下载。vLLM 后端健康检查 `start_period` 为 900s，
首次启动等待模型加载属正常现象。

### 2.3 验证

```bash
# 两个容器均 healthy
docker ps --filter name=paddleocr

# 端点可用（422 = 服务在线、请求体不合法，也算通了）
curl -o /dev/null -w "%{http_code}\n" -X POST http://localhost:8118/layout-parsing \
  -H "Content-Type: application/json" -d '{}'

# 真实解析（file 为 base64，fileType: 0=PDF 1=图片），HTTP 200 且返回 layoutParsingResults
```

## 3. RAGFlow 侧配置

### 3.1 环境变量（docker/.env）

```bash
PADDLEOCR_API_URL=http://172.17.0.1:8118/layout-parsing
PADDLEOCR_ALGORITHM=PaddleOCR-VL-1.6
# 自部署免 token，不要设 PADDLEOCR_ACCESS_TOKEN
```

修改后重启 ragflow 容器生效。`PADDLEOCR_API_URL` 必须以 `/layout-parsing` 结尾——
客户端据此判断走自部署同步端点；否则会误走 AI Studio 云端异步任务端点
`/api/v2/ocr/jobs`，自部署服务器没有该路由，表现为解析日志刷
`[PaddleOCR] submit failed: HTTP 404` 后回退 DeepDOC。

### 3.2 租户模型自动注册

RAGFlow 启动/模型列表刷新时，`ensure_paddleocr_from_env` 会读取上述环境变量，
自动在租户下注册名为 `paddleocr-from-env-<n>` 的 OCR 模型，无需手工添加。

**前端「模型提供方 → PaddleOCR」页面的 API URL / 访问令牌 / 算法等输入框留空即可**，
留空即走 env 自动注册的配置；只有不使用 env 方式时才需要手工填写。

### 3.3 知识库使用

知识库（或文档级）解析配置中把 `layout_recognize` 设为 `PaddleOCR`，可选
`PaddleOCR@模型名` 指定租户下的具体模型。解析链路：
`rag/llm/ocr_model.py (PaddleOCROcrModel)` → `deepdoc/parser/paddleocr_parser.py`。

注意：`naive` 等 chunk 方法在 `layout_recognizer` 为 `paddleocr` 时会将
`chunk_token_num` 置 0（按解析器产出的自然块切片），属预期行为。

## 4. 端到端验证清单

1. 租户模型就绪：模型列表出现 `paddleocr-from-env-*`。
2. 单图解析：建测试知识库，`layout_recognize=PaddleOCR`，导入一份 PDF 触发解析。
3. 日志确认走的是同步端点：
   ```bash
   docker logs <ragflow容器> 2>&1 | grep "sync request to"
   ```
   出现 `sync request to http://...:8118/layout-parsing` 即成功；若看到
   `submitting job` + 404，回到 3.1 检查 URL 后缀。
4. 失败回退具有迷惑性：PaddleOCR 请求失败后任务不会报错，而是**静默回退 DeepDOC**
   继续解析，文档仍会显示 DONE。判断是否真正走了 PaddleOCR 必须看日志或对比解析
   速度（DeepDOC 分钟级/百页，PaddleOCR-VL GPU 实测约 7 分钟/12 页）。

## 5. 常见问题

| 现象 | 原因 | 处理 |
|---|---|---|
| 解析日志 `submit failed: HTTP 404` | `PADDLEOCR_API_URL` 未以 `/layout-parsing` 结尾，走了云端异步端点 | 修正 URL 后缀并重启 ragflow 容器 |
| vLLM `EngineCore` 启动失败 / CUDA OOM | `gpu_memory_utilization` 与同卡其他模型显存冲突 | 调低 `vllm_config.yml` 后 `docker compose restart` |
| 解析 422 | 请求体必须是 JSON（`file` base64 + `fileType`），multipart 会被拒 | 客户端已按 JSON 发送，手工测试时注意 |
| 文档 DONE 但 chunk 数与 DeepDOC 差异巨大 | paddleocr 分支按自然块切片（`chunk_token_num=0`），chunk 数偏多是预期 | 属预期行为 |
| 解析速度远快于预期且无 PaddleOCR 日志 | 任务回退到了 DeepDOC | 见 4.4 排查 |

## 6. 回滚

```bash
docker compose -f docker/paddleocr/docker-compose.yml down
# 数据保留在 /home/paddleocr/，需要彻底清理时再删除
```

RAGFlow 侧把知识库 `layout_recognize` 改回 `DeepDOC`（或删除 `.env` 中的
`PADDLEOCR_*` 变量并重启容器）即可，租户下自动注册的模型可保留，不影响其他解析路径。
