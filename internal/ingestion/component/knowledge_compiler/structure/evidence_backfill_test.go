package structure

import (
	"context"
	"testing"

	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

func TestEntityExpectsEvidence(t *testing.T) {
	cfg := map[string]any{
		"entity":   map[string]any{"output_fields": []any{"evidence"}},
		"relation": map[string]any{"output_fields": []string{"other"}},
	}
	if !EntityExpectsEvidence(cfg) {
		t.Fatal("entity.output_fields with evidence should be detected")
	}
	if RelationExpectsEvidence(cfg) {
		t.Fatal("relation.output_fields without evidence must not be required")
	}
	if EntityExpectsEvidence(nil) || RelationExpectsEvidence(nil) {
		t.Fatal("nil config must not require evidence")
	}
}

func TestBackfillProductEvidenceFillsEntityAndRelation(t *testing.T) {
	cfg := CompileConfig{
		TenantID: "t1",
		DocID:    "d1",
		Type:     TypeHypergraph,
		ParserConfig: map[string]any{
			"entity":   map[string]any{"output_fields": []any{"evidence"}},
			"relation": map[string]any{"output_fields": []any{"evidence"}},
		},
	}
	chunks := map[string]string{
		"c1": "无关的开头。Alpha 负责防汛，Beta 参与值守。",
	}
	deps := common.Deps{Embed: hashEmbedder{dim: 8}}
	prods := []common.Product{
		groundingProduct("organization", "Alpha", "c1", nil),
		groundingRelation("Alpha", "Beta", "c1"),
	}
	out, err := backfillProductEvidence(context.Background(), deps, cfg, prods, chunks)
	if err != nil {
		t.Fatalf("backfillProductEvidence: %v", err)
	}
	for i, prod := range out {
		payload := parsePayload(prod.Content)
		list, ok := payload["evidence"].([]any)
		if !ok || len(list) != 1 {
			t.Fatalf("product %d evidence = %#v, want one entry", i, payload["evidence"])
		}
		entry, ok := list[0].(map[string]any)
		if !ok {
			t.Fatalf("product %d evidence entry = %#v", i, list[0])
		}
		quote, _ := entry["quote"].(string)
		chunkID, _ := entry["chunk_id"].(string)
		if chunkID != "c1" || quote != "Alpha 负责防汛，Beta 参与值守。" {
			t.Fatalf("product %d evidence = %#v", i, entry)
		}
		start, _ := entry["start"].(float64)
		end, _ := entry["end"].(float64)
		si, ei := int(start), int(end)
		if si < 0 || ei <= si || ei > len(chunks[chunkID]) || chunks[chunkID][si:ei] != quote {
			t.Fatalf("product %d evidence offsets = %d:%d quote %q", i, si, ei, quote)
		}
	}
}

func TestBackfillProductEvidenceSkipsWhenTemplateDoesNotAsk(t *testing.T) {
	cfg := CompileConfig{
		TenantID: "t1",
		DocID:    "d1",
		Type:     TypeHypergraph,
		ParserConfig: map[string]any{
			"entity":   map[string]any{"output_fields": []any{"description"}},
			"relation": map[string]any{"output_fields": []any{"description"}},
		},
	}
	prods := []common.Product{groundingProduct("organization", "Alpha", "c1", nil)}
	out, err := backfillProductEvidence(context.Background(), common.Deps{Embed: hashEmbedder{dim: 4}}, cfg, prods, map[string]string{"c1": "Alpha 负责防汛。"})
	if err != nil {
		t.Fatalf("backfillProductEvidence: %v", err)
	}
	if payload := parsePayload(out[0].Content); hasEvidenceEntries(payload) {
		t.Fatalf("unexpected evidence: %#v", payload["evidence"])
	}
}
