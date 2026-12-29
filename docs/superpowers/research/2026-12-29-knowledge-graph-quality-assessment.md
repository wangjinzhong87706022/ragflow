# 桃曲坡知识图谱质量评估与改进建议（2026-12-29）

- **评估对象**：Dataset `lingzhi-kb-f046dce5c0479072-g1`（`75c77b19a7d9452f991b6ccf2a514646`），Go 1.1.0 P2 单链路 graph-only recompile 产物
- **对照口径**：MinIO 中 4 份原始 PDF 文本、ES 中 292 个解析 chunk、doc 层 447 实体 / 337 关系、dataset 合并图 255 实体 / 297 关系
- **结论**：结构性指标较旧基线明显好转，但质量 API 判 `fail（未通过）`；存在少抽、多抽、错抽、弱连/错连、孤立节点与描述接地不足，**足以支撑检索与浏览，尚不宜作为权威知识图谱对外发布**

---

## 1. 本次构建的图谱

| 层级 | 实体 | 关系 | 明细分项 |
|---|---:|---:|---|
| doc 层 | **447** | **337** | 运用计划 35/31、防洪抢险预案 146/94、大坝安全预案 119/101、调度规程 147/111 |
| dataset 合并图 | **255** | **297** | doc 层 297 个唯一三元组 1:1 落到 dataset 层 |

- 4 份 PDF 共 **292 个 chunk**（53/64/80/95），graph-only recompile 未重解析。
- doc 层实体 447/447 `verified`；关系 248 `verified` + 89 `grounded`（89 条全部带 `heading_composition=true`，属 P2 标题挂靠补边）；54 个 doc 实体带非空 `aliases`。
- 实体类型分布：person 152、organization 92、resource 42、engineering_object 35、constraint 35、measure 33、response_stage 22、event 16、hazard 12、dispatch 8。
- 关系谓词分布（14 种）：`member_of` 119、`responsible_for` 66、`associated_with` 45、`stocks` 28、`applies_to` 23、`acts_on` 17、`triggers` 13、`monitors` 7、`part_of` 6、`precedes` 4、`threatens` 4、`governs` 3、`requires` 1、`calls_for` 1。

---

## 2. 质量 API 结果

`GET /api/v1/datasets/:id/structure/graph/quality`（dataset 口径）：

- **结论**：`grade=fail`，`grade_label=未通过`，`conclusion=未通过`，`error_count=104`，`warning_count=139`。
- **error 检查**：
  - `entity_name_not_grounded`：2（「主汛期汛限水位」「铜川市水务局水防中心」）
  - `relation_not_grounded`：102（引用块中没有独立同时出现两端；较短名称仅出现在更长实体名内不算证据）
- **warning 检查**：
  - `grounded`：88（只有 grounded 级证据，多跳检索不使用）
  - `number_absent`：17（描述中的数字在引用块找不到）
  - `isolated_entity`：34（孤立实体，占 255 的 13.3%）
- **关键指标**：
  - `entity_name_grounded=253/255 (99.2%)`
  - `entity_alias_grounded=0`
  - `relation_grounded=195/297 (65.7%)`
  - `relation_desc_grounded=283/297 (95.3%)`，`relation_desc_not_grounded=14`
  - `numbers_grounded=1109/1126 (98.5%)`
  - `verified_rows=464`，`grounded_rows=88`，`missing_confidence=0`
  - 结构健康项全为 0：自环、悬空端点、重名、方向冲突、未知类型/谓词、等级别名冲突、`scope_mismatched_rows`
- **关系证据分级**：`L0_description_exact=77`、`L1_description_normalized=1`、`L2_endpoints_same_sentence=12`、`L3_endpoints_same_chunk=93`、`L4a_endpoints_normalized=18`、`L4b_record_only=96`、`none=0`。
- **API 口径注意**：`chunks_total=0 / chunks_with_graph=0`（dataset 口径统计不到 chunk）；`entity_alias_grounded=0` 是因为 **54 个带 aliases 的 doc 实体在合并到 dataset 层时 aliases 全丢失**（dataset 255 实体 0 别名），并非 doc 层没有别名。

### 与冻结基线对比

| 指标 | 冻结基线 | 本次 P2 产物 |
|---|---:|---:|
| doc 实体 / 关系 | 515 / 574 | 447 / 337 |
| dataset 实体 / 关系 | 337 / 483 | 255 / 297 |
| `entity_name_grounded` | 203/355（57.2%） | **253/255（99.2%）** |
| `relation_grounded` | 105/499（21.0%） | **195/297（65.7%）** |
| 关系证据 L0 原文精确 | 12 | **77** |
| `isolated_entities` | 44 | 34 |
| `scope_mismatched_rows` | 0 | 0 |

按既定决策，质量接口作为回归观测指标，不作为唯一准入闸门；但本轮 API 判 `fail`，且人工复核确认存在实质问题。

---

## 3. 原始 PDF 与解析 chunk 对照

从 MinIO 取回 4 份原 PDF 抽取文本核对：

- PDF 抽取文本（pypdf）归一化后约 11.6 万字，解析 chunk 合计 **168,149 字**（约 1.45 倍）。差异来自表格/HTML 展开、图片 OCR 与页眉页脚重复：292 个 chunk 中有 **11 个重复文本**，存在 OCR 串码（如「日日日口桃曲坡水库溢洪道纵剖面图…」）。**图谱的事实上限已被 chunk 质量约束**，部分错抽源自解析层。
- 原文核对：「主汛期为7、8、9月份，限制水位786.80m；次汛期为6、10月份，限制水位788.00m」在 PDF 与 chunk 中均有，但原文从未出现「主汛期汛限水位」「次汛期汛限水位」合成词。
- 「铜川市水务局水防中心」在 PDF 与 chunk 中各出现 1 次（大坝预案 `bc7ca8c2` 电话表），图谱却将其归属到调度规程 `9dffcba6` 的 5 个 chunk，导致引用块接地失败。这不是幻觉，而是**归属 chunk 张冠李戴**。

---

## 4. 实体质量评估

### 4.1 少抽（原文有、chunk 有、图谱无）

| 名称 | PDF/chunk 出现 | 图谱 | 说明 |
|---|---:|---:|---|
| 红星水库 | 5 / 5 | 0 | 对齐表 canonical，未驱动补抽 |
| 尚书水库 | 6 / 6 | 0 | 同上 |
| 马栏河 | 12 / 12 | 0 | 同上 |
| 突发水污染 | 3 / 3 | 0 | 对齐表 event，未抽 |
| 漫顶 | 10 / 10 | 0 | 对齐表 event，未抽 |
| 次汛期汛限水位（788.00m） | 原文明确 | 0 | 主/次汛期未拆成两条独立约束 |
| 中心防汛抗旱专家组 | 2 / 2 | 1 | 调度规程有，大坝预案缺 |

- 「马栏河引水口」「陈家坡雨量站」等对齐表词条在原始 PDF/chunk 中实际 0 次命中（原文仅列举「陈家坡、大峪、黄堡…」共享雨量站），属对齐表词条与原文不符，应核对后再决定是否建点。

### 4.2 多抽（描述/条件/职务短语被当成实体）

- 名称 >30 字：`降雨强度大于120mm/h或柳林断面实测流量大于2600m3/s`（32 字，整句启动条件被当成 constraint）。
- 短名被同 doc 长名包含 42 组，典型：
  - `溢洪道` 与 `溢洪道7孔闸门全部无法开启，并遭遇10年一遇以上洪水`
  - `（2）坝体出现大面积渗漏` 与 `（2）坝体出现大面积渗漏，且下游出现翻砂冒水现象`
  - `发电机` 与 `柴油发电机组`
- 152 个 person 实体（34%）大量来自电话表/人员名单，跨预案重复，信息密度低且易产生无意义边。
- 「主汛期汛限水位」为合成名，原文不存在，被 API 判 `entity_name_not_grounded`。

### 4.3 错抽 / 归属错误

- 「铜川市水务局水防中心」原文出自大坝预案电话表，却挂到调度规程 5 个 chunk 上。
- 「桃曲坡水库联合防汛指挥部」在运用计划、防洪抢险预案中引用块不含规范名（原文用「联合防汛指挥部」「水库联防指挥部」），属合法 canonical 归一但 dataset 层 aliases 丢失，API 无法解释而判不接地。
- 实体名带入错字：「严重情况在1天内**上上**报中心灌溉科」。

---

## 5. 关系质量评估

### 5.1 连接正确的部分

- 248 条 `verified` 关系整体可靠：双端同句 45 条，双端同块 191 条（含 L3 93 + L4a 18）。
- 例：「铜川市水务局 --responsible_for--> 汛期严禁长时间超汛限水位运行」对应「由铜川市水务局审查」；「桃曲坡水库枢纽管理站 --stocks--> 石料」对应「枢纽站物资库实有石料40立方米」。
- 119 条 `member_of` 基本对应人员名单与所属机构，但 96 条描述是概括性文字而非原文逐字片段。

### 5.2 错连 / 弱连（主要问题）

1. **89 条 `heading_composition=true` 标题挂靠边是最大风险源**，其中 43 条 `associated_with` 多条仅为消孤立而连：
   - `高放水洞 --associated_with--> 地震`：同 chunk 分别讲工程参数与地震风险，无直接语义关系。
   - `李卫岗 --associated_with--> 范琦`、`吴斌 --associated_with--> 唐小峰`、`张振华 --associated_with--> 唐小峰`：同一人员/职务表的相邻行，不是业务关系。
   - `Ⅲ级应急响应 --associated_with--> Ⅳ级应急响应`、`Ⅰ级应急响应 --associated_with--> Ⅳ级应急响应`：不同响应等级互连，无原文依据。
   - `主汛期汛限水位 --associated_with--> 防洪调度`：描述仅「调度依据\n主汛期汛限水位」，而该 chunk 3.4「调度依据」实为降雨/洪水预报，语义错配。
   - 19 条 `organization --responsible_for--> 组织淹没区群众安全撤离` 由标题补边批量挂给多个机构，需按原文逐条核实。
2. **方向/谓词偏差**：
   - `西安水文局 --monitors--> 桃曲坡水库`：原文为「结合西安水文局预报的洪峰流量Qm」做洪水预报，并非监测水库。
   - `柳林水文站 --monitors--> 桃曲坡水库`：实为测柳林断面流量再推求入库流量，对象应为断面/入库径流。
   - `岔口断面 --associated_with--> Ⅰ级防御`：描述「入库径流\n岔口断面」，同 chunk 讲 P=75% 设计年径流，与 Ⅰ级防御无关。
3. **API 判 102 条 `relation_not_grounded`**：`quality.go` 要求两端在引用块中各自独立出现（短名不能只出现在更长实体名内），`stocks`、`member_of` 与标题补边大量不满足；既有统计口径偏严成分，也确有真实弱证据。

### 5.3 关系描述准确性

- 逐字来自引用块 92/337（约 27%）；归一化命中 5；其余 240 条为概括改写、人员职务摘要（96）、物资限额摘要（28）或标题+名称（23）。
- 概括类多数与原文事实一致，但存在数字/对象漂移：API 报 17 条 `number_absent`（如「桃曲坡水库枢纽管理站 --stocks--> 石料」描述「另需储备块石2400m3」不在其引用块）。
- 结论：描述可读性尚可、API bigram 接地率 95.3%，但**严格逐字可回溯比例偏低**。

---

## 6. 孤立节点

- dataset 口径 **34 个孤立实体**（13.3%）；doc 层若剔除 89 条标题补边，孤立实体升为 **121 个**，说明 P2 补边将 87 个原本孤立的节点强行连上，其中一部分连接不可靠。
- 孤立实体三类：
  - 人员：任晓瑞、周六记
  - 物料/物资：木桩、橡皮船、土工膜、草袋、防汛抢险舟、挖掘机和装载机
  - 条件/调度/险情短语：「紧急情况在1小时内上报中心灌溉科」「严重情况在1天内上上报中心灌溉科」「泥沙调度」「兴利调度」「优先满足城镇居民生活用水」「大坝坝体裂缝」「抗震减灾一级/二级预案」
- 其中木桩/草袋/土工膜、泥沙调度/兴利调度、上报时限约束本应与 `stocks`/`governs`/`triggers` 建立真实连边，属**应连未连的少连**。

---

## 7. 归因与改进方案

### P0：收紧标题挂靠补边（消除假边）

- `repairHeadingOrphanRelations` 的 `associated_with` 兜底过宽（43 条）。建议仅允许有明确标题归属或业务谓词的情形，**禁止 person↔person、不同 response_stage 之间、工程对象↔无关 event 的纯连通边**；宁可保留孤立节点，也不要假边。
- 对 `heading_composition=true` 的 89 条边逐条复核 `responsible_for`（31 条）与 `triggers`（10 条）是否存在同职责批量误挂。
- 修改位置：`internal/ingestion/component/knowledge_compiler/structure/heading_orphan.go`。

### P0：修复实体规范名接地与 chunk 归属

- 「主汛期汛限水位」由 `splitMergedFloodLimit`/`floodLimitName` 合成、原文不存在，且次汛期一条丢失。建议按原文「主汛期…限制水位786.80m / 次汛期…限制水位788.00m」拆成两条**接地名称**，并校验生成名必须在引用块出现。
- 「铜川市水务局水防中心」归属 chunk 错误，建议在 `adoptCitedEntityName`/`anchorEntityCitations` 中优先按规范名/forms 在原 chunk 中定位，禁止把别名表跨文档套用到不含该表述的文档。
- 修改位置：`structure/alignment.go`、`structure/graph_filter.go`。

### P1：对齐表驱动确定性补抽（解决少抽）

- 当前对齐表只用于规范已有实体名与合并判断，没有做原文锚点召回。建议对 canonical/forms 在 chunk 中做确定性匹配补建实体（如红星水库、尚书水库、马栏河、突发水污染、漫顶），并先清理对齐表中原文 0 命中的词条（马栏河引水口、陈家坡雨量站等）。
- 修改位置：`structure/alignment.go` + `reservoir_alignment.yaml`。

### P1：抑制描述/条件短语与电话表人员多抽

- 对 `constraint`/`measure` 名称长度与句式（分号、顿号列举、整句启动条件）设上限，保留原文条件在 description 而非 name。
- 对表格类 person 做名单去重/降权，避免同一人在多文档反复建点并产生无意义 `member_of`/`associated_with`。
- 修正错字实体名（如「上上报」）。
- 修改位置：`structure/graph_filter.go`（`splitSemicolonConstraints`）、`structure/prompt.go`（实体规则/骨架）。

### P1：dataset 合并保留 aliases

- doc 层 54 个实体带 aliases，dataset 层 0 个，导致 `entity_alias_grounded=0` 且规范名接地失败无法自解释。建议在 dataset 合并时 union aliases，并在 `quality.go` 的接地判定中优先使用 aliases。
- 修改位置：`internal/ingestion/knowledge_compile/writer.go` 或 dataset 合并逻辑、`internal/service/datasetartifact/quality.go`。

### P2：关系谓词与证据链精修

- 校正 `monitors` 的对象（断面/入库径流而非水库）、`西安水文局` 的 `forecasts`/`provides_forecast` 谓词。
- 对 `member_of`/`stocks` 的概括性描述补充逐字原文证据句，提高 L0/L2 比例；对 17 条 `number_absent` 做数字回溯校验。
- 解析层治理：去除 11 个重复 chunk 与 OCR 串码，降低图谱事实噪声。

---

## 8. 参考与复现

- 交接文档：`docs/superpowers/research/2026-12-28-knowledge-graph-p2-go-handoff.md`
- 冻结基线：`docs/superpowers/research/2026-12-28-knowledge-graph-quality-regression-baseline.md`
- 质量接口实现：`internal/service/datasetartifact/quality.go`
- P2 编译器：`internal/ingestion/component/knowledge_compiler/structure/{alignment,graph_filter,heading_orphan,merge,prompt,structure}.go`

本报告所有数字来自对 ES 全量行（292 chunk、447 doc 实体、337 doc 关系、255 dataset 实体、297 dataset 关系）、4 份原始 PDF 文本与质量 API 实测结果的直接统计。
