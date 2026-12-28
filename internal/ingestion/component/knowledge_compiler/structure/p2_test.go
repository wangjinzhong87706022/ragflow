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
	canonicalizeEntityPayload(payload)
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
		"description": "水位786.80米，对应库容1.2亿立方米；水位788.00米，对应库容1.5亿立方米",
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
	chunks := map[string]string{"c1": "## Ⅳ级响应\n机构职责负责落实。"}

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
	rows, err := buildRows(context.Background(), common.Deps{Embed: hashEmbedder{dim: 8}}, cfg, nodes, nil, []string{"c1"}, "totally different source")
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
		"kind":        "knowledge_graph",
		"global_rules": "引用 reservoir_alignment.yaml 的实体对齐表。",
		"entity":      map[string]any{"fields": []any{map[string]any{"type": "organization"}}},
		"relation":    map[string]any{"fields": []any{map[string]any{"type": "governs"}}},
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
	plain := map[string]any{
		"kind":        "knowledge_graph",
		"global_rules": "no alignment table",
		"entity":      map[string]any{"fields": []any{map[string]any{"type": "organization"}}},
		"relation":    map[string]any{"fields": []any{map[string]any{"type": "governs"}}},
	}
	nodePlain, edgePlain := HypergraphPrompts(plain, "en")
	if strings.Contains(nodePlain, "## Entity Alignment:") || strings.Contains(edgePlain, "## Entity Alignment:") {
		t.Errorf("alignment section should only be injected when global rules reference the table")
	}
}
