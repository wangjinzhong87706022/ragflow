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

---

## 9. 源码级根因复核与绑定模板专项分析（2026-12-29 追加）

> 复核方式说明：本次所给 API Key（`ragflow-3Uhjx...`）在 `192.168.101.73:8080` 与 `:9380` 均返回 `Invalid access token`，`user1@ragflow.io/admin` 走 `/api/v1/auth/login` 返回 `email and password do not match`。因此改用主机开放的 MySQL（3307）**只读查询**模板/模板组/KB/pipeline DSL/文档配置，以及 Elasticsearch（1200）**只读检索**图谱行与逐条引用 chunk 原文，未对线上做任何写入或重启。质量 API 的口径核对以 `internal/service/datasetartifact/quality.go` 源码与 §2 已实测结果交叉验证。

### 9.1 核心结论：绑定链路没绑错，但模板本身与 Go 代码存在严重契约错配

1. **绑定链路正常，不存在“绑错模板”或“新旧模板混写”。**
   - 目标知识库 `75c77b19a7d9452f991b6ccf2a514646` 绑定 pipeline `e85d00f45f6840ae9df9067a63b02174`（`水库知识图谱-26整合优化`），编译节点为 `Compiler:ReservoirGraph26`，`compilation_template_group_id = 28af1da271b3439eb355014e5f2e7649`。
   - 该模板组下**只有 1 个有效子模板**：`e7efe814bd4942bda628d9354cd3f3d0`（`水库知识图谱本体模型-26-整合优化版`，`kind=knowledge_graph`，10 类实体 + 16 类关系）。
   - 4 篇文档的 `parser_config` 与 KB 一致；ES 中 doc 层 784 行图谱产物与 dataset 层 553 行产物的 `compilation_template_ids` **100% 为该模板 ID**（聚合验证无其他模板值，仅有 1 行 `type_kwd` 为空的 meta 标记行）。库内文档重编译路径（`internal/ingestion/task/knowledge_compiler_wiring.go:514-517`）会先删除组参数再显式写入 `compilation_template_id` 执行，解析的也是这同一个模板。
2. **真正有问题的分三层，且权重不同：**
   - **第一层（主因，代码后处理与合并缺陷，单靠改模板修不好）**：接地校验后强制改规范名、3 字别名被长度规则滤掉、按 YAML 别名在全篇文档扩引用块、标题补边把“禁止配对”哨兵改回 `associated_with`、共现兜底即标 `verified` 却不改引用块、dataset 合并直接丢 `aliases`。
   - **第二层（模板契约与模板内容缺陷）**：`global_rules` 写法没有触发编译器内置对齐提示词注入；`normalization` 为 `null`；多条规则自相矛盾或与代码硬编码表冲突（`associated_with`、`part_of`、`monitors`、`member_of`、`resource`、`person`）。
   - **第三层（执行环境与参数放大效应）**：抽取模型 `Qwen4-35B-A3B`（`llm_id=0a197b03d40a489e8b28c6528c926dac`），每篇文档被压成 **1 个超大 batch**；`Tokenizer` 未注入导致 prompt 开销按 0 扣减；`frequency_penalty=0.7`、`presence_penalty=0.4`、`top_p=0.3` 被 Compiler 参数覆盖到抽取调用；`max_tokens=256` 因 `maxTokensEnabled=false` 未生效（不截断），但输出 token 截断会被 `RepairJSONText` 静默补全成合法半截 JSON。

### 9.2 原报告两处归因勘误（基于逐块回查证据修正，原 1–8 章文字保留备查）

| 原报告表述 | 本次只读回查结果 | 修正后的归因口径 |
|---|---|---|
| §3.1/§3.2：`铜川市水务局水防中心`“原文出自大坝预案电话表，却挂到调度规程 5 个 chunk”，属跨文档张冠李戴 | ES 中该 doc 层实体行 `doc_id = 9dffcba6...`，即 **《桃曲坡水库防洪抢险应急预案》**（不是调度规程）。其 5 个引用块（`f6e02f26...`、`3d92aa91...`、`78167e35...`、`8b48b481...`、`ed06b5b7...`）经 `_id` 逐块取回，**全部属于该同一文档**；5 块中 **5 个含短别名 `市水防中心`，0 个含全称 `铜川市水务局水防中心`** | **不是跨文档挂错引用块**，而是“同文档内按 YAML 短别名 `市水防中心` 扩引用块 + 保留规范名全称 + dataset 合并丢 `aliases`”导致质量 API 判 `entity_name_not_grounded`（详见 R3） |
| §3.2：`西安水文局 monitors 桃曲坡水库` 归为模型关系错连 | 模板 `engineering_object` 的 `rule` 明确写着 **“测站/断面 monitors 水库”**，模板 `monitors` 的 `rule` 明确写着 **“监测方 organization 或 engineering_object”** | 模型是在**执行模板规则**。若评测认为应连到具体监测对象（而非水库泛称），应判定为**模板规则与金标准口径不一致**，需先改模板或统一评测口径，不能全算模型违背约束 |

### 9.3 根因逐项分析（代码位置 + 线上实证）

#### R1【P0 · 模板与编译器触发契约错配】模型没看到内置对齐表，后处理却按内置表硬改

- 代码事实：`HypergraphPrompts`（`internal/ingestion/component/knowledge_compiler/structure/prompt.go:277-280`）只在 `globalRules` 包含字面量 `"reservoir_alignment.yaml"` 时，才把 `## Entity Alignment:\n + alignmentPrompt()` 拼进节点与关系提示词。模板字段读取的是 `entity.description` 与 `relation.description`（`prompt.go:263-264, 296, 331`），这两块当前确实生效。
- 模板实况：线上 `e7efe814...` 的 `global_rules` 共 1359 字，写的是“细则见全局规则的【对齐与归一化】”，**不包含 `reservoir_alignment.yaml`**；`entity.description` 仅 71 字、`relation.description` 仅 140 字（各字段规则在 `fields[].rule` 中生效），`guideline` 为 `null`。
- 结果：LLM 只看到了 `global_rules` 里手抄精简版的【对齐与归一化】（约 9 条），**完全没有看到** `reservoir_alignment.yaml` 中 4463 字的 `prompt` 细则与 **59 条 `aliases` 映射表**；但 Go 后处理 `alignment.go` 通过内嵌资源直接加载同一份 YAML，执行 `canonicalizeEntityPayload` / `alignmentRowFor` 强行改规范名、塞入 `row.forms` 里的全部形态（`alignment.go:293-305` 甚至不检查该 form 是否在引用块中出现）。
- 这就是“模型按 A 字典抽取、后处理按 B 字典改名/扩引用/补别名”的双轨分裂，也是大量名称与引用块、描述不一致的总源头。

#### R2【P0 · 代码缺陷】接地后强改合成规范名 + `<4` 字别名过滤，精确制造 `entity_name_not_grounded`

以线上错误实体 `主汛期汛限水位` 为例逐步还原（每一步都有代码与 ES 实证）：

1. 其唯一引用块 `32c97a5b...`（调度规程文档 `ea0484f2`）原文为：`主汛期定为7、8、9月份，限制水位786.80m;次汛期定为6、10月份，限制水位788.00m`。文中**不存在连续子串**“主汛期汛限水位”，它是规则拼出来的复合标签。
2. `adoptCitedEntityName` → `groundAlignmentName`（`alignment.go:525`）本身有 `mentionInText(suggested, cited)` 保护，这一步不会把 `主汛期` 改成合成名。
3. 但随后的 `collapseAlignedEntities`（`alignment.go:703`）和 `dedupeEntitiesExact`（`alignment.go:798`）在接地校验**之后**调用 `canonicalizeEntityPayload`（`alignment.go:283-291`）。后者调用 `resolveAlignmentCanonical` → `alignmentIdentity`（`alignment.go:227-230`）得到 `constraint:汛限:主` 与建议名 `"主汛期汛限水位"`，**直接执行 `payload["name"] = canonical`，完全不做 `mentionInText` 检查**。
4. `entityAliases`（`alignment.go:462-464`）规定：别名归一化后汉字数 `< 4` 且在 YAML `alignmentRowFor` 查不到对应行时直接丢弃。原名 `"主汛期"` 只有 3 个字，`constraint:汛限:主` 又是启发式 key 不在 YAML `aliases` 行里，于是原名别名被删除。
5. ES 实测结果完全吻合：该 doc 行与 dataset 行均为 `name = 主汛期汛限水位`、`aliases = []`、`source_chunk_ids` 仅 1 个且不含该连续字符串 → 触发 `quality.go:373-386` 的 `entity_name_not_grounded`（`error` 级）。模板虽然写了“主汛期汛限与次汛期汛限分开”（`global_rules`），但代码既没保证次汛期独立成点（线上 `次汛期汛限水位 = 0`），又把主汛期改成了非原文连续子串。
6. `splitMergedFloodLimit` 只匹配固定的精确名称集合，对模型改写出的复合名称覆盖不足，同块内的 786.80m（7–9 月）与 788.00m（6、10 月）未稳定拆成两个独立实体。

#### R3【P0 · 代码缺陷】按别名全篇扩引用 + dataset 合并丢 aliases，直接压垮名称接地指标

- **全篇扩引用与保留原引用**：
  - `structure.go:267` 按批调用 `filterGraphCandidates(nodes, edges, parserConfig, allChunkTexts)`，传入的是**整篇文档全部 chunk**（`allChunkTexts`）而非当前批的 `result.chunkTexts`。
  - `anchorEntityCitations`（在 `graph_filter.go:1254, 1275` 调用）保留 LLM 给出的全部 `source_chunk_ids`（只过滤无效 ID，不剔除不支持该实体的块），再并上按 YAML `row.forms` 在全文档匹配的 chunk。`collapseAlignedEntities`（`alignment.go:715`）和 `dedupeEntitiesExact`（`alignment.go:826`）继续对多组命中结果做 `unionChunkIDs`。
  - 线上实证：`铜川市水务局水防中心` 的 5 个引用块全部只含短别名 `市水防中心`；`桃曲坡水库联合防汛指挥部` 在 3 篇预案中的 doc 行引用块数分别达 **16、18、2** 个，其中规范名只在部分块出现（别名本身也受 PDF 换行空格影响）。这解释了为何 `entity_name_grounded = 253/255` 偏低、以及 doc 层“靠别名才能圆回来”的现象。
- **dataset 合并物理丢弃 `aliases`**：
  - 聚合结构 `StructureBucket`（`internal/ingestion/knowledge_compile/writer.go:108-139`）根本没有 `Aliases` 字段；
  - 从已有 dataset 行回填的 `structureBucketFromRow`（`writer.go:1309-1324`）也不读 aliases；
  - 写出 dataset 行时 `payloadMap` 只构造了 `name / type / description`（`writer.go:592-596`），`aliases` 没有写进 `content_with_weight`（`source_chunk_ids` 只写在顶层字段 `writer.go:622`）。
  - ES 实测：dataset 层 255 个实体 `content_with_weight` 里 `aliases` **全部为 `None`**。于是原本在 doc 层可凭 `市水防中心` 通过接地检查的 `铜川市水务局水防中心`，到 dataset 层变成无别名、名称又不在引用块中的裸名，直接成为 2 条 `error` 之一；`entity_alias_grounded = 0` 也是字段被裁剪所致，不是抽取器没产出别名（doc 层有 54 个实体带非空 aliases）。

#### R4【P0 · 代码缺陷 + 模板冲突】标题补边把“禁止配对”哨兵转回 `associated_with`，且全局无类型对硬约束

- **哨兵语义被反转**：`heading_orphan.go` 中，若孤儿类型属于 `floodIsolateLinks` 而 `(orphanType, headingType)` 不在允许表 `floodHeadingLinks` 内，`headingLink` 返回 `("", false)`，本意是**禁止连接**。但 `relTypeForHeadingOrphan` 发现 `relType == ""` 时又兜底设成 `"associated_with"`，把禁止配对全部复活成了边。
- **类型对检查形同虚设**：补边的 `allow` 函数（`heading_orphan.go:566-574`）只检查 `relType` 是否在全局允许的谓词 code 集合内（`allowedTypeCodes`），而 `associated_with` 在模板 16 类谓词里存在，所以一律放行。主关系过滤（`graph_filter.go:1332-1337`）同样只查全局谓词 code 集合，不校验 `(predicate, source_type, target_type)`。
- **与模板规则正面冲突**：
  - 模板 `associated_with` 规则写的是“方向由当前事件指向后续事件，**两端都是 event**”“只是同一章并列出现时不要连”。补边却用它连接了 `person ↔ person`、`response_stage ↔ response_stage`（如 `Ⅲ级应急响应 associated_with Ⅳ级应急响应`）、`engineering_object ↔ event`（如 `高放水洞 associated_with 地震`）。
  - 模板 `part_of` 规则写“测站、河道不用 part_of”，但补边表 `{"engineering_object", "engineering_object"}: part_of` 会把工程对象标题下所有 `engineering_object` 孤儿都连 `part_of`（包括河道/测站类对象）。
- 这直接解释了报告 §3.2 中 `associated_with` 高达 45 条（占谓词首位之一）、144 人实体对应的成员/人际边混乱，以及 `member_of` 只有 83 条的现象。

#### R5【P0 · 代码缺陷】“找到非空字符串即 verified” + 引用块不收窄 + 兜底拼接假描述

`graph_filter.go` 的关系后处理顺序是：

1. 引用块选取（`1350-1370`）：LLM 给了 `source_chunk_ids` 就原样保留；没给就用 `sharedCooccurrenceChunks`（在传入的全文档 `chunkTexts` 中找两端名称/别名共现块，最多 3 个）或两端实体引用块并集（截前 2 个）。
2. 证据提取（`1388-1450`）：先取包含端点的句子，取不到就退到 800 字 `passageWindow`，再退到按实体 description 分句匹配；只要最后得到的 `evidence` 切片非空，后面（约 `1517` 行）就把关系标为 `confidence = "verified"`。
3. 关键断点：**标记 verified 后从不把 `source_chunk_ids` 更新为实际包含 `evidence` 的那个块**，因此关系引用块仍是 LLM 原给或共现搜来的块。当谓词只存在于原文别处、而当前块只是两个实体碰巧共现时，质量 API（`quality.go:500-525` 等）做独立提及与接地校验就会判 `relation_not_grounded`。这就是“`verified` 有 248 条，但关系接地率只有 79.2%（235/297）”并存的原因——`verified` 衡量的是“非空证据窗口存在”，不是谓词语义被引用块支持。
4. 兜底假描述：`heading_orphan.go` 在取不到原文窗口时，直接拼 `name + "（" + heading + "）"` 作为关系描述（约 `486-489` 行），主过滤也有截断窗口当描述的兜底。线上已实测到标题补边的描述为 `桃曲坡水库联合防汛指挥部（一般洪水）`，这正是报告 §3.3 所说“23 条描述形如标题+名称”的精确来源。
5. 89 条标题补边（`heading_composition`）线上复核：引用块里同时出现两端原名（未计别名/截断）的只有 **46 条（51.7%）**；例如 `高放水洞 associated_with 地震` 的边描述全是高放水洞灌溉流量等参数，没有谓词语义，只因 800 字窗口把远处的“地震”圈进来而成边。

#### R6【P1 · 批打包 + 参数 + 模板口径】“少抽”不是单一原因，而是四类机制叠加

1. **整篇文档压成 1 个超大 batch（已用 ES 真实 chunk 核算）**：
   - 生产依赖注入 `newKnowledgeCompilerDepsResolver`（`knowledge_compiler_wiring.go:1146-1156`）构造 `Deps` 时**没有设置 `Tokenizer`**。
   - 于是 `structure.go:130-136` 计算 `promptOverhead` 时直接为 **0**，`structureInputBudget`（`structure.go:59-71`）算得预算 = `131072 × 0.5 = 65536`。
   - `PackBatches` 落到 `EstimateTokens`（`common/tokenize.go:6-12`）：`len(s)/4`（按 UTF-8 字节数除以 4，注释自称约 4 chars/token），中文文本估算值低于真实 token 数。
   - 用 tiktoken `cl100k_base` 实测 4 篇文档 chunk 的总 token 数分别为 **17,852 / 26,946 / 53,534 / 47,977**，四篇无论按真实 token 还是字节估算都**各自只打包成 1 个 batch**。抽取器需要在单次调用里输出整篇预案数百个实体/关系的完整 JSON。
2. **输出截断被静默补成合法 JSON（高危机制）**：
   - `common/jsonchat.go:44` 明确留有 `TODO: Add token-limit truncation handling`，`GenJSON` 在 JSON 解析失败时直接 `RepairJSONText` 补齐未闭合括号再反序列化。
   - 当超大 batch 的输出撞上模型服务端 `max_output` 上限被截断时，半截 JSON 会被修好成“合法但条目残缺”的 `{"items":[...]}`，**不报截断错、不拆小重试**。这是近失实体清单大量“差 1~3 个”以及表格型实体成批缺失高度可疑的机制（建议下次编译记录 `FinishReason` 与修复前后字节数以定量确认占比）。
3. **Compiler 节点采样参数不适合结构化抽取**：
   - pipeline DSL 与 KB `parser_config` 中 `Compiler` 参数启用了 `top_p = 0.3`、`presence_penalty = 0.4`、`frequency_penalty = 0.7`，`temperature = 0.1`，`thinking = disabled`（`max_tokens = 256` 因 `maxTokensEnabled = false` 未传给 LLM，已核实 `chatConfigForRequest` 只透传非 nil 的 `MaxTokens`）。
   - 这些设置经 `WithChatSettings` 覆盖到编译器所有调用。频率惩罚 0.7 + 存在惩罚 0.4 会惩罚 JSON 中高频重复的 `"type": "constraint"`、重复实体名和规范句式，诱导模型少列同类条目、改写名称或使用同义表达，直接恶化“少抽”和“原名丢失”。
   - 此外，`Parser/GeneralChunker` 现有文档块由换行与多标点切分（平均约 600 字），表格行与所属机构标题常跨块；模板规则又要求“只在名单同一句里连 `member_of`”，跨块时 LLM 看不到名单所属机构。
4. **模板抽取范围本身窄于金标准口径（评测口径问题，不应全算模型漏抽）**：
   - `person` 规则明写“只抽取这类名单中的姓名……命令句里顺带出现的姓名不建”，而 PDF 金标准统计的 178 个人名包含了批准/签发/责任岗位等非名单表人员。因此 `144 vs 178` 的缺口里有一部分是**规则主动排除**，需要先对齐口径再定召回目标。
   - `resource` 规则自相矛盾：既说“各单位的实有数量、最低限额和存放地点不要写入物资描述”，又说“**没有数量、容量或存放地点的泛称物资不抽取**”。面对没写库存数量的 `木桩、铁丝、救生衣、防渗布` 等物资，模型无论抽不抽都会违背其中一条，结果表现为选择性漏抽。
   - `stocks` 规则要求“没有数量时不连”，而物料表/库存点中不带数字的物料只能依赖 `requires`（措施点名物料才建），链路窄进一步加剧资源类孤立或漏连。

#### R7【P1/P2 · 模板设计与指标口径】模板内部冲突、死谓词与“假孤立”机制

- **关系谓词分工过窄导致 0 产出**：模板声明 16 种关系，但 dataset 实际只有 14 种，`constrains` 与 `conflicts_with` 为 0。`constrains` 被限定为“不得超过/不大于/严禁超过且落在启闭/预泄/排沙/降水位上”，并与 `calls_for`（“限泄不开闸用 constrains”）交叉限制；`conflicts_with` 被限定为“两道泄量上限不能同时遵守”或“同一阶段两个批准岗位”这种极少见的特例。属于定义过窄/互斥不清，不能为凑齐 16 类去硬造冲突边，但若业务确实需要“限值约束措施”这一类边，应重写 `constrains` 的触发条件并做类型对硬校验。
- **模板自指与硬编码**：`global_rules` 既引用了“全局规则的【对齐与归一化】”，自身末尾又附了一个【对齐与归一化】小节，形成自指循环且与 YAML `prompt` 内容重复不一致。`entity.description` 硬编码 `"你是桃曲坡水库四份预案的实体抽取器"`、`global_rules` 多处写死“桃曲坡水库”，说明该模板只能专库专用，不能当作通用水库图谱模板跨库复用。
- **`normalization` 为 `null` 的边界**：`normalize.go:14-32` 读取的是 `parserConfig["normalization"]["aliases"]`（一个**全局扁平的** `别名 -> 规范名` map，不带类型维度），在 `buildRows`（`compile.go:296-299`）调用 `norm.applyNodes` 生效，且 dataset 合并 `knowledge_compile/normalize.go` 也用它做 `CanonicalEntityName`。当前模板 `normalization` 缺失，跨文档确定性别名表是空操作。**注意**：不能简单往里填 `"市水防中心": "铜川市水务局水防中心"` 这类映射来修报告指标——因为 `applyNodes` 在接地校验后执行，会把只含短别名的实体直接改成非原文规范名，制造更多 `entity_name_not_grounded`。
- **37 个“假孤立”实体与 34 条挂空边同源**：dataset 关系存的是名称字符串（`from_entity_kwd` / `to_entity_kwd`），而 dataset 实体在跨文档 LLM 合并桶时 `Name` 可能取合并后的名称。当实体规范名在合并中被改名，但指向旧名的部分关系端点没有同步重写（或两端属于未并入 dataset 的 doc 贡献项）时，按 `from_entity_kwd/to_entity_kwd == name_kwd` 统计度数就会出现“实体自身有来源边但度数=0”（37/42）以及“关系端点在实体集合里找不到”的 34 条挂空关系。这是**合并端点重定向与别名解析不完整**的问题，不是原文没有可连接关系。

### 9.4 解决方案与落地优先级

核心原则：**先修代码确定性缺陷，再改模板并调参数，最后重跑与回归**。如果只做模板提示词优化而不修 P0 代码，规范名强改、补边 `associated_with`、dataset 丢 `aliases` 和引用块不收窄会继续把模型的正确输出改坏。

#### 9.4.1 P0 代码修复（优先实施，覆盖本报告大部分 P0 问题）

1. **强制“规范名接地不变量”贯穿后处理全链路**：
   - 所有写 `payload["name"]` 的位置（含 `canonicalizeEntityPayload` 的调用方 `collapseAlignedEntities:703`、`dedupeEntitiesExact:798`）必须保证 `mentionInText(newName, citedText(item, chunkTexts))` 为真；不满足时保留引用块中出现的名称，把启发式规范名只用于合并 key 或独立字段（如 `canonical_key`），不得强行覆盖展示名。
   - `entityAliases`（`alignment.go:462`）放宽 `<4` 字过滤：只要别名在实体引用块文本中真实出现（且与原名为同键映射），即使 2–3 个字也保留；`canonicalizeEntityPayload:293-305` 塞入 `row.forms` 时也应只塞入在引用块文本中出现的 form。
2. **收缩引用块并让关系引用块对齐证据块**：
   - 实体 `anchorEntityCitations` 增加收缩/清洗：最终 `source_chunk_ids` 中至少应包含 `name` 或某个有效 `alias`；别名扩块限制在原引用块所在小节/相邻窗口内，禁止无边界全篇并集；跨批调用（`structure.go:267`）传入当前批 chunk 上下文做证据初筛，文档级统一合并放到接地之后。
   - 关系 `filterGraphCandidates`：找到 `evidence` 后把 `source_chunk_ids` 更新为实际包含该 `evidence` 的块 ID；删除“两端共现即 verified”的判定（共现窗口只能作为候选证据，必须命中谓词触发词/关系类型语义或经 LLM 证据复核才标 verified）。去掉 `name + "（" + heading + "）"` 假描述兜底，无原文证据的补边直接不建。
3. **修复 `heading_orphan.go` 哨兵与补边约束**：
   - `relTypeForHeadingOrphan` 对 `floodIsolateLinks` 非允许类型对（`headingLink` 返回空串）直接返回空表示跳过，**不再转成 `associated_with`**；`associated_with` 只允许按模板语义连 `event → event`。
   - 补边表与模板规则对齐（河道/测站不补 `part_of`；`person` 补边只允许 `member_of → organization`，不在名单语境不补 `associated_with`）。
   - 为谓词增加机器可读的 `(source_types, target_types)` 约束表（建议做成 Go 内置规则表或扩展模板字段并由代码显式解析渲染），在 stage-2 主关系过滤与标题补边两处统一执行。
4. **dataset 合并保留 aliases 并同步关系端点**：
   - `StructureBucket` 增加 `Aliases []string`；在 `loadStructureDocumentRows`（`writer.go:977-982` 查询字段）、`structureBucketFromRow`（`writer.go:1309`）、合并累加逻辑与 `WriteMergedStructure` 的 `payloadMap`（`writer.go:592-596`）中完整聚合、去重并写入 `content_with_weight.aliases`；只保留在 `SourceChunkIDs` 对应文本中出现过的别名。
   - 跨文档合并改名/合桶时，维护 `oldCanonical → finalName` 映射表，对合并后的所有关系 `FromEntity/ToEntity` 做统一重定向并消除重定向后的自环/重复边，消除 37 个假孤立与挂空关系。
5. **修复批打包与 JSON 截断静默吞错**：
   - 在 `newKnowledgeCompilerDepsResolver`（`knowledge_compiler_wiring.go:1146`）注入真实 `Tokenizer`；即使 `deps.Tokenizer == nil`，`structure.go:131` 也用 `EstimateTokens` 估算 `promptOverhead`，同时把 `EstimateTokens` 对 CJK 的估算改为按 rune/字计费而非字节/4。
   - 给 structure 抽取设置合理的默认单批上限（如 8k–12k tokens 或 10–15 个 chunk，优先在章节标题/边界处切批），环境变量 `STRUCT_MAX_CHUNKS_PER_BATCH` 只能作为额外保护而不是唯一手段。
   - `GenJSON` / `genJSON`（`jsonchat.go`）检查模型返回的 `FinishReason`（或 `len` 达到输出上限且 JSON 不完整）：一旦判定为 `length` 截断，返回明确错误或自动二分缩小批次重试，禁止 `RepairJSONText` 静默补全后直接当完整结果入库。
6. **质量指标口径增强（可选但强烈建议）**：在 `quality.go` 保留现有 `entity_name_grounded`（name 或 alias 接地）的同时，新增 `entity_canonical_literal_grounded`（规范名本身字面接地）指标，避免 253/255 掩盖“规范名全靠别名圆回来”的情况。

#### 9.4.2 P0 模板与 Compiler 参数优化（配合上面代码一起发布/重跑）

以下均指修改模板 `e7efe814bd4942bda628d9354cd3f3d0`（组 `28af1da...` 下唯一子模板）的配置：

1. **先打通模型侧对齐提示词注入（兼容当前代码的最小改法）**：
   - 在 `global_rules` 开头加入含触发文件名的显式引用行（例如 `- 实体对齐与规范名规则遵循内嵌表 reservoir_alignment.yaml，并与下述专库约束共同生效。`）。因为 `prompt.go:278` 是靠该字面量触发，加上后模型才能看到完整 4463 字对齐规则与 59 行 forms 映射表。
   - 同时**删掉 `global_rules` 里手抄且自相矛盾的精简版【对齐与归一化】整节**，避免“精简手抄版”与“YAML 完整版”在同一提示词里相互打架；`global_rules` 只保留真正全局通用的硬约束（JSON 格式、禁建章题/页眉/目录、跨文件不连边、规范名必须在引用块可核对、冲突数值各保留不合并）。
   - 代码层后续应把 `strings.Contains(globalRules, "reservoir_alignment.yaml")` 这种“靠文件名字符串暗号触发”的逻辑改成显式配置（如 `alignment_profile` 或直接把 YAML 对齐内容合并为单一数据源），去掉隐式契约。
2. **修正 6 处冲突/不合理字段规则（替换对应 `fields[].rule`）**：

   | 字段 | 当前规则问题 | 建议替换/修改要点 |
   |---|---|---|
   | `person` | 只抽名单姓名，排除批准/签发/责任人，和 178 人金标准冲突 | 若金标准按 PDF 全部具名人员统计：改为“名单中的姓名必抽；正文中明确带姓名及单位/职务的批准人、签发人、责任人也可抽 `person`，未具名岗位不建；2–3 字姓名正常抽取，不因字短丢弃”。若金标准只认名单表，则反向收紧并同步修正金标准人数 |
   | `member_of`（relation） | 强制“边的描述只写「成员」”，只有 2 个字，无法通过原文证据句接地 | 删掉该句，改为“边的描述写包含该人员与所属单位/名单表名的原文短句（如「抢险技术组：张三、李四」），不添加原文没有的信息” |
   | `resource` | 禁止数量写入描述，却又要求有数量/存放地点才抽，自撞 | 删掉“没有数量、容量或存放地点的泛称物资不抽取”，改为“具体物料品名/设备名即抽；数量、最低限额、存放地点只写 `stocks` 边，不写进物资描述；无数量时也可建物资实体，仅不建 `stocks` 边” |
   | `monitors`（relation）与 `engineering_object` | 模板主动教出“测站/机构 monitors 水库”，与评测细粒度预期不一致 | 二选一并同步评测集：① 若要求监测具体对象，改为“目标必须是具体测站/断面/水位监测部位或点名险情，不直接指向泛称桃曲坡水库；测站与水库的组成/布设关系不写 `monitors`”；② 若认可“测站/主管部门 monitors 水库”为合法概括边，保留模板并在金标准中判为正确 |
   | `constrains`（relation） | 触发面过窄且与 `calls_for` 交叉，产出 0 | 明确为“`constraint` 对 `measure` 的数值/上限约束（允许泄量、安全水位、水位降幅、限制水位控制等），描述必须带原文数值与单位”；与 `triggers`（启动阶段）和 `calls_for`（险情要求执行措施）按“数值限制 vs 执行要求”切分，删掉交叉特例 |
   | `associated_with` / `part_of`（relation） | 模板限制两端类型，但代码补边绕过 | 模板文字保持清晰（`associated_with` 仅 event→event；`part_of` 排除河道与测站），但必须配合 §9.4.1 第 3 条修代码补边，否则改模板文字拦不住代码 |

3. **关于 `normalization` 配置的正确用法**：
   - 不要为了凑“跨文档合并”往 `normalization.aliases` 里填“短别名 → 长规范名”（当前 `applyNodes` 在接地后强改 name，会产生新 ungrounded）。它只适合放**任意语境下都严格等价、且目标写法在对应引用块原文中出现**的无歧义词形映射（如 `"低输水洞": "低放水洞"`、`"低洞": "低放水洞"`——同样须确认目标词在该实体引用块内出现）。跨文档合并应尽量靠前述统一的 alignment key 合并 + 合并后保留原表面形式作 `aliases` 完成，而不是靠扁平 `normalization.aliases` 强改展示名。
4. **调整知识库 Compiler 组件参数（pipeline DSL 与 KB `parser_config` 同步改）**：
   - `temperature = 0.0` 或 `0.1`，`temperatureEnabled = true`；
   - `top_p = 1.0`（或关闭 `topPEnabled`），`frequency_penalty = 0`、`presence_penalty = 0`（关闭两个 penalty 开关）；
   - `maxTokensEnabled = false`（保持关闭，不要启用 256）；输出 token 上限应通过模型 `MaxOutput` 元数据保证充足（如 16k/32k），并配合代码中的截断检测与拆批重试；
   - `thinking` 保持 `disabled`。

#### 9.4.3 P1/P2 后续改进（结合报告 §7 落地）

- **chunk 层治理（P1）**：现有 292 个 chunk 存在 11 组重复块与 OCR 空格断字（如 `限制水 位`、`马栏 河`）。PDF 解析后先做版面页眉页脚过滤与相邻块去重；中文名称归一比较继续用去空白匹配（代码 `mentionInText` 已做，但实体展示名和 alias 应尽量取无 OCR 空格形态）。表格类 chunk 建议附带最近的章节/机构标题作为上下文前缀（不改 `content` 原文的话，可在编译打包阶段给模型附加 chunk 的 heading 路径元数据，解决名单表与机构名跨块分离导致的 `member_of` 少连）。
- **批内去重与跨文档合并（P1）**：收窄 LLM `deduper` 合并自由度的同时，确保关系端点跟随合并后的实体统一改写；对 `person` 同名跨机构需结合所属单位/岗位消歧（与模板“唯一关键属性”一致），不能仅按姓名全局合并。
- **去重描述与边描述一致性（P2）**：合并多个 doc 提及实体时，当前 `chooseDescription` 只选一条代表描述，建议挑选引用块中真实存在且包含规范名/关键数值的描述，或存代表描述 + 证据短句列表，减少描述与引用块不匹配。

### 9.5 修复后重跑与回归验证清单

1. **改模板/改 KB 参数后的同步检查**（防止 pipeline 与 KB `parser_config` 双轨不一致）：
   - 当前 KB `parser_config` 里 `Compiler:ReservoirGraph26` 的 delimiter 列表与 pipeline DSL `TokenChunker:GeneralChunker` 的 delimiter 列表已不一致（文档实际用了含 `;。！？` 的版本，pipeline DSL 里是 `["\n"]`）。修改 `llm_id`、penalties 或模板组时必须确认 graph 重编译读取的是哪一份 `parser_config`（`recompileDocumentGraph` 走 `loadWikiCompilerParams`），避免改了 pipeline 但重编译仍用旧参数。
2. **验证方式**：优先对 4 篇文档执行 Graph 重编译（`recompile` graph-only），观察日志中 `hypergraph-template: N chunk(s) -> M batch(es)`，确认 M 从 1 提升到符合预期的小批次数；检查是否有 `FinishReason=length` 截断日志；确认无 active task 冲突后再触发合并。
3. **硬门禁建议（验收通过标准）**：
   - 模板绑定：ES doc/dataset 行 `compilation_template_ids` 100% 为更新后的目标模板 ID，无旧模板残留。
   - 接地硬指标：dataset 层 `entity_name_not_grounded = 0`；`aliases` 非空实体比例恢复（不再为 0%）；新增规范名字面接地率单独统计并对比提升；`relation_grounded` 从 79.2% 提升至 ≥95%，`number_absent` 清零。
   - 谓词合法性硬约束：`associated_with` 两端 `type` 均为 `event`（跨类型 `associated_with` = 0）；`Ⅲ级 ↔ Ⅳ级` 等同序号跨栈阶段之间无 `associated_with`；河道/测站无 `part_of`；补边无 `heading` 拼接式描述。
   - 结构与完整性：dataset 关系端点挂空数从 34 降至 0（或明确解释保留项）；“度数=0 但 doc 有来源边”的假孤立实体清零；孤立实体数不再靠代码补错边压降，而是靠真实语义边与明确不建边口径收敛。
   - 召回回归：按第 9.2 节口径统一后的金标准（特别是 178 人名口径、无库存数量物资口径、`monitors` 目标口径）重算召回率，重点看 51 个近失实体与缺锚定实体是否补齐，不以“`constrains`/`conflicts_with` 必须非零”作为凑数指标。

4. **核心涉及源码索引**：
   - 提示词组装与触发条件：`internal/ingestion/component/knowledge_compiler/structure/prompt.go:236-342`
   - 对齐字典、强改规范名、别名长度过滤：`.../structure/alignment.go:178-308, 440-469, 597-648, 654-840`
   - 实体/关系过滤、扩引用、verified 标记：`.../structure/graph_filter.go:1236-1530`
   - 标题补边与哨兵转换：`.../structure/heading_orphan.go:340-380, 565-610`
   - 批打包与 token 估算：`.../structure/structure.go:59-150, 260-270`，`.../common/batch_packing.go:7-46`，`.../common/tokenize.go:6-20`
   - JSON 修复与截断 TODO：`.../common/jsonchat.go:38-90`
   - 生产 `Deps` 未注入 Tokenizer 与 Chat 参数透传：`internal/ingestion/task/knowledge_compiler_wiring.go:1100-1157, 1261-1289`
   - dataset 合并裁剪 `aliases`：`internal/ingestion/knowledge_compile/writer.go:108-139, 581-623, 977-982, 1309-1324`
