# 桃曲坡水利知识图谱构建质量：独立评审与既有报告复审（综合报告）

- **评审日期**：2026-12-21
- **评审对象**：本地 RAGFlow v1.1.0，数据集 `23ba85e453a84fc390519b71db4a40c7`（桃曲坡标签库 4 份 PDF）的知识图谱产物
- **数据来源**：Elasticsearch 索引 `ragflow_70b07912929b42e2b2ed3dfe17898ed6`（实时查询 + 2026-12-21 09:43 全量快照 `/tmp/graph_page{1,2,3}.json`）
- **被复审文档**：`docs/superpowers/research/2026-12-21-knowledge-graph-quality-review.md`
- **方法**：ES 实时聚合核对字段与分层 → 快照全量 2332 行重算全部指标 → 对 dataset 级 597 条关系逐条人工语义复核 → 对旧报告每条结论逐项验证

---

## 0. 一句话结论

图谱**数据层结构完好**（无悬空端点、无自环、描述 100% 完整），正确口径为 **424 实体 / 597 关系**；旧报告的核心缺陷「26 条 null 端点关系」**并不存在**，是分析时把 doc 级与 dataset 级两层产物混算产生的伪问题。真正的问题集中在**语义层**（谓词误用、同一事实多谓词重复、别名分裂、附录名跨文档歧义、险情与预警体系碎片）和**可达性层**（旧图谱 API 返回空、agentic 检索双层重复、`mention_count_int` 恒为 1）。

---

## 1. 复核口径：索引里有两层图谱产物

这是旧报告出错根源，必须先讲清。

| scope_kwd | type_kwd | 行数 | payload 端点字段 | 顶层端点列 | source_doc_ids | source_chunk_ids | available_int | 时间范围 |
|---|---|---|---|---|---|---|---|---|
| dataset | entity | 424 | `name/type/description` | `name_kwd` | 有 | 有 | 1 | 12-17 17:16→18:29 |
| dataset | relation | 597 | **`from`/`to`** | `from_entity_kwd`/`to_entity_kwd` | 有 | 有 | 1 | 同上 |
| doc | entity | 644 | `name/type/description` | `name_kwd` | 无 | 有 | 1 | 同上 |
| doc | relation | 666 | **`source`/`target`** | `from_entity_kwd`/`to_entity_kwd` | 无 | 有 | 1 | 同上 |
| dataset | kg_build_meta | 1 | 无 | 无 | 无 | 无 | 0 | 12-17 18:30:15 |

要点：

1. **两层都带顶层 `from_entity_kwd`/`to_entity_kwd`**（666 / 597 行全部存在），端点从不缺失。doc 层 payload 用 `source`/`target` 只是写入口径差异（`internal/ingestion/component/knowledge_compiler` 写 doc 级，`internal/ingestion/knowledge_compile/writer.go:553` 写 dataset 级 `from`/`to`）。
2. **两层都来自同一次构建**（时间戳同为 2026-12-17 17:16–18:29），doc 层不是残留旧产物，而是合并前的原始产物，设计上共存。
3. dataset 层是 doc 层的合并结果：唯一三元组 597 ⊂ 609，**合并丢弃 12 条**（见 §2.6）。
4. **正确口径**：dataset 级 = 424 实体 / 597 关系；doc 级 = 644 实体行 / 666 关系行（609 唯一三元组）；两层并集仍是 609。
5. 旧报告的 623 = 597 + 26：它只解析 payload 的 `from`/`to`，把 666 条 doc 级关系全部读成 `(None, None, type)`，去重后塌成 26 个"幽灵自环"。

---

## 2. 独立评审结果

### 2.1 结构完整性（优）

| 指标 | dataset 级 | 判定 |
|---|---|---|
| 实体 / 关系 | 424 / 597 | 密度合理（1.41 边/点） |
| 实体类型 / 谓词 | 23 / 26 | 覆盖水利核心对象 |
| 实体描述缺失 | 0 | ✅ |
| 关系描述缺失 | 0 | ✅ |
| 端点为空的关系 | **0** | ✅（旧报告的 26 条不成立） |
| 自环 | **0** | ✅ |
| 端点不在实体集中的关系 | **0** | ✅ 引用完整 |
| 孤立实体 | 39（9.2%） | ⚠️ 混合型，见 §2.3 |
| 全部行携带 `compilation_template_ids` | 2331/2331（= `df446802...`） | ✅ 可追溯到模板 |

### 2.2 语义质量：对 597 条关系逐条人工复核

判定标准：谓词是否符合本体定义、方向是否正确、描述是否支持该谓词。

**结论：约 56 条（9.4%）存在谓词误用或方向错误；另有 34 组同一事实被 2–4 个谓词重复表达（涉及 75 条边，多余 41 条）。** 旧报告"抽样显示语义准确率高"的结论不成立——问题不是噪声，而是**系统性模式**。

| 模式 | 数量 | 典型证据 |
|---|---|---|
| `manages` 被当成"负有职责"的兜底 | 14/18 | `耀州区交通运输局 -manages-> 桃曲坡水库大坝`（描述：负责抢险车辆30辆）；`中国电信耀州区分公司 -manages-> 大坝`（描述：通讯线路维护） |
| `caused_by` 方向反或主语错 | 6/10 | `坝体滑坡 -caused_by-> 溢洪道右岸高边坡滑坡`（描述：地震导致土坝滑坡）；`溢洪道及高低洞口被漂浮物堵塞 -caused_by-> 溃坝洪水`（因果倒置）；`泥沙调度 -caused_by-> 降雨量`（主语应为泥沙） |
| `upstream_of` 错误 + 与 `downstream_of` 矛盾 | 2/5 错，1 组矛盾 | `桃曲坡水库 -upstream_of-> 沮河`（描述：向下游泄放生态用水）与 `桃曲坡水库 -downstream_of-> 沮河` 并存；`桃曲坡水库 -upstream_of-> 岔口引水枢纽`（描述是泄放生态流量，非空间关系） |
| `threatens` 用于"本体自身缺陷" | 3 | `大坝坝体裂缝 -threatens-> 桃曲坡水库大坝`、`放水塔塔体裂缝、位移 -threatens-> 放水塔`（应建模为 has_defect） |
| `triggers` 用于"上报/通知" | 3 | `放水塔塔体裂缝、位移 -triggers-> 中心灌溉科`、`溢洪道右岸高边坡裂缝… -triggers-> 陕西省桃曲坡水库灌溉中心`（应为 reports_to） |
| `responds_to` 预警级别建模错误 | 4 | 一般/较重/严重/特别严重四级**全部** `-responds_to-> 溃坝洪水`，而描述分别讲 20 年/100 年/1000 年一遇洪水量级 |
| `triggers` 同义反复 | 4 | 四个预警级别 `-triggers-> 启动应急响应`（真正的触发方是阈值/降雨） |
| `warns` 级别—颜色映射错乱 | 5 | `大坝安全应急指挥机构 -warns-> Ⅲ级黄色预警`（描述把 Ⅲ/Ⅱ/Ⅰ 级一并挂到黄色） |
| `indicates` 误用 | 2/4 | `降雨量 -indicates-> 桃曲坡水库`（描述是预报预警），且与同对的 `triggers` 重复 |
| `supplies` 方向反 | 1 | `高放水洞 -supplies-> 桃曲坡水库`（高放水洞是水库的组成部分） |
| `belongs_to` 误用 | 4 | `QPQ2×25t固定卷扬式启闭机 -belongs_to-> 溢洪道平面钢闸门`（方向反，且与 `operates` 重复）；`陕西飞龙水利水电工程有限公司 -belongs_to-> 灌溉中心`（该公司是承包商，描述为其总经理列入防汛名单） |
| `operates` 主语非操作者 | 3 | `溢洪道加闸工程初步设计报告 -operates-> 溢洪道`；`溢洪道平面钢闸门 -operates-> 溢洪道`；`枢纽管理站 -operates-> 兴利调度单`（填表） |
| `cites` 主语与描述不符 | 2 | `柳林水文站 -cites-> 水文情报预报拍报办法`（描述是"严格执行"，非编制依据） |

**同一事实多谓词重复（34 组 / 75 条边，多余 41 条）**，前 5 类组合：

| 组合 | 组数 | 说明 |
|---|---|---|
| `operates` + `regulates` | 5 | 调度规程 → 防洪/供水/灌溉/生态/泥沙调度，同一章节事实建了两条边 |
| `belongs_to` + `located_in` + `part_of` | 4 | 大坝/溢洪道/高放水洞/低放水洞 → 桃曲坡水库，同一"枢纽组成"事实建了三条边 |
| `manages` + `operates` | 4 | 灌溉中心/市水务局/市防指/联防指挥部 → 桃曲坡水库 |
| `belongs_to` + `part_of` | 3 | 闸门 → 放水洞 |
| `located_in` + `supplies` | 2 | 桃曲坡水库 → 耀州区/铜川市 |

**枢纽污染（度分布与构成）**——旧报告只给了度，没给构成：

| Hub | 出度 | 构成 |
|---|---|---|
| 桃曲坡水库汛期调度运用计划 | 69 | `related_to` 55 + `cites` 13 + `regulates` 1；目标类型：material 20、regulation 15、exhibit 6、indicator 5、operation 5、hazard 5、river 4… |
| 桃曲坡水库调度规程 | 40 | `cites` 15 + `related_to` 9 + `operates` 7 + `regulates` 7 + `warns` 1 + `applies_to` 1 |
| 桃曲坡水库 | 25 | `supplies` 7 + `constrained_by` 7 + `upstream_of` 4 + `located_in` 3 + 其他 4 |

计划实体的 69 条出边里，**20 条是物资库存清单**（洋镐、雨衣、铁锨、铅丝、编织袋、草袋、彩条布、救生圈、应急灯、电缆、石料、砂料、桩木、橡皮舟…）、6 条是附表引用——缺的是"清单/引用"谓词，而不是"文档实体不该有出边"。

### 2.3 实体归一化：比旧报告严重得多

**(a) 15 组已确认的同实体别名，影响 231/597 条边（38.7%）**

| 别名对 | 触及边数 |
|---|---|
| 桃曲坡水库汛期调度运用计划 / 汛期调度运用计划 | 98 |
| 桃曲坡水库大坝 / 主坝 | 28 |
| 桃曲坡水库溢洪道 / 溢洪道 | 27 |
| 桃曲坡水库枢纽管理站 / 桃曲坡水库枢纽站 | 23 |
| 陕西省桃曲坡水库灌溉中心（另有"省桃曲坡水库灌溉中心"等写法） | 22 |
| 桃曲坡水库联合防汛指挥部 / 桃曲坡水库联防指挥部 | 13 |
| 沮河 / 沮水河 | 10 |
| 陕西省水利厅 / 省水利厅 | 5 |
| 挑流鼻坎 / 挑流坎 | 4 |
| 中心灌溉科 / 省桃曲坡水库灌溉中心灌溉科 | 3 |
| 陕西省防汛抗旱总指挥部 / 省防汛抗旱总指挥部 | 3 |
| 2010年7·24洪水 / 2010年7月24日洪水 | 3 |
| 2003年8.29洪水 / 2003年8月洪水 | 3 |
| 高放水塔 / 放水塔 | 3 |
| 桃曲坡水库工程巡查工作制度 / 水库工程巡查工作制度 | 2 |

这些别名直接制造重复与矛盾边，例如 `沮河→石川河`（`feeds_into` + `part_of`）与 `沮水河→石川河`（`part_of`）并存；`刘根战` 同时连到"枢纽管理站"和"枢纽站"；`杨一波` 同时连到两处。名称互相包含的实体对实测 **190 对**（旧报告写 50 组）。

**(b) 8 个实体在 doc 层与 dataset 层类型不一致**（合并时二选一，检索读哪层就看到哪种类型）：溢流堰/挑流鼻坎（structure↔spillway）、桃曲坡水库枢纽站/枢纽管理站（station↔organization）、汛期调度运用计划/大坝安全管理应急预案/防洪抢险应急预案/大中型水库汛期调度运用规定（regulation↔operation）。

**(c) 附录/附表实体名跨文档歧义（26 个 exhibit 中 7 个）**——`附件1` 在 4 份文档里是 4 种东西：洪水特征数据 / 水库工程特性表 / 水文工程特性表 / 预案附件清单第 1 项；`附件3` 既是"枢纽平面布置图"又是"险情及抢险情况报告表"；`附件4` 既是"泄洪输水建筑物纵横剖面图"又是"大坝安全鉴定报告书"；`附件5`、`附件8`、`附表7` 同理。dataset 级按名称合并后，这些边的事实指向是错的（涉及 15 条边）。`表1/表2/表4/表5/表6/表7` 与 `附表1…附表7` 又是两套编号。

**(d) 险情实体碎片化（34 个 hazard，实际约 12–15 个）**——模板专门为这批文档增强了 `hazard`，但归一化没跟上：

- 高边坡类 6 个变体：溢洪道旁高边坡滑坡 / 溢洪道右岸高边坡滑坡 / 溢洪道右岸高边坡裂缝、位移、坍塌 / 高边坡裂缝开裂 / 高边坡滑塌体阻塞溢洪道及高低放水洞 / 库岸边坡坍滑
- 渗漏类 10 个：坝肩渗漏 / 土坝渗漏 / 坝体大面积渗漏 / 坝体局部渗漏 / 大坝坝基和绕坝渗漏 / 坝前渗漏漏水点 / 绕坝渗流异常 / 浸润线渗出点偏高 / 水库大坝渗流破坏 / 坝体渗透破坏
- 裂缝类 3 个、滑坡类 3 个

**(e) 预警级别四套体系并存，3 个孤儿**——`一般/较重/严重/特别严重预警级别`（4）、`Ⅰ级红色/Ⅱ级橙色/Ⅲ级黄色/Ⅳ级蓝色预警`（4）、`Ⅰ–Ⅳ级应急响应`（4）、`Ⅰ/Ⅱ/Ⅲ/Ⅳ级预警`（4）、`抗震减灾一/二/三级预案`（3），共 19 个 alarm。其中 `Ⅰ级预警`、`Ⅱ级预警`、`Ⅲ级预警` 度为 0（孤立），是前两套的重复命名；文档本身明确要求"两者序号级别不同不得合并"，所以正确做法是建立映射而不是合并，但重复命名必须消除。

**(f) 孤立实体 39 个**是混合型，不能一概视为"低频材料可接受"：真缺口（副坝、东干渠、东支渠进水闸、渭河、铜川市人民政府、卢军、樊军纪、启闭机、发电机）与噪声（袋类、投光灯具、木桩、塑料薄膜、土工膜）并存。

### 2.4 `related_to` 兜底分解（166 条 = 27.8%）

旧报告只说"偏高"。按主语/宾语类型分解后，**约六成有精确谓词可用**：

| 主语类型 | 条数 | 可用谓词 |
|---|---|---|
| regulation（文档） | 64 | 其中 20 条指向 material（库存清单）、6 条指向 exhibit（附录引用）→ `mentions`/`inventory_of`/`has_appendix` |
| person | 36 | 全部是任职/职责（"××任站长/指挥长/科长"）→ `member_of`/`works_for`/`role_in` |
| organization | 27 | 职责型（"负责……"）→ `responsible_for` |
| exhibit | 13 | 附录引用 |
| 其他 | 26 | 少量真正模糊 |

同一批职责事实还被复制到两个目标上（如 `耀州区人武部` 既连"汛期调度运用计划"又连"桃曲坡水库"，`耀州区水务局`/`民政局`/`经贸局`/`公安局耀州分局`/`铜川军分区` 同样如此）。

### 2.5 覆盖度：分块级 49.6%

按 `source_chunk_ids` 与索引内 522 个普通分块比对：**259 个分块（49.6%）产出了图谱行**，四份文档分布均匀（7c99b01e 51.4%、5cca330e 51.4%、f9836424 48.2%、570289cb 45.5%）。旧报告用"四份文档关系贡献 198/185/146/122 均衡"当作覆盖度结论，掩盖了"一半正文没有进入图谱"这一事实。需要确认剩余分块是内容原因（表格、附图、纯目录）还是抽取/分块配置原因。

### 2.6 合并与跨层一致性

| 问题 | 数量 | 说明 |
|---|---|---|
| 合并丢弃的三元组 | 12 | 端点未归一化：`桃曲坡水库灌区`、`桃曲坡水库防汛调度单/执行单`、`桃曲坡水库管理单位`、`桃曲坡水库灌溉中心`、`洪水量级`、`最低控制库容1070万立方米、水位774米` |
| 同一三元组两层描述不同 | 42 | 例：`桃曲坡水库 -supplies-> 富平县` dataset 层讲灌溉面积，doc 层讲水污染影响；`高放水洞 -part_of-> 桃曲坡水库` 两层措辞不同 |
| 同一实体两层类型不同 | 8 | 见 §2.3(b) |
| 同一实体名描述变体 | 118 | 含上述别名与附录歧义 |

### 2.7 可达性与检索（实测）

| 接口 | 实测结果 |
|---|---|
| `GET /api/v1/datasets/{id}/graph` | `{"graph":{},"mind_map":{}}` — **空**。handler 只找 `knowledge_graph_kwd/type_kwd = "graph"` 的整块 blob 行（`internal/handler/dataset.go:819-830`），而当前编译器不再写这种行（`internal/ingestion/component/knowledge_compiler/structure/structure.go:300` 注明 blob 已移除） |
| `GET /api/v1/datasets/{id}/artifacts/graph` | `total_entities=0, total_relations=0` — 该接口只读 wiki 实体/关系行（`internal/service/datasetartifact/service.go:1282-1283`） |
| `GET /api/v1/datasets/{id}/artifacts/structure?kind=graph` | **424 / 597**（唯一可用路径） |
| `GET /api/v1/datasets/{id}/compilation/status` | `state=completed`，`last_completed_at=2026-12-17T18:30:17` |

代码级另有两处影响检索质量（未实跑工具验证，结论基于代码）：

1. **agentic 图谱遍历不过滤 scope**：`internal/agentic_rag/kg_service.go:229-233` 全库走查时 `scopeKwd = ""`，doc 层与 dataset 层关系都会被命中；去重按行 `id`（`:266-284`），两层 id 不同 → **同一条边会返回两次**。
2. **`mention_count_int` 恒为 1**：ES 聚合显示 1734 行全部为 1，dataset 级关系行根本没有该字段。而种子实体按 `mention_count_int` 降序重排（`kg_service.go:392-395, 564-586`）→ **排序信号失效**。
3. `kg_build_meta` 行只记 `id/kb_id/compile_kwd/create_time`，**未记模板 id、模型与参数**（行级 `compilation_template_ids` 有记，故可追溯性尚可）。

---

## 3. 对既有报告的逐条复审

| # | 旧报告结论 | 复核结果 | 判定 |
|---|---|---|---|
| 1 | 产物 2332 行（1263 关系 + 1068 实体 + 1 meta） | 与 ES 实时一致 | ✅ 正确 |
| 2 | 去重后 **424 实体 / 623 关系** | dataset 层是 **424 / 597**；623 = 597 + 26 个幽灵行 | ❌ 口径错误 |
| 3 | 实体/关系描述完整率 100% | 一致 | ✅ |
| 4 | 重名实体 0 组 | 按名称去重后必然为 0，属同义反复；真问题是 15 组别名 + 8 组类型冲突 | ⚠️ 误导 |
| 5 | **悬空/自环 26 条（4.2%），端点为 null** | 端点 0 缺失、自环 0；这 26 行是 doc 层 `source`/`target` payload | ❌ 不成立 |
| 6 | "最大硬伤"，建议从 description 回抽实体对定向修复 | 无需修复；该建议会浪费一轮重跑 | ❌ 建议作废 |
| 7 | 孤立实体 38 个（8%） | 39 个（9.2%），且含真缺口而非全是低频材料 | ⚠️ 数字接近、归因偏乐观 |
| 8 | related_to 167/623 = 26.8% | 166/597 = 27.8%；旧报告未做类型分解 | ⚠️ 数字偏差，缺关键分解 |
| 9 | 23 实体类型 / 26 谓词、类型分布表 | 与实测完全一致 | ✅ |
| 10 | 语义准确率高（抽样覆盖 26 个谓词） | 全量复核 597 条：约 56 条谓词/方向错误 + 34 组多谓词重复 | ❌ 结论相反 |
| 11 | 50 组名称互相包含，收益有限（约 4% 边），可暂缓 | 包含对 190；已确认别名 15 组影响 **38.7%** 的边，并直接制造重复/矛盾边 | ❌ 严重低估 |
| 12 | 文档实体吸收关系（69 度 hub），建议限制为 cites/applies_to/defined_by | 方向对但方案错：69 条中 20 条是物资清单、6 条是附录引用，缺的是 `mentions`/`inventory_of` 谓词 | ⚠️ 需改方案 |
| 13 | 四份文档关系贡献均衡，无遗漏 | 数字一致（198/185/146/122），但分块级覆盖只有 49.6% | ⚠️ 结论过强 |
| 14 | 历史对照：首轮 597 vs 本轮 623 | 597 才是正确值，两行不是"口径差异"而是一对一错 | ❌ |
| 15 | 未涉及 | 双层产物结构、合并丢弃 12 条、跨层 42 条描述冲突、8 条类型冲突、附录名歧义、险情/预警体系碎片、三个图谱 API 实测、agentic 双层重复、`mention_count_int` 恒 1、分块覆盖 49.6% | ❌ 全部缺失 |

---

## 4. 两份评审的差异汇总

**一致**：产物规模（2332 行）、实体类型分布、谓词数量、描述完整率、四份文档关系贡献、枢纽度数值。

**相反**：结构缺陷定性（null 端点 vs 无缺陷）、语义质量（"准确率高" vs 9.4% 谓词/方向错误 + 34 组重复）、归一化严重度（"4% 边、收益有限" vs 38.7% 边）、related_to 性质（"模板约束不足" vs 约六成可用精确谓词表达）。

**旧报告独有但需修正**：hub 约束方案（应补谓词而非禁出边）。

**本次新增**：图谱分层与正确口径、合并损失、跨层一致性、附录名跨文档歧义、险情与预警体系碎片、分块级覆盖度、图谱可达性（三个 API + agentic 检索 + mention_count）。

---

## 5. 综合问题清单与建议

| 优先级 | 问题 | 建议动作 | 是否需重跑 |
|---|---|---|---|
| P0 | 评审口径混层，导致"26 条 null 端点"伪结论 | 分析脚本一律按 `scope_kwd=dataset` 过滤；作废旧报告中该项及"定向回抽修复"建议 | 否 |
| P0 | `GET /datasets/{id}/graph` 返回空，UI 图谱页可能空白 | 改 `internal/handler/dataset.go:819-830` 读 `type_kwd ∈ {entity,relation}` 行，或前端改用 `/artifacts/structure?kind=graph` | 否 |
| P0 | agentic 图谱遍历不过滤 scope，同边返回两次；`mention_count_int` 恒 1 使种子排序失效 | `kg_service.go:229-233` 全库走查固定 `scope_kwd=dataset`（或按 id 前缀去重）；合并时聚合 mention_count | 否（读侧修复） |
| P1 | 15 组别名、190 组包含对、8 组类型冲突 | 模板加 canonical naming + 别名表；合并阶段做别名折叠与类型投票 | 是 |
| P1 | 附录/附表名跨文档歧义（`附件1` 四义） | 附录类实体名强制带文档前缀（如 `大坝预案-附件1`） | 是 |
| P1 | 34 个 hazard 实际约 12–15 个；19 个 alarm 四套体系、3 个孤儿 | 险情实体归一；预警级别保留四套但建立显式映射，删除 `Ⅰ/Ⅱ/Ⅲ级预警` 重复命名 | 是 |
| P1 | 谓词误用/方向错误约 56 条；34 组多谓词重复 | 模板补方向规则（upstream/downstream、caused_by、supplies、threatens）与职责边界；`part_of`/`belongs_to`/`located_in` 三选一；`manages` 限定为管理关系 | 是 |
| P1 | related_to 166 条中约六成可用精确谓词 | 模板新增 `mentions`/`inventory_of`/`member_of`/`responsible_for`/`reports_to`/`approves`，并对 related_to 加负面约束 | 是 |
| P2 | 49.6% 分块无图谱产出 | 抽查未产出分块内容，确认是内容原因还是分块/抽取配置原因 | 视结论 |
| P2 | 合并丢弃 12 条三元组 | 随别名表修复自然解决（端点未归一化是主因） | 是（随 P1） |
| P2 | 42 条跨层描述冲突 | 明确检索只读 dataset 层，或合并时保留多描述并标注来源分块 | 否 |
| P2 | `kg_build_meta` 缺模板 id/模型/参数 | 写入 `compilation_template_ids` 与模型信息，便于版本对比 | 否 |

**不建议做的事**：为"null 端点"做回抽修复；为 623/597 的差异重跑；为"文档实体禁止出边"而裁剪现有边。

---

## 6. 复核方法与可复现命令

```bash
# 分层与字段核对
ES=http://elastic:<pass>@127.0.0.1:1200; IDX=ragflow_70b07912929b42e2b2ed3dfe17898ed6
curl -s "$ES/$IDX/_search?size=0" -H 'Content-Type: application/json' -d \
 '{"aggs":{"scope":{"terms":{"field":"scope_kwd"},"aggs":{"type":{"terms":{"field":"type_kwd"},
   "aggs":{"from_kwd":{"filter":{"exists":{"field":"from_entity_kwd"}}},
           "mc":{"terms":{"field":"mention_count_int"}}}}}}}'

# 接口可达性
curl -H "Authorization: Bearer $KEY" http://127.0.0.1:8080/api/v1/datasets/$DS/graph
curl -H "Authorization: Bearer $KEY" "http://127.0.0.1:8080/api/v1/datasets/$DS/artifacts/structure?kind=graph"
```

指标重算脚本（本次使用）：`/tmp/kg_audit.py`（分层与基础指标）、`/tmp/kg_audit2.py`（schema/悬空/冲突/包含）、`/tmp/kg_audit3.py`（分层统计与跨层对比）、`/tmp/kg_audit5.py`（hub 构成/related_to 分解/附录歧义/合并损失）、`/tmp/kg_audit6.py`（别名影响与谓词逐条检查）；全量关系清单 `/tmp/rels_dataset.txt`（597 行，语义复核依据）。

---

## 附录 A：关键证据索引

- 分层与写入：`internal/ingestion/knowledge_compile/writer.go:553-605`（dataset 级 `from`/`to` + `available_int=1` + `scope_kwd=dataset`）、`internal/ingestion/component/knowledge_compiler/component.go:453-458`（doc 级 `scope_kwd=doc`）
- 读取与合并：`internal/ingestion/knowledge_compile/reader.go:552-556`（从 `from_entity_kwd`/`to_entity_kwd` 还原端点）
- agentic 遍历：`internal/agentic_rag/kg_service.go:229-233`（不过滤 scope）、`:266-284`（按行 id 去重）、`:392-395` 与 `:564-586`（mention_count 排序）
- 旧图谱接口：`internal/handler/dataset.go:819-830`（只找 `graph` blob 行）；blob 已移除说明：`internal/ingestion/component/knowledge_compiler/structure/structure.go:300`
- wiki 图谱接口：`internal/service/datasetartifact/service.go:1282-1283`
- 引擎过滤映射：`internal/engine/elasticsearch/chunk.go:1946-1956`（`knowledge_graph_kwd` → `type_kwd OR knowledge_graph_kwd`）
