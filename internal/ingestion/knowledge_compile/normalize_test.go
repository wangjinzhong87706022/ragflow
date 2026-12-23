package knowledge_compile

import "testing"

func TestNormalizationCanonicalEntityName(t *testing.T) {
	cfg := LoadNormalizationConfig(map[string]any{
		"normalization": map[string]any{
			"strip_book_marks": true,
			"aliases": map[string]any{
				"开启低输水洞和部分溢洪道闸门泄洪": "全开低输水洞和部分溢洪道闸门泄洪",
			},
			"keep_separate": []any{
				[]any{"低放水洞平板检修钢闸门", "高放水洞平板检修钢闸门"},
			},
		},
	})
	if got := cfg.CanonicalEntityName("《中华人民共和国水法》"); got != "中华人民共和国水法" {
		t.Fatalf("book marks: got %q", got)
	}
	if got := cfg.CanonicalEntityName("水库大坝安全评价导则》（SL258-2017）"); got != "水库大坝安全评价导则（SL258-2017）" {
		t.Fatalf("interior book marks: got %q", got)
	}
	if got := cfg.CanonicalEntityName("开启低输水洞和部分溢洪道闸门泄洪"); got != "全开低输水洞和部分溢洪道闸门泄洪" {
		t.Fatalf("alias: got %q", got)
	}
	if got := cfg.CanonicalEntityName("低放水洞平板检修钢闸门"); got != "低放水洞平板检修钢闸门" {
		t.Fatalf("keep_separate: got %q", got)
	}
}

func TestCompoundActionAndPredicateRules(t *testing.T) {
	cfg := LoadNormalizationConfig(map[string]any{
		"normalization": map[string]any{
			"drop_compound_actions": true,
			"predicate_rules": []any{
				map[string]any{"when_type": "responds_to", "object_type": "response", "action": "reverse_to_triggers"},
				map[string]any{"when_type": "operates", "object_type": "response", "action": "set_type", "to_type": "performs"},
			},
		},
	})
	if !cfg.IsCompoundAction("全开低放水洞并逐步开启溢洪道闸门泄洪", "response") {
		t.Fatal("compound action not detected")
	}
	if cfg.IsCompoundAction("加密监测", "response") {
		t.Fatal("atomic action wrongly flagged")
	}
	from, to, pred := cfg.NormalizeRelation("溃坝", "组织淹没区群众安全撤离", "responds_to", "hazard", "response")
	if from != "组织淹没区群众安全撤离" || to != "溃坝" || pred != "triggers" {
		t.Fatalf("reverse rule: %s -%s-> %s", from, pred, to)
	}
	from, to, pred = cfg.NormalizeRelation("枢纽站", "关闭检修闸门", "operates", "station", "response")
	if from != "枢纽站" || to != "关闭检修闸门" || pred != "performs" {
		t.Fatalf("set_type rule: %s -%s-> %s", from, pred, to)
	}
}

func TestMentionCountsFromPayloadIdempotent(t *testing.T) {
	bucket := &StructureBucket{Name: "桃曲坡水库"}
	payload := map[string]any{
		"source_doc_mention_counts": map[string]any{
			"doc-a": float64(2),
			"doc-b": float64(3),
		},
	}
	mergeMentionCounts(bucket, payload)
	if bucket.MentionByDoc["doc-a"] != 2 || bucket.MentionByDoc["doc-b"] != 3 {
		t.Fatalf("mention counts: %v", bucket.MentionByDoc)
	}
}

func TestNormalizationTypePrecedence(t *testing.T) {
	cfg := LoadNormalizationConfig(map[string]any{
		"normalization": map[string]any{
			"type_precedence": map[string]any{
				"桃曲坡水库大坝安全管理应急预案": "regulation",
			},
		},
	})
	if got := cfg.PreferredType("桃曲坡水库大坝安全管理应急预案", "operation"); got != "regulation" {
		t.Fatalf("precedence: got %q", got)
	}
	if got := cfg.PreferredType("其他", "operation"); got != "operation" {
		t.Fatalf("non-precedence: got %q", got)
	}
}
