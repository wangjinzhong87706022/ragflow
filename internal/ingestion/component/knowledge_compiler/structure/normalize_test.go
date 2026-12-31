package structure

import (
	"strings"
	"testing"
)

func TestNormalizationConfigApplyNodes(t *testing.T) {
	cfg := loadNormalizationConfig(map[string]any{
		"normalization": map[string]any{
			"aliases": map[string]any{
				"汛期调度运用计划": "桃曲坡水库汛期调度运用计划",
			},
			"doc_scoped_types": map[string]any{"exhibit": true},
		},
	})
	nodes := []map[string]any{
		{"name": "汛期调度运用计划", "type": "regulation", "description": "a", "mention_count": 1},
		{"name": "桃曲坡水库汛期调度运用计划", "type": "regulation", "description": "b", "mention_count": 2},
		{"name": "附件1", "type": "exhibit", "description": "c"},
	}
	out := cfg.applyNodes(nodes, "7c99b01e2b384beabab310d0a353e91b")
	if len(out) != 2 {
		t.Fatalf("nodes = %d, want 2 (alias folded)", len(out))
	}
	if out[0]["name"] != "桃曲坡水库汛期调度运用计划" {
		t.Errorf("canonical name = %v", out[0]["name"])
	}
	if got := mentionCountOf(out[0]); got != 3 {
		t.Errorf("mention_count = %d, want 3", got)
	}
	if out[1]["name"] != "附件1@7c99b01e" {
		t.Errorf("doc-scoped name = %v", out[1]["name"])
	}
}

func TestNormalizationConfigApplyEdges(t *testing.T) {
	cfg := loadNormalizationConfig(map[string]any{
		"normalization": map[string]any{
			"aliases": map[string]any{"沮水河": "沮河", "挑流坎": "挑流鼻坎"},
		},
	})
	edges := []map[string]any{
		{"source": "桃曲坡水库", "target": "沮水河", "type": "feeds_into"},
		{"from": "挑流坎", "to": "桃曲坡水库溢洪道", "type": "part_of"},
	}
	out := cfg.applyEdges(edges, "source", "target", nil)
	if out[0]["target"] != "沮河" {
		t.Errorf("target = %v, want 沮河", out[0]["target"])
	}
	if out[1]["source"] != "挑流鼻坎" {
		t.Errorf("source = %v, want 挑流鼻坎", out[1]["source"])
	}
}

func TestPayloadConfidence(t *testing.T) {
	source := "水库调度中，开启溢洪道闸门泄洪，关闭检修闸门。"
	entity := map[string]any{"name": "溢洪道闸门", "description": "开启溢洪道闸门泄洪"}
	if got := payloadConfidence(entity, source); got != "verified" {
		t.Fatalf("entity confidence = %s", got)
	}
	relation := map[string]any{"from": "溢洪道闸门", "to": "泄洪", "description": "开启溢洪道闸门泄洪"}
	if got := payloadConfidence(relation, source); got != "verified" {
		t.Fatalf("relation confidence = %s", got)
	}
	unsupported := map[string]any{"name": "虚构实体", "description": "完全不存在的内容"}
	if got := payloadConfidence(unsupported, source); got != "grounded" {
		t.Fatalf("unsupported confidence = %s", got)
	}
}

func TestNormalizationConfigDocScopedEndpoints(t *testing.T) {
	cfg := loadNormalizationConfig(map[string]any{
		"normalization": map[string]any{
			"doc_scoped_types": map[string]any{"exhibit": true},
		},
	})
	nodes := []map[string]any{{"name": "附件1", "type": "exhibit"}}
	scoped := cfg.docScopedNameMap(nodes, "7c99b01e2b384beabab310d0a353e91b")
	edges := []map[string]any{{"source": "桃曲坡水库", "target": "附件1", "type": "has_appendix"}}
	out := cfg.applyEdges(edges, "source", "target", scoped)
	if out[0]["target"] != "附件1@7c99b01e" {
		t.Errorf("target = %v, want prefixed exhibit name", out[0]["target"])
	}
}

func TestNormalizationConfigEmpty(t *testing.T) {
	cfg := loadNormalizationConfig(nil)
	if !cfg.empty() {
		t.Fatal("nil config should be empty")
	}
	nodes := []map[string]any{{"name": "A"}}
	if got := cfg.applyNodes(nodes, "doc"); len(got) != 1 || got[0]["name"] != "A" {
		t.Fatalf("empty config changed nodes: %v", got)
	}
}

func TestSplitSentencesKeepsDecimalsAndDates(t *testing.T) {
	parts := splitSentences("汛限水位786.8米，日期2026.12.31；坝高99米。下一句.")
	joined := strings.Join(parts, "|")
	if !strings.Contains(joined, "786.8") || !strings.Contains(joined, "2026.12.31") {
		t.Fatalf("decimal or date was split: %#v", parts)
	}
	if len(parts) != 3 {
		t.Fatalf("split into %d parts, want 3: %#v", len(parts), parts)
	}
	if parts[0] != "汛限水位786.8米，日期2026.12.31；" || parts[1] != "坝高99米。" || parts[2] != "下一句." {
		t.Fatalf("unexpected parts: %#v", parts)
	}
}
