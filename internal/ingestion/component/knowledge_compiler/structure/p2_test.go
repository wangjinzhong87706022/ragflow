package structure

import (
	"context"
	"strings"
	"testing"

	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

func TestP2AlignmentCanonicalAndVerdict(t *testing.T) {
	table := loadAlignmentTable()
	if len(table.rows) < 50 || strings.TrimSpace(table.prompt) == "" {
		t.Fatalf("embedded alignment table looks empty: %d rows", len(table.rows))
	}
	if got := resolveAlignmentCanonical("organization", "枢纽管理站", ""); got != "桃曲坡水库枢纽管理站" {
		t.Errorf("canonical for 枢纽管理站 = %q", got)
	}
	if got := resolveAlignmentCanonical("engineering_object", "低洞", ""); got != "低放水洞" {
		t.Errorf("canonical for 低洞 = %q", got)
	}
	if got := resolveAlignmentCanonical("response_stage", "Ⅳ级响应", ""); got != "Ⅳ级应急抢险响应" {
		t.Errorf("canonical for Ⅳ级响应 = %q", got)
	}
	if got := alignmentVerdict(
		map[string]any{"type": "organization", "name": "桃曲坡水库枢纽管理站"},
		map[string]any{"type": "organization", "name": "枢纽管理站"},
	); got != "merge" {
		t.Errorf("aligned pair verdict = %q, want merge", got)
	}
	if got := alignmentVerdict(
		map[string]any{"type": "engineering_object", "name": "低放水洞"},
		map[string]any{"type": "engineering_object", "name": "高放水洞"},
	); got != "reject" {
		t.Errorf("distinct aligned pair verdict = %q, want reject", got)
	}
	if got := alignmentVerdict(
		map[string]any{"type": "organization", "name": "Alpha"},
		map[string]any{"type": "organization", "name": "Beta"},
	); got != "unknown" {
		t.Errorf("unaligned pair verdict = %q, want unknown", got)
	}

	payload := map[string]any{"type": "organization", "name": "枢纽管理站", "description": "原文出处"}
	canonicalizeEntityPayload(payload, "", "")
	if payload["name"] != "桃曲坡水库枢纽管理站" {
		t.Errorf("canonicalizeEntityPayload name = %v", payload["name"])
	}
	if !containsString(payloadAliases(payload), "枢纽管理站") {
		t.Errorf("original surface form must be kept as alias: %v", payload["aliases"])
	}
}

func TestP2ResponseStageCrossSystemDrop(t *testing.T) {
	chunks := map[string]string{
		"c1": "按照防洪抢险预案启动Ⅳ级应急抢险响应事件。",
		"c2": "大坝安全应急预案规定Ⅳ级应急响应由指挥机构启动。",
	}
	// Same level, but c1 explicitly cites an external plan's response event.
	extrinsic := map[string]any{
		"type": "response_stage", "name": "Ⅳ级应急响应",
		"source_chunk_ids": []string{"c1"}, "description": "按预案执行",
	}
	if !shouldDropResponseStage(extrinsic, chunks, "name") {
		t.Errorf("extrinsic response_stage mention should be dropped")
	}
	// In a flood-rescue-dominated document set, a dam emergency response from
	// a different system must be dropped as cross-system noise.
	native := map[string]any{
		"type": "response_stage", "name": "Ⅳ级应急响应",
		"source_chunk_ids": []string{"c2"}, "description": "本预案响应",
	}
	if !shouldDropResponseStage(native, chunks, "name") {
		t.Errorf("cross-system response_stage should be dropped")
	}
}

func TestP2SplitMergedFloodLimit(t *testing.T) {
	chunks := map[string]string{
		"c1": "主汛期汛限水位786.80米，次汛期汛限水位788.00米。",
	}
	item := map[string]any{
		"type": "constraint", "name": "汛限水位",
		"description":      "水位786.80米，对应库容1.2亿立方米；水位788.00米，对应库容1.5亿立方米",
		"source_chunk_ids": []string{"c1"},
	}
	pieces := splitMergedFloodLimit(item, chunks["c1"], "name", chunks)
	if len(pieces) != 2 {
		t.Fatalf("splitMergedFloodLimit got %d pieces, want 2", len(pieces))
	}
	if pieces[0]["name"] != "主汛期汛限水位" || pieces[1]["name"] != "次汛期汛限水位" {
		t.Errorf("split names = %v / %v", pieces[0]["name"], pieces[1]["name"])
	}
}

func TestP2FilterGraphCandidatesEvidenceAndConfidence(t *testing.T) {
	chunks := map[string]string{
		"c1": "Alpha 与 Beta 协同开展防汛抢险。",
	}
	parserConfig := map[string]any{
		"relation": map[string]any{"fields": []any{map[string]any{"type": "triggers"}, map[string]any{"type": "other"}}},
	}
	nodes := []map[string]any{
		{"type": "organization", "name": "Alpha", "source_chunk_ids": []string{"c1"}},
		{"type": "measure", "name": "Beta", "source_chunk_ids": []string{"c1"}},
	}
	edges := []map[string]any{
		{
			"type": "triggers", "source": "Alpha", "target": "Beta",
			"heading_composition": true, "_graph_evidence_kind": "heading",
		},
		{"type": "triggers", "source": "Alpha", "target": "Ghost", "description": "hallucinated"},
	}
	keptEntities, keptRelations, evidences, folded := filterGraphCandidates(nodes, edges, parserConfig, chunks)
	if len(keptEntities) != 2 || len(keptRelations) != 1 || len(evidences) != 1 {
		t.Fatalf("filterGraphCandidates got %d entities, %d relations, %d evidences (folded=%d)",
			len(keptEntities), len(keptRelations), len(evidences), folded)
	}
	rel := keptRelations[0]
	if rel["confidence"] != "verified" {
		t.Errorf("accepted relation confidence = %v, want verified", rel["confidence"])
	}
	if _, ok := rel["heading_composition"]; ok {
		t.Errorf("heading_composition must be stripped from accepted relation")
	}
	if _, ok := rel["_graph_evidence_kind"]; ok {
		t.Errorf("_graph_evidence_kind must be stripped from accepted relation")
	}
	if strings.TrimSpace(stringOf(rel["description"])) == "" {
		t.Errorf("accepted relation must carry an evidence-backed description")
	}
}

func TestP2HeadingOrphanRepair(t *testing.T) {
	deps := common.Deps{Chat: &graphChat{}, Embed: hashEmbedder{dim: 8}, TenantID: "t1"}
	cfg := CompileConfig{Type: TypeHypergraph, DocID: "d1", TenantID: "t1", Variant: common.VariantStructure}
	chunks := map[string]string{"c1": "## Ⅳ级应急抢险响应\n机构职责由桃曲坡水库枢纽管理站负责落实。"}

	linkedHost := map[string]any{
		"type": "organization", "name": "桃曲坡水库枢纽管理站",
		"description": "管理机构", "source_chunk_ids": []string{"c1"},
	}
	stage := map[string]any{
		"type": "response_stage", "name": "Ⅳ级应急抢险响应",
		"description": "响应等级", "source_chunk_ids": []string{"c1"},
	}
	orphan := map[string]any{
		"type": "organization", "name": "机构职责",
		"description": "负责落实", "source_chunk_ids": []string{"c1"},
	}
	skipped := map[string]any{
		"type": "other", "name": "未分类游离点",
		"description": "不补边", "source_chunk_ids": []string{"c1"},
	}
	prods := make([]common.Product, 0, 5)
	for _, p := range []map[string]any{linkedHost, stage, orphan, skipped} {
		prods = append(prods, common.Product{
			Content: payloadJSON(p),
			Vector:  []float32{1, 0},
			Meta:    map[string]any{"kind": "entity", "name": stringOf(p["name"]), "source_chunk_ids": []string{"c1"}},
		})
	}
	prods = append(prods, common.Product{
		Content: payloadJSON(map[string]any{
			"type": "responsible_for", "source": "桃曲坡水库枢纽管理站", "target": "Ⅳ级应急抢险响应",
			"description": "已有关系", "source_chunk_ids": []string{"c1"},
		}),
		Vector: []float32{1, 0},
		Meta: map[string]any{
			"kind": "relation", "from": "桃曲坡水库枢纽管理站", "to": "Ⅳ级应急抢险响应",
			"relation_type": "responsible_for", "source_chunk_ids": []string{"c1"},
		},
	})

	out, err := repairHeadingOrphanRelations(context.Background(), deps, cfg, prods, chunks)
	if err != nil {
		t.Fatalf("repairHeadingOrphanRelations: %v", err)
	}
	if len(out) != len(prods)+1 {
		t.Fatalf("expected exactly one new heading orphan relation, got %d added", len(out)-len(prods))
	}
	added := out[len(out)-1]
	payload := parsePayload(added.Content)
	if payload["confidence"] != "grounded" || payload["heading_composition"] != true {
		t.Errorf("heading orphan payload markers = %v", payload)
	}
	if common.MetaString(added.Meta, "confidence") != "grounded" {
		t.Errorf("heading orphan meta confidence = %v", added.Meta["confidence"])
	}
	if payload["type"] != "responsible_for" || payload["source"] != "机构职责" || payload["target"] != "Ⅳ级应急抢险响应" {
		t.Errorf("heading orphan relation = %v", payload)
	}
}

func TestP2BuildRowsPreservesAssignedConfidence(t *testing.T) {
	cfg := CompileConfig{Type: TypeHypergraph, DocID: "d1", TenantID: "t1", Variant: common.VariantStructure}
	nodes := []map[string]any{
		{"type": "organization", "name": "Alpha", "description": "unrelated", "confidence": "verified", "source_chunk_ids": []string{"c1"}},
	}
	rows, err := buildRows(context.Background(), common.Deps{Embed: hashEmbedder{dim: 8}}, cfg, nodes, nil, []string{"c1"}, nil, "totally different source")
	if err != nil {
		t.Fatalf("buildRows: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rows))
	}
	if got := parsePayload(rows[0].Content)["confidence"]; got != "verified" {
		t.Errorf("payload confidence overwritten: %v", got)
	}
	if got := common.MetaString(rows[0].Meta, "confidence"); got != "verified" {
		t.Errorf("meta confidence overwritten: %v", got)
	}
}

func TestP2MergeAlignmentShortCircuit(t *testing.T) {
	chat := &graphChat{}
	existing := payloadJSON(map[string]any{"type": "organization", "name": "桃曲坡水库枢纽管理站", "description": "管理机构"})
	incoming := payloadJSON(map[string]any{"type": "organization", "name": "枢纽管理站", "description": "管理机构"})
	merged, err := mergePair(context.Background(), chat, "llm1", existing, incoming)
	if err != nil || merged == nil {
		t.Fatalf("aligned merge should short-circuit without LLM: merged=%v err=%v", merged, err)
	}
	if merged["name"] != "桃曲坡水库枢纽管理站" {
		t.Errorf("aligned canonical name = %v", merged["name"])
	}
	if chat.mergeCalls != 0 {
		t.Errorf("aligned merge made %d LLM calls, want 0", chat.mergeCalls)
	}
	rejected, err := mergePair(context.Background(), chat, "llm1",
		payloadJSON(map[string]any{"type": "engineering_object", "name": "低放水洞"}),
		payloadJSON(map[string]any{"type": "engineering_object", "name": "高放水洞"}))
	if err != nil || rejected != nil || chat.mergeCalls != 0 {
		t.Fatalf("rejected pair must not call LLM: merged=%v err=%v calls=%d", rejected, err, chat.mergeCalls)
	}

	d := NewLLMMergeDecider(chat, "llm1", hashEmbedder{dim: 8}, 0.99)
	pairs := []MergePairInput{
		{Index: 0, Existing: existing, Incoming: incoming},
		{Index: 1, Existing: payloadJSON(map[string]any{"type": "letter", "name": "Alpha", "description": "the letter Alpha"}),
			Incoming: payloadJSON(map[string]any{"type": "letter", "name": "Beta", "description": "the letter Beta"})},
	}
	results, err := d.DecideBatch(context.Background(), pairs)
	if err != nil {
		t.Fatalf("DecideBatch: %v", err)
	}
	if chat.mergeCalls != 1 {
		t.Errorf("only unresolved pairs should call LLM, got %d calls", chat.mergeCalls)
	}
	if len(results) != 2 || results[0].Index != 0 || results[1].Index != 1 {
		t.Fatalf("result indices not preserved: %+v", results)
	}
	if !results[0].Duplicated || results[0].Merged == nil {
		t.Errorf("aligned pair should be merged without LLM: %+v", results[0])
	}
	if results[1].Duplicated {
		t.Errorf("unresolved distinct pair should stay distinct: %+v", results[1])
	}
}

func TestP2PromptIncludesAliasesAndAlignment(t *testing.T) {
	cfg := map[string]any{
		"kind":         "knowledge_graph",
		"global_rules": "引用 reservoir_alignment.yaml 的实体对齐表。",
		"entity":       map[string]any{"fields": []any{map[string]any{"type": "organization"}}},
		"relation":     map[string]any{"fields": []any{map[string]any{"type": "governs"}}},
	}
	node, edge := HypergraphPrompts(cfg, "en")
	if !strings.Contains(node, `"aliases": ["<other surface form>", ...]`) {
		t.Errorf("entity skeleton missing aliases")
	}
	if !strings.Contains(node, "## Entity Alignment:") || !strings.Contains(edge, "## Entity Alignment:") {
		t.Errorf("alignment section must be injected into both node and edge prompts")
	}
	if !strings.Contains(node, "桃曲坡水库枢纽管理站") {
		t.Errorf("alignment prompt content missing")
	}
	for _, rule := range []string{"单个名称不超过 30 字", "person 名称去掉 OCR 插入的空格", "主汛期汛限水位"} {
		if !strings.Contains(node, rule) {
			t.Errorf("alignment prompt missing rule %q", rule)
		}
	}
	plain := map[string]any{
		"kind":         "knowledge_graph",
		"global_rules": "no alignment table",
		"entity":       map[string]any{"fields": []any{map[string]any{"type": "organization"}}},
		"relation":     map[string]any{"fields": []any{map[string]any{"type": "governs"}}},
	}
	nodePlain, edgePlain := HypergraphPrompts(plain, "en")
	if strings.Contains(nodePlain, "## Entity Alignment:") || strings.Contains(edgePlain, "## Entity Alignment:") {
		t.Errorf("alignment section should only be injected when global rules reference the table")
	}
	section := map[string]any{
		"kind":         "knowledge_graph",
		"global_rules": "对齐细则见全局规则的【对齐与归一化】小节。",
		"entity":       map[string]any{"fields": []any{map[string]any{"type": "organization"}}},
		"relation":     map[string]any{"fields": []any{map[string]any{"type": "governs"}}},
	}
	nodeSection, edgeSection := HypergraphPrompts(section, "en")
	if !strings.Contains(nodeSection, "## Entity Alignment:") || !strings.Contains(edgeSection, "## Entity Alignment:") {
		t.Errorf("alignment section must also be injected when global rules reference its heading")
	}
}

func TestP2CanonicalizeKeepsUngroundedSurfaceForm(t *testing.T) {
	payload := map[string]any{
		"type": "constraint", "name": "主汛期",
		"description": "主汛期定为7、8、9月份，限制水位786.80m",
	}
	cited := "主汛期定为7、8、9月份，限制水位786.80m;次汛期定为6、10月份，限制水位788.00m"
	canonicalizeEntityPayload(payload, cited, "")
	if payload["name"] != "主汛期" {
		t.Fatalf("ungrounded canonical rename must not happen, name = %v", payload["name"])
	}
	if containsString(payloadAliases(payload), "主汛期汛限水位") {
		t.Errorf("synthesized canonical must not be stored as an alias: %v", payload["aliases"])
	}
}

func TestP2ExplicitAlignmentCanonicalRequiresGrounding(t *testing.T) {
	// Explicit row canonical names only replace a grounded surface form when
	// the canonical spelling itself appears in the cited chunk.
	payload := map[string]any{
		"type": "organization", "name": "桃曲坡水库灌溉中心",
		"description": "中心机关",
	}
	canonicalizeEntityPayload(payload, "桃曲坡水库灌溉中心负责防汛。", "")
	if payload["name"] != "桃曲坡水库灌溉中心" {
		t.Fatalf("ungrounded canonical must not rename, name = %v", payload["name"])
	}
	if containsString(payloadAliases(payload), "陕西省桃曲坡水库灌溉中心") {
		t.Fatalf("ungrounded canonical must not be stored as alias: %v", payload["aliases"])
	}

	payload = map[string]any{
		"type": "organization", "name": "枢纽站",
		"description": "管理机构",
	}
	canonicalizeEntityPayload(payload, "枢纽站负责日常巡查。", "")
	if payload["name"] != "枢纽站" {
		t.Fatalf("ungrounded 枢纽站 canonical = %v, want 枢纽站", payload["name"])
	}

	// Short name normalized through an LLM alias that names an alignment row
	// still needs the canonical spelling in the cited text.
	payload = map[string]any{
		"type": "organization", "name": "中心",
		"aliases":     []string{"陕西省桃曲坡水库灌溉中心"},
		"description": "灌溉中心",
	}
	canonicalizeEntityPayload(payload, "中心负责防汛。", "")
	if payload["name"] != "中心" {
		t.Fatalf("ungrounded alias-driven canonical = %v, want 中心", payload["name"])
	}

	// When the canonical spelling is grounded, the rename applies and the
	// grounded old surface form is kept as an alias.
	payload = map[string]any{
		"type": "organization", "name": "枢纽站",
		"description": "管理机构",
	}
	canonicalizeEntityPayload(payload, "桃曲坡水库枢纽管理站负责日常巡查，原枢纽站已并入。", "")
	if payload["name"] != "桃曲坡水库枢纽管理站" {
		t.Fatalf("grounded canonical name = %v, want 桃曲坡水库枢纽管理站", payload["name"])
	}
	if !containsString(payloadAliases(payload), "枢纽站") {
		t.Fatalf("grounded old form must be kept as alias: %v", payload["aliases"])
	}

	// 桃曲坡水库管理站 is an explicit form of the hub station row.
	if got := resolveAlignmentCanonical("organization", "桃曲坡水库管理站", ""); got != "桃曲坡水库枢纽管理站" {
		t.Fatalf("桃曲坡水库管理站 canonical = %q, want 桃曲坡水库枢纽管理站", got)
	}
}

func TestP2CanonicalizeRegisteredFormFallsBackToDocumentGrounding(t *testing.T) {
	// A roster chunk truncated the surname, so the cited chunk only carries the
	// registered form 绥鹏 while the full canonical 叶绥鹏 exists elsewhere in
	// the same document. The name itself matches an explicit alignment row, so
	// document-level grounding is enough to rename.
	payload := map[string]any{
		"type": "person", "name": "绥鹏",
		"description": "第一支队队长", "source_chunk_ids": []string{"roster"},
	}
	cited := "队长：绥鹏，负责第一支队。"
	docText := cited + "\n叶绥鹏作为枢纽管理站站长列席会商。"
	canonicalizeEntityPayload(payload, cited, docText)
	if payload["name"] != "叶绥鹏" {
		t.Fatalf("document-grounded registered form should rename, name = %v", payload["name"])
	}
	if !containsString(payloadAliases(payload), "绥鹏") {
		t.Fatalf("old surface form must be kept as alias: %v", payload["aliases"])
	}

	// When the canonical appears nowhere in the document the rename must not
	// happen — a fabricated canonical cannot be introduced through this path.
	payload = map[string]any{
		"type": "person", "name": "绥鹏",
		"description": "第一支队队长", "source_chunk_ids": []string{"roster"},
	}
	canonicalizeEntityPayload(payload, cited, "本段只有名单，没有完整姓名。")
	if payload["name"] != "绥鹏" {
		t.Fatalf("canonical absent from the document must not rename, name = %v", payload["name"])
	}

	// A row matched only through an alias keeps the strict cited-chunk rule:
	// document-level grounding alone is not enough to rename. 「中心」 is not a
	// registered form, so the row is matched through the alias only.
	payload = map[string]any{
		"type": "organization", "name": "中心",
		"aliases": []string{"陕西省桃曲坡水库灌溉中心"},
	}
	canonicalizeEntityPayload(payload, "中心负责防汛。", "陕西省桃曲坡水库灌溉中心负责防汛。")
	if payload["name"] != "中心" {
		t.Fatalf("alias-matched row must keep the strict cited rule, name = %v", payload["name"])
	}
}

func TestP2EntityAliasesDropsUngroundedAlias(t *testing.T) {
	item := map[string]any{
		"type": "organization", "name": "桃曲坡水库枢纽管理站",
		"aliases": []string{"枢纽站", "不存在的别名"},
	}
	got := entityAliases(item, "枢纽站（桃曲坡水库管理站）负责运行。")
	if !containsString(got, "枢纽站") {
		t.Fatalf("grounded alias dropped: %v", got)
	}
	if containsString(got, "不存在的别名") {
		t.Fatalf("ungrounded alias must be dropped: %v", got)
	}
}

func TestP2CollapseAlignedEntitiesRequiresGroundedCanonical(t *testing.T) {
	chunks := map[string]string{"c1": "桃曲坡水库灌溉中心和枢纽站共同值守。"}
	entities := []map[string]any{
		{"type": "organization", "name": "桃曲坡水库灌溉中心", "description": "中心", "source_chunk_ids": []string{"c1"}},
		{"type": "organization", "name": "陕西省桃曲坡水库灌溉中心", "description": "中心", "source_chunk_ids": []string{"c1"}},
		{"type": "organization", "name": "枢纽站", "description": "枢纽", "source_chunk_ids": []string{"c1"}},
	}
	collapsed, _ := collapseAlignedEntities(entities, chunks, "name")
	names := map[string]bool{}
	for _, item := range collapsed {
		names[stringOf(item["name"])] = true
	}
	if !names["桃曲坡水库灌溉中心"] || !names["枢纽站"] {
		t.Fatalf("grounded surface names missing after collapse: %v", names)
	}
	if names["陕西省桃曲坡水库灌溉中心"] || names["桃曲坡水库枢纽管理站"] {
		t.Fatalf("ungrounded canonical names must not replace surface forms: %v", names)
	}
}

func TestP2CollapseAlignedEntitiesUsesGroundedCanonical(t *testing.T) {
	chunks := map[string]string{"c1": "陕西省桃曲坡水库灌溉中心和桃曲坡水库枢纽管理站共同值守，原枢纽站已并入。"}
	entities := []map[string]any{
		{"type": "organization", "name": "桃曲坡水库灌溉中心", "description": "中心", "source_chunk_ids": []string{"c1"}},
		{"type": "organization", "name": "陕西省桃曲坡水库灌溉中心", "description": "中心", "source_chunk_ids": []string{"c1"}},
		{"type": "organization", "name": "枢纽站", "description": "枢纽", "source_chunk_ids": []string{"c1"}},
	}
	collapsed, _ := collapseAlignedEntities(entities, chunks, "name")
	names := map[string]bool{}
	for _, item := range collapsed {
		names[stringOf(item["name"])] = true
	}
	if !names["陕西省桃曲坡水库灌溉中心"] || !names["桃曲坡水库枢纽管理站"] {
		t.Fatalf("grounded canonical names missing after collapse: %v", names)
	}
}

func TestP2EntityAliasesKeepsGroundedShortAlias(t *testing.T) {
	item := map[string]any{
		"type": "organization", "name": "铜川市水务局水防中心",
		"aliases": []string{"水防中"},
	}
	got := entityAliases(item, "由水防中负责组织防汛抢险。")
	if !containsString(got, "水防中") {
		t.Fatalf("grounded short alias was dropped: %v", got)
	}
	if dropped := entityAliases(item, "与本市无关的文本。"); containsString(dropped, "水防中") {
		t.Fatalf("ungrounded short alias must be dropped: %v", dropped)
	}
	alignmentItem := map[string]any{
		"type": "engineering_object", "name": "低放水洞",
		"aliases": []string{"低洞"},
	}
	if dropped := entityAliases(alignmentItem, "与本市无关的文本。"); containsString(dropped, "低洞") {
		t.Fatalf("ungrounded alignment short alias must be dropped: %v", dropped)
	}
	if kept := entityAliases(alignmentItem, "开启低洞泄洪。"); !containsString(kept, "低洞") {
		t.Fatalf("grounded alignment short alias was dropped: %v", kept)
	}
}

func TestP2AnchorEntityCitationsShrinksAndFallsBack(t *testing.T) {
	chunks := map[string]string{
		"c1": "Alpha 负责防汛。",
		"c2": "无关段落。",
		"c3": "Alpha 再次出现。",
	}
	item := map[string]any{"name": "Alpha", "source_chunk_ids": []string{"c1", "c2"}}
	got := anchorEntityCitations(item, chunks, "name")
	if len(got) != 1 || got[0] != "c1" {
		t.Fatalf("anchored citations = %v, want only supporting c1", got)
	}
	unsupported := map[string]any{"name": "Alpha", "source_chunk_ids": []string{"c2"}}
	got = anchorEntityCitations(unsupported, chunks, "name")
	if !containsString(got, "c1") || !containsString(got, "c3") {
		t.Fatalf("fallback inference should find supporting chunks, got %v", got)
	}
	if containsString(got, "c2") {
		t.Fatalf("fallback must discard the unsupported cited chunk, got %v", got)
	}
}

func TestP2HeadingOrphanSkipsForbiddenPairs(t *testing.T) {
	allow := func(relType string) string {
		if relType == "" {
			return ""
		}
		return relType
	}
	if relType, _ := relTypeForHeadingOrphan("response_stage", "response_stage", allow); relType != "" {
		t.Fatalf("forbidden response_stage pair must be skipped, got %q", relType)
	}
	if relType, _ := relTypeForHeadingOrphan("person", "person", allow); relType != "" {
		t.Fatalf("person under non-organization heading must be skipped, got %q", relType)
	}
	if relType, _ := relTypeForHeadingOrphan("person", "organization", allow); relType != "member_of" {
		t.Fatalf("person under organization heading = %q, want member_of", relType)
	}
	// A typed link the template rejects must not resurface as an untyped
	// associated_with edge.
	strictAllow := func(relType string) string {
		if relType == "responsible_for" {
			return relType
		}
		return ""
	}
	if relType, _ := relTypeForHeadingOrphan("organization", "dispatch", strictAllow); relType != "" {
		t.Fatalf("rejected typed link must be dropped, got %q", relType)
	}
}

func TestP2HeadingOrphanRequiresProximityForAllPredicates(t *testing.T) {
	// applies_to previously skipped the proximity gate, so a wide-section host
	// pulled in entities that merely shared the section hundreds of runes away
	// (the Ⅱ级应急抢险响应 -[applies_to]-> 保证水库通讯畅通 fake edges).
	deps := common.Deps{Chat: &graphChat{}, Embed: hashEmbedder{dim: 8}, TenantID: "t1"}
	cfg := CompileConfig{Type: TypeHypergraph, DocID: "d1", TenantID: "t1", Variant: common.VariantStructure}
	filler := strings.Repeat("按分级负责原则做好各项防汛准备工作并逐级上报执行情况。", 8)
	chunks := map[string]string{"c1": "## Ⅳ级应急抢险响应\n" + filler + "\n保证水库通讯畅通由电信部门负责落实。"}

	stage := map[string]any{
		"type": "response_stage", "name": "Ⅳ级应急抢险响应",
		"description": "响应等级", "source_chunk_ids": []string{"c1"},
	}
	orphan := map[string]any{
		"type": "measure", "name": "保证水库通讯畅通",
		"description": "通讯保障措施", "source_chunk_ids": []string{"c1"},
	}
	prods := make([]common.Product, 0, 2)
	for _, p := range []map[string]any{stage, orphan} {
		prods = append(prods, common.Product{
			Content: payloadJSON(p),
			Vector:  []float32{1, 0},
			Meta:    map[string]any{"kind": "entity", "name": stringOf(p["name"]), "source_chunk_ids": []string{"c1"}},
		})
	}
	out, err := repairHeadingOrphanRelations(context.Background(), deps, cfg, prods, chunks)
	if err != nil {
		t.Fatalf("repairHeadingOrphanRelations: %v", err)
	}
	if len(out) != len(prods) {
		t.Fatalf("distant host must not receive a heading edge, got %d added", len(out)-len(prods))
	}

	// The same pair within the proximity window still gets its typed edge.
	closeChunks := map[string]string{"c1": "## Ⅳ级应急抢险响应\n保证水库通讯畅通由电信部门负责落实。"}
	closeStage := map[string]any{
		"type": "response_stage", "name": "Ⅳ级应急抢险响应",
		"description": "响应等级", "source_chunk_ids": []string{"c1"},
	}
	closeOrphan := map[string]any{
		"type": "measure", "name": "保证水库通讯畅通",
		"description": "通讯保障措施", "source_chunk_ids": []string{"c1"},
	}
	closeProds := make([]common.Product, 0, 2)
	for _, p := range []map[string]any{closeStage, closeOrphan} {
		closeProds = append(closeProds, common.Product{
			Content: payloadJSON(p),
			Vector:  []float32{1, 0},
			Meta:    map[string]any{"kind": "entity", "name": stringOf(p["name"]), "source_chunk_ids": []string{"c1"}},
		})
	}
	out, err = repairHeadingOrphanRelations(context.Background(), deps, cfg, closeProds, closeChunks)
	if err != nil {
		t.Fatalf("repairHeadingOrphanRelations close: %v", err)
	}
	if len(out) != len(closeProds)+1 {
		t.Fatalf("close host should still receive exactly one heading edge, got %d added", len(out)-len(closeProds))
	}
}

func TestP2TruncateNameAtBoundary(t *testing.T) {
	// Hard rune cuts produced "（SL252-20" and "在对应水位772."; the boundary
	// cut stops at the last balanced closing punctuation instead.
	got := truncateNameAtBoundary("依据《水利水电枢纽工程等级划分及洪水标准》（SL252-2017修订", 30)
	if got != "依据《水利水电枢纽工程等级划分及洪水标准》" {
		t.Fatalf("book-title boundary = %q", got)
	}
	got = truncateNameAtBoundary("2010年7月水库“洪水淤泥翻底”事件后，在对应水位772.00米", 30)
	if got != "2010年7月水库“洪水淤泥翻底”事件后" {
		t.Fatalf("decimal boundary = %q", got)
	}
	if got := truncateNameAtBoundary("短名", 30); got != "短名" {
		t.Fatalf("short name must pass through, got %q", got)
	}
	if got := truncateNameAtBoundary(strings.Repeat("abcdefghijklmnopqrstuvwxyz", 3), 30); got != "" {
		t.Fatalf("no-boundary input must be dropped, got %q", got)
	}
}

func TestP2AlternativeJoinedPrecedesDropped(t *testing.T) {
	// "直至低洞闸门全开或溢洪道闸门全部开启" is an either/or branch, not a
	// sequence; the precedes edge between the two must be rejected.
	if !alternativeJoinedEndpoints("低洞闸门全开", "溢洪道闸门全部开启",
		"调度方式：直至低洞闸门全开或溢洪道闸门全部开启，使溢流堰敞开自由泄流。") {
		t.Fatal("或-joined pair must be detected as alternative")
	}
	if alternativeJoinedEndpoints("低洞闸门全开", "溢洪道闸门全部开启",
		"先低洞闸门全开，随后溢洪道闸门全部开启。") {
		t.Fatal("ordered steps without 或 must be kept")
	}
	// 或 inside an endpoint's own name does not count as a join.
	if alternativeJoinedEndpoints("坝肩或土坝渗漏", "溢洪道闸门全部开启",
		"坝肩或土坝渗漏发展后，溢洪道闸门全部开启。") {
		t.Fatal("或 inside an endpoint name must not count")
	}
	if alternativeJoinedEndpoints("低洞闸门全开", "溢洪道闸门全部开启", "") {
		t.Fatal("empty citation must not reject")
	}
}

func TestP2RelationCitationsTiedToEvidenceChunk(t *testing.T) {
	chunks := map[string]string{
		"c1": "Alpha 单独出现。",
		"c2": "Alpha 触发 Beta 启动响应。",
	}
	parserConfig := map[string]any{
		"relation": map[string]any{"fields": []any{map[string]any{"type": "triggers"}, map[string]any{"type": "other"}}},
	}
	nodes := []map[string]any{
		{"type": "event", "name": "Alpha", "source_chunk_ids": []string{"c1", "c2"}},
		{"type": "measure", "name": "Beta", "source_chunk_ids": []string{"c2"}},
	}
	edges := []map[string]any{{
		"type": "triggers", "source": "Alpha", "target": "Beta",
		"source_chunk_ids": []string{"c1", "c2"},
	}}
	_, relations, _, _ := filterGraphCandidates(nodes, edges, parserConfig, chunks)
	if len(relations) != 1 {
		t.Fatalf("expected 1 relation, got %d", len(relations))
	}
	cited := rawAliases(relations[0]["source_chunk_ids"])
	if len(cited) != 1 || cited[0] != "c2" {
		t.Fatalf("relation citations = %v, want evidence chunk c2", cited)
	}
}

func TestP1PrepareGraphItemsCleansNamesAndSuppressesSentences(t *testing.T) {
	chunks := map[string]string{
		"c1": "严重情况在1天内上上报中心灌溉科。田 荣负责巡查。库区24小时面雨量大于260mm时启动响应。",
	}
	nodes := []map[string]any{
		{"type": "constraint", "name": "严重情况在1天内上上报中心灌溉科", "description": "严重情况在1天内上上报中心灌溉科", "source_chunk_ids": []string{"c1"}},
		{"type": "person", "name": "田 荣", "description": "巡查人员", "source_chunk_ids": []string{"c1"}},
		{"type": "constraint", "name": "库区24小时面雨量大于260mm时启动响应", "description": "启动条件", "source_chunk_ids": []string{"c1"}},
		{"type": "constraint", "name": "当预报有洪水过程入库时，根据具体情况预泄", "description": "条件", "source_chunk_ids": []string{"c1"}},
		{"type": "measure", "name": "通知甲、乙、丙、丁、戊、己、庚、辛、壬、癸全部到岗", "description": "列举", "source_chunk_ids": []string{"c1"}},
		{"type": "constraint", "name": "库区24小时面雨量大于260mm", "description": "条件", "source_chunk_ids": []string{"c1"}},
	}
	edges := []map[string]any{
		{"type": "responsible_for", "source": "田 荣", "target": "严重情况在1天内上上报中心灌溉科"},
	}
	prepared, relations := prepareGraphItems(nodes, edges, nil, chunks)
	names := map[string]bool{}
	for _, item := range prepared {
		names[stringOf(item["name"])] = true
	}
	if !names["严重情况在1天内上报中心灌溉科"] {
		t.Errorf("typo name was not cleaned: %v", names)
	}
	if !names["田荣"] {
		t.Errorf("person name space was not removed: %v", names)
	}
	for _, dropped := range []string{
		"库区24小时面雨量大于260mm时启动响应",
		"当预报有洪水过程入库时，根据具体情况预泄",
		"通知甲、乙、丙、丁、戊、己、庚、辛、壬、癸全部到岗",
	} {
		if names[dropped] {
			t.Errorf("sentence-sized name should be suppressed: %q", dropped)
		}
	}
	if !names["库区24小时面雨量大于260mm"] {
		t.Errorf("short grounded constraint must be kept: %v", names)
	}
	if len(relations) != 1 {
		t.Fatalf("renamed relation count = %d, want 1", len(relations))
	}
	if relations[0]["source"] != "田荣" || relations[0]["target"] != "严重情况在1天内上报中心灌溉科" {
		t.Errorf("relation endpoints not renamed: %v", relations[0])
	}
}

func TestP1AlignmentAnchorExtraction(t *testing.T) {
	table := loadAlignmentTable()
	foundMain, foundSecond := false, false
	for _, row := range table.rows {
		if row.entityType == "constraint" && row.canonical == "主汛期汛限水位" {
			foundMain = len(row.matchAny) == 1 && row.matchAny[0] == "主汛期" && len(row.require) == 1 && row.require[0] == "786.8"
		}
		if row.entityType == "constraint" && row.canonical == "次汛期汛限水位" {
			foundSecond = len(row.matchAny) == 1 && row.matchAny[0] == "次汛期" && len(row.require) == 1 && row.require[0] == "788"
		}
	}
	if !foundMain || !foundSecond {
		t.Fatalf("flood-limit anchor rows missing: main=%v second=%v", foundMain, foundSecond)
	}
	if row := alignmentRowFor("constraint", "主汛期"); row != nil {
		t.Fatalf("主汛期 must not directly match the flood-limit row: %+v", row)
	}

	chunks := map[string]string{
		"c1": "主汛期为7、8、9月份,汛限水位786.8米；次汛期为6、10月份，汛限水位788.0米。",
		"c2": "红星水库和突发水污染由桃曲坡水库灌溉中心负责。Ⅳ级应急抢险响应启动。",
	}
	seed := common.Product{
		Content: payloadJSON(map[string]any{"type": "organization", "name": "桃曲坡水库灌溉中心", "description": "桃曲坡水库灌溉中心"}),
		Meta:    map[string]any{"kind": "entity", "name": "桃曲坡水库灌溉中心"},
	}
	cfg := CompileConfig{Type: TypeHypergraph, DocID: "d1", TenantID: "t1", Variant: common.VariantStructure,
		ParserConfig: map[string]any{"global_rules": "Follow reservoir_alignment.yaml rules"}}
	deps := common.Deps{Embed: hashEmbedder{dim: 8}}
	out, err := anchorAlignmentEntities(context.Background(), deps, cfg, []common.Product{seed}, chunks)
	if err != nil {
		t.Fatalf("anchorAlignmentEntities: %v", err)
	}
	byName := map[string]map[string]any{}
	// Inspect only newly added rows (all products after the seed).
	for _, prod := range out[1:] {
		if common.MetaString(prod.Meta, "kind") != "entity" {
			continue
		}
		payload := parsePayload(prod.Content)
		byName[stringOf(payload["name"])] = payload
	}
	mainPayload := byName["主汛期汛限水位"]
	if mainPayload == nil {
		t.Fatalf("missing anchored 主汛期汛限水位: %v", byName)
	}
	if !containsString(rawAliases(mainPayload["aliases"]), "主汛期") {
		t.Errorf("flood-limit anchored alias = %v, want grounded 主汛期", mainPayload["aliases"])
	}
	if desc := stringOf(mainPayload["description"]); !strings.Contains(desc, "786.8") {
		t.Errorf("flood-limit description not a verbatim snippet: %q", desc)
	}
	secondPayload := byName["次汛期汛限水位"]
	if secondPayload == nil || !containsString(rawAliases(secondPayload["aliases"]), "次汛期") {
		t.Fatalf("missing anchored 次汛期汛限水位/alias: %v", secondPayload)
	}
	if byName["红星水库"] == nil || byName["突发水污染"] == nil {
		t.Errorf("missing anchored entities 红星水库/突发水污染: %v", byName)
	}
	for name, payload := range byName {
		if stringOf(payload["type"]) == "response_stage" {
			t.Errorf("response_stage must not be anchored: %s", name)
		}
	}
	// Existing entity must prevent duplicate anchoring.
	seedFlood := common.Product{
		Content: payloadJSON(map[string]any{"type": "constraint", "name": "主汛期汛限水位", "description": "主汛期汛限水位786.8米"}),
		Meta:    map[string]any{"kind": "entity", "name": "主汛期汛限水位"},
	}
	out2, err := anchorAlignmentEntities(context.Background(), deps, cfg, []common.Product{seed, seedFlood}, chunks)
	if err != nil {
		t.Fatalf("anchorAlignmentEntities second run: %v", err)
	}
	count := 0
	for _, prod := range out2 {
		payload := parsePayload(prod.Content)
		if common.MetaString(prod.Meta, "kind") == "entity" && stringOf(payload["name"]) == "主汛期汛限水位" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("covered flood-limit row should not be anchored again, got %d", count)
	}
}

func TestP1AlignmentAnchorRequiresTemplateReference(t *testing.T) {
	chunks := map[string]string{
		"c1": "主汛期为7、8、9月份,汛限水位786.8米；次汛期为6、10月份，汛限水位788.0米。",
	}
	seed := common.Product{
		Content: payloadJSON(map[string]any{"type": "organization", "name": "桃曲坡水库灌溉中心", "description": "桃曲坡水库灌溉中心"}),
		Meta:    map[string]any{"kind": "entity", "name": "桃曲坡水库灌溉中心"},
	}
	cfg := CompileConfig{Type: TypeHypergraph, DocID: "d1", TenantID: "t1", Variant: common.VariantStructure,
		ParserConfig: map[string]any{"global_rules": "Generic extraction rules"}}
	out, err := anchorAlignmentEntities(context.Background(), common.Deps{Embed: hashEmbedder{dim: 8}}, cfg, []common.Product{seed}, chunks)
	if err != nil {
		t.Fatalf("anchorAlignmentEntities: %v", err)
	}
	if len(out) != 1 {
		t.Fatalf("anchor must not run without an alignment-table reference, got %d products", len(out))
	}
}

func TestP1AlignmentAnchorEmptyProducts(t *testing.T) {
	chunks := map[string]string{
		"c1": "主汛期为7、8、9月份,汛限水位786.8米。",
	}
	cfg := CompileConfig{Type: TypeHypergraph, DocID: "d1", TenantID: "t1", Variant: common.VariantStructure,
		ParserConfig: map[string]any{"global_rules": "【对齐与归一化】"}}
	out, err := anchorAlignmentEntities(context.Background(), common.Deps{Embed: hashEmbedder{dim: 8}}, cfg, nil, chunks)
	if err != nil {
		t.Fatalf("anchorAlignmentEntities: %v", err)
	}
	found := false
	for _, prod := range out {
		payload := parsePayload(prod.Content)
		if stringOf(payload["name"]) == "主汛期汛限水位" {
			found = true
		}
	}
	if !found {
		t.Fatalf("empty extraction should still anchor alignment entities, got %d products", len(out))
	}
}

func TestP1AlignmentAnchorReplacesSpecialSurfaceEntityAndRewritesRelation(t *testing.T) {
	chunks := map[string]string{
		"c1": "主汛期为7、8、9月份,汛限水位786.8米；次汛期为6、10月份，汛限水位788.0米。",
	}
	surface := common.Product{
		Content: payloadJSON(map[string]any{"type": "constraint", "name": "主汛期", "description": "工程监测以人工和自动化相结合，汛限水位786.8米"}),
		Meta:    map[string]any{"kind": "entity", "name": "主汛期", "entity_type": "constraint", "source_chunk_ids": []string{"c1"}},
	}
	relation := common.Product{
		Content: payloadJSON(map[string]any{"from": "主汛期", "to": "加强巡查", "type": "constrains", "description": "主汛期应加强巡查"}),
		Meta:    map[string]any{"kind": "relation", "from": "主汛期", "to": "加强巡查", "relation_type": "constrains", "source_chunk_ids": []string{"c1"}},
	}
	cfg := CompileConfig{Type: TypeHypergraph, DocID: "d1", TenantID: "t1", Variant: common.VariantStructure,
		ParserConfig: map[string]any{"global_rules": "Follow reservoir_alignment.yaml rules"}}
	out, err := anchorAlignmentEntities(context.Background(), common.Deps{Embed: hashEmbedder{dim: 8}}, cfg, []common.Product{surface, relation}, chunks)
	if err != nil {
		t.Fatalf("anchorAlignmentEntities: %v", err)
	}
	var canonical map[string]any
	for _, prod := range out {
		payload := parsePayload(prod.Content)
		if common.MetaString(prod.Meta, "kind") == "entity" && stringOf(payload["name"]) == "主汛期" {
			t.Fatalf("surface flood-limit entity must be replaced, not kept: %+v", payload)
		}
		if stringOf(payload["name"]) == "主汛期汛限水位" {
			canonical = payload
		}
		if common.MetaString(prod.Meta, "kind") == "relation" {
			if stringOf(payload["from"]) != "主汛期汛限水位" {
				t.Fatalf("relation endpoint not rewritten: %+v", payload)
			}
		}
	}
	if canonical == nil {
		t.Fatalf("missing canonical anchored entity")
	}
	if !containsString(rawAliases(canonical["aliases"]), "主汛期") {
		t.Fatalf("canonical entity lost grounded alias: %v", canonical["aliases"])
	}
	if desc := stringOf(canonical["description"]); !strings.Contains(desc, "786.8") || strings.Contains(desc, "工程监测") {
		t.Fatalf("canonical description should use the grounded flood-limit snippet: %q", desc)
	}
}

func TestP1AlignmentAnchorSkipsSyntheticAndUngroundedRenameTargets(t *testing.T) {
	chunks := map[string]string{
		"c1": "主汛期为7、8、9月份,汛限水位786.8米。",
	}
	row := alignmentRow{entityType: "constraint", key: "汛限:主", canonical: "主汛期汛限水位", forms: []string{"主汛期汛限水位"}, matchAny: []string{"主汛期"}, require: []string{"786.8"}}
	synthetic := alignmentAnchorExisting{prodIndex: -1, entityType: row.entityType, key: row.entityType + ":" + row.key}
	if targets := findAlignmentAnchorTargets([]alignmentAnchorExisting{synthetic}, row, 0); len(targets) != 0 {
		t.Fatalf("synthetic anchor entry must never be treated as a product target: %+v", targets)
	}
	surface := common.Product{
		Content: payloadJSON(map[string]any{"type": "constraint", "name": "主汛期", "aliases": []string{"不存在别名"}, "description": "主汛期"}),
		Meta:    map[string]any{"kind": "entity", "name": "主汛期", "entity_type": "constraint", "source_chunk_ids": []string{"c1"}},
	}
	groundedRel := common.Product{
		Content: payloadJSON(map[string]any{"from": "主汛期", "to": "加强巡查", "type": "constrains", "description": "主汛期应加强巡查"}),
		Meta:    map[string]any{"kind": "relation", "from": "主汛期", "to": "加强巡查", "relation_type": "constrains"},
	}
	ungroundedRel := common.Product{
		Content: payloadJSON(map[string]any{"from": "不存在别名", "to": "加强巡查", "type": "constrains", "description": "不存在别名应加强巡查"}),
		Meta:    map[string]any{"kind": "relation", "from": "不存在别名", "to": "加强巡查", "relation_type": "constrains"},
	}
	cfg := CompileConfig{Type: TypeHypergraph, DocID: "d1", TenantID: "t1", Variant: common.VariantStructure,
		ParserConfig: map[string]any{"global_rules": "Follow reservoir_alignment.yaml rules"}}
	out, err := anchorAlignmentEntities(context.Background(), common.Deps{Embed: hashEmbedder{dim: 8}}, cfg,
		[]common.Product{surface, groundedRel, ungroundedRel}, chunks)
	if err != nil {
		t.Fatalf("anchorAlignmentEntities: %v", err)
	}
	rewrittenGrounded := 0
	for _, prod := range out {
		if common.MetaString(prod.Meta, "kind") != "relation" {
			continue
		}
		payload := parsePayload(prod.Content)
		switch stringOf(payload["from"]) {
		case "主汛期汛限水位":
			rewrittenGrounded++
		case "不存在别名":
		default:
			t.Fatalf("unexpected relation endpoint: %+v", payload)
		}
	}
	if rewrittenGrounded != 1 {
		t.Fatalf("grounded relation endpoint rewrite count = %d, want 1", rewrittenGrounded)
	}
}

func TestP1AlignmentAnchorRequiresFloodLevelNumber(t *testing.T) {
	chunks := map[string]string{
		"c1": "主汛期为7、8、9月份，但本块没有水位数值。",
	}
	seed := common.Product{
		Content: payloadJSON(map[string]any{"type": "organization", "name": "桃曲坡水库灌溉中心", "description": "桃曲坡水库灌溉中心"}),
		Meta:    map[string]any{"kind": "entity", "name": "桃曲坡水库灌溉中心"},
	}
	cfg := CompileConfig{Type: TypeHypergraph, DocID: "d1", TenantID: "t1", Variant: common.VariantStructure,
		ParserConfig: map[string]any{"global_rules": "Follow reservoir_alignment.yaml rules"}}
	out, err := anchorAlignmentEntities(context.Background(), common.Deps{Embed: hashEmbedder{dim: 8}}, cfg, []common.Product{seed}, chunks)
	if err != nil {
		t.Fatalf("anchorAlignmentEntities: %v", err)
	}
	for _, prod := range out {
		payload := parsePayload(prod.Content)
		if stringOf(payload["name"]) == "主汛期汛限水位" {
			t.Fatalf("flood-limit anchor must require the level number")
		}
	}
}

func TestEntityAliasesRejectExplicitlyExcludedAlias(t *testing.T) {
	if !AlignmentAliasExcluded("organization", "耀州区防汛抗旱指挥部", "区防汛办") {
		t.Fatal("区防汛办 must be excluded from 耀州区防汛抗旱指挥部 aliases")
	}
	if AlignmentAliasExcluded("organization", "耀州区防汛抗旱指挥部", "耀州区防指") {
		t.Fatal("unrelated alias should not be excluded")
	}
	item := map[string]any{
		"type":    "organization",
		"name":    "耀州区防汛抗旱指挥部",
		"aliases": []string{"区防汛办"},
	}
	got := entityAliases(item, "耀州区防汛抗旱指挥部（区防汛办）负责巡查。")
	if containsString(got, "区防汛办") {
		t.Fatalf("excluded alias survived entityAliases: %v", got)
	}
}
