# 桃曲坡水库知识图谱质量评测报告

评测时间：2026-12-22
评测对象：dataset `23ba85e453a84fc390519b71db4a40c7`（桃曲坡标签库），ES 索引 `ragflow_70b07912929b42e2b2ed3dfe17898ed6`
口径：`scope_kwd=dataset` 的 entity/relation 行；源文为 4 份 PDF 的 522 个分块。

## 一、总体结论

| 维度 | 评分 | 结论 |
|---|---|---|
| 结构与一致性 | 95/100 | 无悬空端点、无自环、无重复身份，谓词/类型均在模板内；孤立节点 43（9.6%） |
| 幻觉/事实性 | 85/100 | 描述文本全部与源文有高覆盖率，未发现源文不存在的数字；存在个别错误引用/错误关系指向 |
| 关系语义与方向 | 50/100 | `related_to` 373/839（44.5%）过高，`responds_to` 方向混用，多个谓词存在明显误用 |
| 规范化/去重 | 65/100 | 15 组别名已消除、40 个 exhibit 已加文档前缀；仍有 7 组书名号重复、16 组近重复；`mention_count` 全为 1 |
| 覆盖度 | 60/100 | 281/522 个源分块被引用（53.8%），单文档 46%–67% |
| 类型一致性 | 70/100 | 5 个实体跨文档类型冲突；模板有 3 个实体类型/3 个关系类型未使用 |
| 溯源/证据 | 75/100 | 100% 行带 `source_chunk_ids`；但无 quote 级 evidence 字段 |

综合判断：**图谱的"结构干净度"和"事实幻觉控制"较好，但关系语义质量是当前最大短板**；`related_to` 占比和方向/谓词误用显著拉低可用性。

## 二、规模与结构

- 实体 448，关系 839
- 实体类型 23/26：response 78、organization 45、regulation 42、exhibit 40、hazard 30、material 25、person 23、equipment 20、alarm 20、threshold 19、structure 17、operation 17、gate 16、indicator 14、region 10、flood_event 9、station 5、river 5、basin 4、canal 4、reservoir 3、spillway 1、dam 1
- 未使用实体类型：article、other、pump_station
- 关系谓词 26/29，未使用：amends、exceeds、other
- 关系分布：related_to 373、responds_to 80、operates 59、cites 50、part_of 31、triggers 28、manages 27、monitors 27、constrained_by 21、defined_by 19、threatens 18、belongs_to 17、warns 12、indicates 12、feeds_into 10、supplies 10、affected 8、located_in 6、evacuates 6、measured_at 6、regulates 6、applies_to 5、caused_by 4、protects 2、downstream_of 1、upstream_of 1
- 平均度 3.75；最大度：陕西省桃曲坡水库灌溉中心 128、桃曲坡水库 91、桃曲坡水库大坝安全应急指挥机构 88
- 连通分量 48；最大分量 392（87.5%）；孤立节点 43（9.6%）
- 自环 0；悬空端点 0；重复身份 0

## 三、幻觉与事实性

### 方法
- 全量实体/关系描述与源文做双字覆盖率比对
- 提取描述中的数字并在源文中核验
- 实体/关系端点名称与源文做覆盖率比对
- 抽样人工复核低覆盖项与可疑关系

### 结果
- 实体描述覆盖率：最小 0.676、中位 0.929；低于 0.5 的 0 条
- 关系描述覆盖率：最小 0.60、中位 0.92；低于 0.5 的 0 条
- 实体/关系描述中的数字在源文中找不到的：0 条
- 实体名称双字覆盖率 ≥0.75：412/448；中位 1.0
- 低覆盖实体名称 36 条，其中绝大多数是带 `@docid` 的 exhibit（剥离前缀后仅 6 条非 exhibit：东干渠、增加巡查测次、坝体滑坡、水质指标、坝顶横墙隔断抢护裂缝、高边坡裂缝与位移），均为源文内容的概括/简称，不是编造
- 未发现凭空捏造的实体或描述；事实性风险主要体现在**关系指向/谓词错误**而不是实体描述幻觉

### 明确的问题样例
- 错误引用：`桃曲坡水库防洪抢险应急预案 --cites--> 2026年度桃曲坡水库汛期调度运用计划`，描述却是"具体抢护措施参照《桃曲坡水库防洪抢险应急预案》执行"，目标文档明显不对
- `cites` 50 条中有 16 条描述未出现目标名称（多数为"编制依据之一"或"附件为规程组成部分"，需抽检，不一定错误）
- 个别关系描述与端点语义不匹配（如 `桃曲坡水库大坝安全应急指挥机构 --related_to--> 附件1@570289cb`，描述是"7附则 1.水库工程特性表……附件1"）

## 四、关系语义与方向

- `related_to` 373/839 = 44.5%，是主要语义兜底；类型对集中为 organization→response 42、organization→organization 38、organization→person 20、organization→material 17、person→regulation 17、person→organization 16，大量本应是 `responsible_for`/`member_of`/`reports_to`/`approves`
- `responds_to` 方向混用：response→hazard 23、response→alarm 17、hazard→response 17，同一谓词双向使用
- `cites` 50：regulation→regulation 41、regulation→exhibit 8，存在 1 条明确错配（见上），16 条描述未显式出现目标
- 可疑误用样例：
  - `belongs_to`：桃曲坡水库汛期调度运用计划 → 铜川市水务局（更像审批/发布关系）
  - `operates`：桃曲坡水库洪水调度原则与方式 → 桃曲坡水库溢洪道（原则/方式不能 operate 溢洪道）
  - `manages`：耀州区交通运输局 → 桃曲坡水库（职责是运输保障，不是管理水库）
  - `feeds_into`：西干渠 → 岔口引水枢纽（描述更像水库经渠系向枢纽下游补水，方向可疑）
  - `caused_by`：坝前区漏水点与绕坝渗流异常 → 桃曲坡水库大坝（因果关系疑似反了）
  - `constrained_by`：放水塔 → 放水塔塔体裂缝、位移（结构被险情约束，方向可疑）
- 优点：hazard/alarm 相关 `triggers`、`threatens`、`warns` 主体方向大致合理；`part_of` 闸门→建筑物、河流→流域基本正确

## 五、规范化与去重

- 15 组已配置别名全部消除（汛期调度运用计划、桃曲坡水库联防指挥部、桃曲坡水库枢纽站、沮水河、挑流坎、主坝、省水利厅、省防汛抗旱总指挥部等）
- exhibit 前缀生效：40/40 带 `@docid`，跨文档同名不再合并（如 附件1 按文档区分）
- 仍存在 7 组书名号导致的同名分裂：中华人民共和国水法/《中华人民共和国水法》等
- 非 exhibit 近似重复（相似度≥0.88）共 23 对（含上述 7 对），代表：
  - 桃曲坡水库洪水调度原则与方式 / 及方式
  - 全开低输水洞和部分溢洪道闸门泄洪 / 开启低输水洞和部分溢洪道闸门泄洪
  - 召开防汛会商会拟定调度方案 / 拟定防御调度方案
  - QPQ2×25t固定卷扬式启闭机 / 溢洪道QPQ2×25t固定卷扬式启闭机
  - 铜川军分区 / 铜川市军分区
  - 市水旱灾害防御中心 / 铜川市水旱灾害防御中心
- `mention_count_int` 全部为 1（0 个 >1），聚合仍未生效

## 六、覆盖度

- 522 个源分块中被图谱行（source_chunk_ids）引用 281 个，覆盖率 53.8%
- 分文档覆盖率：调度运用计划 79/142=56%，大坝安全应急预案 60/112=54%，调度规程 57/85=67%，防洪抢险应急预案 85/183=46%
- 孤立实体 43：exhibit 14、material 8、region 4、gate 4、operation 3，其余零散

## 七、类型一致性与跨文档差异

- 跨文档实体类型冲突 5 组：
  - 桃曲坡水库枢纽管理站：organization vs station
  - 柳林水文站：organization vs station
  - 桃曲坡水库大坝安全管理应急预案：operation vs regulation
  - 桃曲坡水库防洪抢险应急预案：operation vs regulation
  - 桃曲坡水库汛期调度运用计划：operation vs regulation
- 74 个实体存在跨文档描述差异较大的情况（多为不同文件中的职责分工/侧重点，不能直接判为矛盾）；数值差异中部分属于口径不同（如入库洪峰 vs 柳林站实测），少量值得人工核对（如柴油发电机组 1 台 120KW vs 2 台 120KW+75KW）

## 八、建议优先级

1. **P0 关系语义治理**：对 `related_to` 做上限/白名单，新增 `responsible_for`/`member_of`/`reports_to`/`approves` 等谓词并约束方向；对 `responds_to` 固定方向；修正 `cites` 目标校验（引用文档名必须出现在证据或描述中）。
2. **P0 去重补强**：别名表加入书名号归一（去《》再比对）；处理"前缀/粒度"重复（启闭机、电动葫芦、计划名等）；聚合 `mention_count`。
3. **P1 类型统一**：同一实体跨文档类型冲突在合并阶段做类型优先级裁决（预案/计划统一为 regulation，管理站/水文站统一为 station/organization 明确约定）。
4. **P1 覆盖与证据**：提升 46%–67% 的分块覆盖率；模板增加 evidence output_fields，要求关系/实体携带原文摘录并做门禁。
5. **P2 孤立节点**：对 43 个孤立节点（尤其 exhibit/material/gate）补关系或过滤。
6. **回归基线**：对比上一轮（424/597，related_to 27.8%，孤立 39），本轮实体/关系更多但 `related_to` 升至 44.5%，属于 LLM 抽取方差 + 缺少关系类型约束导致的退化，建议以上述 P0 规则约束后重跑对比。

