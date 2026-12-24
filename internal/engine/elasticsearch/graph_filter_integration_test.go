//go:build integration

package elasticsearch

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/elastic/go-elasticsearch/v8"
	"github.com/elastic/go-elasticsearch/v8/esapi"

	"ragflow/internal/common"
	"ragflow/internal/engine/types"
)

// TestGraphFilterReadsMixedGenerationsRealES verifies that canonical type_kwd
// reads and deletes also cover legacy knowledge_graph_kwd rows against a real
// Elasticsearch service, without letting a legacy marker override a stored
// canonical row role.
func TestGraphFilterReadsMixedGenerationsRealES(t *testing.T) {
	if common.GetEnv(common.EnvESTest) != "1" {
		t.Skip("requires ES_TEST=1 and a real Elasticsearch service")
	}
	cfg := getESTestConfig()
	client, err := elasticsearch.NewClient(elasticsearch.Config{
		Addresses: []string{cfg.Hosts}, Username: cfg.Username, Password: cfg.Password,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Avoid NewEngine: its bootstrap writes shared index templates. This test
	// only needs the real client and one disposable tenant index.
	engine := &Engine{client: client}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()

	index := fmt.Sprintf("ragflow_graph_filter_test_%d", time.Now().UnixNano())
	checkResponse := func(res *esapi.Response, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.IsError() {
			t.Fatalf("ES request failed: %s", res.String())
		}
	}
	mapping := `{
		"settings": {"number_of_shards": 1, "number_of_replicas": 0},
		"mappings": {
			"dynamic": false,
			"properties": {
				"id": {"type": "keyword"},
				"doc_id": {"type": "keyword"},
				"kb_id": {"type": "keyword"},
				"scope_kwd": {"type": "keyword"},
				"type_kwd": {"type": "keyword"},
				"knowledge_graph_kwd": {"type": "keyword"},
				"compile_kwd": {"type": "keyword"},
				"available_int": {"type": "integer"}
			}
		}
	}`
	checkResponse(client.Indices.Create(index, client.Indices.Create.WithContext(ctx),
		client.Indices.Create.WithBody(strings.NewReader(mapping))))
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cleanupCancel()
		res, err := client.Indices.Delete([]string{index}, client.Indices.Delete.WithContext(cleanupCtx))
		if err != nil {
			t.Errorf("cleanup %s: %v", index, err)
			return
		}
		defer res.Body.Close()
		if res.IsError() {
			t.Errorf("cleanup %s: %s", index, res.String())
			return
		}
	})

	rows := []map[string]interface{}{
		{"id": "canonical-entity", "doc_id": "doc-1", "type_kwd": "entity"},
		{"id": "canonical-relation", "doc_id": "doc-1", "type_kwd": "relation"},
		{"id": "legacy-entity", "doc_id": "doc-1", "knowledge_graph_kwd": "entity"},
		{"id": "legacy-relation", "doc_id": "doc-1", "knowledge_graph_kwd": "relation"},
		{"id": "legacy-empty-type", "doc_id": "doc-1", "knowledge_graph_kwd": "entity", "type_kwd": ""},
		{"id": "canonical-graph", "doc_id": "doc-1", "type_kwd": "graph"},
		{"id": "legacy-graph", "doc_id": "doc-1", "knowledge_graph_kwd": "graph"},
		{"id": "conflict-entity-graph", "doc_id": "doc-1", "type_kwd": "entity", "knowledge_graph_kwd": "graph"},
		{"id": "conflict-relation-graph", "doc_id": "doc-1", "type_kwd": "relation", "knowledge_graph_kwd": "graph"},
		{"id": "plain-chunk", "doc_id": "doc-1", "scope_kwd": "doc"},
	}
	if _, err := engine.InsertChunks(ctx, rows, index, "kb-1", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.InsertChunks(ctx, []map[string]interface{}{
		{"id": "other-dataset-legacy", "doc_id": "doc-1", "knowledge_graph_kwd": "entity"},
	}, index, "kb-2", ""); err != nil {
		t.Fatal(err)
	}

	searchIDs := func(filter map[string]interface{}) []string {
		t.Helper()
		res, err := engine.Search(ctx, &types.SearchRequest{
			IndexNames:   []string{index},
			KbIDs:        []string{"kb-1"},
			Filter:       filter,
			SelectFields: []string{"id", "type_kwd", "knowledge_graph_kwd"},
			Limit:        100,
		})
		if err != nil {
			t.Fatal(err)
		}
		ids := make([]string, 0, len(res.Chunks))
		for _, chunk := range res.Chunks {
			id, _ := chunk["id"].(string)
			ids = append(ids, id)
		}
		sort.Strings(ids)
		return ids
	}
	assertIDs := func(name string, filter map[string]interface{}, want ...string) {
		t.Helper()
		got := searchIDs(filter)
		sort.Strings(want)
		if !slices.Equal(got, want) {
			t.Fatalf("%s ids = %v, want %v", name, got, want)
		}
	}

	// Canonical entity/relation reads include legacy rows and prefer the stored
	// canonical role on rows that also carry a legacy compilation marker.
	assertIDs("canonical roles", map[string]interface{}{"type_kwd": []string{"entity", "relation"}},
		"canonical-entity", "canonical-relation", "legacy-entity", "legacy-relation",
		"legacy-empty-type", "conflict-entity-graph", "conflict-relation-graph")
	// Legacy-key reads still work and find canonical role rows too.
	assertIDs("legacy key roles", map[string]interface{}{"knowledge_graph_kwd": []string{"entity", "relation"}},
		"canonical-entity", "canonical-relation", "legacy-entity", "legacy-relation",
		"legacy-empty-type", "conflict-entity-graph", "conflict-relation-graph")
	// A graph marker never overrides the stored canonical entity/relation role.
	assertIDs("graph marker", map[string]interface{}{"knowledge_graph_kwd": "graph"},
		"canonical-graph", "legacy-graph")
	assertIDs("canonical graph role", map[string]interface{}{"type_kwd": "graph"},
		"canonical-graph", "legacy-graph")

	// Cleanup through the canonical field removes both canonical and legacy
	// entity rows of kb-1 only, leaving relations and graph rows intact.
	deleted, err := engine.DeleteChunks(ctx, map[string]interface{}{"type_kwd": "entity"}, index, "kb-1")
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 4 {
		t.Fatalf("deleted entity rows = %d, want 4", deleted)
	}
	assertIDs("entity roles after delete", map[string]interface{}{"type_kwd": "entity"})
	assertIDs("relation roles after delete", map[string]interface{}{"type_kwd": "relation"},
		"canonical-relation", "legacy-relation", "conflict-relation-graph")
	assertIDs("graph marker after delete", map[string]interface{}{"knowledge_graph_kwd": "graph"},
		"canonical-graph", "legacy-graph")

	// Other datasets in the same tenant index are never touched by the scoped
	// delete.
	other, err := engine.Search(ctx, &types.SearchRequest{
		IndexNames:   []string{index},
		KbIDs:        []string{"kb-2"},
		Filter:       map[string]interface{}{"type_kwd": "entity"},
		SelectFields: []string{"id"},
		Limit:        100,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(other.Chunks) != 1 || other.Chunks[0]["id"] != "other-dataset-legacy" {
		t.Fatalf("other dataset entity rows = %v, want [other-dataset-legacy]", other.Chunks)
	}
}
