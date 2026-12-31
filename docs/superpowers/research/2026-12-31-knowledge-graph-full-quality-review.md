# 桃曲坡水库知识图谱（1.1.0）全面质量评审与 Roadmap

- **评审日期**：2026-12-31
- **评审对象**：实例 `http://192.168.101.73:8080`，数据集 `lingzhi-kb-f046dce5c0479072-g1`（`75c77b19a7d9452f991b6ccf2a514646`）
- **模板**：水库知识图谱本体模型-26-整合优化版（`e7efe814bd4942bda628d9354cd3f3d0`），模板组 `28af1da271b3439eb355014e5f2e7649`
- **数据来源**：文档级图谱 API（4 篇）、全部源 chunk（292 块）、模板配置、实例内置质量报告
- **结论**：结构合规性良好（0 越界类型/谓词、0 重名、0 自环、0 方向冲突），但**图谱是「名单表」而非「业务图」**——`member_of` 占全部关系 31.4%，`person` 占全部实体 23.8%，而响应阶段→措施这条核心业务链几乎断裂。内置质量报告 `grade=fail`（error 188 / warning 255）。

---

## 一、数据总览

### 1.1 规模

| 文档 | 源文（字） | chunks | 实体 | 关系 | 实体密度 | 关系密度 |
|---|---:|---:|---:|---:|---:|---:|
| 大坝安全管理应急预案 | 28,779 | 64 | 213 | 133 | 7.4/千字 | 4.6/千字 |
| 调度规程 | 20,404 | 53 | 88 | 59 | 4.3/千字 | 2.9/千字 |
| 防洪抢险应急预案 | 49,970 | 95 | 320 | 242 | 6.4/千字 | 4.8/千字 |
| 汛期调度运用计划 | 68,705 | 80 | 273 | 196 | 4.0/千字 | 2.9/千字 |
| **文档级合计** | **167,858** | **292** | **894** | **630** | 5.3/千字 | 3.8/千字 |
| **数据集级（合并后）** | — | — | **569** | **517** | — | — |

合并效果：894 → 569 实体（去重 36%），630 → 517 关系（去重 18%）。关系去重率明显低于实体，说明同一关系在多文档重复抽取但未能完全折叠。

### 1.2 实例内置质量报告（数据集级）

| 指标 | 数值 | 比率 |
|---|---:|---:|
| 实体名接地 | 562 / 569 | 98.77% |
| 实体描述接地 | 569 / 569 | 100% |
| 关系描述接地 | 504 / 517 | 97.49% |
| **关系两端接地** | **336 / 517** | **64.99%** |
| 数字溯源 | 2259 / 2314 | 97.62% |
| **孤立实体** | **191 / 569** | **33.57%** |
| 悬空端点 | 4 | — |
| 自环 / 重名 / 方向冲突 / 未知类型 / 未知谓词 | 0 / 0 / 0 / 0 / 0 | — |
| error / warning | 188 / 255 | — |
| **grade** | **fail（未通过）** | — |

关系证据分级（517 条）：

| 级别 | 含义 | 数量 | 占比 |
|---|---|---:|---:|
| L0 | 关系描述与原文精确匹配 | 25 | 4.8% |
| L1 | 关系描述归一化后匹配 | 50 | 9.7% |
| L2 | 两端同句 | 59 | 11.4% |
| L3 | 两端同 chunk | 208 | 40.2% |
| L4a | 两端归一化后可匹配 | 30 | 5.8% |
| **L4b** | **仅记录，无原文证据** | **145** | **28.0%** |

**只有 26% 的关系有句级证据（L0+L1+L2），28% 完全没有原文证据。** 这是最严重的质量短板。

---

## 二、维度逐项评估

### 2.1 合规性：✅ 良好

| 检查项 | 结果 |
|---|---|
| 实体类型越界（10 类本体外） | **0** |
| 关系谓词越界（16 类本体外） | **0** |
| 实体名超长（模板规定 constraint/measure ≤30、event/engineering_object ≤40） | **0** |
| 同名不同类型 | 1（`备用电源`：measure vs resource） |
| 自环 | 0 |
| 方向冲突 | 0 |
| 跨文档 chunk 引用（模板明令禁止） | **0** |

模板约束执行得很干净。类型白名单（[graph_filter.go:38](internal/ingestion/component/knowledge_compiler/structure/graph_filter.go#L38) `allowedTypeCodes`）和名称长度抑制（[graph_filter.go:789](internal/ingestion/component/knowledge_compiler/structure/graph_filter.go#L789) `shouldSuppressGraphEntityName`）都生效了。

**唯一硬错误**：`entity_name_not_grounded` 3 条——`坝肩渗漏`、`坝体裂缝`、`开启溢洪道闸门泄洪`。根因是 [alignment.go:355](internal/ingestion/component/knowledge_compiler/structure/alignment.go#L355) 的 `explicitRow` 分支允许 canonical 不在引用块出现就直接改名。

### 2.2 少抽（漏抽）：⚠️ 中等，且集中在核心业务链

#### 2.2.1 响应阶段→响应措施：几乎完全断裂 🔴

这是**最严重的业务缺陷**。防洪预案四个响应阶段：

| 响应阶段 | 入边（启动条件） | 出边（响应措施） |
|---|---:|---:|
| Ⅳ级应急抢险响应 | 6 | **0** |
| Ⅲ级应急抢险响应 | 9 | **0** |
| Ⅱ级应急抢险响应 | 7 | 2（且都是 `grounded` 兜底边） |
| Ⅰ级应急抢险响应 | 3 | **0** |

原文每个阶段都有完整的「1.启动条件 / 2.响应措施 / 3.响应终止」三段结构，措施有 5–8 条。抽出的 78 个 measure 中有 15 个完全孤立。原文明确的措施名——`召开会商会`、`制定调度方案`、`通报险情`、`24小时值守查险`、`河道防汛抢险`——**一个都没抽出来**。

模板对此有明确要求（`response_stage` 字段规则）：「启动条件拆条 triggers 阶段」、「挂边依节标题 response_stage」。**规则写对了，抽取没做到。**

#### 2.2.2 Ⅰ级响应的启动条件漏了 3 条

原文 Ⅰ级启动条件共 6 条，抽出 3 条：

| 原文条件 | 是否抽出 | 是否 triggers Ⅰ级 |
|---|---|---|
| 水库发生超标准洪水（1000年一遇及以上、溃坝洪水） | 部分（`超标准洪水` event） | ❌ |
| 坝体出现大范围滑坡 | ✅ | ✅ |
| 坝体出现大面积渗漏，伴有翻砂冒水 | 实体在，**无边** | ❌ |
| 溢洪道7孔闸门全部无法开启 + 30年一遇 | ❌ 未抽出 | ❌ |
| 大坝安全鉴定提出的隐患问题引起的突发特别重大险情 | ✅ | ✅ |
| 其他需要启动Ⅰ级响应的情况 | ✅ | ✅ |

对比 Ⅱ级（7 条入边，6 条条件全覆盖）可以看出这是**单点抽取失败**，不是系统性设计问题——Ⅱ级做到了，Ⅰ级没做到。

#### 2.2.3 `constrains` 谓词几乎未使用 🔴

模板对 `constrains` 的定义很具体：「原文写不得超过、不大于、不小于、控制在、保持、严禁超过…且该限制落在启闭、预泄、排沙、降水位或控泄等具体措施上时建立」。还给了具体例子：「低洞最大泄量限制低洞开启，水位降幅限制预泄，对称启闭和出口确认限制溢洪道开启」。

实际使用：**全库 630 条关系中只有 1 条 `constrains`**（`子埝顶高于库水位0.5-1米 → 修筑子埝`）。

而符合条件却孤立的 constraint 有 20 个：

| 孤立 constraint | 应连的 measure |
|---|---|
| 主汛期汛限水位（4 文档都孤立） | 防洪调度 / 预泄 |
| 次汛期汛限水位（4 文档都孤立） | 防洪调度 / 预泄 |
| 低洞出库流量不低于10.0m3/s | 开启低放水洞 |
| 柳林断面实测流量大于2600m3/s | 防洪调度 |
| 库区开始降雨且降雨强度大于120mm/h | 防洪调度 |
| 汛期最低运用水位一般不低于774米 | 城市供水 |
| 现状淤积面高程达到770m | 冲沙清淤 |
| 高干各站引用流量不低于0.3m3/s | 分水配水 |

**主/次汛期汛限水位是整个水库调度最核心的两个阈值，四个文档全部抽出来了，但全部零度孤立。** 这是最不能接受的漏连。

#### 2.2.4 Ⅲ级黄色预警缺失

大坝预案原文有「Ⅲ级黄色预警」（1 次），抽出 7 个 response_stage：Ⅰ/Ⅱ/Ⅲ/Ⅳ级应急响应 + Ⅳ蓝/Ⅱ橙/Ⅰ红预警，**唯独缺 Ⅲ级黄色预警**。四色预警体系不完整。

#### 2.2.5 调度规程的调度权限链完全未抽

原文 3.5 调度权限段落明确写了四级预警的指挥权归属：

> Ⅳ级预警级别的洪水由桃曲坡水库灌溉中心主任负责调度指挥；Ⅲ级预警级别的洪水由联合防汛指挥部总指挥长负责调度指挥；Ⅱ级预警级别的洪水由铜川市防汛抗旱指挥部副总指挥长负责调度指挥；Ⅰ级预警级别的洪水由市防汛抗旱指挥部总指挥长负责调度指挥。

调度规程抽出 88 个实体，**0 个 response_stage**，也没有任何一条「预警级别 → 指挥机构」的边。这是**权限链的完全缺失**——而这恰好是调度规程最核心的业务内容。

对齐表里有 `response_stage` 相关规则：「规程里的预警级别不对齐到抢险或大坝响应」，这句本意是防止跨体系污染，但实际效果是**规程里的预警级别整个没建点**。

#### 2.2.6 必抽项覆盖

| 类型 | 对齐表必抽 | 缺失 |
|---|---:|---|
| engineering_object | 11 | 0 ✅ |
| event | 10 | 0 ✅ |
| dispatch | 6 | 0 ✅ |
| organization | 22 | 0 ✅ |
| response_stage | 12 | 1（Ⅲ级黄色预警） |

对齐表硬约束的必抽项基本齐了。**问题不在「该有的实体没有」，而在「有实体但没连边」。**

### 2.3 多抽（噪声）：⚠️ 中等

#### 2.3.1 附表人员名单刷屏 🟡

| 项 | 数量 | 占比 |
|---|---:|---:|
| `person` 实体 | 213 / 894 | 23.8% |
| `member_of` 关系 | 198 / 630 | 31.4% |
| 来自「附表7 下游防汛成员名单」的人员 | 46 | — |

`person` 是**第一大实体类型**，`member_of` 是**第一大关系类型**。附表7 是「桃曲坡水库下游沮河防汛成员名单」，46 个村级联系人（村支书、校长、厂长）全部建了 person 实体，全部孤立。

这些人对水库调度业务查询没有任何价值，却占了 1/4 的实体配额。模板 `person` 规则没有区分「调度决策人员」和「联络名单」。

#### 2.3.2 泛称实体未按对齐表抑制

对齐表明令：「泛称『水库』『大坝』『闸门』『泄水洞』『水库枢纽』不单建点」。实际抽出：

| 泛称 | 出现文档 | 状态 |
|---|---|---|
| `大坝` | 大坝预案、防洪预案 | 独立成点，且孤立 |
| `坝体` | 防洪预案 | 独立成点，且孤立 |
| `主坝` | 4 文档 | 与 `拦河坝` 并存（特性表栏名 vs 规范名） |
| `泄水洞` | 防洪预案 | 独立成点 |
| `中心` | 调度规程 | 独立成点，**并导致数据集级悬空端点** |

`主坝` 和 `拦河坝` 在 4 个文档里都并存。对齐表说「左侧水文特性写入桃曲坡水库/沮河描述，右侧主坝/溢洪道/放水洞分栏写入对应 engineering_object」，把「主坝」当**栏名**处理，但抽取器把它当成了独立实体。

#### 2.3.3 复合动作名未抑制

数据集级 `IsCompoundAction`（[normalize.go:164](internal/ingestion/knowledge_compile/normalize.go#L164)）只在 `type == "response"` 时生效，而本库没有 `response` 类型（用的是 `measure`），所以**完全没生效**。全库有 38 个含「和/并/及/或」的复合动作名：

```
全开低放水洞并逐步开启溢洪道闸门泄洪
全升低放水洞和溢洪道闸门敞泄
防汛值班、汛情报送和工程巡查
通讯设施及线路维护
下达交通管制令和撤离令
抢险队伍、材料设备的集结和调用
...
```

模板 `measure` 规则明确要求「多步程序逐步抽取，低洞全开与溢洪道全开分开」。这些复合名违反该规则，且内部质量报告也把 `开启溢洪道闸门泄洪` 列为 `entity_name_not_grounded` 错误。

### 2.4 错抽（事实性）：⚠️ 少量但存在

#### 2.4.1 描述被 ASCII 小数点截断 🔴（代码缺陷）

[graph_filter.go:263](internal/ingestion/component/knowledge_compiler/structure/graph_filter.go#L263) 的 `splitSentences` 把 ASCII `.` 当句末符：

```go
case '。', '！', '？', '；', '\n', '.', '!', '?', ';':
```

后果——**「次汛期汛限水位」这个最核心的阈值，四个文档的描述全部被截断**：

| 文档 | 描述 |
|---|---|
| 大坝预案 | `次汛期为6、10月份，汛限水位788.` |
| 调度规程 | `次汛期定为6、 10月份，限制水位788.` |
| 防洪预案 | `次汛期为6、10月份，汛限水位788.` |
| 运用计划 | `次汛期定为6、10月份，限制水位788.` |

**「788.00 米」这个数值在图谱里根本不存在。** 更严重的是，这不只是描述问题——对齐表的特殊锚点要求 `require: [788]`（[reservoir_alignment.yaml:133](internal/ingestion/component/knowledge_compiler/structure/reservoir_alignment.yaml#L133)），而 `788.` 恰好包含 `788` 子串，所以锚点判定「通过」了。缺陷被掩盖了。

同样的截断也命中了实体名：调度规程有个 constraint 名叫 `2010年7月水库"洪水淤泥翻底"事件后，在对应水位772.`——名称以小数点结尾，明显是截断产物。

修复建议：`splitSentences` 的 `.` 需要前后文判断（前后都是数字时不切分）。

#### 2.4.2 描述被文件头/批复正文污染

`主汛期汛限水位` 在两个文档的描述是整段批复文件头：

```
大坝预案: 桃曲坡水库大坝安全管理应急预案
          OPERATIONMANUALSTANDARDIZEDMANAGEMENT OF TAOQUPO RESERVOIR...
          铜川市水务局文件 / 铜水河湖发［2026］6号 / ...
          省桃曲坡水库灌溉中心：你中心报来的〈关于2026年度...
防洪预案: 桃曲坡水库防洪抢险应急预案
          IRRIGATION AREA IN SHAANXI PROVINCE / 铜川市水务局文件 / ...
```

这是最近提交 `3c61e7602` 修过的问题（「特殊锚点描述混入无关句段」），但**修复没有覆盖这两个文档**——修复逻辑走的是 `anchorReplacementPayload`，而这两个实体是模型直接抽出的，没走锚点路径。

#### 2.4.3 描述含原始 HTML 表格

| 实体 | 描述 |
|---|---|
| 柳林水文站（运用计划） | `<tr><td>刘浩</td><td>铜川市人民政府副市长</td><td>1\*\*\*\*\*\*\*\*\*\*</td>...` |
| 石柱（运用计划） | `<tr><td>桃曲坡水库</td><td>铜川市</td><td>耀州区</td><td>石柱镇</td>...` |

Chunk 里的 HTML 表格标签没清洗，直接进了实体描述。

#### 2.4.4 垃圾描述

| 实体 | 描述 |
|---|---|
| 黄堡（防洪预案） | `·黄堡` |
| 耀州区应急局防汛办 | `防汛联络单位，电话0919-******、*******。`（仅电话） |

#### 2.4.5 关键数值描述与源文不一致（需人工核对）

`桃曲坡水库`（大坝预案）的描述有 750 字，跨 3 段。逐条比对源文后发现若干数值在**本文件原文中找不到**：

| 描述中的断言 | 本文件原文 |
|---|---|
| 调洪库容820万m3 | 无（但 820 在文件里出现 1 次） |
| 死库容1050万m3 | 无（1050 出现 1 次） |
| 死水位755m | 无（755 出现 3 次） |
| 正常蓄水位788.50m | 无 |
| 历史最高库水位789.29m | 无（789.29 出现 1 次） |
| 历史最大入库流量1353m³/s | 无（1353 出现 1 次） |
| 2007年建成大坝安全监测系统 | 无（2007 出现 1 次） |
| 2025年改造提升 | 无 |
| 水质自动化监测系统2024年重建 | 无（2024 出现 2 次） |

这些数值在其它三个文档里也找不到精确字符串。可能是**模型把特性表里的裸数字重新组合成了原文没有的表述**（例如原文写「死库容 1050」，模型写成「死库容1050万m3」——单位是推断的）。这属于**单位推断**而非幻觉，但违反了模板「不补事实」规则。

**建议**：对 55 条 `number_absent` warning 逐条人工核对，区分「单位推断」和「真幻觉」。

#### 2.4.6 域/值域约束违反 41 条

按模板 `relation.fields[].rule` 声明的域/值域：

| 谓词 | 违反 | 数量 | 说明 |
|---|---|---:|---|
| `responsible_for` | domain | 9 | `person → measure`（模板要求 organization） |
| `calls_for` | domain | 8 | `response_stage → measure`（模板要求 constraint/hazard） |
| `monitors` | range | 4 | `organization → measure`（模板要求 engineering_object/hazard） |
| `applies_to` | domain | 3 | `event → engineering_object`（模板要求 response_stage/constraint） |
| `responsible_for` | range | 3 | `organization → engineering_object` |
| `applies_to` | range | 3 | `response_stage → constraint` |
| `calls_for` | domain | 3 | `event → measure` |
| `responsible_for` | range | 2 | `organization → constraint` |
| `member_of` | range | 1 | `person → engineering_object`（`卢军 → 柳林水文站`） |
| `acts_on` | domain | 1 | `dispatch → engineering_object` |
| `triggers` | range | 1 | `constraint → event` |

**代码层面没有任何域/值域校验**——[normalize.go:170](internal/ingestion/knowledge_compile/normalize.go#L170) 的 `NormalizeRelation` 只做谓词/端点归一化，没有 `(predicate, srcType, tgtType)` 约束表。模板里写的方向规则（`A triggers B` 中 A 为 event/constraint）**只在 prompt 文本里，从不校验**。

### 2.5 重抽（重复）：⚠️ 少量

#### 2.5.1 文档内重复边 43 条

| 文档 | 重复组 | 多余边 |
|---|---:|---:|
| 运用计划 | 29 | 31 |
| 防洪预案 | 6 | 7 |
| 大坝预案 | 3 | 3 |
| 调度规程 | 2 | 2 |

根因：[merge.go:1022](internal/ingestion/component/knowledge_compiler/structure/merge.go#L1022) 的 `groupKey` 对关系的分桶键**只含 from/to，不含关系类型**：

```go
return "relation\x00" + normalizedEntityName(from) + "\x00" + normalizedEntityName(to)
```

虽然类型不同也能进同一桶（不是错误），但同一 `(from, to, type)` 三元组的重复边没有被折叠。样例：

```
张永康 -[member_of]-> 桃曲坡水库联合防汛指挥部  x3
  chunks=[64cfc6bb] desc=桃曲坡水库联防指挥部指挥长张永康
  chunks=[a30aaa64] desc=指挥长：张永康，全面负责中心防汛工作...
  chunks=[233fc433] desc=附表9名单：指挥长张永康，省桃曲坡水库灌溉中心主任
```

三条边来自三个不同 chunk，描述不同。这**不是纯冗余**——它们携带不同证据。但数据集级合并把它们折叠成 1 条后，证据就丢了。

#### 2.5.2 同一概念多写法并存（对齐表 forms 不全）🔴

| 概念 | 并存的写法 | 对齐表状态 |
|---|---|---|
| 省级防汛指挥机构 | `省防汛抗旱指挥部`（调度规程）、`省防汛抗旱总指挥部`（3 文档）、`省防总`（2 文档） | 只登记了 `省防汛抗旱指挥部`，forms 里没有「总指挥部」和「省防总」 |
| 防汛抗旱专家组 | `中心防汛抗旱专家组`（度=0）、`防汛抗旱专家组`（度=22） | canonical=`中心防汛抗旱专家组`，forms=`[中心防汛抗旱专家组]`——**「防汛抗旱专家组」不在 forms 里** |
| 抢险专家组 | `中心防汛应急抢险专家组`、`应急抢险专家组`、`抢险专家组` | 对齐表未覆盖 |
| 发电机 | `发电机`、`备用发电机`、`柴油发电机组`、`5kw汽油发电机`、`10kw柴油发电机` | 对齐表未覆盖 resource |
| 土工布/土工膜 | `土工布`、`防渗土工布`、`土工膜`、`土工膜截渗` | 同上 |
| 洪水等级 | `设计标准洪水`、`校核标准洪水`、`设防标准洪水`、`超设防标准洪水`、`超标准洪水` | 对齐表登记了前 4 个，`设防标准洪水`/`超设防标准洪水` 未登记 |
| 水污染 | `突发水污染`、`水污染`、`水库水污染事件` | 对齐表 canonical=`突发水污染`，forms 不全 |
| 坝 | `拦河坝`、`主坝`、`大坝`、`坝体` | 对齐表只登记 `拦河坝` |
| 演练 | `应急演练`、`开展应急演练` | 未覆盖 |
| 预泄 | `预泄`、`提前开闸预泄`、`预泄腾库`、`提前腾库` | 未覆盖 |
| 管涌流土 | `管涌、流土`、`管涌流土` | 未覆盖 |

**最典型的是专家组**：对齐表 prompt 文本里写了「防汛抗旱专家组：中心防汛抗旱专家组」，但 `aliases` 行的 `forms` 只有 `[中心防汛抗旱专家组]`。结果 [alignment.go:146](internal/ingestion/component/knowledge_compiler/structure/alignment.go#L146) 的 `alignmentRowFor` 只按 canonical + forms 精确匹配，「防汛抗旱专家组」匹配不上，两者在同一文档里并存，其中一个有 22 条边，另一个 0 条。

**这是一个「prompt 说了但代码没执行」的典型不一致**——prompt 文本和 `forms` 字段应该同源。

### 2.6 孤立节点：🔴 严重

| 口径 | 孤立数 | 占比 |
|---|---:|---:|
| 数据集级（实例报告） | 191 / 569 | 33.6% |
| 按名合并（本次复算） | 195 / 580 | 33.6% |
| **剔除 `member_of` 后** | **254 / 580** | **43.8%** |

按类型（合并后）：

| 类型 | 孤立数 | 占该类型 |
|---|---:|---:|
| person | 45 | 42% |
| measure | 42 | 24% |
| organization | 23 | 33% |
| resource | 23 | 35% |
| constraint | 20 | 34% |
| engineering_object | 19 | 56% |
| hazard | 16 | 44% |
| event | 4 | 27% |
| response_stage | 2 | 12% |
| dispatch | 1 | 17% |

#### 2.6.1 孤立的核心业务节点（最不能接受的）

| 类型 | 节点 | 业务影响 |
|---|---|---|
| response_stage | Ⅱ级应急响应、Ⅲ级应急响应 | 大坝预案的两级响应无任何边 |
| dispatch | 兴利调度 | 调度业务主干无边 |
| engineering_object | 主坝、坝体、大坝、尚书水库、红星水库、马栏引水枢纽、高干渠、低干隧洞、灌区干渠、东支渠进水闸、挑流鼻坎、检修钢闸门、柳林断面、庙湾、瑶曲、石柱、陈家坡、黄堡、高干渠首沮河渡槽分水闸 | 枢纽组成物无法通过图遍历到达 |
| event | 水库水污染事件、水污染、设防标准洪水、超设防标准洪水 | 事件无任何关联 |
| constraint | 主/次汛期汛限水位（4 文档全孤立） | 核心阈值脱网 |

**工程对象 56% 孤立**——枢纽建筑物的连接性比人员名单还差。`红星水库`、`尚书水库` 是对齐表明令必抽的独立水库，抽出来了但没连任何边。

#### 2.6.2 孤立根因：不是「无关系可连」

复算显示：**孤立点中 95% 与其它实体共享同一个 chunk**（运用计划 74/74，大坝预案 32/33，防洪预案 111/115，调度规程 125/127）。其中 60% 以上的孤立点，所在 chunk 里有 ≥3 个其它实体。

也就是说——**证据就在那里，只是没建边**。这排除了「原文确实无关系」的可能性，指向抽取侧的 stage-2 关系生成不足。

标题孤儿补边机制（[heading_orphan.go:597](internal/ingestion/component/knowledge_compiler/structure/heading_orphan.go#L597)）确实在跑，但只补出 9 条 `confidence=grounded` 的边，而其中 4 条是假边（见 2.7.2）。

### 2.7 边的正确性：⚠️ 部分存疑

#### 2.7.1 关系两端接地的独立复算

| 文档 | 关系数 | 两端均在引用块 | 仅一端 | 都不在 |
|---|---:|---:|---:|---:|
| 大坝预案 | 133 | 94 (71%) | 38 (29%) | 1 |
| 调度规程 | 59 | 40 (68%) | 19 (32%) | 0 |
| 防洪预案 | 242 | 186 (77%) | 55 (23%) | 1 |
| 运用计划 | 196 | 123 (63%) | 73 (37%) | 0 |

剔除 `member_of` 后（业务边 432 条）：

| 证据强度 | 数量 | 占比 |
|---|---:|---:|
| 两端同句 | 133 | 30.8% |
| 两端同 chunk | 165 | 38.2% |
| **仅一端在引用块** | **132** | **30.6%** |
| 都不在 | 2 | 0.5% |

**近 1/3 的业务边，只有一端能在引用块里找到。** 典型样例：

```
陕西省桃曲坡水库灌溉中心 -[stocks]-> 发电机
陕西省桃曲坡水库灌溉中心 -[stocks]-> 编织袋
陕西省桃曲坡水库灌溉中心 -[stocks]-> 救生衣
陕西省桃曲坡水库灌溉中心 -[stocks]-> 抽水泵
桃曲坡水库枢纽管理站 -[monitors]-> 低放水洞
桃曲坡水库枢纽管理站 -[monitors]-> 拦河坝
```

`stocks` 和 `monitors` 是「机构 → 物资/工程」的跨句关系：机构名在责任表里，物资名在物资清单里，两个 chunk 不同。stage-2 只在本 batch 内建边，跨 chunk 就连不上。

代码根因：[batch_packing.go:36](internal/ingestion/component/knowledge_compiler/common/batch_packing.go#L36) 的 `PackBatches` 逐 chunk 包装，**相邻 chunk 之间没有 overlap 也没有 heading 上下文**；stage-2 的 `{known_nodes}` 只含本批实体，跨批的实体互相看不见。

#### 2.7.2 标题孤儿补边产出了假边 🔴

9 条 `confidence=grounded` 的边中，4 条的证据站不住：

| 边 | from 在引用块 | to 在引用块 | 问题 |
|---|---|---|---|
| Ⅱ级应急抢险响应 -[applies_to]-> 保证水库通讯畅通 | ❌ | ✅ | 描述里两端都不出现，纯兜底 |
| Ⅱ级应急抢险响应 -[applies_to]-> 确保水库供电正常 | ❌ | ✅ | 同上 |
| 中心 -[responsible_for]-> 生态用水调度 | ✅ | ✅ | `中心` 是泛称，被对齐表明令禁止 |
| 省防总 -[responsible_for]-> Ⅲ级应急抢险响应 | ✅ | ✅ | `省防总` 是简称，未归一 |

而这 4 条边的描述都是 200 字的截断窗口，与关系本身无关：

```
Ⅱ级应急抢险响应 -[applies_to]-> 保证水库通讯畅通
desc=启，并遭遇10年一遇以上洪水；大坝安全鉴定提出的隐患问题引起的突发重大险情；
     其他不可预见的突发事件引起的可能危及到库区工程安全的重大险情。
     （3）其他需要启动Ⅱ级响应的情况。/ 2.响应措施 /（1）联防指挥部办公室组织联防指挥部...
```

根因：[heading_orphan.go:366](internal/ingestion/component/knowledge_compiler/structure/heading_orphan.go#L366) 的 `relTypeForHeadingOrphan` 在配对不在 `floodHeadingLinks` 时会走 `allow("associated_with")` 兜底，而 `allow`（[:644](internal/ingestion/component/knowledge_compiler/structure/heading_orphan.go#L644)）**只查全局谓词码集合，不校验 `(predicate, src_type, tgt_type)` 三元组**。主关系过滤（[graph_filter.go:1500](internal/ingestion/component/knowledge_compiler/structure/graph_filter.go#L1500)）同样只查谓词码。

另外 [heading_orphan.go:412](internal/ingestion/component/knowledge_compiler/structure/heading_orphan.go#L412) 的 `headingOrphanNeedsProximity` 只对 `responsible_for`/`requires`/`acts_on` 三种谓词要求 160 字内共现，`applies_to` 不要求——所以 `Ⅱ级应急抢险响应` 和 `保证水库通讯畅通` 隔了几百字也能连上。

#### 2.7.3 业务主链断裂

防洪调度主线的连通性：

| 文档 | 桃曲坡水库 → 防洪调度 | → 溢洪道 | → 低放水洞 |
|---|---|---|---|
| 大坝预案 | **不连通** | 1 跳 | 1 跳 |
| 调度规程 | 2 跳 | 1 跳 | 1 跳 |
| 防洪预案 | 2 跳 | 1 跳 | 1 跳 |
| 运用计划 | **不连通** | 1 跳 | 1 跳 |

`桃曲坡水库` 与 `防洪调度` 在两个文档里完全不连通。核心业务实体之间的路径要靠中间节点绕，检索时多跳遍历会失败。

连通分量统计（剔除 `member_of`）：274 个分量，最大分量只占 47.1%，次大分量仅 6 个节点。**图谱是碎片化的。**

### 2.8 描述质量：⚠️ 参差不齐

| 指标 | 数值 |
|---|---|
| 描述长度 | max=1335, p90=153, median=52, min=3 |
| 含 ≥2 个换行（多来源拼接） | 77 / 894 |
| 空描述 | 0 |
| <10 字的极短描述 | 3 |
| 描述句子总数 | 1863 |
| **无引用块支撑的句子（严格 8-gram）** | 1230 (66%) —**方法过严，见下** |
| **引用块二元组覆盖率 <50%** | **100 / 864 (11.6%)** |
| 覆盖率分位 | p10=0.46, p25=0.67, **median=0.85**, p75=0.91 |

说明：8-gram 口径的 66% 是误报——OCR 把「校核洪水位790.5米」拆成「校核洪水位790.5」+「米」两行，跨行片段匹配不上。改用二元组覆盖率后，**中位数 0.85、11.6% 低覆盖**，这个数字更可信。

#### 2.8.1 引用严重不足 🔴

`桃曲坡水库`（大坝预案）：描述 750 字，跨 3 段，**只引用了 2 个 chunk**（合计 922 字）。逐段追溯：

| 描述段落 | 实际所在 chunk | 是否被引用 |
|---|---|---|
| 段0：位于渭河流域…流域总面积1335km2… | `b316cc27b64ad62c` | ❌ **未引用** |
| 段1：以农业灌溉…设计总库容5720万m3… | `ca1d6e3692aa4393` 等 | ❌ **未引用** |
| 段2：本库；2007年建成大坝安全监测系统… | — | 部分 |

同样问题在 110 个实体上出现：

| 实体 | 引用块数 | 缺失块数 | 描述字数 |
|---|---:|---:|---:|
| 陕西省桃曲坡水库灌溉中心（调度规程） | 3 | 5 | 431 |
| 兴利调度（调度规程） | 1 | 4 | 367 |
| 溢洪道（调度规程） | 1 | 4 | 583 |
| 防洪调度（防洪预案） | 1 | 3 | 482 |
| 桃曲坡水库（运用计划） | 2 | 3 | 750 |
| 地震（防洪预案） | 1 | 3 | 325 |

根因：[structure.go:289](internal/ingestion/component/knowledge_compiler/structure/structure.go#L289) 把 `allChunkTexts`（整篇文档）传给 `filterGraphCandidates`，[graph_filter.go:700](internal/ingestion/component/knowledge_compiler/structure/graph_filter.go#L700) 的 `anchorEntityCitations` 保留模型给的引用并按 YAML forms 全篇追加——**描述被合并了，引用块没有同步合并**。

`source_chunk_ids` 数量分布（实体）：1 块 705 个、2 块 116 个、3 块 46 个、4+ 块 27 个。**79% 的实体只引用 1 个 chunk**，但其中大量描述跨多块。

#### 2.8.2 描述拼接无来源标注

77 个实体的描述含 ≥2 个换行，是多来源拼接。`桃曲坡水库`（大坝预案）的描述把「工程概况」「特性表参数」「监测系统」「历史运行记录」四类信息拼在一起，**没有任何来源标注**，无法区分哪句来自哪个 chunk。

这直接影响可信度：用户看到一段 750 字的描述，无法验证任何一句。

#### 2.8.3 描述里的个人信息（合规风险）🟡

| 类型 | 含电话的描述数 | 电话号码数 |
|---|---:|---:|
| person | — | 138 |
| organization | — | 26 |
| resource | — | 4 |
| engineering_object | — | 4 |
| **合计** | **117** | **172** |

样例（号码已脱敏）：

```
杨一波    134****4216
刘根战    135****5556
许峰      157****2632
叶绥鹏    139****5083
机关片    139****5083, 157****2632
枢纽片    134****4216, 135****5556
飞龙片    182****9690, 136****5068
防汛通讯联络系统  0919-***8315, 0919-***8312, 0919-***2009, 010-****7028
```

**117 条实体描述含 172 个真实手机号/固话。** 这些号码随图谱进入 ES 索引、检索结果、API 响应、LLM 上下文。如果图谱对外服务或用于 RAG 生成，属于**个人信息泄露风险**。建议按《个人信息保护法》做脱敏处理（手机号中间 4 位掩码），并评估是否需要在检索时过滤。

完整号码清单见 `_analysis/kg/`（未纳入版本控制）。

### 2.9 跨文档合并：⚠️ 基本正确，4 处缺陷

#### 2.9.1 合并效果

| 项 | 文档级 | 数据集级 | 去重率 |
|---|---:|---:|---:|
| 实体 | 894（580 唯一名） | 569 | 36% |
| 关系 | 630（519 唯一三元组） | 517 | 18% |

跨文档类型冲突只有 1 个（`备用电源`：measure vs resource），别名归一化生效（0 条未归一到规范名）。这部分做得不错。

#### 2.9.2 悬空端点 4 条 🔴

| 关系 | 缺失端点 | 文档级是否存在 |
|---|---|---|
| 陕西省桃曲坡水库灌溉中心 -[stocks]-> 发电机 | to=发电机 | ✅ 大坝预案有 |
| 中心 -[responsible_for]-> 生态用水调度 | from=中心 | ✅ 调度规程有 |
| 陕西省桃曲坡水库灌溉中心 -[stocks]-> 土工布 | to=土工布 | ✅ 大坝预案有 |
| 修筑子埝 -[requires]-> 土工膜 | to=土工膜 | ✅ 调度规程/防洪预案有 |

**四个端点在文档级都是真实实体，数据集级合并时被丢掉了，但引用它们的关系没被清理。**

根因链：
1. [structure_alias.go:123](internal/ingestion/knowledge_compile/structure_alias.go#L123) 的 `isGenericStructureAlias` 把「中心」列为泛称，不做硬别名 → `中心` 实体在数据集级消失
2. `发电机`/`土工布`/`土工膜` 是 resource，与 `备用发电机`/`柴油发电机组`/`防渗土工布` 属于同一物资族，别名解析时选了另一个代表名，原名实体行未保留
3. [consumer.go:1975](internal/ingestion/knowledge_compile/consumer.go#L1975) 有端点完整性检查（`knownEntities`），但它在 `isDropped` 检查之后、且只查规范化后的名字——别名解析把端点改成了不存在的名字时，检查失效

修复方向：数据集输出前强制校验「关系端点必须存在于最终实体 bucket 或其别名映射」，不满足则补齐实体或删除关系。

#### 2.9.3 同一实体对多种关系类型 10 组

```
陕西省桃曲坡水库灌溉中心 <-> 大坝安全监测资料分析 : monitors + responsible_for
陕西省桃曲坡水库灌溉中心 <-> 工程安全监测 : monitors + responsible_for
张永康 <-> 桃曲坡水库联合防汛指挥部 : member_of + responsible_for
Ⅳ级防御 <-> 一般洪水 : applies_to + triggers
Ⅱ级防御 <-> 校核标准洪水 : applies_to + triggers
```

`Ⅳ级防御` 与 `一般洪水` 之间同时有 `applies_to` 和 `triggers` 两个方向相反的边——**语义上是同一事实的两种表述**（「Ⅳ级防御适用于一般洪水」=「一般洪水触发Ⅳ级防御」）。这类冗余会让多跳检索产生重复路径。

`monitors` + `responsible_for` 并存（灌溉中心 → 大坝安全监测资料分析）也是同一事实的两种谓词选择，说明 stage-2 对谓词选择不稳定。

### 2.10 其它业界维度

| 维度 | 评估 | 说明 |
|---|---|---|
| **本体覆盖度** | ⚠️ 部分类型未被使用 | 16 个谓词中 `conflicts_with` **0 次使用**，`constrains` 仅 1 次。模板定义了但抽取器不会用，说明 prompt 里的谓词定义对模型不够可操作 |
| **粒度一致性** | ⚠️ 不一致 | 同一概念有短语（`预泄`）和长句（`提前开闸预泄`）两种粒度；`裂缝`族有 5 种写法 |
| **命名规范** | ✅ 良好 | 无超长名、无整句名（除 3 条边界情况）、person 姓名已去 OCR 空格 |
| **时间维度** | 🔴 缺失 | 图谱无时间属性。「汛限水位786.80m（主汛）」「788.00m（次汛）」靠名字区分；「2003年除险加固」「2024年第二次除险加固」建成独立实体而非同一实体的时序版本。无法回答「2020年的汛限水位是多少」 |
| **数值属性化** | 🔴 缺失 | 所有数值都在描述文本里，无结构化字段。无法做范围查询（「下泄流量 > 1000 的措施」）。业界做法是把阈值抽成 `(value, unit)` 属性 |
| **置信度校准** | ⚠️ 失效 | `confidence` 分布：verified 893 + grounded 1（实体）、verified 621 + grounded 9（关系）。**99.2% 都是 verified**，而内置质量报告判 181 条关系无证据。置信度字段失去了区分度 |
| **可解释性** | ⚠️ 弱 | 关系描述无来源标注；`evidence` 字段在 payload 里但未在读侧暴露。`/graph` API 只返回 `description` |
| **增量更新** | ⚠️ 未验证 | `RebuildDataset` 会清空并重放合并层。但文档更新后旧实体是否会正确退役、跨文档别名变更是否需要全量重抽，缺少端到端测试 |
| **检索可用性** | 🔴 差 | 最大连通分量仅 47%（剔除 member_of）。`kg_service.go:683` 会排除 `confidence=grounded` 的边，实际可用的业务边更少 |
| **数据合规** | 🔴 风险 | 172 个真实电话号码在实体描述中 |
| **可复现性** | ⚠️ 差 | temperature 0.1，两次 recompile 的 error 计数在 152–188 之间波动（见 [2026-12-31 评审](docs/superpowers/research/2026-12-31-knowledge-graph-review-and-optimization.md)）。回归评估需要多次采样取均值 |

---

## 三、根因定位（代码层面）

| # | 缺陷 | 代码位置 | 机制 |
|---|---|---|---|
| R1 | 描述/名称被小数点截断 | [graph_filter.go:263](internal/ingestion/component/knowledge_compiler/structure/graph_filter.go#L263) | `splitSentences` 把 ASCII `.` 当句末，`788.00` → `788.` |
| R2 | 域/值域无校验 | [normalize.go:170](internal/ingestion/knowledge_compile/normalize.go#L170) | `NormalizeRelation` 无 `(predicate, srcType, tgtType)` 约束表，41 条违反 |
| R3 | 关系两端接地率低 | [batch_packing.go:36](internal/ingestion/component/knowledge_compiler/common/batch_packing.go#L36) | chunk 间无 overlap/heading 上下文，stage-2 跨批看不见实体 |
| R4 | 引用块未随描述合并 | [structure.go:289](internal/ingestion/component/knowledge_compiler/structure/structure.go#L289) + [graph_filter.go:700](internal/ingestion/component/knowledge_compiler/structure/graph_filter.go#L700) | 传整篇 `allChunkTexts`，描述拼了、引用没拼 |
| R5 | 复合动作名未抑制 | [normalize.go:164](internal/ingestion/knowledge_compile/normalize.go#L164) | `IsCompoundAction` 只判 `type == "response"`，本库用 `measure` |
| R6 | 合成规范名不接地校验 | [alignment.go:355](internal/ingestion/component/knowledge_compiler/structure/alignment.go#L355) | `explicitRow` 分支允许 canonical 不在引用块就改名 |
| R7 | 对齐表 forms 与 prompt 文本不一致 | [reservoir_alignment.yaml](internal/ingestion/component/knowledge_compiler/structure/reservoir_alignment.yaml) | prompt 写了「防汛抗旱专家组：中心防汛抗旱专家组」，forms 却只有 `[中心防汛抗旱专家组]`；[alignment.go:146](internal/ingestion/component/knowledge_compiler/structure/alignment.go#L146) 只按 forms 精确匹配 |
| R8 | 标题补边兜底过宽 | [heading_orphan.go:366](internal/ingestion/component/knowledge_compiler/structure/heading_orphan.go#L366) + [:644](internal/ingestion/component/knowledge_compiler/structure/heading_orphan.go#L644) | `allow` 只查谓词码，不校验类型三元组；`applies_to` 不要求 proximity |
| R9 | 数据集级悬空端点 | [structure_alias.go:123](internal/ingestion/knowledge_compile/structure_alias.go#L123) + [consumer.go:1975](internal/ingestion/knowledge_compile/consumer.go#L1975) | 泛称拦截 + 别名解析改端点名，端点完整性检查在改名之后失效 |
| R10 | 关系分桶键不含类型 | [merge.go:1022](internal/ingestion/component/knowledge_compiler/structure/merge.go#L1022) | `groupKey` 只用 from/to，重复边折叠时证据丢失 |
| R11 | 关系证据兜底过宽 | [graph_filter.go:1560-1660](internal/ingestion/component/knowledge_compiler/structure/graph_filter.go#L1560) | 多级兜底（句子→标题→800字窗口→实体描述）只要非空就标 `verified`；`sharedCooccurrenceChunks` 全文档搜共现 |
| R12 | 置信度无区分度 | [compile.go:224](internal/ingestion/component/knowledge_compiler/structure/compile.go#L224) | `payloadConfidence` 用 bigram 覆盖率 ≥0.75 判 verified，阈值过松 |
| R13 | 输出截断被静默修复 | [common/jsonchat.go:172](internal/ingestion/component/knowledge_compiler/common/jsonchat.go#L172) | `RepairJSONText` 用 jsonrepair 补齐未闭合括号，不检查 `FinishReason == length`，撞 max_output 时半截 JSON 入库 |
| R14 | 批过大 | [structure.go:59-99](internal/ingestion/component/knowledge_compiler/structure/structure.go#L59) | 预算 = 0.5 × contextLen − promptOverhead；131k 窗口 → 65k 预算，12000 硬顶是唯一护栏。超长 chunk 永不切分 |
| R15 | 模板关键开关全空 | 模板 config | `normalization`/`output_fields`/`mode`/`use_blueprint`/`rechunk` 全为空。**`relation.output_fields` 缺 `evidence` → `RelationExpectsEvidence` 返回 false（[evidence.go:40](internal/ingestion/component/knowledge_compiler/structure/evidence.go#L40)），证据门控对关系完全不生效** |
| R16 | 专库硬编码 | [alignment.go:122](internal/ingestion/component/knowledge_compiler/structure/alignment.go#L122)、[graph_filter.go:469](internal/ingestion/component/knowledge_compiler/structure/graph_filter.go#L469)、[heading_orphan.go:20](internal/ingestion/component/knowledge_compiler/structure/heading_orphan.go#L20) | `ontologyEntityTypes`、`responseStageRegime`、`floodHeadingLinks`、`floodIsolateLinks`、`isolateHost` 全部硬编码水库业务。换模板即失效 |
| R17 | 对齐规则注入靠字符串契约 | [prompt.go:349](internal/ingestion/component/knowledge_compiler/structure/prompt.go#L349) | `alignmentRulesReferenced` 要求 `global_rules` 字面含 `reservoir_alignment` 或 `【对齐与归一化】`，否则 4463 字对齐 prompt 不注入，而后处理仍无条件按同一 YAML 改名 → 系统性制造 `entity_name_not_grounded` |

**R15 是最容易被忽略但影响最大的**：模板没有声明 `relation.output_fields: [evidence]`，导致整个证据门控机制（[evidence.go:151](internal/ingestion/component/knowledge_compiler/structure/evidence.go#L151) `ValidatePayloadEvidence`）对关系不生效。关系证据完全依赖 [graph_filter.go](internal/ingestion/component/knowledge_compiler/structure/graph_filter.go) 的多级兜底，而兜底逻辑过宽（R11）。

---

## 四、改进建议与 Roadmap

### P0 — 阻断性缺陷（1–2 周）

目标：消除硬错误，修复会造成错误事实的代码缺陷。

| # | 任务 | 位置 | 验收标准 |
|---|---|---|---|
| P0-1 | **修复 `splitSentences` 的小数点误切** | [graph_filter.go:263](internal/ingestion/component/knowledge_compiler/structure/graph_filter.go#L263) | `.` 前后都是数字时不切分。回归：`次汛期汛限水位` 描述含完整 `788.00`；`2010年7月水库"洪水淤泥翻底"事件后，在对应水位772.` 这类名称消失 |
| P0-2 | **模板补 `relation.output_fields: [evidence]`** | 模板 config | 证据门控对关系生效；`relation_evidence` 的 L4b 从 145 降到 <50 |
| P0-3 | **数据集级端点引用完整性** | [consumer.go:1975](internal/ingestion/knowledge_compile/consumer.go#L1975) | 端点必须存在于最终实体 bucket 或别名映射，否则补齐实体或删除关系。验收：`dangling_endpoint = 0`（当前 4） |
| P0-4 | **实体名接地校验** | [alignment.go:355](internal/ingestion/component/knowledge_compiler/structure/alignment.go#L355) | 合成规范名必须在引用块出现（归一化空白/标点后匹配），否则保留原名或丢弃。验收：`entity_name_not_grounded = 0`（当前 3） |
| P0-5 | **电话号码脱敏** | 写库前 | 117 条描述中的 172 个号码掩码处理。验收：正则扫描图谱 payload 无 11 位手机号 |
| P0-6 | **补全对齐表 forms** | [reservoir_alignment.yaml](internal/ingestion/component/knowledge_compiler/structure/reservoir_alignment.yaml) | forms 与 prompt 文本同源。至少覆盖：`省防总`/`省防汛抗旱总指挥部`、`防汛抗旱专家组`、`应急抢险专家组`、`抢险专家组`、`设防标准洪水`/`超设防标准洪水`、`水污染`/`水库水污染事件`、`主坝`→`拦河坝`、`泄水洞`、`发电机`族、`土工布`族。验收：同机构多写法并存 = 0 |
| P0-7 | **描述清洗** | 写库前 | 剥离 HTML 表格标签、文件头/批复正文、纯电话描述。验收：`黄堡` 描述不再是 `·黄堡`；`主汛期汛限水位` 描述不含 `OPERATIONMANUAL...` |

### P1 — 核心业务链修复（3–4 周）

目标：让图谱从「名单表」变成「业务图」。

| # | 任务 | 位置 | 验收标准 |
|---|---|---|---|
| P1-1 | **域/值域约束表 + 校验** | [normalize.go:170](internal/ingestion/knowledge_compile/normalize.go#L170) | 从模板 `relation.fields[].rule` 解析出 `(predicate, srcTypes, tgtTypes)` 三元组表（建议模板增加结构化 `domain`/`range` 字段而非靠自然语言解析），抽取后校验。验收：41 条违反清零 |
| P1-2 | **stage-2 关系覆盖增强** | [compile.go:55](internal/ingestion/component/knowledge_compiler/structure/compile.go#L55) | ① chunk 间加 heading 上下文；② stage-2 分批但共享全文档实体清单（`known_nodes` 用文档级而非批级）；③ 对孤立实体做第三轮定向补边（按类型配对规则，而非通用兜底）。验收：孤立率 33.6% → <15%；四个响应阶段都有 ≥3 条措施出边 |
| P1-3 | **`constrains` 谓词专项** | prompt + 后处理 | 数值上限类 constraint 必须连到其限制的 measure。验收：主/次汛限水位、`低洞出库流量不低于10.0m3/s` 等 20 个孤立 constraint 全部有边；`constrains` 使用量 ≥20 |
| P1-4 | **引用块与描述同步** | [structure.go:289](internal/ingestion/component/knowledge_compiler/structure/structure.go#L289) | 合并描述时同步 union 贡献描述的 `source_chunk_ids`；描述分段标注来源。验收：`number_absent` 55 → <10；110 个引用不足实体降到 <20 |
| P1-5 | **复合动作名抑制** | [normalize.go:164](internal/ingestion/knowledge_compile/normalize.go#L164) | `IsCompoundAction` 支持 `measure`/`hazard` 类型（或改为模板驱动：模板声明哪些类型适用）。验收：38 个复合动作名清零或被拆分 |
| P1-6 | **标题补边收紧** | [heading_orphan.go:366](internal/ingestion/component/knowledge_compiler/structure/heading_orphan.go#L366) | ① `allow` 校验类型三元组；② 所有谓词都要求 proximity（不只 3 种）；③ 泛称实体不参与补边。验收：4 条假边消失；补出的边 100% 有双端同块证据 |
| P1-7 | **置信度重新校准** | [compile.go:224](internal/ingestion/component/knowledge_compiler/structure/compile.go#L224) + [graph_filter.go:1650](internal/ingestion/component/knowledge_compiler/structure/graph_filter.go#L1650) | 分层：`verified`（双端同句）/`grounded`（双端同块）/`inferred`（仅一端）/`rejected`（无证据）。`sharedCooccurrenceChunks` 产出的边最高 `inferred`。验收：置信度分布有区分度；多跳检索只用 `verified`+`grounded` |
| P1-8 | **调度规程权限链** | 模板 + 抽取 | 规程里的「×级预警级别」建 response_stage（用独立键，不与抢险/大坝响应对齐）。验收：4 条「预警级别 → 指挥机构」边存在 |

### P2 — 结构性改进（1–2 月）

| # | 任务 | 说明 | 验收标准 |
|---|---|---|---|
| P2-1 | **数值属性化** | 阈值抽成结构化 `(value, unit, operator)` 字段而非塞描述。ES mapping 加 `*_f`/`*_d` 字段 | 支持范围查询：「下泄流量 > 1000 的措施」可查 |
| P2-2 | **时间维度** | 实体/关系加 `effective_from`/`effective_to`；除险加固、汛限水位调整建成时序版本而非独立实体 | 可回答「2020 年的汛限水位」 |
| P2-3 | **人员名单降权** | 模板 `person` 规则区分「调度决策人员」和「联络名单」；附表名单建 `roster` 类型或只保留描述不建实体 | `person` 占比 23.8% → <10%；`member_of` 占比 31.4% → <15% |
| P2-4 | **关系分桶键加类型** | [merge.go:1022](internal/ingestion/component/knowledge_compiler/structure/merge.go#L1022) | 重复边折叠时保留证据 union（`source_chunk_ids` 合并而非取一条）。验收：43 条重复边折叠后证据不丢 |
| P2-5 | **去硬编码** | [alignment.go:122](internal/ingestion/component/knowledge_compiler/structure/alignment.go#L122)、[graph_filter.go:469](internal/ingestion/component/knowledge_compiler/structure/graph_filter.go#L469)、[heading_orphan.go:20](internal/ingestion/component/knowledge_compiler/structure/heading_orphan.go#L20) | 水库业务类型/谓词表移到模板 config，图谱编译器变成通用引擎。验收：换一套本体模板无需改 Go 代码 |
| P2-6 | **对齐规则注入改为显式开关** | [prompt.go:349](internal/ingestion/component/knowledge_compiler/structure/prompt.go#L349) | 模板用 `alignment_table: reservoir_alignment` 显式声明，替代字符串匹配。验收：未声明时后处理也不加载该表 |
| P2-7 | **截断检测** | [common/jsonchat.go:172](internal/ingestion/component/knowledge_compiler/common/jsonchat.go#L172) | 检查 `FinishReason == length`，命中时拆批重试而非静默修复。验收：单批超长文档不再静默丢实体 |
| P2-8 | **批大小动态调整** | [structure.go:59](internal/ingestion/component/knowledge_compiler/structure/structure.go#L59) | 按实际 token 数而非 contextLen 的一半定预算；超长 chunk 切分并保留 heading 上下文 |
| P2-9 | **质量 API 别名感知** | [quality.go](internal/service/datasetartifact/quality.go) | 关系接地同时支持规范名与已登记别名，分开输出 `relation_grounded_canonical`/`relation_grounded_alias`/`relation_ungrounded`（见 [2026-12-31 评审](docs/superpowers/research/2026-12-31-knowledge-graph-review-and-optimization.md) §2.4.1） |
| P2-10 | **`/graph` API 去截断 + 分页** | [dataset.go:1565](internal/handler/dataset.go#L1565) | 硬编码 256/128 截断改为分页参数，默认返回全量或明确标注 `truncated: true` |
| P2-11 | **可复现性** | [compile.go:32](internal/ingestion/component/knowledge_compiler/structure/compile.go#L32) | temperature 降到 0 或固定 seed；固定回归集连续跑 3 次取均值。验收：同输入两次编译 error 计数差异 <5% |
| P2-12 | **端到端质量回归测试** | Go test（`integration` tier） | 用真实四份预案做 fixture，断言：孤立率 <15%、`dangling_endpoint` = 0、四个响应阶段都有措施边、核心阈值全部连通 |

### 优先级建议

```
P0-1（小数点）→ P0-2（证据门控）→ P0-3（悬空端点）→ P0-6（对齐表）
                    ↓
              P1-2（stage-2 覆盖）→ P1-3（constrains）→ P1-1（域值域）
                    ↓
              P1-4（引用同步）→ P1-7（置信度）→ P1-6（补边收紧）
                    ↓
              P2-1（数值属性）→ P2-3（名单降权）→ P2-5（去硬编码）
```

**理由**：P0-1 是纯 bug（15 分钟可修），但它掩盖了对齐表的锚点判定，先修它才能看到真实的接地率。P0-2 打开证据门控后，P1-2 的补边效果才可测量。P1-2 是孤立率的主要杠杆，必须在 P1-1 域值域校验之前完成——否则新连的边会被校验拦掉。

### 不建议做的事

- **不要为了让 `grade=pass` 放宽质量 API 判定**。当前 fail 反映的是真实问题。
- **不要用 `associated_with` 泛化补边来降孤立率**。现有的 4 条假边已经证明这条路的代价。
- **不要在 P2-5（去硬编码）之前换模板**。当前实现是专库硬编码，换模板会静默失效。

---

## 五、总体判断

**这套图谱在「结构合规」上做到了 95 分，在「业务可用」上只有 40 分。**

做得好的：类型/谓词零越界、命名零超长、零自环、零方向冲突、零跨文档引用、别名归一化 100% 生效、必抽项基本齐全。模板规则设计得相当细致（对齐表 132 行、4463 字 prompt），约束执行链路完整。

做得差的：

1. **图谱形态错位**——`member_of` 占 31%、`person` 占 24%，而 `constrains` 占 0.2%、`conflicts_with` 占 0%。这是一个「人员名单关系图」，不是「水库调度知识图」。
2. **核心业务链断裂**——四个响应阶段 3 个零出边；主/次汛限水位四文档全孤立；调度规程权限链完全缺失；`桃曲坡水库` 与 `防洪调度` 在两个文档不连通。
3. **证据链脆弱**——只有 26% 的关系有句级证据，28% 完全无原文证据；99.2% 标 `verified` 但质量报告判 181 条无证据，置信度字段失去意义。
4. **工程对象连接性最差**——56% 孤立，比人员名单（42%）还差。
5. **合规风险**——172 个真实电话号码在实体描述里。

根因不在模型能力，在工程链路：

- 模板没开 `relation.output_fields: [evidence]`，证据门控整条失效（R15）
- `splitSentences` 的小数点 bug 掩盖了对齐表锚点判定（R1）
- chunk 间无上下文，stage-2 跨批看不见实体（R3）
- 描述合并了、引用没合并（R4）
- 域/值域、补边类型约束都只查谓词码，不查类型三元组（R2/R8）
- 对齐表 forms 与 prompt 文本不同源（R7）

**优先修 P0 的 7 项（预计 1–2 周），可以把硬错误清零、核心阈值恢复完整。P1 的 8 项（3–4 周）是让图谱真正可用的关键，其中 stage-2 关系覆盖（P1-2）和 `constrains` 专项（P1-3）收益最大。**

---

## 附：分析脚本与原始数据

```
_analysis/kg/
  analyze.py    # 结构合规、拓扑、域值域、溯源、描述、跨文档合并
  analyze2.py   # 近似重复、孤立根因、必抽覆盖、证据充分性、重复边、粒度
  analyze3.py   # 泛称实体、重复实体族、截断/垃圾描述、PII、悬空端点、业务链连通
  analyze4.py   # 修正口径的溯源复算（二元组覆盖率）、跨文档污染检测
  report*.txt   # 各脚本输出
  doc_*.json    # 4 篇文档级图谱
  chunks_*.json # 292 个源 chunk
  quality.json  # 实例内置质量报告
  tpl_group.json # 模板配置
```
