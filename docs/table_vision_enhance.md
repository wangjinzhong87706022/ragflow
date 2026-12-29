# RAGFlow 表格识别优化记录（扫描件表格 VLM 增强）

> 本文档记录本机 RAGFlow v0.27.1 针对**扫描件密集表格识别**问题的诊断过程、代码改动、验证效果与部署步骤，
> 与 `docs/deployment_manual.md` 配套，供运维与后续迭代参考。
>
> 场景：行业标准知识库（`SL-T-447-2026` 水土保持等水利行业标准扫描件）中附录表 D.0.x 识别乱码。

---

## 1. 背景与问题

| 项 | 实测 |
|---|---|
| 文档 | `SL-T-447-2026_p79-96.pdf`（18 页切片，530×768pt，无文字层，全页扫描图） |
| 原解析表现 | 18 个表格全部为 TSR+OCR 乱码：形近字误识（水土→本土、沟壑→沟整、经济→齐济、盐碱→盐融、沼泽→招泽）+ 行列错位（"现状表D.0.4表"倒序） |
| 对比结论 | 同页 VLM（figure 路径）输出正确 → 根因是轻量 OCR 精度与 TSR 组装，非文档本身无法识别 |

## 2. 根因诊断（三步定位）

1. **文档实况**：原书 128 页中第 82–95 页（14 页）为横版侧躺大表（`/Rotate=0` 但内容旋转 90°）；本机解析的 79–96 切片已由同事转正 → **旋转不是本次乱码的根因**。
2. **旋转判定行为**：切片 18 表全部 `Best table orientation: 0°`（内容正放，判定正确）；rot90cw 对照版（内容真侧躺）16 表也全部 0° → 旋转判据对真侧躺内容失效属已知弱点（置信度信号弱），但与本场景无关。
3. **真正根因**（代码 + 日志坐实）：
   - DBNet+CRNN 轻量 OCR（`det.onnx` 4.6M + `rec.onnx` 11M）对密集小字号扫描中文误识率高；
   - TSR（SLANet）行列组装在无边框/密集表上错位；
   - **表格永不进 VLM**：`deepdoc/parser/figure_parser.py` 的 `is_figure_item` 只收 `(img, list)` 的 figure 项，表格项是 `(img, HTML字符串)` 被排除；
   - DLA 把部分大表判为 figure → 走 figure 描述（`- Visual Type: 表格` 结构描述）而非 Markdown 表。

## 3. 优化实现

### 第一轮：表格 VLM 增强（`table_vision_enhance`）

| 文件 | 改动 |
|---|---|
| `rag/prompts/vision_llm_table_describe_prompt.md` | **新增**：表格转录专用 prompt（Markdown 输出、保留表头/跨行列/单位/注释、空单元格留空、侧躺转正、禁止编造） |
| `rag/prompts/generator.py` | 加载模板 + `vision_llm_table_describe_prompt(language)` 函数 |
| `deepdoc/parser/figure_parser.py` | `VisionFigureParser` 支持 `prompt` 覆盖；wrapper 读 `table_vision_enhance` 开关（顶层或 `ext` 兜底），开启时把 TSR 表格图送 VLM 并**用 Markdown 替换 TSR 输出**；空结果/异常回退保留原 TSR；先表后图避免 payload 类型混淆 |
| `test/unit_test/deepdoc/parser/test_figure_parser.py` | +5 用例（prompt 覆盖、开关关闭不动、开启替换、空返回回退、ext 嵌套读取） |
| Go 侧 `internal/ingestion/component/vision_enhancement.go` | **已内置**同名单开关（读 inputs/setups、替换语义、失败回退、30s 超时、10 并发、14 个测试），唯一缺失的 prompt 文件由本轮新增补齐 → **Go 侧零代码改动即生效** |
| 前端 `web/src/pages/dataset/setting/python/**` | 知识库设置 → General 新增"使用视觉模型增强表格识别"开关（`common-item.tsx`、`naive.tsx`、`form-schema.ts`、默认值）+ 3 个 TS 接口 + en/zh i18n |

配置链路：前端 `extractParserConfigExt` 自动把未知键放入 `parser_config.ext` → 文档级 API 合并 ext 到顶层、数据集级保持嵌套 → wrapper 双读（顶层 + ext）均兼容。

### 第二轮：格式统一与精度提升（A1 + A2 + B3）

| 项 | 改动 |
|---|---|
| **A1** figure→表格二次转录 | `figure_parser.py` 新增 `_looks_like_vision_table`（检测 `- Visual Type: 表格/table` 标记）+ `_retranscribe_vision_tables`（命中则用表格 prompt 对该图重跑并替换输出，空结果/异常回退保留原文），在 figure 增强后挂接 |
| **A2** prompt 加固 | 表格 prompt 新增 **FORBIDDEN OUTPUT PATTERNS**（禁止 `- Visual Type:` 字段列表/自然语言描述/代码围栏）+ **超大表必须完整输出**（不得截断/省略/用"等"跳过） |
| **B3** 形近字指令 | 表格 prompt 新增 **CHARACTER FIDELITY** 段：逐字转录、形近字对清单（经/轻、栽/载/培/陪、水/小、土/本、碱/融、壑/整、沼/招…）、禁止"修正"成常见词、看不清标 `[?]` |
| 测试 | +3 用例（标记检测、二次转录替换、空输出回退） |

注：A1/A2/B3 共用同一 prompt 文件，Go 侧同步受益。

## 4. 验证效果（三轮解析对比）

| 指标 | 旧文档 `d4709c0`（TSR） | 第二轮 `220ace60`（VLM 增强） | 第三轮 `2946e91c`（+A1/A2/B3） |
|---|---|---|---|
| 总 chunks | 27 | 27 | 27 |
| HTML(TSR) 表格 | 18 | 0 | 0 |
| Markdown(VLM) 表格 | 0 | 18 | **22** |
| 描述模式（`- Visual Type: 表格`） | 0（figure 路径原本就少） | 5 | **0** |

同页对照示例：

| 切片页 | 旧（TSR/OCR） | 新（VLM Markdown） |
|---|---|---|
| 1（续表D.0.1-3） | `放木建筑物` `mXmi` | `放水建筑物` `断面尺寸（宽×高）` `m×m` |
| 6（表D.0.5） | `沟整密度 /(km/ km"` | `分区/总面积/km²/轻度~剧烈占比/侵蚀模数[t/(km²·a)]/沟壑密度` |
| 10 | `本土保特单项` | `分区/省/县/小流域名称/流域总面积/水土流失面积/建设规模/单项工程数量` |
| 13 | `事土 保持林` `乔木#` | `淤地坝/拦沙坝座数、总库容/万m³、淤积面积/蓄水塘/沟头防护/经济林栽培园和果园` |
| 16（表D.0.18/19） | 仅 figure 描述 | `省/项目区/措施/总投资 + 各措施带 投资/万元、占比/%` |
| 18（p96 对照） | 已较干净 | Markdown 更规整（项目/单位/指标值/备注） |

**结论**：18/18 表格从乱码 HTML 变为结构化 Markdown；描述模式 5 → 0，格式全部统一；形近字误识大幅下降（仅剩零星噪声）。

## 5. 部署步骤（docker 部署，本机）

```bash
cd /opt/ragflow-v0.27.1
C=docker-ragflow-cpu-1

# 1) 同步 Python 与 prompt 文件（前端改动需重建，见步骤 2）
docker cp deepdoc/parser/figure_parser.py $C:/ragflow/deepdoc/parser/figure_parser.py
docker cp rag/prompts/generator.py $C:/ragflow/rag/prompts/generator.py
docker cp rag/prompts/vision_llm_table_describe_prompt.md $C:/ragflow/rag/prompts/vision_llm_table_describe_prompt.md

# 2) 前端重建（镜像内无 web 源码，需拷入宿主源码在容器内构建）
docker cp web/. $C:/ragflow/web_build
docker cp docs/references/http_api_reference.md $C:/ragflow/docs/references/   # 构建依赖
docker exec $C sh -c 'cd /ragflow/web_build && npm ci && npm run build && rm -rf /ragflow/web/dist && cp -r dist /ragflow/web/'

# 3) 重启并验证
docker restart $C
curl -s -o /dev/null -w "%{http_code}" http://localhost:9381/api/v1/datasets   # 401 = 服务就绪

# 4) 启用开关（UI：知识库设置→General→"使用视觉模型增强表格识别"；或 API）
curl -X PUT "http://localhost:9381/api/v1/datasets/<dataset_id>" \
  -H "Authorization: Bearer $KEY" -H "Content-Type: application/json" \
  -d '{"parser_config": {"ext": {"table_vision_enhance": true}}}'

# 5) 重新解析目标文档
```

## 6. 配置与成本说明

- 键名：`table_vision_enhance`（bool），兼容 `parser_config` 顶层与 `parser_config.ext` 两种存放方式。
- 触发条件：需要租户配置了视觉模型（img2txt），否则静默跳过；仅对 PDF/DOCX/Markdown 的 JSON 解析输出生效。
- 成本：每个表格一次 VLM 调用（本机 Qwen3.8-27B 实测约 13s/图，18 表约 +4 分钟）；figure 二次转录仅对"被判为表格的 figure"额外一次调用（本文档 4 个）。
- 失败兜底：VLM 空返回/超时（30s×3）/异常均回退保留原 TSR/描述输出。

## 7. 遗留问题与后续建议

1. **个别形近字残余**（如"载后园"←"栽培园"）：根因是视觉模型能力（Qwen3.8-27B Q4_K_M 量化小模型）。建议：
   - **B1（效果最大，纯配置）**：租户 img2txt 换更强视觉模型（Qwen2.5-VL-7B/32B、GLM-4.5V 或云端 API 视觉模型）；
   - **B4（后处理）**：内置/配置水利标准术语词典，对 table 类 chunk 做精确替换纠错。
2. **容器内代码是临时的**：`docker cp` 的改动在容器重建后丢失。持久化建议：在 `docker/docker-compose.yml` 给 ragflow-cpu 服务添加源码 bind mount（如 `/opt/ragflow-v0.27.1/deepdoc:/ragflow/deepdoc`），或基于源码重建镜像。
3. **旋转判据弱点（与本文档无关但已知）**：`_evaluate_table_orientation` / Go `EvaluateTableOrientation` 用识别置信度打分，对真侧躺内容可能判 0°。若需解析原书全量（含 82–95 侧躺页），可改为检测框长宽比中位数打分（旋转敏感量）。

## 8. 相关文件清单

改动文件（13 个，已打包为 `table_vision_enhance.patch`，可 `git apply`）：

```
deepdoc/parser/figure_parser.py
rag/prompts/generator.py
rag/prompts/vision_llm_table_describe_prompt.md        （新增）
test/unit_test/deepdoc/parser/test_figure_parser.py
web/src/pages/dataset/setting/python/configuration/common-item.tsx
web/src/pages/dataset/setting/python/configuration/naive.tsx
web/src/pages/dataset/setting/python/form-schema.ts
web/src/pages/dataset/setting/python/index.tsx
web/src/interfaces/database/dataset.ts
web/src/interfaces/database/document.ts
web/src/interfaces/request/document.ts
web/src/locales/en.ts
web/src/locales/zh.ts
```

测试：`python3 -m pytest test/unit_test/deepdoc/parser/test_figure_parser.py`（20 项通过）。
