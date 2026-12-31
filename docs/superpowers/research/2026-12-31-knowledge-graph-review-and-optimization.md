# 桃曲坡知识图谱远端提交评审与下一步优化意见（2026-12-31）

- **评审对象**：`5d3c07138 fix(knowledge-graph): apply alignment anchors and scope alias governance per template`
- **评审结论**：主体方向正确，评审发现 3 处隐患并已修复为本地提交 `3c61e7602`；修复后已部署、重新编译 4 篇文档并完成质量复核。质量 API 仍为 `grade=fail`，主要短板在关系证据与数据集合并层的端点完整性。
- **涉及代码**：
  - `internal/ingestion/component/knowledge_compiler/structure/alignment_anchor.go`
  - `internal/ingestion/component/knowledge_compiler/structure/p2_test.go`
  - `internal/ingestion/knowledge_compile/consumer.go`
  - `internal/ingestion/knowledge_compile/writer.go`
  - `internal/service/datasetartifact/quality.go`

---

## 1. 代码评审意见

### 1.1 远端提交的合理部分

- 特殊锚点匹配后同步改写实体描述与引用该实体的关系端点，编译结构与图谱保持一致。
- `droppedByGroup`、`entityTypeByGroup` 按 `(template, compile kind)` 隔离，避免一个模板的丢弃/类型规则污染同批其他模板。
- 删除 person 组件错拼合并启发式，收敛到锚点与别名解析路径。
- 增量合并清理被本批完全替代的旧行，减少残留行。

### 1.2 发现并修复的问题

1. **合成锚点条目被误认为真实产品**
   - 原实现把锚点补抽的合成条目追加到 `existing` 时未设置有效 `prodIndex`，默认 0；同 key 再次命中时会被当作 `prods[0]` 替换，存在越界或误替换风险。
   - 修复：合成条目统一标记 `prodIndex: -1`，`findAlignmentAnchorTargets` 过滤越界与合成索引。

2. **关系端点重命名范围过宽**
   - 原实现将旧实体全部别名写入 `renames`，包括未在引用块中出现、未接地的别名。
   - 修复：仅重写能在引用块中核对的接地别名。

3. **特殊锚点描述混入无关句段**
   - 原逻辑只要求模型描述包含所需数值就沿用长描述，导致「主汛期汛限水位」等实体描述混入监测、批复等无关文本。
   - 修复：特殊锚点统一使用接地 `snippet`，并删除不再使用的 `anchorDescriptionHasRequired`。

### 1.3 测试与验证

- 定向单测通过：

```bash
PATH=/usr/local/go/bin:$PATH bash build.sh --test \
  ./internal/ingestion/component/knowledge_compiler/structure/... \
  ./internal/ingestion/knowledge_compile/...
```

- `PATH=/usr/local/go/bin:$PATH bash build.sh --go` 构建成功，`./bin/ragflow_server --help` 正常。
- 新增回归测试 `TestP1AlignmentAnchorSkipsSyntheticAndUngroundedRenameTargets`，并强化特殊锚点描述接地断言。
- 全量 `bash build.sh --test` 执行超时；其中 `internal/engine/oceanbase` 的 `TestKnowledgeGraphFilterSupportsCurrentAndLegacyRows` 为既有失败，与本轮改动无关。

---

## 2. 部署与重建后的质量复核

### 2.1 部署与重建

- 新二进制部署至 `docker-ragflow-cpu-1`，容器内二进制 SHA256 与本地构建产物一致，旧二进制已备份。
- 重启后日志正常，无 panic/error。
- 对 4 篇文档完成 graph-only recompile：`ea0484f2`、`dcce4bb0`、`bc7ca8c2`、`9dffcba6`。
- 最终质量快照：`/tmp/opencode/audit/quality_after_remote_fix.json`（基于重建后的实际图谱）。

### 2.2 指标对比

| 指标 | 部署前基线 | 最终 |
|---|---:|---:|
| 实体 / 关系 | 640 / 528 | 569 / 517 |
| 实体名接地 | 635 / 640（99.22%） | 562 / 569（98.77%） |
| 别名未接地 | 3 | **0** |
| 悬空端点 | 2 | 4 |
| 重复名 | 0 | 0 |
| 关系接地 | 338 / 528（64.02%） | 336 / 517（64.99%） |
| 关系描述未接地 | 3 | 13 |
| 孤立实体 | 271 | **191** |
| 数字缺原文 | 68 | **55** |
| error / warning | 195 / 349 | **188 / 255** |
| grade | fail | fail |

### 2.3 仍存在的硬错误

- `relation_not_grounded`：181 条
- `dangling_endpoint`：4 条（`发电机`、`中心`、`土工布`、`土工膜`）
- `entity_name_not_grounded`：3 条（`坝肩渗漏`、`坝体裂缝`、`开启溢洪道闸门泄洪`）

### 2.4 关键发现

1. **质量 API 关系接地只看规范名，未纳入别名**
   - `internal/service/datasetartifact/quality.go` 的 `graphRelationInChunk(cited, fromKey, toKey, longerNames)` 只用关系两端规范名检查引用块。
   - 按相同边界规则把实体 payload 中已登记 `aliases` 纳入后的试验性审计：严格规范名口径约 340/517，别名感知口径约 442/517（约 85.5%），约 102 条可由别名补足证据，仍有约 75 条找不到双端证据。
   - 说明 181 条中相当部分是口径偏严，真正无原文证据的关系仍需单独治理；别名口径修改前需复核泛称别名（如「中心」）的质量。

2. **悬空端点源于数据集合并层缺失引用完整性检查**
   - 4 条悬空关系对应的实体在 doc 级其实存在：`中心` 在 `ea0484f2`，`发电机`、`土工布` 在 `dcce4bb0`，`土工膜` 在 `bc7ca8c2`；但 dataset 级实体行缺失，关系行却保留。
   - dataset 合并/写入在别名解析、drop、类型归一化之后，需要再校验关系端点必须能对应到最终实体或实体别名，否则补齐实体或删除关系。

3. **LLM 采样带来评估波动**
   - 两次 recompile 之间 error 计数出现过 152 → 188 的差异，temperature 0.1 下指标存在采样噪声；单次涨跌不能全部归因于代码。

---

## 3. 下一步优化意见

按「先修口径与硬错误，再治理关系证据，最后处理连通性与稳定性」推进；质量 API 保持回归观测定位，不为了 `grade=pass` 放宽判定。

### P0：清除硬错误与统计误报

1. **质量 API 增加别名感知证据口径**
   - 在 `quality.go` 构建实体 `name + aliases` 的证据形式集合，关系接地同时支持规范名与别名。
   - 拆分输出 `relation_grounded_canonical`、`relation_grounded_alias`、`relation_ungrounded`，保留严格口径，不直接替换。
   - 增加单测覆盖别名命中与「短名仅出现在长实体名内部不算证据」的边界场景。
   - 验收：报告可区分别名口径误报与真正无证据关系。

2. **数据集合并层消除悬空端点**
   - 在 `consumer.go` / `writer.go` 的最终 dataset 输出前强制关系端点引用完整性：端点必须存在于最终实体 bucket 或实体别名映射。
   - 对 `drop_compound_actions`、泛称丢弃、别名归并后的关系同步处理；无法解析时补齐/保留实体或删除关系，不能仅丢实体留关系。
   - 使用本次 4 个真实案例补回归测试。
   - 验收：`dangling_endpoint = 0`。

3. **编译阶段实体名接地与复合动作抑制**
   - 在 `structure` 编译后处理阶段校验规范名在引用块中接地（规范化空白/标点后匹配）。
   - 找不到时先尝试定位真正包含证据的 chunk 并修正引用；仍找不到则丢弃或降级。
   - 完善 `normalize.go` 的 `IsCompoundAction` 或模板规则，抑制「开启溢洪道闸门泄洪」这类复合动作名称。
   - 验收：`entity_name_not_grounded = 0`。

### P1：关系证据与数字来源治理

4. **关系证据溯源与门控**
   - 区分「引用块不完整」与「模型过度推断」两类未接地关系。
   - 关系 bucket 合并时保留能同时覆盖两端（含已登记别名）的证据 chunk 集合；描述与引用块保持来源一致；必要时收缩 `source_chunk_ids` 到真实证据块。
   - 无任何双端证据的关系不标记 `verified`，或分层为严格证据边/语义候选边，避免直接进入多跳检索。
   - 验收：严格口径下真正无证据关系降至个位数百分比，对外发布关系均可指出证据块。

5. **描述与数字来源块对齐**
   - `writer.go` 合并多个实体描述时，同步合并贡献描述的来源 chunk，不拼接无来源描述片段。
   - 增加多 chunk 描述合并后引用集合覆盖数字来源的单测。
   - 验收：剩余 `number_absent` 清零或逐条可解释。

### P2：连通性与评估稳定性

6. **孤立实体治理**
   - 先统计孤立实体的类型与来源分布，区分 stage-2 漏边、本身无业务关系、被错误过滤三类情况。
   - 优化 stage-2 提示词对已知实体的关系覆盖；不伪造业务谓词，可考虑文档/章节级归属字段辅助检索。
   - 验收：孤立实体占比下降，同时不以增加低质量边为代价。

7. **回归评估流程**
   - 固定回归集，连续重跑 2–3 次取均值/区间，避免单次采样波动误导判断。
   - 保存修复前后快照 diff；确定性规则全部用 Go 单测覆盖，LLM 指标仅作回归观测。
   - 评估降低 temperature 或固定 seed 对稳定性的影响。
