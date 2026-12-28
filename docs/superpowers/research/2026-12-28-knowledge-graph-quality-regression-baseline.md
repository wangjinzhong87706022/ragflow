# 桃曲坡知识图谱质量回归基线（2026-12-28）

- **基线对象**：Dataset `lingzhi-kb-f046dce5c0479072-g1`（`75c77b19a7d9452f991b6ccf2a514646`）
- **租户 / ES 索引**：租户 `70b07912929b42e2b2ed3dfe17898ed6`，索引 `ragflow_70b07912929b42e2b2ed3dfe17898ed6`
- **数据口径**：Go 1.1.0 单链路编译产物，4 篇文档有效 chunk 及其 `scope_kwd=doc` 图行、`scope_kwd=dataset` 合并图行
- **用途**：P0/P1 修复后的回归基线；后续 P2 语义改造、graph-only recompile 与平台读侧改动均按本口径对比，不以单一质量闸的通过率替代质量结论

## 1. 文档与产物基线

| 文档 ID | 有效 chunk | 实体 | 关系 |
|---|---:|---:|---:|
| `ea0484f2765e4e34990baf8e32ac8b17` | 53 | 65 | 89 |
| `dcce4bb06f844fd89da0ca8eaa1bac11` | 64 | 124 | 136 |
| `bc7ca8c2f68749f5b16f7c6f0575436a` | 80 | 143 | 155 |
| `9dffcba6c5784a97a78a9158a61dc400` | 95 | 183 | 194 |
| **合计** | **292** | **515** | **574** |

- 4 篇文档源文合计约 167,858 字。
- doc 层置信度：实体 515/515 `verified`，关系 574/574 `grounded`。
- dataset 合并图：**337 实体 / 483 关系**（consumer 不再跳过 `grounded` 关系后保留完整 dataset 图）。
- 关键字段覆盖：ES 原始关系行 574/574 均带 `description`、`source_chunk_ids`、`confidence`；公开 doc graph API 投影应补齐这些字段，读侧不得丢字段。
- 模板 `normalization.aliases` 尚未体现在已上传产物中：payload 的 `aliases` / `normalized_from` 计数均为 0。后续通过 graph-only recompile 或读侧 alias 支持处理，不在本基线内假定已生效。

## 2. 关系证据口径基线

对 4 篇文档 574 条 doc 关系逐条对照全文及引用块：

| 口径 | 命中数 | 占比 |
|---|---:|---:|
| 至少一端名称在全文逐字不出现 | 270 / 574 | 47.0% |
| 至少一端名称归一化后仍不在全文 | 259 / 574 | 约 45.9% |
| 两端都在全文但不在同一引用块 | 128 / 574 | 22.3% |

- 旧报告中的“至少一端全文不逐字出现 349（60.9%）”不可复现，不再作为基线。
- 关系描述证据分级（Go quality 接口，dataset 口径 483 条关系）：
  - `l0_description_exact=12`
  - `l1_description_normalized=7`
  - `l2_endpoints_same_sentence=10`
  - `l3_endpoints_same_chunk=87`
  - `l4a_endpoints_normalized=7`
  - `l4b_record_only=360`
  - `none=0`
- 关系描述接地：`relation_desc_total=483`，`relation_desc_grounded=473`，`relation_desc_not_grounded=10`。

## 3. Go quality 接口基线（dataset 口径）

| 指标 | 基线值 |
|---|---:|
| `total_entities` | 337 |
| `total_relations` | 483 |
| `isolated_entities` | 44 |
| `relation_desc_total` | 483 |
| `relation_desc_grounded` | 473 |
| `relation_desc_not_grounded` | 10 |
| `scope_mismatched_rows` | 0 |

- `GET /api/v1/datasets/:dataset_id/structure/graph/quality` 与 doc 级质量接口作为回归观测指标，不作为唯一准入闸门。
- “86.5% 闸 ok 率”出处尚未复核，暂不纳入基线，也不据此设置阈值。
- 读侧兼容事实：本地 Dataset `/datasets/:id/artifacts/graph` 返回 0 实体/0 关系；`/datasets/:id/artifacts/structure?kind=graph` 返回 337 实体/483 关系。平台读侧走 structure 回退并做模板选桶，不依赖空 graph 接口。

## 4. 平台读侧回归要点

平台（`/opt/git/lingzhi-ai-platform`，`agentic` 分支）已实现并纳入回归：

- 读侧优先消费编译行 / 1.1 structure 记录，补回 `source_chunk_ids`，套质量闸与实体别名映射，并按 `source_chunk_ids` 回读原文证据。
- 边证据排除图谱记录/编译 JSON，前端区分“关系依据（图谱记录 JSON）”与“原文证据”。
- 同键重复关系合并 `sourceChunkIds`、保留最长非空 `description`、按 `verified > grounded > 其它` 取最强置信度，并暴露 `stats.mergedRelations`。
- 模板/本体版本隔离：structure 多模板按 `templateIds` → `templateName` → 最大桶稳定选唯一桶；状态记录模板快照与别名表指纹，缺失/漂移或切换模板后标 `stale` 并给出可读 `progressMessage`；worker 构建阶段校验漂移并以 `RAGFLOW_GRAPH_TEMPLATE_DRIFTED` 拒绝陈旧任务。

## 5. 回归验证命令

```bash
# Go 质量接口与图谱链路
PATH=/usr/local/go/bin:$PATH bash build.sh --test ./internal/service/datasetartifact/...
PATH=/usr/local/go/bin:$PATH bash build.sh --test ./internal/ingestion/knowledge_compile/...
PATH=/usr/local/go/bin:$PATH bash build.sh --test ./internal/ingestion/component/knowledge_compiler/...

# 平台读侧 / 状态 / worker
cd /opt/git/lingzhi-ai-platform
pnpm --filter @lingzhi-ai/contracts build
pnpm --filter @lingzhi-ai/control-api typecheck
pnpm --filter @lingzhi-ai/control-api exec vitest run \
  test/agp-knowledge-status.test.ts \
  test/agp-ragflow-clients.test.ts \
  test/ragflow-graph-search-1-1.test.ts \
  test/ragflow-graph-normalize.test.ts \
  test/ragflow-job-worker.test.ts
```

## 6. 环境异常记录（非基线）

2026-12-28 现场复查发现本地 ES 的 doc 层产物与上述冻结基线暂不一致：

- doc 层仅剩 3 篇文档有图行：`9dffcba6c5784a97a78a9158a61dc400`（183 实体 / 194 关系）、`dcce4bb06f844fd89da0ca8eaa1bac11`（124 / 136）、`ea0484f2765e4e34990baf8e32ac8b17`（65 / 89）。
- `bc7ca8c2f68749f5b16f7c6f0575436a` 仅剩 80 条 chunk，无 doc 层图行。
- 汇总变为 doc 层 372 实体 / 419 关系，dataset 层仍为 337 实体 / 483 关系 + 1 meta 行；kb 总文档 1904 条（含 292 chunk）。
- 原因尚未查明；恢复方式为对缺失文档执行 graph-only recompile（不重解析、chunk 数应保持 292），恢复后再按第 1–3 节口径复核。
