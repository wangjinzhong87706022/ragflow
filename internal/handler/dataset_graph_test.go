package handler

import (
	"encoding/json"
	"testing"
)

func TestBuildKnowledgeGraphFromRows(t *testing.T) {
	payload := func(v map[string]interface{}) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	rows := []map[string]interface{}{
		{
			"type_kwd": "entity",
			"content_with_weight": payload(map[string]interface{}{
				"name": "桃曲坡水库", "type": "reservoir", "description": "中型水库",
			}),
			"mention_count_int": float64(2),
		},
		{
			"type_kwd": "entity",
			"content_with_weight": payload(map[string]interface{}{
				"name": "柳林水文站", "type": "station", "description": "上游水文站",
			}),
			"mention_count_int": float64(1),
		},
		{
			"type_kwd": "relation",
			"content_with_weight": payload(map[string]interface{}{
				"from": "柳林水文站", "to": "桃曲坡水库", "type": "upstream_of", "description": "位于坝址以上12km",
			}),
		},
		{
			// Document-level spelling: payload uses source/target while the
			// top-level keyword columns still carry the endpoints.
			"type_kwd":            "relation",
			"content_with_weight": payload(map[string]interface{}{"source": "桃曲坡水库", "target": "柳林水文站", "type": "monitors", "description": "监测水位"}),
			"from_entity_kwd":     "桃曲坡水库",
			"to_entity_kwd":       "柳林水文站",
		},
	}

	graph := buildKnowledgeGraphFromRows(rows)
	nodes := mapSlice(graph["nodes"])
	edges := mapSlice(graph["edges"])
	if len(nodes) != 2 {
		t.Fatalf("nodes = %d, want 2", len(nodes))
	}
	if len(edges) != 2 {
		t.Fatalf("edges = %d, want 2", len(edges))
	}
	if nodes[0]["id"] != "桃曲坡水库" || nodes[0]["entity_type"] != "reservoir" {
		t.Errorf("unexpected first node: %v", nodes[0])
	}
	if numericValue(nodes[0]["weight"]) != 2 {
		t.Errorf("weight = %v, want 2", nodes[0]["weight"])
	}
	if numericValue(nodes[0]["pagerank"]) != 2 {
		t.Errorf("pagerank = %v, want 2", nodes[0]["pagerank"])
	}
	for _, edge := range edges {
		source, _ := edge["source"].(string)
		target, _ := edge["target"].(string)
		if source == "" || target == "" {
			t.Fatalf("edge without endpoints: %v", edge)
		}
	}
}

func TestBuildKnowledgeGraphFromRowsEmpty(t *testing.T) {
	graph := buildKnowledgeGraphFromRows(nil)
	if len(mapSlice(graph["nodes"])) != 0 || len(mapSlice(graph["edges"])) != 0 {
		t.Fatalf("expected empty graph, got %v", graph)
	}
}
