# 对「架构诊断文档」的评审 — 兼论证据链断裂的机制根因

- **评审日期**：2026-12-31
- **评审对象**：[2026-12-31-knowledge-graph-architecture-diagnosis.md](2026-12-31-knowledge-graph-architecture-diagnosis.md)（170 行，提交 `e114c6f4a`）
- **评审方式**：逐条核验其技术论断（代码定位 + 数据复算），并补充其未覆盖的机制
- **结论**：**核心判断正确，方向建议可采纳。但有 1 处论断需修正、2 处需精确化，且遗漏了一个关键的机制级根因——「解析损坏 → 接地约束阻止归一 → 实体分裂」的闭环。**

---

## 一、论断核验结果

### 1.1 ✅ 成立（10 项）

| # | 论断 | 核验 |
|---|---|---|
| 1 | 上游 chunk 已损坏，花名册粘连 | ✅ 确认。chunk `3857e1940eb72c51` 内容为 `刘彦妮高珂炜李冰雷洁冰冯琳琳孟张娟`，无空格分隔 |
| 2 | TOC 混入产生假关系 | ✅ 确认 6 条，描述即目录文本 `......6.4.2抢险指挥通信方式... 40`；9 个目录 chunk、6 个仍被引用、共 55 次引用 |
| 3 | `bc7ca8c2` 表格缺失 | ✅ 与 opencode 报告的 8-gram 覆盖率 64.0% 一致 |
| 4 | grounding 拿损坏 chunk 当真值 | ✅ 确认。`孟张娟` 在 chunk 里确实存在，故 `entity_name_grounded` 判通过；`樊军` 是 `樊军纪` 的子串，也判通过 |
| 5 | 关系只能引用本 batch 实体 | ✅ [compile.go:78](internal/ingestion/component/knowledge_compiler/structure/compile.go#L78) 原文 `Relations can only reference entities from this batch`；[prompt.go:356](internal/ingestion/component/knowledge_compiler/structure/prompt.go#L356) `Only create relations between entities listed in 'Known Entities'` |
| 6 | 花名册 chunk 81 实体 0 关系 | ✅ 确认，且**实际更严重**：5 个 chunk 有 15+ 实体却 0 关系（`c223dc5eff71a5ef` 75 实体、`3857e1940eb72c51` 62 实体、`568d58a87ed0dd81` 45 实体、`1ffab24d9e2b225a` 22 实体、`79f370779ab3fbcd` 16 实体） |
| 7 | 文档级数字告警 268 vs 数据集级 24 | ✅ 精确一致：27 + 22 + 98 + 121 = 268；数据集级 24 |
| 8 | 143 条 strict 未接地中 64 条别名可救、79 条真未接地 | ✅ 与实例质量报告字段一致 |
| 9 | 16 种关系实际用到 15 种 | ✅ 确认。仅 `conflicts_with` 未使用；`constrains` 仅 2 次 |
| 10 | 后处理 pass 链路 | ✅ [structure.go](internal/ingestion/component/knowledge_compiler/structure/structure.go) 确认 6 个 pass：`filterGraphCandidates`(289) → `anchorAlignmentEntities`(338) → `repairHeadingOrphanRelations`(342) → `groundEntityProducts`(346) → `sanitizeProductDescriptions`(368) → `backfillProductEvidence`(372) |

### 1.2 ⚠️ 需修正（1 项）

**论断**：「同名合并直接把描述拼起来（`merge.go` 里 `left + "\n" + right`），这就是 15 个实体出现重复描述的直接原因之一」

**核验**：拼接确实存在，但因果链需修正。

[merge.go:277](internal/ingestion/component/knowledge_compiler/structure/merge.go#L277) 的 `mergeEntitiesByName` 无去重拼接：

```go
if left != "" && right != "" && !strings.EqualFold(left, right) {
    merged["description"] = left + "\n" + right
}
```

它是同名合并的**必经路径**（[merge.go:201](internal/ingestion/component/knowledge_compiler/structure/merge.go#L201) `sameEntityName` 命中即调用），所以「无去重」成立。

**但**：主合并路径 `chooseDescription`（[alignment.go:1197](internal/ingestion/component/knowledge_compiler/structure/alignment.go#L1197)）**有去重**——`strings.Contains(chosen, incomingDesc)` 会跳过已包含的描述（[:1232](internal/ingestion/component/knowledge_compiler/structure/alignment.go#L1232)），且按数字新颖性决定是否追加（[:1235-1242](internal/ingestion/component/knowledge_compiler/structure/alignment.go#L1235)）。

**更重要的是**：我在当前实例数据中复算「描述中同一句重复出现」的实体数，结果是 **0**（不是 15）。所以这个论断引用的现象在当前数据中已不存在。

**修正后的表述**：`mergeEntitiesByName` 的无去重拼接是一个**潜在**缺陷（同名合并走这条路径），但当前未观察到实际重复；15 个重复描述的原始数据可能来自修复前的状态，或统计口径不同。

### 1.3 ⚠️ 需精确化（2 项）

| 论断 | 核验 |
|---|---|
| 「`structure` 目录下 9 个核心文件已经约 7150 行」 | ⚠️ 实际：13 个非测试文件合计 **8506 行**（含 `alignment.go` 1303、`alignment_anchor.go` 504）。若只算 9 个则需明确是哪 9 个。量级判断成立 |
| 「`constraint` 里 56% 是长条件句」 | ⚠️ 复算：35/68 = **51.5%**（按「名称 ≥14 字或含标点且 ≥8 字」口径）。若用 opencode 的口径则是 56%。需注明统计口径 |

### 1.4 ❌ 未覆盖的关键机制（本文主要贡献）

诊断文档说「P0 里加的 grounding 本质上是在已经损坏的文本内部做一致性校验，无法判断『这个名字本来就不该存在』」。这个判断正确，但**没有说明 grounding 约束如何反过来阻止了修复**。

我查证了一个完整的**自锁闭环**：

#### 机制：解析吃姓 → 接地约束阻止归一 → 实体分裂

**第一步：解析层丢失姓氏**

chunk `3857e1940eb72c51` 的实际内容：

```
第一支队（74人）|队长：绥鹏电话：139****1508副队长：峰电话：157****2632
成员： 荣赵愿利王婷刘羽扬田刘军江宋敏王刚 ...
```

对比同文档其它 chunk 的完整写法：`叶绥鹏` 出现 3 次、`寇峰` 1 次、`田荣` 3 次。

**姓氏被解析层吃掉了**——`叶绥鹏`→`绥鹏`、`寇峰`→`峰`、`田荣`→`荣`。这不是「粘连」，是**姓名首字被截断**。

**第二步：接地约束阻止对齐表归一**

对齐表正确配置了这条规则（[reservoir_alignment.yaml:105](internal/ingestion/component/knowledge_compiler/structure/reservoir_alignment.yaml#L105)）：

```yaml
- {type: person, key: 叶绥鹏, canonical: 叶绥鹏, forms: [叶绥鹏, 绥鹏]}
```

但 [alignment.go:428](internal/ingestion/component/knowledge_compiler/structure/alignment.go#L428) 的 `canonicalizeEntityPayload` 要求 **canonical 必须接地于引用块**：

```go
// Even explicit alignment rows only rename to a canonical name that is
// grounded in the cited chunk; otherwise the grounded surface form stays.
if canonical != name && (cited == "" || mentionGroundedInText(canonical, cited)) {
    payload["name"] = canonical
```

而 `绥鹏` 引用的 chunk `3857e1940eb72c51` 里**没有「叶绥鹏」**（只有「绥鹏」），所以改名被拒绝。

**第三步：结果——同一人物分裂成两个实体**

| 文档 | 实体名 | 别名 | 引用块含「叶绥鹏」 |
|---|---|---|---|
| 大坝预案 | `叶绥鹏` | `['绥鹏']` | ✅ 是 |
| 防洪预案 | `叶绥鹏` | `['绥鹏']` | ✅ 是 |
| **运用计划** | **`绥鹏`** | `None` | ❌ **否** |

`绥鹏` 在运用计划成了独立实体，未被对齐表归一。

**这个闭环的严重性**：

1. 解析层的错误**无法被后处理修复**——接地约束本意是防幻觉，但它把「解析丢失的字符」当成了「模型编造的名字」来保护
2. 接地约束与对齐表**互相矛盾**：对齐表说「绥鹏 → 叶绥鹏」，接地约束说「引用块里没有叶绥鹏，不能改」
3. 数据集级合并也救不回来——`structure_alias.go` 的 `buildStructureAliasResolver` 依赖 payload 里的 `aliases` 字段，而 `绥鹏` 实体的 `aliases` 是 `None`（它没有别名可解析）

**这正是诊断文档所说「P0 修复无法改变问题被生产出来的方式」的具体机制**——但文档没有指出接地约束本身是闭环的一环。

#### 推论：接地约束对「解析损坏」和「模型幻觉」应该区别对待

当前 `mentionGroundedInText(canonical, cited)` 是一个二元判定：canonical 在引用块里就改名，不在就不改。但这两种「不在」的性质完全不同：

| 情况 | canonical 不在引用块 | 应采取的动作 |
|---|---|---|
| 模型编造（幻觉） | 引用块是干净的，canonical 确实没出现 | **拒绝改名**（当前行为正确） |
| 解析损坏 | 引用块是坏的，canonical 的字符被解析层吃掉 | **应该改名**（当前行为错误） |

区分方法：检查 `name` 是否是对齐表 `forms` 里的**已知表面形式**。如果是（如 `绥鹏` 是 `叶绥鹏` 的登记 form），说明不是模型编造，而是解析层的问题，应当允许归一。

这可以作为诊断文档 §4.1「Graph-ready chunk 契约」的一个**过渡期补偿**：即使解析层短期修不好，也能在编译层把已知 form 归一到 canonical。

---

## 二、对目标架构的评估

诊断文档提出 6 个方向，逐条评估：

### 2.1 ✅ 强烈认同

| 方向 | 评估 |
|---|---|
| **Graph-ready chunk 契约** | ✅ 优先级判断正确。5 个「实体多 0 关系」的 chunk 全部是名单/物资清单，证明解析层是天花板 |
| **语义评测体系（gold set）** | ✅ 这是当前最缺的。没有 gold set 就无法判断「修好了」还是「指标被绕过了」——我的独立复算与质量 API 在多处出现口径差异（严格接地 74.0% vs 69.3%），正说明指标本身需要交叉验证 |
| **本体与模板瘦身** | ✅ 16 种谓词中 `conflicts_with` 0 次、`constrains` 2 次；10 类实体中 `person` 占 33.5%。本体过大且模型无法有效使用 |

### 2.2 ⚠️ 需要补充约束

| 方向 | 补充建议 |
|---|---|
| **Evidence-first 抽取** | ⚠️ 方向正确，但需注意：`evidence_gate_mode: hard` + `output_fields: [evidence]` **已经配置并生效**，证据数据可能已写入 ES。问题是**读侧不投影**（[structure_graph.go:144](internal/service/datasetartifact/structure_graph.go#L144) `projectEntity` 无 `evidence` 字段），1043 实体 + 542 关系的 API 返回中 evidence 出现 0 次。**在重构抽取链路之前，先把已有数据暴露出来**——否则无法评估 evidence-first 的实际效果 |
| **Canonical entity 层** | ⚠️ 方向正确，但需处理**接地约束与对齐表的冲突**（见 §1.4）。新架构必须明确：canonical 归一与 grounding 校验的优先级和适用条件，否则会重蹈覆辙 |
| **Document-level relation assembly** | ⚠️ 这是解决 50.7% 孤立率的关键。但要注意成本：当前 `PackBatches` 的 12k token 上限是为了控制单次 LLM 调用规模，文档级关系抽取意味着要把全文档实体清单塞进 prompt。对 68k 字的运用计划，这可能超出上下文预算。**建议分阶段**：先做「跨 batch 实体可见」（stage-2 的 known_nodes 用文档级而非 batch 级），再评估是否需要完全文档级 |

### 2.3 🔴 诊断文档未提及的当务之急

**evidence 读侧投影**（1 行代码）应该排在所有架构重构之前。理由：

1. 证据数据可能已在 ES 中，只差读侧暴露
2. 它是评估 evidence-first 重构效果的**基线**——没有当前数据，无法证明重构有效
3. 它让用户能验证每条边的事实来源，直接改善可信度

这是唯一一个「投入 1 天、收益立即可见、无架构风险」的项。

---

## 三、对「第一步对照实验」的评估

诊断文档 §4.2 建议「只修解析/chunk 层，不动图编译代码，重跑对比」。这个实验设计**很好**，理由：

- 单一变量，能干净地归因
- 成本低（解析层改动 + 一次重建）
- 无论结果如何都有决策价值

**补充三点**：

1. **需要固定评估口径**。我的复算与质量 API 在严格接地率上差 4.7 个百分点（74.0% vs 69.3%），因为「短名在长名内不算证据」的判定依赖实体名全集，而文档级与数据集级的全集不同。实验前后必须用同一口径（建议同时报告文档级和数据集级）。

2. **建议同时观测「假人名/错别名清零」这个直接指标**，而不只看接地率。解析层修复的最直接效果应该是 `孟张娟`/`高珂炜`/`刘青帜`/`余田根`/`樊军` 5 个假人名消失、`政党焕`/`宁同永锋`/`绥鹏` 3 个错别名消失——这些是二元的、可精确判定的。

3. **建议顺便验证 §1.4 的补偿方案**：如果解析层短期无法修好，在编译层加一条「已知 form 允许归一」的规则，看 `绥鹏` 是否归一到 `叶绥鹏`。这能独立验证接地约束是否是实体分裂的原因。

---

## 四、修订后的优先级建议

诊断文档的 6 个方向排序基本合理，但建议插入两个「低成本高收益」项：

```
【立即】evidence 读侧投影                    ← 1 天，暴露已有数据
【立即】已知 form 允许归一（§1.4 补偿）       ← 2 天，验证实体分裂机制
        ↓
【实验】只修解析层重跑（诊断文档 §4.2）        ← 1 周，决定主战场
        ↓
【并行】gold set 建设                        ← 与实验并行，否则无法判断好坏
        ↓
    ┌───┴───┐
    │       │
解析层为主  抽取架构为主
    │       │
    ↓       ↓
Graph-ready  Evidence-first + Canonical entity
chunk 契约   + Document-level relation
    │       │
    └───┬───┘
        ↓
   本体瘦身 + 语义评测替代 grounding 验收
```

**理由**：
- 前两项是「让已有数据可见」和「验证机制假设」，不改变架构，风险极低
- 实验是决策分叉点，不做就无法判断该投解析层还是抽取层
- gold set 必须与实验并行——否则实验结果无法解释

---

## 五、总结

诊断文档的**核心判断完全正确**：

> 当前的状态不是「再修几个 bug 就能到高质量」，而是**输入层、抽取架构、评价体系三者错位**。

我的独立核验支持这个结论：

- 解析层：5 个 chunk 有 15+ 实体却 0 关系，姓名被截断，目录被抽取，表格缺失 36%
- 抽取架构：batch-local 约束确实存在（[compile.go:78](internal/ingestion/component/knowledge_compiler/structure/compile.go#L78) 原文可查），跨 batch 关系无机会抽出
- 评价体系：文档级数字告警 268 vs 数据集级 24，接地判定无法区分「解析损坏」与「模型幻觉」

**本文的补充贡献**是指出了一个诊断文档未点明的**自锁闭环**：

```
解析层吃姓（叶绥鹏 → 绥鹏）
    ↓
接地约束要求 canonical 出现在引用块
    ↓
引用块是坏的，「叶绥鹏」不在里面
    ↓
对齐表归一被拒绝
    ↓
同一人物在不同文档分裂成两个实体
    ↓
数据集级合并也救不回来（绥鹏 的 aliases 是 None）
```

这个闭环说明：**后处理不仅无法修复解析层的错误，接地约束本身还会阻止修复**。这为诊断文档「P0 修复无法改变问题被生产出来的方式」提供了具体的机制解释，也给出了一个可立即验证的补偿方案。

**唯一需要修正的论断**是「15 个实体重复描述由 `left + "\n" + right` 造成」——拼接代码确实存在且是同名合并必经路径，但主路径 `chooseDescription` 有去重，且当前数据中重复描述为 0。

---

## 附：核验方法

| 论断类型 | 核验方式 |
|---|---|
| 代码行为 | 定位到 `file:line`，读原始实现 |
| 统计数字 | 从实例 API 重新拉取数据，独立复算 |
| 文档间一致性 | 交叉核对三份文档（我的评审 / opencode 质量评审 / 架构诊断）的数字 |
| 因果链 | 逐环节验证（chunk 内容 → 对齐表配置 → 接地条件 → 实体结果） |

核验脚本与数据在 `_analysis/kg2/`（未纳入版本控制）。
