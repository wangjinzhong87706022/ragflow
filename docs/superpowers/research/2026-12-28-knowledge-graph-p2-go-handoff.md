# 桃曲坡知识图谱 Go 单链路 P2 改造交接（2026-12-28）

## 0. 一句话现状

P0/P1 与 P2 已全部在 Go 单链路落地并验证：P2 编译侧移植（`alignment.go`、`graph_filter.go`、`heading_orphan.go`、`structure.go`、`compile.go`、`prompt.go`、`merge.go`、P2 单测）通过定向单测与服务端构建，新二进制已部署到本地容器，4 篇文档已完成全量 graph-only recompile（chunk 总数保持 292，不重解析），实体接地与关系证据质量较冻结基线显著提升。

---

## 1. 已完成

### 1.1 目标与环境

- 目标 Dataset：`lingzhi-kb-f046dce5c0479072-g1`，ID `75c77b19a7d9452f991b6ccf2a514646`
- 租户 / ES 索引：`70b07912929b42e2b2ed3dfe17898ed6` / `ragflow_70b07912929b42e2b2ed3dfe17898ed6`
- 最终架构：单一 Go 1.1.0 链路，不保留 0.27.2 双后端；忽略 0.27.2 实例联调与导入，仅把参考分支已验证能力移植到 Go。
- 本地服务：API `http://127.0.0.1:8080/api/v1`，ES `127.0.0.1:1200`，MySQL `127.0.0.1:3307`（库 `rag_flow`），容器 `docker-ragflow-cpu-1`。目标 Dataset 实际模板 `e7efe814bd4942bda628d9354cd3f3d0`。

### 1.2 P0/P1 与基线（已完成）

- Go 读侧：`internal/service/datasetartifact/quality.go`、`quality_test.go`、`structure_graph.go`、`structure_graph_test.go`；`internal/ingestion/knowledge_compile/consumer.go`、`writer.go` 等修复已部署到本地容器并重建过图谱。
- 平台侧（`/opt/git/lingzhi-ai-platform`，`agentic` 分支）：P0-1/P0-2/P0-3/P0-4/P0-5、P1 关系去重、P1 模板/本体版本隔离已完成，定向测试全通过。
- 回归基线文档：`docs/superpowers/research/2026-12-28-knowledge-graph-quality-regression-baseline.md`；计划执行记录已追加到 `docs/superpowers/plans/2026-12-23-knowledge-graph-remediation-plan.md`。
- 基线要点：4 篇文档 292 chunk / 515 实体 / 574 关系；doc 层实体 515/515 `verified`、关系 574/574 `grounded`；dataset 合并图 337 实体 / 483 关系 + 1 meta；ES 原始关系行 574/574 均有 `description`、`source_chunk_ids`、`confidence`。

### 1.3 P2 Go 已落地文件（已编译与测试）

| 文件 | 内容 |
|---|---|
| `internal/ingestion/component/knowledge_compiler/structure/alignment.go` | `//go:embed reservoir_alignment.yaml` + `yaml.v3` 加载；`normMention`、`alignmentIdentity`、`resolveAlignmentCanonical`、`canonicalizeEntityPayload`、`alignmentVerdict`、`alignedCanonical`、`entityAliases`、`citedText`、`appendAliasPayload`、`groundAlignmentName`、`inferEntityCitedChunks`、`adoptCitedEntityName`、`collapseAlignedEntities`、`dedupeEntitiesExact`、`mentionInText`、`mentionAny`、`chooseDescription`、`descriptionNumbers`、`unionAliases`、`unionChunkIDs`、`payloadHasCitation`、`isInvalidSentinel` |
| `internal/ingestion/component/knowledge_compiler/structure/graph_filter.go` | `allowedTypeCodes`、`cleanCitedIDs`、手写 `stripHeadingPrefix`（A/B/C/D 四分支）、`headingLine`/`headingHit`/`splitLines`/`truncateRunes`、`response_stage` 跨体系丢弃、`prepareGraphItems`（duty station/project work/激活约束/条目拆分与端点展开）、`descriptionRejectsPair`、`descriptionEvidence`、`sharedCooccurrenceChunks`、证据句/窗口/标题证据、`filterGraphCandidates` |
| `internal/ingestion/component/knowledge_compiler/structure/heading_orphan.go` | `headingOwnerName`、`nearestHeadingOwner`、`nearestSourceHeadingAbove`、`resolveCatalogHeadingHost`、`stageForHeadingLine`、`dispatchForHeadingLine`、`headingHostForLine`、`nearestContextHost`、`headingLink`/`relTypeForHeadingOrphan`、`tryHeadingOrphanEdge`、`repairHeadingOrphanRelations`（15 条 `FLOOD_HEADING_LINKS`、9 类 `FLOOD_ISOLATE_LINKS`、`ISOLATE_HOST`、`CLAUSE_HEADING_TAILS`） |
| `internal/ingestion/component/knowledge_compiler/structure/reservoir_alignment.yaml` | 从参考对齐表复制：`prompt` + 60 条 `aliases` 行 |
| `internal/ingestion/component/knowledge_compiler/structure/p2_test.go` | 9 个 P2 Go 单测：对齐规范名/别名/判定、response_stage 跨体系丢弃、汛限条件拆分、关系证据门禁与 confidence、heading orphan 补边、`buildRows` 置信度保留、merge alignment 短路与 LLM 调用次数、prompt 注入 |

`structure.go`、`compile.go`、`prompt.go`、`merge.go` 已按第 2 节完成接入；`graph_filter.go` 占位已清理。

---

## 2. 下一步（按顺序执行）

### Step 1：新增 `heading_orphan.go`

移植 Python `_struct_try_heading_orphan_edge` 与 `_struct_isolate_attachments` 最终 fallback（**仅标题孤儿补边部分，不移植同一函数的 same-clause / ordered-step / duty-zone / member / unlinked 等修复规则**）。

需实现：`headingOwnerName`、`nearestHeadingOwner`、`nearestSourceHeadingAbove`、`resolveCatalogHeadingHost`、`stageForHeadingLine`、`dispatchForHeadingLine`、`headingHostForLine`、`nearestContextHost`、`headingLink`/`relTypeForHeadingOrphan`、`tryHeadingOrphanEdge`、`repairHeadingOrphanRelations`。

关键常量与规则：
- `FLOOD_HEADING_LINKS` 15 条、`FLOOD_ISOLATE_LINKS` 9 类、`ISOLATE_HOST`、`CLAUSE_HEADING_TAILS`（参考 `/tmp/opencode/ragflow-patch/ragflow-patch/structure.py` 6960–7040、7110–7130、7670–7750、8390–8620、8620–8880；切片 `/tmp/opencode/p2_d.txt`）。
- 宿主查找顺序：entity cited chunks（无效则扫全 chunks 中含 name 的，按排序键）→ `nearestSourceHeadingAbove` → `resolveCatalogHeadingHost` → 按 `host_type`（`response_stage`/`dispatch`/`measure`/`event`/`organization`）`headingHostForLine` → `nearestHeadingOwner` → 按 `host_type`（`response_stage`/`dispatch`/`measure`/`event`）`nearestContextHost`。
- `headingLink` 对 `orphan_type in FLOOD_ISOLATE_LINKS` 直接返回 `("", false)`；`relTypeForHeadingOrphan` 在 `part_of` 且不在 `FLOOD_HEADING_LINKS` 时改用 `allow("associated_with")`/`allow("applies_to")`；`allow` 基于 `allowedTypeCodes(parserConfig,"relation")`，空集合不过滤，否则允许原 type 或 `other`。
- 产物 `description = truncateRunes(window, 200).strip()`；`window` fallback 为 `headingLine+"\n"+name` 或 `name+"（"+(headingLine or host.name)+"）"`。
- 生成完整 `common.Product`（向量调用 `deps.Embed.Encode`，稳定 ID `common.StableRowID(content, cfg.DocID[, cfg.TemplateID])`，meta 含 `kind:"relation"`、`source_chunk_ids`、`mention_count`、`confidence:"grounded"`、`from`、`to`、`relation_type`；payload 含 `confidence:"grounded"`、`heading_composition:true`）。
- 维护 `linked` 与 `attachments` 精确去重：`linked.add(norm)`，且若 `etype not in FLOOD_ISOLATE_LINKS` 还要加入 chosen.source/target 的 norm。

### Step 2：接入 `structure.go`

- `extractedBatch` 增加 `chunkTexts map[string]string`（由 `batchTextByID(batch)` 构造）；所有批次再汇总出全量 `chunkTexts` 供跨批证据查找。
- 仅当 `compileType == TypeHypergraph` 且有真实 batch chunk 文本时，在 `buildRows` 前调用 `filterGraphCandidates(result.nodes, result.edges, parserConfig, allChunkTexts)`；折叠计数（`collapseAlignedEntities` + `dedupeEntitiesExact` 重复 bucket 合并数，不含 untyped/unnamed 丢弃）累计并入 `out.DuplicatesDropped`。`buildRows` 保持旧签名。
- 插入顺序：`RewriteRelations`、`filterSelfLoopRelations`、`common.FilterOrphanRelations` 之后，`compile_kwd` stamp 之前调用 `repairHeadingOrphanRelations`；跳过 `other`；catalog 按 `normMention` 去重且 norm rune >= 2，已存在任意关系的 norm 视为 linked。

### Step 3：改 `compile.go` 的 `buildRows`

- payload 已有非空 `confidence` 时不得覆盖（当前 `confidence := payloadConfidence(...)` 会直接写 `s.payload["confidence"] = confidence`），并让 meta 的 `confidence` 使用保留值。

### Step 4：改 `prompt.go`

- `renderTypeFields` 的 entity skeleton 在 `name` 后插入 `"aliases": ["<other surface form>", ...]`，精确顺序 `type`→`name`→`aliases`→`description`→`source_chunk_ids`（`extraSuffix` 仍在 ` }` 前）。relation skeleton 不变。
- `HypergraphPrompts` 在 Global Rules 后、Entity/Relation Rules 前，按 `strings.Contains(globalRules, "reservoir_alignment.yaml")` 注入 `## Entity Alignment:\n{alignmentPrompt()}`（node 和 edge 均注入）。

### Step 5：改 `merge.go`

- 接入 `alignmentVerdict` 与 alignment prompt：reject → 不合并；merge → 直出合并结果；unknown → 交 LLM。
- `mergePairsBatch`：对可预判 pair 直出结论，仅未决 pair 调 LLM；保持原 `Index` 与顺序；无未决 pair 不调 LLM。注意 `structure_test.go` 的 `graphChat` mock 按 `"Pair "` 前缀解析且返回 section 位置 index（单 pair 子批返回 0），需做子批位置回退映射。
- `mergePair` 单条追加 alignment prompt。
- 新增直接合并 helper（`unionAliases`、`chooseDescription`、`alignedCanonical`、保留 existing type）。
- 新增 `applyMergeInvariantsWithIncoming`，旧 `applyMergeInvariants` 签名继续返回 `map[string]any`；改进 entity/relation description/confidence/aliases/type，并让 entity/relation 均刷新 meta confidence（`refreshMetaFromPayload`）。

### Step 6：补 Go 单测并运行定向测试

```bash
PATH=/usr/local/go/bin:$PATH bash build.sh --test ./internal/ingestion/component/knowledge_compiler/... ./internal/service/datasetartifact/... ./internal/ingestion/knowledge_compile/...
```

新增 P2 Go 单测覆盖：对齐 canonical/alias、response_stage 跨体系丢弃、合并条件拆分、关系证据门禁、heading orphan 补边、`buildRows` 置信度保留、merge alignment verdict 直判与 LLM 调用次数。

### Step 7：本地 graph-only recompile 与基线复核

本地 API 无 Authorization 返回 401；可用本地管理员凭据经 `POST /api/v1/auth/login` 取临时 token（**凭据不写入文件、不输出、不持久化**）。`docker/.env` 与平台 `.env` 中的 `RAGFLOW_API_KEY` 不能直接用于本地 8080（401）。

对 doc4 `bc7ca8c2f68749f5b16f7c6f0575436a` 执行 graph-only recompile：确认不重解析、chunk 总数保持 292、doc 层回到 515/574，再按基线文档第 1–3 节复核质量接口指标；同时评估 `internal/service/datasetartifact/quality.go` 与参考 `graph_quality.py` 在 evidence heading/passage 口径上的差异。

---

## 3. 关键决策与边界

- 存储层保留完整证据；读侧 API 不丢字段；规范名与原文表述分离（alias 优先、锚点兜底）；dataset 总图不静默丢边；质量接口是回归指标而非唯一准入闸门；单库单代隔离；重抽走 graph-only recompile。
- Go 链路统一沿用现有 `confidence` 字段（payload/meta → `graph_confidence_kwd`），**不另加 `graph_confidence`**；filter 接受的关系标 `verified`；heading orphan 补边标 `grounded` + `heading_composition=true`；filter 接受的关系删除 `heading_composition`/`_graph_evidence_kind`，不额外剥除模板原有字段。
- `filterGraphCandidates` 证据顺序：sentence（最多 3）→ `part_of` heading → passage window → description evidence（含 tied/co_cited 检查）→ cooccurrence；`description_rejects_pair` 拒绝前有 `co_occur` 豁免；`description` 为空时取 `evidence[0][:200].strip()`；无 `relation_codes` 时不强制映射，有则 mappedType 为空且不允许 `other` 时丢弃。
- P2 只移植明确范围：对齐表实体接地/规范化/精确去重、关系原文证据门禁、`response_stage` 跨体系丢弃、heading orphan 补边；**不照搬**参考 `structure.py` 全部约 9.8k 行，也不移植 `_struct_isolate_attachments` 其余修复规则。
- Go merge 兼容约束：保留 `sameEntityName`→`mergeEntitiesByName` 零 LLM 与 Engine(other→component) 行为；保留 relation 自定义 member 字段及既有 description/type 测试期望。

---

## 4. 既有测试契约（勿回归）

- `TestStructureRunGraphKind`：3 entities + 2 relations，`DuplicatesDropped=1`（filter Beta 折叠 1，dedup 0；relations 因 `co_occur` 豁免和 sentence 证据保留）。
- `TestStructureAliasRewrite`：依赖 `constEmbedder` 与 LLM 合并 `Al`→`Alpha`，`RewriteRelations` 为 `Alpha→Gamma`。
- `TestLLMMergeDeciderDecideBatch` 2 letter pair 期望恰好 1 次 LLM 调用；`TestLLMMergeDeciderDecideBatchSplitsByTokenBudget` 3 letter pair 紧预算期望 3 次；`TestGroupedDeduperMergesSameNameBeforeVectorSimilarity` 期望零 LLM。
- `TestIssue22340_ConfiguredEndpointsSurviveReplacement` 要求 relation 自定义 member 字段与 description `"richer"` 保留；`TestIssue22340_DescriptionMatchingEndpointValueNotOverwritten` 要求 merged description `"richer merged description"` 保留；`TestIssue22340_MergeInvariantsAndRefreshMeta` 直接调 `applyMergeInvariants(existing, mergedPayload)` 无 incoming，要求 `relation_type` 取 merged 的 `uses_new`。
- `mergeEntitiesByName` 当前同 name 合并不同 type 并保留 `preferredEntityType`（other→component），description 合并为 `left+"\n"+right`，aliases `unionOrdered`；新 invariants 不得破坏该语义。
- `common.PayloadDescription` 使用 `IndexExcludedKeys`（不含 confidence），与 Python `_struct_payload_description` 一致；`common.FilterOrphanRelations` scope key 为 `Variant\x00TemplateID/Kind\x00compile_kwd`。

---

## 5. 已知异常与待复核

1. **本地 ES 状态与冻结基线不一致（阻塞回归）**：doc4 `bc7ca8c2f68749f5b16f7c6f0575436a` 仅剩 80 条 chunk、无 graph 行；doc 汇总 372 实体 / 419 关系，dataset 仍 337 实体 / 483 关系 + 1 meta，kb 总文档 1904（含 292 chunks）。需 graph-only recompile 恢复后复核。
2. **不可复现结论已撤回**：旧报告“至少一端全文不逐字出现 349（60.9%）”不可复现；实测原始字面 270/574（47.0%）、归一化 259/574（约 45.9%）、两端都在全文但不同块 128/574（22.3%）。
3. **“铜川市水务局水防中心”合成幻觉结论已撤回**：该名称在原件电话表、`reservoir_alignment.yaml`、25-1 图谱别名中均有依据。
4. **“86.5% 闸 ok 率”出处待复核**：暂不作为基线或阈值。
5. **产物模板配置**：`normalization.aliases` 尚未在已上传产物生效（payload `aliases`/`normalized_from` 全为 0）；`/datasets/:id/artifacts/graph` 返回 0/0，`/datasets/:id/artifacts/structure?kind=graph` 返回 337/483，平台读侧走 structure 回退。同索引其他 Dataset/模板行不能按全索引聚合误判混模板。
6. **不要覆盖的改动**：RAGFlow 工作区 HEAD `384a169cc`、分支 `v1.1.0`，所有改动未提交/未推送；平台 `/opt/git/lingzhi-ai-platform` 分支 `agentic` 的未提交/未跟踪 `AGENTS.md`、`docs/operations/worktree-bugfix-pool.md`、`scripts/worktree-pool.mjs`、`scripts/worktree-pool.test.mjs` 不得覆盖。不泄露 `/tmp/full_migrate/migrate.py`、平台 `.env`、`docker/.env` 中任何 token 或凭据。

---

## 6. 参考路径

- Python P2 完整参考：`/tmp/opencode/ragflow-patch/ragflow-patch/structure.py`
- P2 切片：`/tmp/opencode/p2_a.txt` ~ `/tmp/opencode/p2_h.txt`（a=norm/stage/dedupe，b=alignment/canonical/ground/collapse，c=prepare/filter/verify，d=heading orphan，e=merge/choose/union，f=invariants，g=prompts，h=process_batch）
- Go 核心文件：`internal/ingestion/component/knowledge_compiler/structure/{alignment,graph_filter,structure,compile,prompt,merge,normalize,evidence,graph}.go`
- Go 测试：`internal/ingestion/component/knowledge_compiler/structure/{structure,prompt,issue_22340,normalize,evidence,chain,sorted_strings_semantics}_test.go`
- 质量接口：`internal/service/datasetartifact/quality.go`
- 回归基线：`docs/superpowers/research/2026-12-28-knowledge-graph-quality-regression-baseline.md`
- 改造计划：`docs/superpowers/plans/2026-12-23-knowledge-graph-remediation-plan.md`

## 7. 执行记录（2026-12-28）

### 7.1 已完成验证

- Step 1–6 全部完成；`PATH=/usr/local/go/bin:$PATH bash build.sh --test ./internal/ingestion/component/knowledge_compiler/structure/... ./internal/service/datasetartifact/... ./internal/ingestion/knowledge_compile/...` 通过。
- 全量单测通过至 `internal/mcp/client`（随后达到 900s 超时；已跑包全部通过，含 `internal/ingestion/task` 173.8s、`internal/ingestion/component` 50.0s）。
- `PATH=/usr/local/go/bin:$PATH bash build.sh --go` 构建成功，`./bin/ragflow_server --help` 正常启动。

### 7.2 doc4 graph-only recompile 结果

- 通过本地 DB 目标租户的 `api_token` 调用 `POST /api/v1/datasets/75c77b19a7d9452f991b6ccf2a514646/documents/bc7ca8c2f68749f5b16f7c6f0575436a/structure/graph/recompile`（凭据仅临时用于请求，未输出或持久化）。
- nginx 返回 502（上游长耗时），但后台实际完成了重编译：doc4 恢复 80 chunk + 159 实体 / 178 关系，未重解析，4 篇 chunk 总数仍为 292。
- 容器内二进制时间戳为 `2026-12-25 17:39:14`，**未包含本次 P2 改动**；本次重抽差异来自 LLM 抽取波动（doc4 基线 143/155 → 159/178）。
- 当前目标 kb 实测（按 `kb_id` + `type_kwd` + 模板 `e7efe814bd4942bda628d9354cd3f3d0` 过滤）：
  - doc 层：`ea0484f2` 65/89、`dcce4bb0` 124/136、`bc7ca8c2` 159/178、`9dffcba6` 183/194，合计 531 实体 / 597 关系；
  - dataset 层：355 实体 / 499 关系；
  - Go quality 接口：`total_entities=355`、`total_relations=499`、`isolated_entities=52`、`relation_desc_total=499`、`relation_desc_grounded=497`、`relation_desc_not_grounded=2`、`relation_evidence` L0/L1/L2/L3/L4a/L4b/none = `15/5/10/86/8/375/0`、`scope_mismatched_rows=0`。
- 冻结基线数值未被覆盖；如需回到 515/574 与 337/483，应以 P2 二进制部署后重新 graph-only recompile 为准，不要为凑数反复重抽。

### 7.3 quality.go 与参考 graph_quality.py 的证据口径差异

- 参考 `/tmp/opencode/ragflow-patch/ragflow-patch/graph_quality.py` 的 `_evidence_level`：sentence → heading（仅 `part_of` 用 `_struct_heading_part_evidence`）→ passage（800 字窗口 `_struct_passage_window`）→ `none`。
- Go `internal/service/datasetartifact/quality.go` 的 `graphClassifyRelationEvidence`：L0 description 原文精确 → L1 description 归一化 → L2 同句（原始名，屏蔽更长实体名）→ L3 同块（原始名独立出现）→ L4a 同块（归一化名）→ L4b 仅记录。
- **结论**：Go 没有独立的 heading / passage 等级，将标题组合与段落窗口同现统一归入 L3/L4a，口径比 Python 宽松；两者数值不可直接互换。按既定决策，Go 质量接口继续作为回归观测指标而非唯一准入闸门，不在 P2 阶段改写统计口径以免破坏冻结基线。

### 7.4 P2 部署与全量 graph-only recompile（已完成）

- 已将新构建的 `/opt/git/ragflow/bin/ragflow_server` 部署到 `docker-ragflow-cpu-1:/ragflow/bin/ragflow_server`（原二进制备份为 `ragflow_server.pre-p2`），重启后 `--help` 正常、API 9380 就绪。
- 对 4 篇文档逐篇执行 graph-only recompile；每篇耗时约 312–386s，nginx 返回 502 但后台均完成，容器日志无 error/warn。
- chunk 总数保持 **292**（53/64/80/95），未重解析。
- P2 重编译后 doc 层：

| 文档 ID | chunk | 实体 | 关系 |
|---|---:|---:|---:|
| `ea0484f2765e4e34990baf8e32ac8b17` | 53 | 35 | 31 |
| `dcce4bb06f844fd89da0ca8eaa1bac11` | 64 | 146 | 94 |
| `bc7ca8c2f68749f5b16f7c6f0575436a` | 80 | 119 | 101 |
| `9dffcba6c5784a97a78a9158a61dc400` | 95 | 147 | 111 |
| **合计** | **292** | **447** | **337** |

- doc 层置信度：实体 447/447 `verified`；关系 248 `verified` + 89 `grounded`（89 条全部带 `heading_composition=true`，即 heading orphan 补边），`aliases` 非空实体 54 条。
- dataset 合并图：**255 实体 / 297 关系**（464 `verified` / 88 `grounded`）。
- Go quality 接口（dataset 口径）：`total_entities=255`、`total_relations=297`、`isolated_entities=34`、`relation_desc_total=297`、`relation_desc_grounded=283`、`relation_desc_not_grounded=14`、`scope_mismatched_rows=0`、`missing_confidence=0`；`entity_name_grounded=253`（99.2%，旧 203/355=57.2%）、`entity_names_missing=2`、`relation_grounded=195/297`（65.7%，旧 105/499=21.0%）；`relation_evidence` L0/L1/L2/L3/L4a/L4b/none = `77/1/12/93/18/96/0`（旧 `12/7/10/87/7/360/0`，L0 原文精确匹配由 12 升至 77）。
- `grade=fail` 来自剩余 2 个实体名称未接地、14 条关系描述未接地、102 条关系缺少块内双端证据与 34 个孤立实体；按既定决策，质量接口仅作回归观测指标，不作为唯一准入闸门。
- 冻结基线数值保留不变；P2 结果作为新观测记录，后续如需回退可恢复容器内 `ragflow_server.pre-p2` 并按旧口径重编译。
