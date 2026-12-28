# 知识图谱 P0 修复与分阶段落地实施计划

- **日期**：2026-12-23
- **代码库**：`/opt/git/ragflow`（Go 后端，当前工作区包含未提交改动）
- **目标数据集**：`23ba85e453a84fc390519b71db4a40c7`
- **参考文档**：`/home/scada/知识图谱优化更新总结-2026-12-22.md`
- **前置文档**：`docs/superpowers/plans/2026-12-23-knowledge-graph-construction-task.md`

## 1. 实施目标

围绕当前 Go 知识图谱编译链路，先完成会直接造成脏图与错误拦截的 P0 修复，再按“可操作的重建 → 可视错误与续构 → 语义质量提升”的顺序落地。所有改动必须落在真实 Go 代码路径中，并以 Go 单元测试验证；不得覆盖工作区已有未提交改动。

主评测口径：

- dataset 层：`scope_kwd=dataset`（当前 413 实体 / 807 关系）
- doc 层：`scope_kwd=doc`（当前 654 实体 / 1969 关系，存在 1031 条悬空端点）

## 2. P0 修复清单（治脏 + 止损）

| 编号 | 任务 | 落点 | 验收标准 | 状态 |
| --- | --- | --- | --- | --- |
| P0-1 | 单批次抽取后强制校验关系端点 | `internal/ingestion/component/knowledge_compiler/structure/compile.go` | `buildRows` 在规范化后按本批实体集合过滤端点非法、缺失、自环的关系；relation-only 测试补齐实体节点 | 已完成 |
| P0-2 | 编译结果去重后统一过滤孤儿关系 | `internal/ingestion/component/knowledge_compiler/structure/structure.go` | `Run` 在 `RewriteRelations` 后调用 `common.FilterOrphanRelations`，保留 `compile_kwd` 元数据 | 已完成 |
| P0-3 | 写入前对图产物统一过滤孤儿关系 | `internal/ingestion/component/knowledge_compiler/component.go` | 仅 structure/mindmap/tree 的 entity/relation 图产物做 orphan 过滤，wiki relation 不受影响 | 已完成 |
| P0-4 | 编译产物写入 `update_time` | `component.go` | doc 层图产物写入 `update_time`（`2006-01-02 15:04:05`）；Infinity 映射/OceanBase schema 同步补齐字段 | 已完成 |
| P0-5 | dataset 合并跳过 `grounded` 关系 | `internal/ingestion/knowledge_compile/consumer.go` | `mergeStructureDataset` 关系分支跳过 confidence 为 `grounded` 的 product；实体与 `verified`/历史无字段关系保留 | 已完成 |
| P0-6 | dataset 合并行写 `update_time` 并保留 `create_time` | `internal/ingestion/knowledge_compile/writer.go` | `StructureBucket` 读回已有 `create_time`/`create_timestamp_flt`；首次写创建时间、后续合并保留创建时间并刷新 `update_time` | 已完成 |
| P0-7 | 单文档图删除覆盖新旧两代行 | `internal/service/datasetartifact/service.go` | `DeleteDocumentGraph` 同时查询 `scope_kwd=doc` + entity/relation 与旧 `compiled_graph_kwd=graph`，按 ID 去重后删除 | 已完成 |
| P0-8 | 质量报告四档结论、比例、缺失置信度与错误项 | `internal/service/datasetartifact/quality.go` | 输出 `empty/pass/review/fail` 与中文结论标签、五项比例、`missing_confidence`、失败项/提示项；每种问题最多 8 条 finding，标题计数为全量 | 已完成 |
| P0-9 | 质量规则对齐 §26 | `quality.go` | 名称必须在引用块命中；关系需同句/同块证据且短名不能只藏在长实体名中；别名、孤立实体、`other`、数字归一（`786.80`=`786.8`）、`grounded` 归提示；`response_level`/`response_stage` 共用别名、类型/谓词不在本体、自环、悬空端点、方向冲突归错误 | 已完成 |

## 3. 第二阶段：可操作的单文档图重建

| 编号 | 任务 | 落点 | 验收标准 | 状态 |
| --- | --- | --- | --- | --- |
| P1-1 | 新增 graph-only recompile seam | `internal/ingestion/knowledge_compile/graph_recompile.go` | 定义 `GraphRecompileRequest` / `GraphRecompileResult` / `GraphRecompiler` / `SetGraphRecompiler` / `RecompileDocumentGraph`，风格与 wiki dirty seam 一致 | 已完成 |
| P1-2 | 组合根实现单文档图重建 | `internal/ingestion/task/knowledge_compiler_wiring.go` | 读取文档与编译参数，仅筛选解析为 structure/mindmap 的模板；基于现有有效分块重抽，不重跑 Parser/Chunker；新行写 doc 层并删除旧 doc graph 行；刷新 dataset 合并图 | 已完成 |
| P1-3 | 新增单文档图重建接口与路由 | `internal/handler/dataset_artifact.go`、`internal/router/router.go` | 提供 `POST /datasets/:dataset_id/documents/:document_id/structure/graph/recompile`（及参考路径兼容别名如需），校验文档读写权限，返回重建统计 | 已完成 |

## 4. 第三阶段：可视错误与续构（本次可落地部分）

| 编号 | 任务 | 落点 | 验收标准 | 状态 |
| --- | --- | --- | --- | --- |
| P2-1 | 图谱读取返回 `update_time` | `internal/service/datasetartifact/structure_graph.go`、`internal/handler/dataset.go` | 实体/关系投影与 dataset graph 输出均带 `update_time` | 已完成 |
| P2-2 | 质量接口输出四档中文结论与失败项 | `quality.go` / handler | 接口直接返回结论、英文 grade、错误/提示全量计数、失败项与提示项 | 已完成 |
| P2-3 | 失败批次与任务状态增强 | 现有 `CompilationStatus` / 编译状态链路 | 先复用现有状态字段与错误返回，记录失败原因/计数；不破坏既有进度模型；后续再扩展 `failed_chunks` 表结构 | 已完成（本轮最小实现） |

## 5. 第四阶段：语义质量提升（本轮优先落 P0 与可落地项）

- 总图合并跳过 `grounded` 关系（已纳入 P0-5）。
- 跨批次同句补边、模板对齐表、表格/父块规则、§19-§39 其余语义规则作为后续迭代项，避免一次性扩大改动面。

## 6. 验证命令

```bash
bash build.sh --test ./internal/ingestion/component/knowledge_compiler/...
bash build.sh --test ./internal/ingestion/knowledge_compile/...
bash build.sh --test ./internal/service/datasetartifact/...
bash build.sh --test ./internal/handler/...
bash build.sh --test ./internal/router/...
bash build.sh --go
```

## 7. 执行记录

- [x] P0-1 ~ P0-9：单批次关系端点校验、去重后统一 orphan 过滤、写入前图产物 orphan 过滤、doc 层 `update_time` 写入与 Infinity/OceanBase 字段同步、dataset 合并跳过 `grounded` 关系、dataset 合并行保留 `create_time` 并刷新 `update_time`、`DeleteDocumentGraph` 覆盖新旧两代行、质量接口四档结论/五项比例/错误提示分类与 §26 规则对齐。
- [x] P1-1 ~ P1-3：新增 `graph_recompile` seam、组合根单文档 graph-only 重建逻辑与接口路由；基于已入库有效 chunk 重抽，仅筛选 structure/mindmap 模板，写入 doc 层新行并清理旧 doc graph 行后发布 `PublishCompleted` 刷新 dataset 合并图。
- [x] P2-1 ~ P2-2：图谱实体/关系投影与 dataset graph 输出 `update_time`；质量接口直接返回四档中文结论、英文 `grade`、错误/提示全量计数及失败项/提示项。
- [x] P2-3：复用现有 `CompilationStatus` 与 `error_msg` 链路，失败批次诊断记录失败原因、受影响文档数、队列条目数与变体类型；抽取/嵌入失败按批次聚合失败批次数与未入图 chunk 数并写入进度消息，未改动 `failed_chunks` 表结构。
- [x] 针对性单元测试：
  - `PATH=/usr/local/go/bin:$PATH bash build.sh --test ./internal/ingestion/component/knowledge_compiler/...`
  - `PATH=/usr/local/go/bin:$PATH bash build.sh --test ./internal/ingestion/knowledge_compile/...`
  - `PATH=/usr/local/go/bin:$PATH bash build.sh --test ./internal/service/datasetartifact/...`
  - `PATH=/usr/local/go/bin:$PATH bash build.sh --test ./internal/ingestion/task/...`
  - `PATH=/usr/local/go/bin:$PATH bash build.sh --test ./internal/handler/...`
  - `PATH=/usr/local/go/bin:$PATH bash build.sh --test ./internal/router/...`
  - `PATH=/usr/local/go/bin:$PATH bash build.sh --test ./internal/engine/oceanbase/...`
- [x] 构建验证：`PATH=/usr/local/go/bin:$PATH bash build.sh --go`，并执行产物 `--help` 验证启动。
- [x] 统一图谱读写过滤字段（第二轮第 2 项）：
  - 应用层图谱读取、合并、清理与删除过滤统一使用 canonical `type_kwd`（`writer.go`、`structure_graph.go`、`datasetartifact/service.go`、`knowledge_compiler_wiring.go`、`handler/dataset.go`、`agentic_rag/kg_service.go`、`tool_navigate_structure.go`、`service/graph/*`、`service/nlp/datasetnav.go`），保留读取时对历史 `knowledge_graph_kwd` 的字段回退与 `SelectFields` 兼容。
  - `types.CompilationFilter` 统一将图谱类 `type_kwd` 与历史 `knowledge_graph_kwd` 重写为带 legacy 回退的 OR 分支，并递归处理 `and`/`or`/`must_not`；legacy 分支由 canonical 守卫（仅当 `type_kwd` 缺失或为空时生效），避免历史行 `knowledge_graph_kwd=graph` + `type_kwd=entity` 被误判为 graph blob。
  - ES/OpenSearch/Infinity 移除引擎级 `knowledge_graph_kwd` 特判；OceanBase/SereneDB/Vastbase/OpenGauss 接入统一过滤语义并补齐嵌套 `and`/`or`/`must_not` 与 canonical 测试。
  - 新增真实 ES 集成测试 `internal/engine/elasticsearch/graph_filter_integration_test.go`（`//go:build integration`）：建临时索引写入 canonical/legacy/空 `type_kwd`/冲突行，验证 `type_kwd` 读取同时覆盖新旧行且 canonical 优先，验证 `DeleteChunks` 通过 `type_kwd=entity` 同时清理 canonical 与 legacy 行且不影响其他数据集/关系/graph 行，测试结束删除临时索引。
  - 针对性验证通过：`PATH=/usr/local/go/bin:$PATH bash build.sh --test ./internal/engine/types/... ./internal/engine/elasticsearch/... ./internal/engine/opensearch/... ./internal/engine/infinity/... ./internal/engine/oceanbase/... ./internal/engine/serenedb/... ./internal/engine/vastbase/... ./internal/engine/opengauss/... ./internal/ingestion/knowledge_compile/... ./internal/ingestion/task/... ./internal/service/datasetartifact/... ./internal/handler/... ./internal/agentic_rag/... ./internal/service/graph/... ./internal/service/nlp/...`；真实 ES 集成验证通过：`PATH=/usr/local/go/bin:$PATH ES_TEST=1 bash build.sh --test-integration-go -run TestGraphFilterReadsMixedGenerationsRealES ./internal/engine/elasticsearch/...`。
- [x] 参考文档 §17 知识库总图按文档增量更新（第三轮）：
  - `WriteMergedStructure` 改为按 `StructureMergeScope{AffectedDocs}` 精确识别本文档+事件 variant 影响的知识库行；仅独占贡献的实体/关系删除，共用行从其他来源文档当前 doc 层行重算描述、次数、来源与置信度，其他文档 doc 层行缺失时保留其来源并沿用总图原描述；未涉及行不改动；不同模板/变体相互隔离；`grounded` 关系不计入总图来源，若更新后仅剩 grounded 边则对应总图关系删除。
  - consumer 从 completed/enabled 条目按 structure/mindmap variant 构造撤回范围（历史空 variant 覆盖全部 structure/mindmap），即使本批无新 bucket 也会执行旧贡献撤回。
  - 新增单元测试 `internal/ingestion/knowledge_compile/structure_incremental_test.go` 覆盖独占删除、共用重算、缺失 doc 行保留原来源/描述、grounded 撤回、未涉及行与变体/模板隔离、consumer scope 构造与空 bucket 撤回。
  - 针对性验证通过：`PATH=/usr/local/go/bin:$PATH bash build.sh --test ./internal/ingestion/knowledge_compile/... ./internal/ingestion/task/... ./internal/service/datasetartifact/... ./internal/engine/types/... ./internal/engine/elasticsearch/... ./internal/engine/opensearch/... ./internal/engine/infinity/... ./internal/engine/oceanbase/...`。
- [x] 本地 1.1.0 产物质量回归基线固化（2026-12-28）：
  - 新增 `docs/superpowers/research/2026-12-28-knowledge-graph-quality-regression-baseline.md`，冻结 4 篇文档 292 chunk / 515 实体 / 574 关系（doc 层）与 337 实体 / 483 关系（dataset 层）基线。
  - 记录关系证据分级（L0/L1/L2/L3/L4a/L4b/none = 12/7/10/87/7/360/0）、关系描述接地 473/483、孤立实体 44、`scope_mismatched_rows=0`，并注明旧报告 349（60.9%）不可复现、86.5% 闸 ok 率待复核不作基线。
  - 记录本地 ES 2026-12-28 现场 doc4 图行缺失异常（doc 层暂为 372/419，3 篇）为环境待恢复项，后续以 graph-only recompile 恢复并复核。
  - 固化平台读侧回归要点与验证命令（evidence 原文回读、模板唯一桶选择、状态模板/别名表指纹 stale、worker 漂移拒绝）。
- [ ] 后续迭代（本轮明确不扩展）：`failed_chunks` 独立持久化表结构、§19-§39 其余语义质量规则。
