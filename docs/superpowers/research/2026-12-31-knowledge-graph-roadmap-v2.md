# 桃曲坡知识图谱 Roadmap v2 — P1/P2 逐项裁决与执行顺序

- **日期**：2026-12-31
- **性质**：对 [full-quality-review](2026-12-31-knowledge-graph-full-quality-review.md) 与 [post-p0-quality-review](2026-12-31-knowledge-graph-post-p0-quality-review.md) 两份 roadmap 的**重新裁决**（v1 → v2），吸收 [架构诊断](2026-12-31-knowledge-graph-architecture-diagnosis.md) 与其 [评审](2026-12-31-architecture-diagnosis-review.md) 的结论
- **背景**：P0 全部落地 + 两个「立即」项已完成（`13a2710f8` evidence 读侧投影、registered-form 文档级归一），小打包 B 已实现（见 §4）
- **裁决原则**：修机制优先于修症状；两臂实验先行；P0 之后的证据门控改变了部分旧补丁的风险收益

---

## 一、逐项裁决

### P1（8 项 → 完成 2、继续 2、改造 2、停止 2）

| 项 | 裁决 | 依据 |
|---|---|---|
| P1-1 evidence 读侧投影 | ✅ 已完成（`13a2710f8`） | `projectEntity`/`projectRelation` 投影 `evidence: [{quote, chunk_id, start, end}]`；无证据时省略 key |
| P1-2 stage-2 关系覆盖 | **拆两半**：廉价版升级为实验第二臂；重型版停止 | 廉价版 = stage-2 `known_nodes` 从 batch 级改文档级（[compile.go:68](internal/ingestion/component/knowledge_compiler/structure/compile.go#L68)）。**hard 门控使其变安全**：跨 batch 幻觉边会被 `ValidatePayloadEvidence`（[structure.go:230](internal/ingestion/component/knowledge_compiler/structure/structure.go#L230)）自动丢弃。重型版（第三轮定向补边）是诊断批评的典型补丁，并入 document-level relation assembly |
| P1-3 constrains 专项 | **停止** | `constrains` 仅 2 次使用的根因是谓词语义交叉（本体问题），单独专项是在即将瘦身的本体上做无用功。并入本体瘦身 |
| P1-4 置信度分层 | **降级为单点修正，完整分层并入新架构** | 只改一处：兜底窗口证据不再标 `verified`（[graph_filter.go:1650](internal/ingestion/component/knowledge_compiler/structure/graph_filter.go#L1650) 一带）。注意检索语义：[kg_service.go:683](internal/agentic_rag/kg_service.go#L683) 将 `grounded` 边排除出多跳——降级 = 减召回，需检索侧知情。四档分层需穿 merge/writer/quality 全链路，属新架构范畴 |
| P1-5 复合动作名拆分 | **保留，降为实验后** | 现状为死代码（[normalize.go:167](internal/ingestion/knowledge_compile/normalize.go#L167) 要求 `typ=="response"` + 模板 `normalization` 为 None）。drop 会连边一起丢（38 复合名涉及 172 条边），**拆分优先于丢弃**；且它改变图谱形状，实验中途做会污染 A/B 对照 |
| P1-6 标题补边收紧 | ✅ **本轮已实现**（见 §4） | 标题补边位于 [structure.go:342](internal/ingestion/component/knowledge_compiler/structure/structure.go#L342)，在证据门控之后，**绕过 gate**——4 条假边由此存活 |
| P1-7 机构归一 | ✅ 已完成（上游 forms + `13a2710f8` 的 doc-grounded 激活） | — |
| P1-8 截断名修复 | ✅ **本轮已实现**（见 §4） | 2 条 30 字硬截断名 |

### P2（8 项 → 继续 3、推迟 3、停止 2）

| 项 | 裁决 | 依据 |
|---|---|---|
| P2-1 域/值域约束表 | **推迟并入模板驱动重构** | 现在做 = 把 16 个谓词的域值域硬编码进编译器，与诊断「领域规则移出编译核心」方向相反。30 条违反待本体瘦身后再按新谓词集建表 |
| P2-2 模板规则修订 | ✅ **本轮已实现**（见 §4） | `response_stage → measure` 误用 `calls_for`（12 条域违反的大头）是模板规则文本自相矛盾：模板自己写了「阶段→措施用 applies_to」，但模型仍输出 calls_for，需要负向规则 + 确定性修复双管齐下 |
| P2-3 孤立实体定向补边 | **停止** | 被 three-way 覆盖：解析实验（坏名单 chunk 修复）、P2-4（roster 降权）、document-level assembly（结构性解决）。第三轮补边是最典型的「为消孤立而连边」 |
| P2-4 名单类 person 降权 | **保留并提前——孤立率的最大单一杠杆** | 数据集级 360 孤立中 person 占 178；86 个 roster person 100% 孤立；5 个名单 chunk 贡献 233 实体 0 关系。模板 person 规则 + 对齐表可做，零代码。取舍：名单人员若需可检索（「马咀村联系人是谁」），聚合为 roster 实体而非删除。**必须在实验基线采集之后做**，否则污染 A/B |
| P2-5 constrains 专项 | （与 P1-3 重复）停止 | 同 P1-3 |
| P2-6 引用块与描述同步 | **推迟** | evidence 现在可见，可先量化再决定；真正解法在 evidence-first 重构的 citation 语义里 |
| P2-7 方向/谓词校验 | **保留最小版**（确定性拒绝，不做语义修复）；✅ 或-连接部分本轮已实现 | `precedes` 两端被「或」连接（`直至低洞闸门全开或溢洪道闸门全部开启`）是择一不是时序，确定性丢弃。**诚实说明**：评审曾列的另外两类（`precedes` 反向、`governs` 宾语是特征水位）**无法确定性识别**——时序词存在不代表方向正确（反向样例的描述里就有「再」），特征水位与行为约束同为 constraint 类型，类型规则无法区分。这两类留给 gold set / 语义层，不硬编码 |
| P2-8 关系分桶键加类型 | **保留，低成本** | [merge.go:1022](internal/ingestion/component/knowledge_compiler/structure/merge.go#L1022) 分桶键缺 type，19 条重复边。一行改动，需回归测试确认 alignmentVerdict 的 type-reject 不变形 |

---

## 二、修订后的执行顺序

```
已完成：
  13a2710f8  evidence 读侧投影 + registered-form 文档级归一
  本轮       小打包 B（P1-6 / P1-8 / P2-7 最小版 / P2-2）
        ↓
现在并行：
  A. 两臂实验准备 + gold set ← 决策分叉
  B. 实验臂1：只修解析层（TOC 过滤 / 花名册姓名分隔 / 表格解析）
  C. 实验臂2：stage-2 known_nodes 文档级（P1-2 廉价版）
  → 归因孤立率：解析层 vs batch-local 各占多少
        ↓
实验后（按收益排序）：
  1. P2-4 roster 降权（孤立率最大杠杆：360 → ~250，person 33.5% → ~20%）
  2. P1-5 复合动作拆分（38 复合名 + 25 条 acts_on 未接地）
  3. P1-4 置信度赋值修正（verified 95.6% → 与句级证据率对齐）
  4. P2-8 关系分桶键加类型（19 条重复边）
        ↓
并入架构重构：
  域/值域约束表（P2-1）/ 完整置信度分层 / 引用块同步（P2-6）/
  document-level relation assembly / 本体瘦身 / gold set 验收替代 grounding 验收
```

**两臂实验的归因逻辑**：诊断文档原实验只测解析层，若改善有限就推断「抽取架构是主矛盾」——但 batch-local 限制与解析损坏是两个独立变量，单臂无法归因。两臂各自单变量，结论才干净。

## 三、量化预期（实验前后的可核查指标）

| 改动 | 预期效果 | 验收口径 |
|---|---|---|
| P2-4 roster 降权 | 孤立 360 → ~250；person 33.5% → ~20%；`member_of` 30.6% 显著下降 | 数据集级质量 API + 独立复算 |
| 臂2（doc 级 known_nodes） | 5 个「实体多 0 关系」chunk 中非名单部分可连边 | 孤立率下降幅度 = batch-local 归因 |
| 小打包 B（本轮） | 4+ 条 applies_to 假边消失；2 条截断名消失；12 条 calls_for 域违反清零（数据集级）；precedes 或连接边清零 | 质量 API 域值域复算 + 边数对比 |
| P1-5 拆分 | 38 复合名 → 0；25 条 acts_on 未接地 → <5 | 长句实体占比 + 严格接地率 |
| P1-4 赋值修正 | `verified` 占比 95.6% → 与句级证据率（34%）对齐 | confidence 分布 vs 证据等级分布 |
| P2-8 分桶键 | 19 条重复边 → 0，证据 union 不丢 | 文档级重复边统计 |

## 四、小打包 B 实施记录（本轮）

| 项 | 实现 | 测试 |
|---|---|---|
| **P1-6 标题补边收紧** | ① [heading_orphan.go:560](internal/ingestion/component/knowledge_compiler/structure/heading_orphan.go#L560) 全谓词 proximity（删除 `headingOrphanNeedsProximity` 白名单）；② `relTypeForHeadingOrphan` / `headingLink` 删除 associated_with/applies_to 泛化兜底——类型化链接被模板拒绝时直接丢弃，不再降级为无类型边；删除随之失去调用方的 `hasFloodHeadingLink` | `TestP2HeadingOrphanRequiresProximityForAllPredicates`（远距宿主不出边 + 近距宿主仍出边）、`TestP2HeadingOrphanSkipsForbiddenPairs` 增加拒绝降级断言 |
| **P1-8 截断名** | [graph_filter.go](internal/ingestion/component/knowledge_compiler/structure/graph_filter.go) 新增 `truncateNameAtBoundary`：在限额内找最后一个**括号/引号平衡**的标点边界（书名号、括号、引号、顿号等），尾部列举标点修剪，最少保留 6 字；无干净边界返回 ""，调用方丢弃该碎片而非硬切出 `（SL252-20` / `在对应水位772.` | `TestP2TruncateNameAtBoundary`（两个真实坏例 + 直通 + 无边界丢弃） |
| **P2-7 最小版（代码）** | `alternativeJoinedEndpoints`：两端名称在引用块中**之间**的文本含「或」→ `precedes` 边丢弃（[graph_filter.go](internal/ingestion/component/knowledge_compiler/structure/graph_filter.go) 关系过滤循环接入）。只检查两端之间的文本，端点名内含「或」（如 `坝肩或土坝渗漏`）不误伤 | `TestP2AlternativeJoinedPrecedesDropped`（或连接 / 真时序 / 名称内或 / 空引用） |
| **P2-2 模板修订** | 实例模板（`e7efe814bd4942bda628d9354cd3f3d0`）经 API 更新：① `calls_for` 规则文本追加负向规则（response_stage 不得作 A 端）；② `config.normalization.predicate_rules` 增加 `{when_type: calls_for, subject_type: response_stage, action: set_type, to_type: applies_to}`——走 [normalize.go:170](internal/ingestion/knowledge_compile/normalize.go#L170) `NormalizeRelation` 的既有机制，**数据集合并时确定性修复**，不新增编译器硬编码。更新前备份 + 更新后回读验证 | 脚本 `_analysis/kg2/update_template.py`（幂等，可重跑） |

**P2-7 未实现部分的诚实说明**：`precedes` 反向（`组织淹没区群众安全撤离 precedes 发出撤离报警信号`）与 `governs` 宾语是特征水位这两类错误**没有**确定性解法——前者的描述里含时序词「再」但方向仍反，后者与合法的 `governs` 行为约束同为 constraint 类型。强行用词表/类型表会误伤。留给 gold set 评测与语义层。

## 五、不建议做的事（维持原裁决）

- 不为 `grade=pass` 放宽质量 API 判定；
- 不用 `associated_with` 泛化补边降孤立率（本轮已从代码中删除该兜底）；
- 不在解析层实验之前做实体清洗（假人名/目录关系会持续再生）；
- 不跳过 P1-4 置信度修正直接做多跳检索优化（95.6% verified 意味着无证据边会进入多跳）；
- 不在本体瘦身之前建域/值域表或做 constrains 专项。
