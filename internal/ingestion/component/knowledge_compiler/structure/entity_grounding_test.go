package structure

import (
	"context"
	"strings"
	"testing"

	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

func groundingProduct(typ, name, cited string, aliases []string) common.Product {
	payload := map[string]any{
		"type":             typ,
		"name":             name,
		"description":      name,
		"source_chunk_ids": []string{cited},
	}
	if len(aliases) > 0 {
		payload["aliases"] = aliases
	}
	return common.Product{
		Content: payloadJSON(payload),
		Vector:  []float32{1, 0},
		Meta:    map[string]any{"kind": "entity", "name": name, "source_chunk_ids": []string{cited}},
	}
}

func groundingRelation(from, to, cited string) common.Product {
	return common.Product{
		Content: payloadJSON(map[string]any{
			"type": "applies_to", "source": from, "target": to,
			"description": from + "与" + to, "source_chunk_ids": []string{cited},
		}),
		Vector: []float32{1, 0},
		Meta: map[string]any{
			"kind": "relation", "from": from, "to": to,
			"relation_type": "applies_to", "source_chunk_ids": []string{cited},
		},
	}
}

func TestGroundEntityProductsRepairsRenameAndPrune(t *testing.T) {
	chunks := map[string]string{
		"c1": "Beta 负责防汛，Alpha 值守。",
		"c2": "Alpha 在马栏站值班。",
	}
	prods := []common.Product{
		groundingProduct("organization", "Alpha", "c1", nil),            // grounded in c1
		groundingProduct("organization", "Gamma", "c1", nil),            // ungrounded, no candidate -> drop
		groundingProduct("organization", "旧名称", "c1", []string{"Beta"}), // rename via grounded alias
		groundingProduct("organization", "缺引用", "missing", nil),         // repair citation from c2
		groundingRelation("旧名称", "Alpha", "c1"),
		groundingRelation("Gamma", "Alpha", "c1"),
	}
	// 缺引用 is not in any chunk; give it a grounded alias to exercise rename
	// through support search instead.
	p4 := parsePayload(prods[3].Content)
	p4["name"] = "Alpha"
	p4["source_chunk_ids"] = []string{"missing"}
	prods[3] = common.Product{
		Content: payloadJSON(p4), Vector: []float32{1, 0},
		Meta: map[string]any{"kind": "entity", "name": "Alpha", "source_chunk_ids": []string{"missing"}},
	}

	deps := common.Deps{Embed: hashEmbedder{dim: 8}}
	cfg := CompileConfig{Type: TypeHypergraph, DocID: "d1", TenantID: "t1", Variant: common.VariantStructure}
	out, err := groundEntityProducts(context.Background(), deps, cfg, prods, chunks)
	if err != nil {
		t.Fatalf("groundEntityProducts: %v", err)
	}
	out = common.FilterOrphanRelations(out)
	entities := map[string][]string{}
	for _, prod := range out {
		if common.MetaString(prod.Meta, "kind") != "entity" {
			continue
		}
		name := common.MetaString(prod.Meta, "name")
		payload := parsePayload(prod.Content)
		entities[name] = rawChunkIDList(payload["source_chunk_ids"])
	}
	if _, ok := entities["Gamma"]; ok {
		t.Fatalf("ungrounded entity Gamma should be pruned: %v", entities)
	}
	if ids := entities["Beta"]; len(ids) == 0 {
		t.Fatalf("entity renamed to grounded alias Beta missing: %v", entities)
	}
	if ids := entities["Alpha"]; len(ids) != 2 || ids[0] != "c1" || ids[1] != "c2" {
		t.Fatalf("Alpha citations = %v, want repaired c1,c2", ids)
	}
	for _, prod := range out {
		if common.MetaString(prod.Meta, "kind") != "relation" {
			continue
		}
		if common.MetaString(prod.Meta, "from") == "旧名称" || common.MetaString(prod.Meta, "from") == "Gamma" {
			t.Fatalf("relation endpoints were not rewritten/pruned: %+v", prod.Meta)
		}
		if common.MetaString(prod.Meta, "from") != "Beta" || common.MetaString(prod.Meta, "to") != "Alpha" {
			t.Fatalf("unexpected surviving relation: %+v", prod.Meta)
		}
	}
}

func TestGroundEntityProductsKeepsSpecialAnchorRow(t *testing.T) {
	chunks := map[string]string{
		"c1": "主汛期为7、8、9月份，汛限水位786.8米。",
	}
	prods := []common.Product{
		groundingProduct("constraint", "主汛期汛限水位", "c1", []string{"主汛期"}),
	}
	deps := common.Deps{Embed: hashEmbedder{dim: 8}}
	cfg := CompileConfig{Type: TypeHypergraph, DocID: "d1", TenantID: "t1", Variant: common.VariantStructure,
		ParserConfig: map[string]any{"global_rules": "Follow reservoir_alignment.yaml rules"}}
	out, err := groundEntityProducts(context.Background(), deps, cfg, prods, chunks)
	if err != nil {
		t.Fatalf("groundEntityProducts: %v", err)
	}
	if len(out) != 1 || common.MetaString(out[0].Meta, "name") != "主汛期汛限水位" {
		t.Fatalf("special anchor row must survive grounding: %+v", out)
	}
}

func TestGroundingMatchIgnoresWhitespaceAndPunctuation(t *testing.T) {
	if !mentionGroundedInText("桃曲坡水库（枢纽）管理站", "桃曲坡水库枢纽管理站负责运行。") {
		t.Fatal("punctuation difference must still ground")
	}
	if !mentionGroundedInText("田 荣", "田荣负责巡查。") {
		t.Fatal("whitespace difference must still ground")
	}
}

func TestBuildRowsSyncsPayloadMetaCitationsAndEvidenceChunks(t *testing.T) {
	cfg := CompileConfig{DocID: "d1", TenantID: "t1", Type: TypeHypergraph, ParserConfig: graphParserConfig()}
	nodes := []map[string]any{{
		"type": "organization", "name": "Alpha",
		"source_chunk_ids": []string{"doc-wide", "invalid"},
		"evidence": []any{
			map[string]any{"quote": "引文", "chunk_id": "evidence-chunk"},
			map[string]any{"quote": "越界", "chunk_id": "not-in-doc"},
		},
	}}
	rows, err := buildRows(context.Background(), common.Deps{Embed: hashEmbedder{dim: 4}}, cfg,
		nodes, nil, []string{"batch-chunk"}, []string{"batch-chunk", "doc-wide", "evidence-chunk"}, "source")
	if err != nil {
		t.Fatalf("buildRows: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	want := []string{"doc-wide", "evidence-chunk"}
	payload := parsePayload(rows[0].Content)
	payloadIDs := rawChunkIDList(payload["source_chunk_ids"])
	metaIDs := common.MetaStringSlice(rows[0].Meta, "source_chunk_ids")
	if strings.Join(payloadIDs, ",") != strings.Join(want, ",") {
		t.Fatalf("payload source_chunk_ids = %v, want %v", payloadIDs, want)
	}
	if strings.Join(metaIDs, ",") != strings.Join(want, ",") {
		t.Fatalf("meta source_chunk_ids = %v, want %v", metaIDs, want)
	}
}

func TestGroundEntityProductsPreservesEvidenceChunkOnRename(t *testing.T) {
	chunks := map[string]string{
		"c1": "Beta 负责防汛，Alpha 值守。",
		"c2": "Alpha 在马栏站值班。",
		"c3": "这段证据引文保留来源块。",
	}
	prod := groundingProduct("organization", "旧名称", "c1", []string{"Beta"})
	payload := parsePayload(prod.Content)
	payload["evidence"] = []any{map[string]any{"quote": "证据引文", "chunk_id": "c3"}}
	prod.Content = payloadJSON(payload)
	deps := common.Deps{Embed: hashEmbedder{dim: 8}}
	cfg := CompileConfig{Type: TypeHypergraph, DocID: "d1", TenantID: "t1", Variant: common.VariantStructure}
	out, err := groundEntityProducts(context.Background(), deps, cfg, []common.Product{prod}, chunks)
	if err != nil {
		t.Fatalf("groundEntityProducts: %v", err)
	}
	if len(out) != 1 {
		t.Fatalf("products = %d, want 1", len(out))
	}
	payload = parsePayload(out[0].Content)
	ids := rawChunkIDList(payload["source_chunk_ids"])
	if strings.Join(ids, ",") != "c1,c3" {
		t.Fatalf("renamed entity citations = %v, want c1,c3", ids)
	}
	metaIDs := common.MetaStringSlice(out[0].Meta, "source_chunk_ids")
	if strings.Join(metaIDs, ",") != "c1,c3" {
		t.Fatalf("renamed entity meta citations = %v, want c1,c3", metaIDs)
	}
}
