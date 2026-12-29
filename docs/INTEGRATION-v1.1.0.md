# RAGFlow 融合分支说明（integration/v1.1.0）

本分支由三条自有修改线与上游 `infiniflow/ragflow` 融合而成，用于承接后续开发。

## 1. 分支拓扑

| 分支 / tag | 基线 | 内容 | 状态 |
|---|---|---|---|
| `fork/v1.1.0` | 上游 v1.1.0 (2026-12-07) | knowledge-graph 质量修复 5 个提交 | **本分支基线**（团队当前主开发线） |
| `fork/main` | 上游 v0.27.1 | Python 栈定制 10 个提交（解析/VLM 增强、PaddleOCR-VL、MinerU 部署、wiki 并发、思考模式检索） | 已归档为 `archive/track-a-python-patches-20260912` |
| `fork/local-deploy-patches` | fork/main | MinerU 图注接入 VLM、显存调优 2 个提交 | 已归档为 `archive/track-a-fixes-20260915` |
| `fork/fix/knowledge-compile-fact-preservation` | fork/main | Python 知识编译合并保真 1 个提交（2026-12-09） | 已归档为 `archive/track-c-knowledge-compile-20261209` |
| `integration/v1.1.0`（本分支） | fork/v1.1.0 | + 部署层移植 + `.env` 定制 + **已合并 fork/main** | 开发主线 |

> **合并已完成**（merge commit `280f2623b`）：`fork/main` 的 10 个提交已并入本分支，
> 27 个冲突逐个解决。相对上游 v1.1.0，本分支只多出 16 个文件的改动（见 §2）。
> 合并后仓库为纯 Go 结构：`rag/`、`deepdoc/`、`api/` 等 Python 目录的 tracked
> 文件数为 0。

> **为什么以 v1.1.0 为基线**：上游 v1.1.0 是 Go 重写版，已整体删除 Python 栈
> （`rag/`、`deepdoc/`、`api/` 从 6000+ 文件变为 0）。Track A 的改动绝大部分落在
> 被删除的 Python 代码上；反向把 Track B 回移到 v0.27.1 同样不可行——Track B 有
> 45/90 个文件在 v0.27.1 中不存在（Go 知识编译架构已被重写）。v1.1.0 是唯一
> 可承载两条修改线的基线。

## 2. 本分支已移植内容

### 2.1 部署层（直接可用）

| 文件 | 来源 | 说明 |
|---|---|---|
| `docker/mineru/docker-compose.yml` | `fork/local-deploy-patches` | MinerU 自部署：vLLM(30000) + mineru-api(8886)，`--gpu-memory-utilization 0.35` |
| `scripts/verify_mineru_net.py` | `fork/main` | MinerU 连通性在线验证脚本 |
| `docs/deployment_manual.md` | `fork/main` | 本机部署手册（内容基于 v0.27.1，端口段已按 v1.1.0 更新需复核） |
| `docs/mineru_deployment.md` | `fork/main` | MinerU 部署手册 |
| `docs/paddleocr_deployment.md` | `fork/main` | PaddleOCR-VL 部署手册（服务已于 2026-09-11 下线，仅存档参考） |
| `docs/table_vision_enhance.md` | `fork/main` | 表格 VLM 增强设计说明（**R1 重做参考**） |
| `docs/agentic_retrieval_observability.md` | `fork/main` | 思考模式检索可观测性方案（**R2 重做参考**） |
| `internal/rag/prompts/vision_llm_table_describe_prompt.md` | `fork/main`（随上游目录重命名） | 表格转写 prompt，落在 Go prompt 加载器要求的目录（**R1 需要**） |

### 2.1.1 合并 `fork/main` 时丢弃的内容（无法在 v1.1.0 生效）

| 内容 | 原因 |
|---|---|
| `docker/patches/**`（8 个 Python 文件） | 覆盖层目标路径（`/ragflow/api/...`、`/ragflow/deepdoc/...`、`/ragflow/rag/...`）在 v1.1.0 镜像中已不存在，挂了也不生效 |
| `docker/paddleocr/docker-compose.yml` | 自部署 PaddleOCR 服务已于 2026-09-11 下线（容器与镜像已删），手册 `docs/paddleocr_deployment.md` 保留存档 |
| 12 个 Python 源文件的改动 | 上游 v1.1.0 Go 重写已删除这些文件，改动保留在 `archive/track-a-python-patches-20260912`，语义重新落到 Go 栈（见 §3） |
| `web/src/pages/dataset/setting/python/`（4 个文件） | 上游已删除该目录，解析配置 UI 迁至 `web/src/pages/dataset/setting/` |

### 2.2 `docker/.env` 定制

| 项 | 值 | 说明 |
|---|---|---|
| `SVR_WEB_HTTP_PORT` / `SVR_HTTP_PORT` / `ADMIN_SVR_HTTP_PORT` | 9380 / 9381 / 9385 | 沿用 9 月本地端口规划，避开默认 80/9380/9381 |
| `RAGFLOW_IMAGE` | `swr.cn-north-4.myhuaweicloud.com/infiniflow/ragflow:v1.1.0` | 国内镜像源 |
| `MINERU_BACKEND` / `MINERU_SERVER_URL` / `MINERU_APISERVER` / `MINERU_DELETE_OUTPUT` | `vlm-http-client` / `:30000` / `:8886` / `1` | 对接自部署 MinerU；三个地址须填**宿主机对外地址** |
| `KC_COMPILE_CONCURRENCY` | `6` | 知识编译 LLM 池大小，对齐 MiniMax 稳定并发 6（见 R6） |
| `EXTRACTOR_CONCURRENCY` | `6` | 抽取并发，等价于 Python 栈的 `MAX_CONCURRENT_PROCESS_AND_EXTRACT_CHUNK` |

### 2.3 失效配置说明

上游 v1.1.0 的 `docker/.env` 中 `WIKI_MAP_WORKERS`、`WIKI_MAP_MAX_PENDING`、
`WIKI_REFINE_WORKERS`、`DOC_STRUCTURE_LLM_POOL_SIZE`、`LLM_POOL_RATE_LIMIT_*`
等键**在 Go 运行时无任何读取点**（已核对 `internal/`、`conf/`、`cmd/`），属
Python 时代遗留。Go 栈对应的活开关是 `KC_COMPILE_CONCURRENCY`。修改上述遗留键
不会产生任何效果，勿据此调参。

## 3. 待在 Go / Web 栈重做的功能

以下为 Track A / Track C 在 v1.1.0 上**无法直接生效**的部分，需按新架构重新实现。

### R1 扫描件表格 VLM 增强（`table_vision_enhance`）— 优先级高

> **状态：prompt 已就位，Go 实现待做。**
> `internal/rag/prompts/vision_llm_table_describe_prompt.md` 已在合并中就位
> （Go 的 `//go:embed` 白名单需补上该文件名）。
> 已确认 v1.1.0 的 `vision_enhancement.go` 在 527 行已有表格分支，但语义是
> **追加一个表格注记项**（`parser.NewTableNoteItem`），而 Track A 的语义是
> **用 VLM 转写的 Markdown 替换 OCR/TSR 文本**。重做要点即在此差异。

- 原实现：`606f2d770`。Python `deepdoc/parser/figure_parser.py` 把表格图片交视觉模型转写为 Markdown 并**替换** TSR/OCR 文本；Go 侧 `internal/ingestion/component/vision_enhancement.go` 内置 `table_vision_enhance`（读 `inputs`/`setups`，失败回退原 TSR）；prompt 文件 `vision_llm_table_describe_prompt.md`；前端解析配置开关。
- v1.1.0 现状：`vision_enhancement.go` 已被上游大改（+550/-269），**只有图片级 `enable_vision_enhancement`，无表格模式**；prompt 目录改为 `internal/rag/prompts/`（仅 `vision_llm_describe_prompt.md`、`vision_llm_figure_describe_prompt.md`）。
- 重做落点：
  - `internal/ingestion/component/vision_enhancement.go`：新增表格分支（`isTable` → table prompt → **替换**而非追加语义）
  - 新增 `internal/rag/prompts/vision_llm_table_describe_prompt.md`
  - 前端开关位置为 `web/src/pages/dataset/setting/`（旧的 `setting/python/` 已随 Python 栈删除）
  - 开关沿用上游 `enable_vision_enhancement` 的字段传递模式（`web/src/pages/agent/form/parser-form/schema.ts`）

### R2 思考模式强制首轮检索 + 无引用回答可观测性 — 优先级高

> **状态：前端已完成（commit `8ed4ef904` + `9106ea11a`），Go 后端待做。**
> 已落地：`web/src/components/next-message-item/index.tsx` 的无引用警示条、
> `web/src/interfaces/database/chat.ts` 的 `IMessage` 新增 `tool_called` /
> `retrieved_chunks` / `bind_error`、`web/src/locales/{en,zh}.ts` 的
> `retrievalSkipped` 文案。已通过 `tsc --noEmit`（改动文件零错误）。
> 注意 v1.1.0 的 `useTranslate` 返回 `{ t }` 对象，需解构后使用。
> 待做：Go 侧下发这三个字段。

- 原实现：`c515cad00`。首轮 `tool_choice=required`（provider 拒绝回退 `auto`）；final chunk 携带 `tool_called` / `retrieved_chunks` / `bind_error`；工具绑定失败记录 `bind_error`；sys_prompt 改为契约式措辞强制先检索；前端无引用时显示黄色警示条。
- v1.1.0 现状：Python 侧全部重写。Go 落点：`internal/agent/chat/chat.go`、`internal/handler/chat.go`、`internal/entity/models/chat_tools.go`；agentic 提示词在 `conf/agentic_rag.yaml`（`templates[].content`，上游已有 "Always search configured datasets before answering" 的部分等价表述）。
- 重做落点：
  - `conf/agentic_rag.yaml`：强化首轮必须检索的契约式措辞
  - Go chat 服务：首轮 `tool_choice` 强制与 `tool_called`/`bind_error` 观测字段下发
  - 前端 `web/src/components/next-message-item/index.tsx` + `web/src/interfaces/database/chat.ts` + `web/src/locales/{en,zh}.ts`（这三个文件在 v1.1.0 仍存在，可直接按新结构移植）

### R3 MinerU 图注接入 VLM 描述 + 媒体上下文回填传参

- 原实现：`cfd6e1149`。`_enhance_images_with_vlm` 将 `image_caption`/`image_footnote` 作为 `CONTEXT(ABOVE)` 传给 `vision_llm_figure_describe_prompt_with_context`，使 VLM 描述带图号；`append_context2table_image4pdf` 传参改为 `max(table_context_size, image_context_size)`，修复只配 `table_context_size` 时上下文回填整体失效。
- 重做落点：Go 侧 MinerU 解析路径（`internal/ingestion/component/`、`internal/deepdoc/`）需先定位对应钩子再移植。

### R4 `create_instance` 返回模型对象而非 rowcount

- 原实现：`c96185111`（Python `api/db/services/tenant_model_instance_service.py`）。
- 重做落点：核对 Go `internal/service/model_service.go` 是否存在同等缺陷，必要时补齐并加回归测试。

### R5 知识编译合并事实保真 + 批次失败透传

- 原实现：`5ea662516`（Python）。要求合并两侧都有具体事实；单位感知原子事实 token；同名实体合并保留双方描述；批次失败原因透传到任务进度消息；全部批次失败则将文档标记为失败。
- v1.1.0 现状：Track B 已在 Go 侧重写同一功能（`internal/ingestion/knowledge_compile/structure/merge.go`、`internal/ingestion/knowledge_compile/writer.go`）。
- 重做落点：**语义逐条核对** Go 实现是否覆盖上述 5 条，缺的补上。

### R6 聊天层 LLM 并发上限（无 Go 等价物）

- 原实现：`db6eb82f2` 的 `MAX_CONCURRENT_CHATS=6`（Python 栈）。
- v1.1.0 现状：Go 栈**没有**对应的聊天 LLM 并发开关；上游只提供 `LLM_POOL_RATE_LIMIT_*`（重试参数，但该组键在 Go 中亦无读取点）。
- 重做落点：需确认 Go chat 路径的 LLM 调用是否已有信号量；若无则新增，或确认上游限流重试机制足以覆盖 MiniMax 的 429。

### R7 PaddleOCR-VL 自部署（已下线）

- 状态：2026-09-11 容器与镜像已删除，配置已移除，仅留手册存档。若需复活，需在 Go 栈重新实现 PaddleOCR 解析器对接，工作量大，暂缓。

## 4. 已失效、**未**移植的内容

- `docker/patches/**` 覆盖层（8 个 Python 文件）与 `docker/docker-compose.yml` 中的 8 条 volume 挂载：目标路径（`/ragflow/api/...`、`/ragflow/deepdoc/...`、`/ragflow/rag/...`）在 v1.1.0 镜像中已不存在，移植会静默失效。上游 v1.1.0 的 compose 本就不含这些挂载，本分支保持原样。
- Track A 的 Python 源码改动本体：随上游 Go 重写归档于 `archive/track-a-python-patches-20260912`，不再随主线维护。

## 5. 验证方式

```bash
# Go 编译
go build ./...

# 知识编译相关单测
go test ./internal/ingestion/knowledge_compile/...

# 前端类型检查
cd web && npm run type-check
```

本地未跟踪的评测脚本与报告（`tools/`、`docs/eval_*.json` 等）原样保留在工作区，
它们面向 v0.27.x 的 HTTP 接口，切到 v1.1.0 后需复核接口路径。
