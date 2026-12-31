package knowledge_compile

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"

	"ragflow/internal/engine/types"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
)

// incrementalStructureEngine is an in-memory DocEngine for dataset-merge
// retraction tests. Unlike fakeEngine it honours the structured filters the
// writer uses, projects SelectFields, paginates by Offset/Limit, upserts rows by
// id, and deletes by id so tests can assert the full before/after state.
type incrementalStructureEngine struct {
	*fakeEngine
	rows   []map[string]interface{}
	byID   map[string]int
	insert []map[string]interface{}
}

func newIncrementalStructureEngine(rows ...map[string]interface{}) *incrementalStructureEngine {
	e := &incrementalStructureEngine{fakeEngine: &fakeEngine{engineType: "infinity"}, byID: map[string]int{}}
	for _, row := range rows {
		e.rows = append(e.rows, cloneRow(row))
	}
	e.reindex()
	return e
}

func (e *incrementalStructureEngine) reindex() {
	e.byID = map[string]int{}
	for i, row := range e.rows {
		if id, _ := row["id"].(string); id != "" {
			e.byID[id] = i
		}
	}
}

func (e *incrementalStructureEngine) Search(_ context.Context, req *types.SearchRequest) (*types.SearchResult, error) {
	matched := make([]map[string]interface{}, 0)
	for _, row := range e.rows {
		if !rowMatchesSearch(row, req) {
			continue
		}
		projected := map[string]interface{}{}
		if len(req.SelectFields) == 0 {
			projected = cloneRow(row)
		} else {
			for _, field := range req.SelectFields {
				if value, ok := row[field]; ok {
					projected[field] = value
				}
			}
		}
		matched = append(matched, projected)
	}
	offset := req.Offset
	if offset > len(matched) {
		offset = len(matched)
	}
	end := len(matched)
	if req.Limit > 0 && offset+req.Limit < end {
		end = offset + req.Limit
	}
	return &types.SearchResult{Chunks: matched[offset:end]}, nil
}

func (e *incrementalStructureEngine) InsertChunks(_ context.Context, chunks []map[string]interface{}, _, _, _ string) ([]string, error) {
	ids := make([]string, 0, len(chunks))
	for _, row := range chunks {
		copied := cloneRow(row)
		id, _ := copied["id"].(string)
		if idx, ok := e.byID[id]; ok && id != "" {
			e.rows[idx] = copied
		} else {
			e.rows = append(e.rows, copied)
			if id != "" {
				e.byID[id] = len(e.rows) - 1
			}
		}
		ids = append(ids, id)
		e.insert = append(e.insert, copied)
	}
	return ids, nil
}

func (e *incrementalStructureEngine) DeleteChunks(_ context.Context, condition map[string]interface{}, _, _ string) (int64, error) {
	e.lastDeleteCond = condition
	e.deleteConds = append(e.deleteConds, condition)
	ids := map[string]bool{}
	switch v := condition["id"].(type) {
	case string:
		ids[v] = true
	case []string:
		for _, id := range v {
			ids[id] = true
		}
	case []interface{}:
		for _, raw := range v {
			if id, ok := raw.(string); ok {
				ids[id] = true
			}
		}
	}
	kept := make([]map[string]interface{}, 0, len(e.rows))
	var removed int64
	for _, row := range e.rows {
		if id, _ := row["id"].(string); ids[id] {
			removed++
			continue
		}
		kept = append(kept, row)
	}
	e.rows = kept
	e.reindex()
	return removed, nil
}

func rowMatchesSearch(row map[string]interface{}, req *types.SearchRequest) bool {
	if len(req.KbIDs) > 0 {
		kb, _ := row["kb_id"].(string)
		found := false
		for _, want := range req.KbIDs {
			if kb == want {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	for field, raw := range req.Filter {
		switch field {
		case "exists":
			name, _ := raw.(string)
			if value, ok := row[name]; !ok || value == nil {
				return false
			}
		default:
			if !rowFieldMatches(row[field], raw) {
				return false
			}
		}
	}
	return true
}

func rowFieldMatches(actual interface{}, wanted interface{}) bool {
	switch v := wanted.(type) {
	case string:
		switch a := actual.(type) {
		case string:
			return a == v
		case []string:
			for _, item := range a {
				if item == v {
					return true
				}
			}
			return false
		case []interface{}:
			for _, item := range a {
				if s, ok := item.(string); ok && s == v {
					return true
				}
			}
			return false
		default:
			return false
		}
	case []string:
		for _, one := range v {
			if rowFieldMatches(actual, one) {
				return true
			}
		}
		return false
	case []interface{}:
		for _, one := range v {
			if rowFieldMatches(actual, one) {
				return true
			}
		}
		return false
	default:
		return fmt.Sprint(actual) == fmt.Sprint(wanted)
	}
}

func cloneRow(row map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(row))
	for k, v := range row {
		out[k] = v
	}
	return out
}

func structurePayloadJSON(t *testing.T, payload map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return string(raw)
}

func datasetEntityRow(t *testing.T, kb, tpl, name, typ, desc, compileKwd, templateKind string, sources, chunks []string, mentions map[string]int) map[string]interface{} {
	t.Helper()
	payload := map[string]any{"name": name, "type": typ, "description": desc}
	total := 0
	if len(mentions) > 0 {
		payload["source_doc_mention_counts"] = mentions
		for _, n := range mentions {
			total += n
		}
	}
	row := map[string]interface{}{
		"id":                       datasetLevelStructureID("t1", kb, structureTemplateIdentity(tpl, templateKind), name, typ, compileKwd, ""),
		"doc_id":                   kb,
		"kb_id":                    kb,
		"scope_kwd":                "dataset",
		"available_int":            1,
		"compile_kwd":              types.CanonicalCompilationKind(kccommon.FirstNonEmpty(templateKind, compileKwd)),
		"compilation_template_ids": []string{tpl},
		"type_kwd":                 "entity",
		"name_kwd":                 strings.ToLower(name),
		"entity_type_kwd":          typ,
		"content_with_weight":      structurePayloadJSON(t, payload),
		"source_doc_ids":           sources,
		"source_chunk_ids":         chunks,
	}
	if total > 0 {
		row["mention_count_int"] = total
	}
	return row
}

func datasetRelationRow(t *testing.T, kb, tpl, from, to, relType, desc, compileKwd, templateKind string, sources, chunks []string, confidence string) map[string]interface{} {
	t.Helper()
	name := from + " -> " + to
	payload := map[string]any{"from": from, "to": to, "type": relType, "description": desc}
	if confidence != "" {
		payload["confidence"] = confidence
	}
	row := map[string]interface{}{
		"id":                       datasetLevelStructureID("t1", kb, structureTemplateIdentity(tpl, templateKind), name, "relation", compileKwd, relType),
		"doc_id":                   kb,
		"kb_id":                    kb,
		"scope_kwd":                "dataset",
		"available_int":            1,
		"compile_kwd":              types.CanonicalCompilationKind(kccommon.FirstNonEmpty(templateKind, compileKwd)),
		"compilation_template_ids": []string{tpl},
		"type_kwd":                 "relation",
		"from_entity_kwd":          from,
		"to_entity_kwd":            to,
		"content_with_weight":      structurePayloadJSON(t, payload),
		"source_doc_ids":           sources,
		"source_chunk_ids":         chunks,
	}
	if confidence != "" {
		row["graph_confidence_kwd"] = confidence
	}
	return row
}

func docEntityRow(t *testing.T, docID, kb, tpl, name, typ, desc, compileKwd, templateKind string, chunks []string, mention int, confidence string) map[string]interface{} {
	t.Helper()
	payload := map[string]any{"name": name, "type": typ, "description": desc}
	row := map[string]interface{}{
		"id":                       "doc-entity-" + docID + "-" + name,
		"doc_id":                   docID,
		"kb_id":                    kb,
		"scope_kwd":                "doc",
		"available_int":            0,
		"compile_kwd":              types.CanonicalCompilationKind(kccommon.FirstNonEmpty(templateKind, compileKwd)),
		"compilation_template_ids": []string{tpl},
		"type_kwd":                 "entity",
		"name_kwd":                 strings.ToLower(name),
		"entity_type_kwd":          typ,
		"content_with_weight":      structurePayloadJSON(t, payload),
		"source_chunk_ids":         chunks,
		"mention_count_int":        mention,
	}
	if confidence != "" {
		row["graph_confidence_kwd"] = confidence
	}
	return row
}

func docRelationRow(t *testing.T, docID, kb, tpl, from, to, relType, desc, compileKwd, templateKind string, chunks []string, confidence string) map[string]interface{} {
	t.Helper()
	payload := map[string]any{"from": from, "to": to, "type": relType, "description": desc}
	if confidence != "" {
		payload["confidence"] = confidence
	}
	row := map[string]interface{}{
		"id":                       "doc-relation-" + docID + "-" + from + "-" + to,
		"doc_id":                   docID,
		"kb_id":                    kb,
		"scope_kwd":                "doc",
		"available_int":            0,
		"compile_kwd":              types.CanonicalCompilationKind(kccommon.FirstNonEmpty(templateKind, compileKwd)),
		"compilation_template_ids": []string{tpl},
		"type_kwd":                 "relation",
		"from_entity_kwd":          from,
		"to_entity_kwd":            to,
		"content_with_weight":      structurePayloadJSON(t, payload),
		"source_chunk_ids":         chunks,
	}
	if confidence != "" {
		row["graph_confidence_kwd"] = confidence
	}
	return row
}

func engineDatasetRows(e *incrementalStructureEngine, kind string) []map[string]interface{} {
	out := make([]map[string]interface{}, 0)
	for _, row := range e.rows {
		if row["scope_kwd"] != "dataset" {
			continue
		}
		if kind != "" && row["type_kwd"] != kind {
			continue
		}
		out = append(out, row)
	}
	return out
}

func sortedStrings(in []string) string {
	copied := append([]string(nil), in...)
	sort.Strings(copied)
	return strings.Join(copied, ",")
}

func TestWriteMergedStructureAliasOldRowSupersededByAffectedDocs(t *testing.T) {
	kb := "kb1"
	existing := datasetEntityRow(t, kb, "tpl1", "旧名", "organization", "old desc", "graph", "knowledge_graph", []string{"docA"}, []string{"cA-old"}, map[string]int{"docA": 2})
	eng := newIncrementalStructureEngine(existing)
	w := engineWriter{eng: eng}
	buckets := []StructureBucket{{
		Name: "新名", Type: "organization", Description: "new desc", Aliases: []string{"旧名"},
		SourceDocIDs: []string{"docA"}, SourceChunkIDs: []string{"cA-new"},
		CompileKwd: "knowledge_graph", TemplateID: "tpl1", TemplateKind: "knowledge_graph",
		MentionByDoc: map[string]int{"docA": 2}, MentionCount: 2,
	}}
	scope := StructureMergeScope{AffectedDocs: map[string][]string{"docA": nil}}
	if err := w.WriteMergedStructure(context.Background(), "t1", kb, buckets, scope); err != nil {
		t.Fatalf("WriteMergedStructure: %v", err)
	}
	rows := engineDatasetRows(eng, "entity")
	if len(rows) != 1 {
		t.Fatalf("dataset entity rows = %+v, want only the new row", rows)
	}
	row := rows[0]
	if got := structureString(row["name_kwd"]); got != "新名" {
		t.Fatalf("name_kwd = %q, want 新名", got)
	}
	payload := structureRowPayload(row)
	if desc := structureString(payload["description"]); strings.Contains(desc, "old desc") || !strings.Contains(desc, "new desc") {
		t.Fatalf("old superseded description leaked into row: %q", desc)
	}
	mentions := mentionCountsFromPayload(payload)
	if mentions["docA"] != 2 {
		t.Fatalf("mention counts = %v, want docA=2 without old-row double counting", mentions)
	}
	sources := firstStringSlice(row["source_doc_ids"])
	if len(sources) != 1 || sources[0] != "docA" {
		t.Fatalf("source_doc_ids = %v, want [docA]", sources)
	}
}

func TestWriteMergedStructureExclusiveDocContributionDeleted(t *testing.T) {
	kb := "kb1"
	existing := datasetEntityRow(t, kb, "tpl1", "OnlyA", "component", "A desc", "graph", "knowledge_graph", []string{"docA"}, []string{"cA"}, map[string]int{"docA": 2})
	eng := newIncrementalStructureEngine(existing)
	w := engineWriter{eng: eng}

	err := w.WriteMergedStructure(context.Background(), "t1", kb, nil, StructureMergeScope{
		AffectedDocs: map[string][]string{"docA": {"structure"}},
	})
	if err != nil {
		t.Fatalf("WriteMergedStructure: %v", err)
	}
	if rows := engineDatasetRows(eng, "entity"); len(rows) != 0 {
		t.Fatalf("exclusive doc contribution survived retraction: %+v", rows)
	}
	var deletedID string
	for _, cond := range eng.deleteConds {
		deletedID += fmt.Sprint(cond["id"])
	}
	if !strings.Contains(deletedID, fmt.Sprint(existing["id"])) {
		t.Fatalf("old row id %v was not deleted; delete conditions: %+v", existing["id"], eng.deleteConds)
	}
}

func TestWriteMergedStructureRecomputesSharedRowFromOtherDoc(t *testing.T) {
	kb := "kb1"
	existing := datasetEntityRow(t, kb, "tpl1", "Shared", "component", "A old\nB old", "graph", "knowledge_graph", []string{"docA", "docB"}, []string{"cA-old", "cB-old"}, map[string]int{"docA": 2, "docB": 3})
	otherDoc := docEntityRow(t, "docB", kb, "tpl1", "Shared", "component", "B fresh", "graph", "knowledge_graph", []string{"cB-fresh"}, 3, "verified")
	eng := newIncrementalStructureEngine(existing, otherDoc)
	w := engineWriter{eng: eng}

	err := w.WriteMergedStructure(context.Background(), "t1", kb, []StructureBucket{{
		Name: "Shared", Type: "component", Description: "A fresh", CompileKwd: "graph",
		TemplateID: "tpl1", TemplateKind: "knowledge_graph",
		SourceDocIDs: []string{"docA"}, SourceChunkIDs: []string{"cA-fresh"},
		MentionByDoc: map[string]int{"docA": 1}, MentionCount: 1,
	}}, StructureMergeScope{AffectedDocs: map[string][]string{"docA": {"structure"}}})
	if err != nil {
		t.Fatalf("WriteMergedStructure: %v", err)
	}
	rows := engineDatasetRows(eng, "entity")
	if len(rows) != 1 {
		t.Fatalf("want one reconciled dataset entity row, got %+v", rows)
	}
	row := rows[0]
	if got := sortedStrings(firstStringSlice(row["source_doc_ids"])); got != "docA,docB" {
		t.Fatalf("source docs = %q, want docA,docB", got)
	}
	payload := structureRowPayload(row)
	desc := fmt.Sprint(payload["description"])
	if desc != "B fresh\nA fresh" {
		t.Fatalf("description = %q, want recomputed B fresh + A fresh", desc)
	}
	if strings.Contains(desc, "A old") || strings.Contains(desc, "B old") {
		t.Fatalf("stale descriptions survived: %q", desc)
	}
	if got := structureRowMentionCount(row); got != 4 {
		t.Fatalf("mention_count_int = %d, want 4", got)
	}
	mentions := mentionCountsFromPayload(payload)
	if mentions["docA"] != 1 || mentions["docB"] != 3 || len(mentions) != 2 {
		t.Fatalf("mention counts = %+v, want docA=1 docB=3", mentions)
	}
	if got := sortedStrings(firstStringSlice(row["source_chunk_ids"])); got != "cA-fresh,cB-fresh" {
		t.Fatalf("source chunks = %q, want cA-fresh,cB-fresh", got)
	}
	if got := fmt.Sprint(row["graph_confidence_kwd"]); got != "verified" {
		t.Fatalf("confidence = %q, want verified from other doc row", got)
	}
	if len(eng.deleteConds) != 0 {
		t.Fatalf("shared row should be updated in place, got deletes %+v", eng.deleteConds)
	}
}

func TestWriteMergedStructureKeepsMissingOtherDocSourceAndOldDescription(t *testing.T) {
	kb := "kb1"
	existing := datasetEntityRow(t, kb, "tpl1", "Shared", "component", "shared legacy desc", "graph", "knowledge_graph", []string{"docA", "docB"}, []string{"cA-old", "cB-old"}, map[string]int{"docA": 2, "docB": 3})
	eng := newIncrementalStructureEngine(existing)
	w := engineWriter{eng: eng}

	err := w.WriteMergedStructure(context.Background(), "t1", kb, []StructureBucket{{
		Name: "Shared", Type: "component", Description: "A fresh", CompileKwd: "graph",
		TemplateID: "tpl1", TemplateKind: "knowledge_graph",
		SourceDocIDs: []string{"docA"}, SourceChunkIDs: []string{"cA-fresh"},
		MentionByDoc: map[string]int{"docA": 1}, MentionCount: 1,
	}}, StructureMergeScope{AffectedDocs: map[string][]string{"docA": {"structure"}}})
	if err != nil {
		t.Fatalf("WriteMergedStructure: %v", err)
	}
	rows := engineDatasetRows(eng, "entity")
	if len(rows) != 1 {
		t.Fatalf("want one reconciled dataset entity row, got %+v", rows)
	}
	row := rows[0]
	if got := sortedStrings(firstStringSlice(row["source_doc_ids"])); got != "docA,docB" {
		t.Fatalf("source docs = %q, want missing docB retained alongside docA", got)
	}
	desc := fmt.Sprint(structureRowPayload(row)["description"])
	if !strings.Contains(desc, "shared legacy desc") {
		t.Fatalf("old description was not retained when other doc row is missing: %q", desc)
	}
	if !strings.Contains(desc, "A fresh") {
		t.Fatalf("new doc description was not merged: %q", desc)
	}
	mentions := mentionCountsFromPayload(structureRowPayload(row))
	if mentions["docB"] != 3 || mentions["docA"] != 1 {
		t.Fatalf("mention counts = %+v, want docB=3 retained and docA=1 refreshed", mentions)
	}
	if got := structureRowMentionCount(row); got != 4 {
		t.Fatalf("mention_count_int = %d, want 4", got)
	}
}

func TestWriteMergedStructureRetractsGroundedRelation(t *testing.T) {
	kb := "kb1"
	entityA := datasetEntityRow(t, kb, "tpl1", "A", "component", "A desc", "graph", "knowledge_graph", []string{"docA"}, []string{"cA"}, map[string]int{"docA": 1})
	entityB := datasetEntityRow(t, kb, "tpl1", "B", "component", "B desc", "graph", "knowledge_graph", []string{"docA"}, []string{"cA"}, map[string]int{"docA": 1})
	existing := datasetRelationRow(t, kb, "tpl1", "A", "B", "part_of", "A rel\nB rel", "graph", "knowledge_graph", []string{"docA", "docB"}, []string{"cA", "cB"}, "")
	otherDoc := docRelationRow(t, "docA", kb, "tpl1", "A", "B", "part_of", "A rel", "graph", "knowledge_graph", []string{"cA"}, "verified")
	eng := newIncrementalStructureEngine(entityA, entityB, existing, otherDoc)
	w := engineWriter{eng: eng}

	// docB was recompiled and only leaves a grounded edge, so the consumer
	// produces no bucket for it; only its scope reaches the writer.
	err := w.WriteMergedStructure(context.Background(), "t1", kb, nil, StructureMergeScope{
		AffectedDocs: map[string][]string{"docB": {"structure"}},
	})
	if err != nil {
		t.Fatalf("WriteMergedStructure: %v", err)
	}
	rows := engineDatasetRows(eng, "relation")
	if len(rows) != 1 {
		t.Fatalf("want one relation row retained from docA, got %+v", rows)
	}
	row := rows[0]
	if got := sortedStrings(firstStringSlice(row["source_doc_ids"])); got != "docA" {
		t.Fatalf("relation sources = %q, want docB removed", got)
	}
	if desc := fmt.Sprint(structureRowPayload(row)["description"]); desc != "A rel" {
		t.Fatalf("relation description = %q, want only A rel", desc)
	}
}

func TestWriteMergedStructureGroundedOtherDocRowIsRetained(t *testing.T) {
	kb := "kb1"
	entityA := datasetEntityRow(t, kb, "tpl1", "A", "component", "A desc", "graph", "knowledge_graph", []string{"docA"}, []string{"cA"}, map[string]int{"docA": 1})
	entityB := datasetEntityRow(t, kb, "tpl1", "B", "component", "B desc", "graph", "knowledge_graph", []string{"docA"}, []string{"cA"}, map[string]int{"docA": 1})
	existing := datasetRelationRow(t, kb, "tpl1", "A", "B", "part_of", "A rel\nB rel", "graph", "knowledge_graph", []string{"docA", "docB"}, []string{"cA", "cB"}, "")
	groundedDocA := docRelationRow(t, "docA", kb, "tpl1", "A", "B", "part_of", "A grounded", "graph", "knowledge_graph", []string{"cA"}, "grounded")
	eng := newIncrementalStructureEngine(entityA, entityB, existing, groundedDocA)
	w := engineWriter{eng: eng}

	err := w.WriteMergedStructure(context.Background(), "t1", kb, nil, StructureMergeScope{
		AffectedDocs: map[string][]string{"docB": {"structure"}},
	})
	if err != nil {
		t.Fatalf("WriteMergedStructure: %v", err)
	}
	rows := engineDatasetRows(eng, "relation")
	if len(rows) != 1 {
		t.Fatalf("grounded relation from docA should remain in the merged graph, got %+v", rows)
	}
	row := rows[0]
	if got := sortedStrings(firstStringSlice(row["source_doc_ids"])); got != "docA" {
		t.Fatalf("relation sources = %q, want docA", got)
	}
	if got := fmt.Sprint(row["graph_confidence_kwd"]); got != "grounded" {
		t.Fatalf("confidence = %q, want grounded", got)
	}
	if desc := fmt.Sprint(structureRowPayload(row)["description"]); desc != "A grounded" {
		t.Fatalf("relation description = %q, want A grounded", desc)
	}
}

func TestWriteMergedStructureLeavesUntouchedRowsAndVariantsAlone(t *testing.T) {
	kb := "kb1"
	structureRow := datasetEntityRow(t, kb, "tpl1", "StructureOnly", "component", "structure desc", "graph", "knowledge_graph", []string{"docA"}, []string{"c1"}, map[string]int{"docA": 1})
	mindmapRow := datasetEntityRow(t, kb, "tpl1", "MindmapOnly", "mind_map", "mindmap desc", "mind_map", "mind_map", []string{"docA"}, []string{"c2"}, nil)
	untouched := datasetEntityRow(t, kb, "tpl1", "Untouched", "component", "other desc", "graph", "knowledge_graph", []string{"docC"}, []string{"c3"}, map[string]int{"docC": 1})
	otherTemplate := datasetEntityRow(t, kb, "tpl2", "StructureOnly", "component", "tpl2 desc", "graph", "knowledge_graph", []string{"docC"}, []string{"c4"}, map[string]int{"docC": 1})
	eng := newIncrementalStructureEngine(structureRow, mindmapRow, untouched, otherTemplate)
	w := engineWriter{eng: eng}

	err := w.WriteMergedStructure(context.Background(), "t1", kb, nil, StructureMergeScope{
		AffectedDocs: map[string][]string{"docA": {"structure"}},
	})
	if err != nil {
		t.Fatalf("WriteMergedStructure: %v", err)
	}
	byID := map[string]map[string]interface{}{}
	for _, row := range engineDatasetRows(eng, "entity") {
		byID[fmt.Sprint(row["id"])] = row
	}
	if _, ok := byID[fmt.Sprint(structureRow["id"])]; ok {
		t.Fatalf("structure row for docA should be deleted")
	}
	for name, row := range map[string]map[string]interface{}{
		"mindmap":        mindmapRow,
		"untouched":      untouched,
		"other template": otherTemplate,
	} {
		got, ok := byID[fmt.Sprint(row["id"])]
		if !ok {
			t.Fatalf("%s row was unexpectedly removed", name)
		}
		if got["content_with_weight"] != row["content_with_weight"] {
			t.Fatalf("%s row was unexpectedly rewritten: %v", name, got)
		}
	}
}

func TestMergeStructureDatasetLegacyScopeRetractsWithoutNewBuckets(t *testing.T) {
	fw := &fakeWriter{}
	c := &Consumer{writer: fw}
	completed := []BacklogEntry{
		{DocID: "docA", EventType: string(EventTypeCompleted), Variants: []string{"structure"}},
		{DocID: "docB", EventType: string(EventTypeCompleted)},
		{DocID: "docWiki", EventType: string(EventTypeCompleted), Variants: []string{"wiki"}},
		{DocID: "docDeleted", EventType: string(EventTypeCompleted), Variants: []string{"structure"}},
	}
	scope := structureMergeScopeForCompleted(completed, map[string]bool{"docDeleted": true})
	if _, ok := scope.AffectedDocs["docWiki"]; ok {
		t.Fatalf("wiki-only event must not enter structure retraction scope: %+v", scope.AffectedDocs)
	}
	if _, ok := scope.AffectedDocs["docDeleted"]; ok {
		t.Fatalf("deleted doc must not enter structure retraction scope: %+v", scope.AffectedDocs)
	}
	if got := scope.AffectedDocs["docA"]; len(got) != 1 || got[0] != "structure" {
		t.Fatalf("docA scope = %v, want [structure]", got)
	}
	variants, ok := scope.AffectedDocs["docB"]
	if !ok || len(variants) != 0 {
		t.Fatalf("legacy empty-variant docB should cover all structure variants, got %v (present=%v)", variants, ok)
	}

	if err := c.mergeStructureDataset(context.Background(), "t1", "kb1", nil, scope); err != nil {
		t.Fatalf("mergeStructureDataset: %v", err)
	}
	if len(fw.buckets) != 0 {
		t.Fatalf("expected no new buckets, got %+v", fw.buckets)
	}
	if len(fw.scope.AffectedDocs) != 2 {
		t.Fatalf("writer did not receive retraction scope: %+v", fw.scope.AffectedDocs)
	}
}

func TestWriteMergedStructureSanitizesDescriptionsAndMasksPhones(t *testing.T) {
	kb := "kb1"
	eng := newIncrementalStructureEngine()
	w := engineWriter{eng: eng}
	buckets := []StructureBucket{
		{
			Name: "黄堡", Type: "component", Description: "·黄堡 联系电话：13812345678",
			CompileKwd: "graph", TemplateID: "tpl1", TemplateKind: "knowledge_graph",
			SourceDocIDs: []string{"docA"}, SourceChunkIDs: []string{"c1"},
			MentionByDoc: map[string]int{"docA": 1}, MentionCount: 1,
		},
		{
			Name: "噪声实体", Type: "component", Description: "联系电话：13812345678",
			CompileKwd: "graph", TemplateID: "tpl1", TemplateKind: "knowledge_graph",
			SourceDocIDs: []string{"docA"}, SourceChunkIDs: []string{"c2"},
			MentionByDoc: map[string]int{"docA": 1}, MentionCount: 1,
		},
	}
	if err := w.WriteMergedStructure(context.Background(), "t1", kb, buckets, StructureMergeScope{AffectedDocs: map[string][]string{"docA": {"structure"}}}); err != nil {
		t.Fatalf("WriteMergedStructure: %v", err)
	}
	rows := engineDatasetRows(eng, "entity")
	if len(rows) != 1 {
		t.Fatalf("expected noise-only entity to be dropped, got %+v", rows)
	}
	desc := fmt.Sprint(structureRowPayload(rows[0])["description"])
	if desc != "黄堡 联系电话：138****5678" {
		t.Fatalf("description = %q, want sanitized and masked", desc)
	}
	for _, field := range []string{"content_ltks", "content_sm_ltks"} {
		text := fmt.Sprint(rows[0][field])
		if strings.Contains(text, "13812345678") {
			t.Fatalf("%s leaked unmasked phone: %q", field, text)
		}
		if !strings.Contains(text, "138****5678") {
			t.Fatalf("%s = %q, want masked phone searchable", field, text)
		}
	}
}

func TestWriteMergedStructureDropsRelationsToEmptyEntityAndRetiresOldRelation(t *testing.T) {
	kb := "kb1"
	oldRelation := datasetRelationRow(t, kb, "tpl1", "A", "B", "part_of", "old relation", "graph", "knowledge_graph", []string{"docA"}, []string{"cA"}, "")
	eng := newIncrementalStructureEngine(oldRelation)
	w := engineWriter{eng: eng}
	buckets := []StructureBucket{
		{
			Name: "A", Type: "component", Description: "·",
			CompileKwd: "graph", TemplateID: "tpl1", TemplateKind: "knowledge_graph",
			SourceDocIDs: []string{"docA"}, SourceChunkIDs: []string{"cA"},
			MentionByDoc: map[string]int{"docA": 1}, MentionCount: 1,
		},
		{
			Name: "B", Type: "component", Description: "B desc",
			CompileKwd: "graph", TemplateID: "tpl1", TemplateKind: "knowledge_graph",
			SourceDocIDs: []string{"docA"}, SourceChunkIDs: []string{"cA"},
			MentionByDoc: map[string]int{"docA": 1}, MentionCount: 1,
		},
		{
			Name: "A -> B", Type: "relation", FromEntity: "A", ToEntity: "B", RelationType: "part_of", Description: "fresh relation",
			CompileKwd: "graph", TemplateID: "tpl1", TemplateKind: "knowledge_graph",
			SourceDocIDs: []string{"docA"}, SourceChunkIDs: []string{"cA"},
		},
	}
	if err := w.WriteMergedStructure(context.Background(), "t1", kb, buckets, StructureMergeScope{AffectedDocs: map[string][]string{"docA": {"structure"}}}); err != nil {
		t.Fatalf("WriteMergedStructure: %v", err)
	}
	entities := engineDatasetRows(eng, "entity")
	if len(entities) != 1 || structureString(entities[0]["name_kwd"]) != "b" {
		t.Fatalf("expected only entity B, got %+v", entities)
	}
	if relations := engineDatasetRows(eng, "relation"); len(relations) != 0 {
		t.Fatalf("relation to dropped entity must not survive: %+v", relations)
	}
	for _, row := range eng.rows {
		if structureString(row["id"]) == structureString(oldRelation["id"]) {
			t.Fatalf("old relation row id %v was not retired", oldRelation["id"])
		}
	}
}

func TestWriteMergedStructureKeepsRelationToAliasEndpoint(t *testing.T) {
	kb := "kb1"
	eng := newIncrementalStructureEngine()
	w := engineWriter{eng: eng}
	buckets := []StructureBucket{
		{
			Name: "陕西省桃曲坡水库灌溉中心", Aliases: []string{"省桃曲坡水库灌溉中心"}, Type: "organization", Description: "灌溉中心 desc",
			CompileKwd: "graph", TemplateID: "tpl1", TemplateKind: "knowledge_graph",
			SourceDocIDs: []string{"docA"}, SourceChunkIDs: []string{"c1"},
			MentionByDoc: map[string]int{"docA": 1}, MentionCount: 1,
		},
		{
			Name: "桃曲坡水库", Type: "engineering_object", Description: "水库 desc",
			CompileKwd: "graph", TemplateID: "tpl1", TemplateKind: "knowledge_graph",
			SourceDocIDs: []string{"docA"}, SourceChunkIDs: []string{"c1"},
			MentionByDoc: map[string]int{"docA": 1}, MentionCount: 1,
		},
		{
			Name: "省桃曲坡水库灌溉中心 -> 桃曲坡水库", Type: "relation",
			FromEntity: "省桃曲坡水库灌溉中心", ToEntity: "桃曲坡水库", RelationType: "manages", Description: "中心管理水库",
			CompileKwd: "graph", TemplateID: "tpl1", TemplateKind: "knowledge_graph",
			SourceDocIDs: []string{"docA"}, SourceChunkIDs: []string{"c1"},
		},
	}
	if err := w.WriteMergedStructure(context.Background(), "t1", kb, buckets, StructureMergeScope{AffectedDocs: map[string][]string{"docA": {"structure"}}}); err != nil {
		t.Fatalf("WriteMergedStructure: %v", err)
	}
	if relations := engineDatasetRows(eng, "relation"); len(relations) != 1 {
		t.Fatalf("relation with alias endpoint must survive, got %+v", relations)
	}
}

func TestWriteMergedStructureKeepsRelationToUntouchedExistingEntity(t *testing.T) {
	kb := "kb1"
	entityA := datasetEntityRow(t, kb, "tpl1", "A", "component", "A desc", "graph", "knowledge_graph", []string{"docC"}, []string{"cC"}, map[string]int{"docC": 1})
	entityB := datasetEntityRow(t, kb, "tpl1", "B", "component", "B desc", "graph", "knowledge_graph", []string{"docC"}, []string{"cC"}, map[string]int{"docC": 1})
	eng := newIncrementalStructureEngine(entityA, entityB)
	w := engineWriter{eng: eng}
	buckets := []StructureBucket{{
		Name: "A -> B", Type: "relation", FromEntity: "A", ToEntity: "B", RelationType: "part_of", Description: "A to B",
		CompileKwd: "graph", TemplateID: "tpl1", TemplateKind: "knowledge_graph",
		SourceDocIDs: []string{"docA"}, SourceChunkIDs: []string{"cA"},
	}}
	if err := w.WriteMergedStructure(context.Background(), "t1", kb, buckets, StructureMergeScope{AffectedDocs: map[string][]string{"docA": {"structure"}}}); err != nil {
		t.Fatalf("WriteMergedStructure: %v", err)
	}
	if relations := engineDatasetRows(eng, "relation"); len(relations) != 1 {
		t.Fatalf("relation to untouched existing entities must survive: %+v", relations)
	}
	if entities := engineDatasetRows(eng, "entity"); len(entities) != 2 {
		t.Fatalf("untouched existing entities must remain: %+v", entities)
	}
}
