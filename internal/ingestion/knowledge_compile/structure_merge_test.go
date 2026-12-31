package knowledge_compile

import (
	"context"
	"strings"
	"testing"

	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
)

// fakeWriter is a Writer double that records the last WriteMergedStructure
// buckets so a test can assert the grouping behavior without an engine.
type fakeWriter struct {
	buckets               []StructureBucket
	scope                 StructureMergeScope
	writeMergedCalls      int
	projectWikiGraphCalls int
}

func (f *fakeWriter) WriteMerged(context.Context, string, string, []kccommon.Product) error {
	f.writeMergedCalls++
	return nil
}
func (f *fakeWriter) WriteMergedStructure(_ context.Context, _, _ string, buckets []StructureBucket, scope StructureMergeScope) error {
	f.buckets = buckets
	f.scope = scope
	return nil
}
func (f *fakeWriter) DeleteMergedForVariant(context.Context, string, string, []kccommon.Variant) error {
	return nil
}
func (f *fakeWriter) DeleteStructureForDocs(context.Context, string, string, []string) error {
	return nil
}
func (f *fakeWriter) DeleteMerged(context.Context, string, string) error { return nil }
func (f *fakeWriter) DeleteDocLevelForDocs(context.Context, string, string, []string) error {
	return nil
}
func (f *fakeWriter) StripMergedSources(context.Context, string, string, []string) error {
	return nil
}
func (f *fakeWriter) ProjectWikiGraph(context.Context, string, string) error {
	f.projectWikiGraphCalls++
	return nil
}
func (f *fakeWriter) DropWikiGraph(context.Context, string, string) error { return nil }
func (f *fakeWriter) removeMergedWikiLinksToPages(context.Context, string, string, []kccommon.Product) error {
	return nil
}

// TestMergeStructureDataset_GroupsByName covers G1: structure products are
// bucketed by name, descriptions folded, source ids unioned, and only
// scope_kwd="dataset" structure rows written.
func TestMergeStructureDataset_GroupsByName(t *testing.T) {
	c := &Consumer{writer: &fakeWriter{}}
	products := []kccommon.Product{
		{Variant: kccommon.VariantStructure, DocID: "d1",
			Content: "Engine desc A",
			Meta:    map[string]any{"name": "Engine", "entity_type": "component", "source_chunk_ids": []string{"c1"}}},
		{Variant: kccommon.VariantStructure, DocID: "d2",
			Content: "Engine desc B",
			Meta:    map[string]any{"name": "Engine", "entity_type": "component", "source_chunk_ids": []string{"c2"}}},
		// same name with a different type still belongs to the same graph node
		{Variant: kccommon.VariantStructure, DocID: "d3",
			Content: "Engine desc C",
			Meta:    map[string]any{"name": "Engine", "entity_type": "other", "source_chunk_ids": []string{"c3"}}},
		// non-structure product ignored
		{Variant: kccommon.VariantWiki, DocID: "d4", Content: "wiki page",
			Meta: map[string]any{"name": "Ignored", "kind": "page"}},
	}
	if err := c.mergeStructureDataset(context.Background(), "t1", "kb1", products, StructureMergeScope{}); err != nil {
		t.Fatalf("mergeStructureDataset: %v", err)
	}
	fw := c.writer.(*fakeWriter)
	if len(fw.buckets) != 1 {
		t.Fatalf("want 1 bucket (Engine), got %d", len(fw.buckets))
	}
	var engineBucket *StructureBucket
	for i := range fw.buckets {
		switch fw.buckets[i].Name {
		case "Engine":
			engineBucket = &fw.buckets[i]
		}
	}
	if engineBucket == nil {
		t.Fatalf("missing expected buckets: %+v", fw.buckets)
	}
	if engineBucket.Type != "component" {
		t.Errorf("Engine type = %q, want component", engineBucket.Type)
	}
	if !strings.Contains(engineBucket.Description, "Engine desc A") || !strings.Contains(engineBucket.Description, "Engine desc B") || !strings.Contains(engineBucket.Description, "Engine desc C") {
		t.Errorf("Engine descriptions not folded: %q", engineBucket.Description)
	}
	if len(engineBucket.SourceDocIDs) != 3 {
		t.Errorf("Engine source doc union = %v, want [d1 d2 d3]", engineBucket.SourceDocIDs)
	}
}

func TestMergeStructureDataset_IsolatesTemplates(t *testing.T) {
	c := &Consumer{writer: &fakeWriter{}}
	products := []kccommon.Product{
		{Variant: kccommon.VariantStructure, DocID: "d1", TemplateID: "tpl1", Kind: "knowledge_graph", Content: "first", Meta: map[string]any{"name": "Engine", "entity_type": "component", "compile_kwd": "hypergraph"}},
		{Variant: kccommon.VariantStructure, DocID: "d2", TemplateID: "tpl2", Kind: "knowledge_graph", Content: "second", Meta: map[string]any{"name": "engine", "entity_type": "system", "compile_kwd": "hypergraph"}},
	}
	if err := c.mergeStructureDataset(context.Background(), "t1", "kb1", products, StructureMergeScope{}); err != nil {
		t.Fatalf("mergeStructureDataset: %v", err)
	}
	buckets := c.writer.(*fakeWriter).buckets
	if len(buckets) != 2 {
		t.Fatalf("same-name entities from different templates must remain isolated: %+v", buckets)
	}
	seen := map[string]bool{}
	for _, bucket := range buckets {
		seen[bucket.TemplateID] = true
	}
	if !seen["tpl1"] || !seen["tpl2"] {
		t.Fatalf("template identities were lost: %+v", buckets)
	}
}

// TestMergeStructureDataset_RelationsNotDropped covers review issue 3: structure
// relation products (kind=relation with from/to, no name) must be folded into a
// dataset-level relation bucket instead of being silently dropped.
func TestMergeStructureDataset_RelationsNotDropped(t *testing.T) {
	c := &Consumer{writer: &fakeWriter{}}
	products := []kccommon.Product{
		{Variant: kccommon.VariantStructure, DocID: "d1", Content: "entity A",
			Meta: map[string]any{"kind": "entity", "name": "A"}},
		{Variant: kccommon.VariantStructure, DocID: "d1", Content: "entity B",
			Meta: map[string]any{"kind": "entity", "name": "B"}},
		{Variant: kccommon.VariantStructure, DocID: "d1", Content: "rel desc",
			Meta: map[string]any{"kind": "relation", "from": "A", "to": "B", "source_chunk_ids": []string{"c1"}}},
		{Variant: kccommon.VariantStructure, DocID: "d2", Content: "rel desc 2",
			Meta: map[string]any{"kind": "relation", "from": "A", "to": "B", "source_chunk_ids": []string{"c2"}}},
	}
	if err := c.mergeStructureDataset(context.Background(), "t1", "kb1", products, StructureMergeScope{}); err != nil {
		t.Fatalf("mergeStructureDataset: %v", err)
	}
	fw := c.writer.(*fakeWriter)
	if len(fw.buckets) != 3 {
		t.Fatalf("want 2 entity buckets and 1 relation bucket, got %d", len(fw.buckets))
	}
	var b *StructureBucket
	for i := range fw.buckets {
		if fw.buckets[i].Type == "relation" {
			b = &fw.buckets[i]
			break
		}
	}
	if b == nil {
		t.Fatalf("missing relation bucket: %+v", fw.buckets)
	}
	if b.Type != "relation" || b.FromEntity != "A" || b.ToEntity != "B" {
		t.Errorf("relation bucket = %+v, want Type=relation From=A To=B", b)
	}
	if len(b.SourceDocIDs) != 2 {
		t.Errorf("relation source doc union = %v, want [d1 d2]", b.SourceDocIDs)
	}
}

func TestMergeStructureDataset_GroundedRelationsRetained(t *testing.T) {
	c := &Consumer{writer: &fakeWriter{}}
	products := []kccommon.Product{
		{Variant: kccommon.VariantStructure, DocID: "d1", Content: `{"name":"A","type":"reservoir","confidence":"verified"}`,
			Meta: map[string]any{"kind": "entity", "name": "A", "confidence": "verified"}},
		{Variant: kccommon.VariantStructure, DocID: "d1", Content: `{"name":"B","type":"river","confidence":"verified"}`,
			Meta: map[string]any{"kind": "entity", "name": "B", "confidence": "verified"}},
		{Variant: kccommon.VariantStructure, DocID: "d1", Content: `{"from":"A","to":"B","type":"located_in","description":"A 位于 B","confidence":"grounded"}`,
			Meta: map[string]any{"kind": "relation", "from": "A", "to": "B", "relation_type": "located_in", "confidence": "grounded", "source_chunk_ids": []string{"c1"}}},
	}
	if err := c.mergeStructureDataset(context.Background(), "t1", "kb1", products, StructureMergeScope{}); err != nil {
		t.Fatalf("mergeStructureDataset: %v", err)
	}
	var relationBucket *StructureBucket
	for i := range c.writer.(*fakeWriter).buckets {
		if c.writer.(*fakeWriter).buckets[i].Type == "relation" {
			relationBucket = &c.writer.(*fakeWriter).buckets[i]
			break
		}
	}
	if relationBucket == nil {
		t.Fatalf("grounded relation was dropped from the dataset merge: %+v", c.writer.(*fakeWriter).buckets)
	}
	if relationBucket.Confidence != "grounded" {
		t.Fatalf("relation confidence = %q, want grounded", relationBucket.Confidence)
	}
	if relationBucket.Description != "A 位于 B" {
		t.Fatalf("relation description = %q, want preserved description", relationBucket.Description)
	}
}

func TestMergeStructureDataset_NormalizesRelationIdentity(t *testing.T) {
	c := &Consumer{writer: &fakeWriter{}}
	products := []kccommon.Product{
		{Variant: kccommon.VariantStructure, DocID: "d1", Content: "entity A",
			Meta: map[string]any{"kind": "entity", "name": "A"}},
		{Variant: kccommon.VariantStructure, DocID: "d1", Content: "entity B",
			Meta: map[string]any{"kind": "entity", "name": "B"}},
		{Variant: kccommon.VariantStructure, DocID: "d1", Content: "first",
			Meta: map[string]any{"kind": "relation", "from": " A  ", "to": " B ", "relation_type": " Related  ", "source_chunk_ids": []string{"c1"}}},
		{Variant: kccommon.VariantStructure, DocID: "d2", Content: "second",
			Meta: map[string]any{"kind": "relation", "from": "a", "to": "b", "relation_type": "related", "source_chunk_ids": []string{"c2"}}},
	}
	if err := c.mergeStructureDataset(context.Background(), "t1", "kb1", products, StructureMergeScope{}); err != nil {
		t.Fatalf("mergeStructureDataset: %v", err)
	}
	buckets := c.writer.(*fakeWriter).buckets
	if len(buckets) != 3 {
		t.Fatalf("normalized relation identity should produce two entity buckets and one relation bucket, got %d: %v", len(buckets), buckets)
	}
	var relationBucket *StructureBucket
	for i := range buckets {
		if buckets[i].Type == "relation" {
			relationBucket = &buckets[i]
			break
		}
	}
	if relationBucket == nil {
		t.Fatalf("missing relation bucket: %+v", buckets)
	}
	if got := len(relationBucket.SourceDocIDs); got != 2 {
		t.Fatalf("relation source docs = %v, want two docs", buckets[0].SourceDocIDs)
	}
}

// TestMergeStructureDataset_DescriptionIsPlainText covers the description bug:
// the product Content is the doc row's content_with_weight JSON, so the dataset
// row's folded description must be the plain-text "description" field, NOT the raw
// JSON object (which would leak the whole entity payload into the rendered graph).
func TestMergeStructureDataset_DescriptionIsPlainText(t *testing.T) {
	c := &Consumer{writer: &fakeWriter{}}
	products := []kccommon.Product{
		{Variant: kccommon.VariantStructure, DocID: "d1",
			Content: `{"category":"Person","description":"汉桓帝，禁锢善类","name":"桓帝","type":"entity"}`,
			Meta:    map[string]any{"name": "桓帝", "entity_type": "Person", "compile_kwd": "list", "source_chunk_ids": []string{"c1"}}},
	}
	if err := c.mergeStructureDataset(context.Background(), "t1", "kb1", products, StructureMergeScope{}); err != nil {
		t.Fatalf("mergeStructureDataset: %v", err)
	}
	fw := c.writer.(*fakeWriter)
	if len(fw.buckets) != 1 {
		t.Fatalf("want 1 bucket, got %d", len(fw.buckets))
	}
	got := fw.buckets[0].Description
	if got != "汉桓帝，禁锢善类" {
		t.Errorf("description = %q, want plain-text \"汉桓帝，禁锢善类\" (not the raw JSON payload)", got)
	}
	if strings.Contains(got, "{") || strings.Contains(got, "category") {
		t.Errorf("description leaked the JSON payload: %q", got)
	}
}

func TestMergeStructureDataset_DescriptionFallbacks(t *testing.T) {
	c := &Consumer{writer: &fakeWriter{}}
	products := []kccommon.Product{
		{Variant: kccommon.VariantMindmap, DocID: "d1",
			Content: `{"name":"Root","type":"mindmap"}`,
			Meta:    map[string]any{"kind": "entity", "name": "Root", "entity_type": "mindmap"}},
		{Variant: kccommon.VariantMindmap, DocID: "d1",
			Content: `{"name":"Child","type":"mindmap"}`,
			Meta:    map[string]any{"kind": "entity", "name": "Child", "entity_type": "mindmap"}},
		{Variant: kccommon.VariantMindmap, DocID: "d1",
			Content: `{"from":"Root","to":"Child","type":"related"}`,
			Meta:    map[string]any{"kind": "relation", "from": "Root", "to": "Child", "relation_type": "related"}},
	}
	if err := c.mergeStructureDataset(context.Background(), "t1", "kb1", products, StructureMergeScope{}); err != nil {
		t.Fatalf("mergeStructureDataset: %v", err)
	}
	fw := c.writer.(*fakeWriter)
	if len(fw.buckets) != 3 {
		t.Fatalf("want two entity and one relation bucket, got %d", len(fw.buckets))
	}
	for _, b := range fw.buckets {
		switch b.Type {
		case "mindmap":
			want := b.Name
			if b.Description != want {
				t.Errorf("entity %q fallback description = %q, want %q", b.Name, b.Description, want)
			}
		case "relation":
			if b.Description != "Root related Child" {
				t.Errorf("relation fallback description = %q, want %q", b.Description, "Root related Child")
			}
		default:
			t.Errorf("unexpected bucket: %+v", b)
		}
	}
}

// TestMergeStructureDataset_CompileKwdIsAutotypeNotTemplateKind covers the
// Dataset rows retain the producing compilation kind, independent of extraction shape.
func TestMergeStructureDataset_CompileKwdIsCanonicalKind(t *testing.T) {
	c := &Consumer{writer: &fakeWriter{}}
	products := []kccommon.Product{
		{Variant: kccommon.VariantStructure, DocID: "d1", Kind: "knowledge_graph", TemplateID: "tpl-graph",
			Content: "Engine desc",
			Meta:    map[string]any{"name": "Engine", "entity_type": "component", "compile_kwd": "hypergraph", "source_chunk_ids": []string{"c1"}}},
		{Variant: kccommon.VariantMindmap, DocID: "d2", Kind: "mind_map", TemplateID: "tpl-mindmap",
			Content: "Fuel desc",
			Meta:    map[string]any{"name": "Fuel", "entity_type": "substance", "compile_kwd": "mindmap", "source_chunk_ids": []string{"c2"}}},
	}
	if err := c.mergeStructureDataset(context.Background(), "t1", "kb1", products, StructureMergeScope{}); err != nil {
		t.Fatalf("mergeStructureDataset: %v", err)
	}
	fw := c.writer.(*fakeWriter)
	if len(fw.buckets) != 2 {
		t.Fatalf("want 2 buckets, got %d", len(fw.buckets))
	}
	for i := range fw.buckets {
		b := fw.buckets[i]
		switch b.Name {
		case "Engine":
			if b.CompileKwd != "graph" {
				t.Errorf("Engine compile_kwd = %q, want \"graph\"", b.CompileKwd)
			}
			if b.TemplateKind != "knowledge_graph" {
				t.Errorf("Engine TemplateKind = %q, want \"knowledge_graph\"", b.TemplateKind)
			}
			if b.TemplateID != "tpl-graph" {
				t.Errorf("Engine TemplateID = %q, want \"tpl-graph\"", b.TemplateID)
			}
		case "Fuel":
			if b.CompileKwd != "mind_map" {
				t.Errorf("Fuel compile_kwd = %q, want \"mind_map\"", b.CompileKwd)
			}
			if b.TemplateKind != "mind_map" {
				t.Errorf("Fuel TemplateKind = %q, want \"mind_map\"", b.TemplateKind)
			}
			if b.TemplateID != "tpl-mindmap" {
				t.Errorf("Fuel TemplateID = %q, want \"tpl-mindmap\"", b.TemplateID)
			}
		}
	}
}

// TestDatasetLevelStructureID_StableAndCaseInsensitive covers G1: the id is
// deterministic and case-insensitive on name so merges hit the same row.
func TestDatasetLevelStructureID_StableAndCaseInsensitive(t *testing.T) {
	a := datasetLevelStructureID("t1", "kb1", "tpl1", "Engine", "component", "timeline", "")
	b := datasetLevelStructureID("t1", "kb1", "tpl1", "engine", "component", "timeline", "")
	if a != b {
		t.Errorf("structure id should be case-insensitive on name: %q vs %q", a, b)
	}
	if a == datasetLevelStructureID("t1", "kb1", "tpl1", "Fuel", "component", "timeline", "") {
		t.Errorf("different names must yield different ids")
	}
	if a == datasetLevelStructureID("t1", "kb1", "tpl1", "Engine", "component", "mindmap", "") {
		t.Errorf("different compile kinds must yield different ids")
	}
	if a != datasetLevelStructureID("t1", "kb1", "tpl1", "Engine", "other", "timeline", "") {
		t.Errorf("entity type must not change the dataset-level identity")
	}
	if a == datasetLevelStructureID("t1", "kb1", "tpl2", "Engine", "component", "timeline", "") {
		t.Errorf("different templates must yield different ids")
	}
	if datasetLevelStructureID("t1", "kb1", "tpl1", "A -> B", "relation", "graph", "causes") ==
		datasetLevelStructureID("t1", "kb1", "tpl1", "A -> B", "relation", "graph", "contradicts") {
		t.Errorf("different relation types between the same endpoints must yield different ids")
	}
}

// TestKwdToVariant_MapsStructureSubKinds covers B1a: structure doc-level products
// stamp their inferred compile kind verbatim (hypergraph/list/set/
// page_index/...), and KwdToVariant must reverse-map each to VariantStructure so
// the reader does NOT drop them before the dataset-level merge / nav dispatch.
func TestKwdToVariant_MapsStructureSubKinds(t *testing.T) {
	for _, kwd := range []string{
		"hypergraph", "list", "set", "page_index",
		"session_essence", "session_graph", "knowledge_graph", "graph", "structure",
	} {
		v, err := KwdToVariant(kwd)
		if err != nil {
			t.Errorf("KwdToVariant(%q) unexpected error: %v", kwd, err)
			continue
		}
		if v != kccommon.VariantStructure {
			t.Errorf("KwdToVariant(%q) = %q, want structure", kwd, v)
		}
	}
}

// TestKwdToVariant_RejectsUnknown still hard-fails on a non-whitelisted kwd
// (O2a): a malformed or unknown compile_kwd is rejected, not silently folded.
func TestKwdToVariant_RejectsUnknown(t *testing.T) {
	for _, kwd := range []string{"garbage", "artifact_page", ""} {
		if _, err := KwdToVariant(kwd); err == nil {
			t.Errorf("KwdToVariant(%q) should error", kwd)
		}
	}
}

// TestProductFromChunkMap_RestoresStructureTreeKind covers the second-round fix:
// the reader must restore Meta["kind"] for structure (from knowledge_graph_kwd)
// and tree (from raptor_kwd) products so the dataset-nav dispatch (B2) can pick
// the graph/root summary instead of skipping them.
func TestProductFromChunkMap_RestoresStructureTreeKind(t *testing.T) {
	// structure graph product: compile_kwd is the inferred sub-kind "list",
	// kind is stored in knowledge_graph_kwd.
	structRow := map[string]interface{}{
		"id":                            "s1",
		"doc_id":                        "d1",
		"compile_kwd":                   "list",
		"content_with_weight":           `{"entities":[]}`,
		"knowledge_graph_kwd":           "graph",
		"name_kwd":                      "engine",
		"source_chunk_ids":              []interface{}{"c1"},
		"source_doc_ids":                []interface{}{"d1"},
		"compilation_template_kind_kwd": "list",
	}
	sp, ok := productFromChunkMap(structRow, "t1", kccommon.VariantStructure)
	if !ok {
		t.Fatal("structure row should reconstruct")
	}
	if kind, _ := sp.Meta["kind"].(string); kind != "graph" {
		t.Errorf("structure Meta.kind = %q, want graph (so nav dispatch can pick it)", kind)
	}
	// Round-trip: the raw compile_kwd (autotype) must be preserved in Meta so the
	// dataset merge stamps the SAME value on the dataset row as the doc row.
	if ckwd, _ := sp.Meta["compile_kwd"].(string); ckwd != "list" {
		t.Errorf("structure Meta.compile_kwd = %q, want autotype \"list\" (not \"structure\")", ckwd)
	}

	// tree root product: kind stored in raptor_kwd.
	treeRow := map[string]interface{}{
		"id":                            "t1",
		"doc_id":                        "d1",
		"compile_kwd":                   "tree",
		"content_with_weight":           "overall summary",
		"raptor_kwd":                    "root",
		"source_chunk_ids":              []interface{}{"c1"},
		"source_doc_ids":                []interface{}{"d1"},
		"compilation_template_kind_kwd": "tree",
	}
	tp, ok := productFromChunkMap(treeRow, "t1", kccommon.VariantTree)
	if !ok {
		t.Fatal("tree row should reconstruct")
	}
	if kind, _ := tp.Meta["kind"].(string); kind != "root" {
		t.Errorf("tree Meta.kind = %q, want root (so nav dispatch can pick it)", kind)
	}
}

func TestProductFromChunkMap_PreservesStructurePayloadFieldsThroughMerge(t *testing.T) {
	rows := []map[string]interface{}{
		{
			"id": "entity-acme", "doc_id": "d1", "compile_kwd": "knowledge_graph",
			"content_with_weight": `{"name":" Acme Corp ","type":"organization","description":"Supplier"}`,
			"knowledge_graph_kwd": "graph", "type_kwd": "entity", "name_kwd": "acme corp",
		},
		{
			"id": "entity-beta", "doc_id": "d1", "compile_kwd": "knowledge_graph",
			"content_with_weight": `{"text":"Beta Ltd","type":"organization","description":"Vendor"}`,
			"knowledge_graph_kwd": "graph", "type_kwd": "entity", "name_kwd": "beta ltd",
		},
		{
			"id": "relation-supplies", "doc_id": "d1", "compile_kwd": "knowledge_graph",
			"content_with_weight": `{"from":"Acme Corp","to":"Beta Ltd","type":"supplies","description":"supply"}`,
			"knowledge_graph_kwd": "graph", "type_kwd": "relation",
			"from_entity_kwd": " ACME CORP ", "to_entity_kwd": "BETA LTD ",
		},
		{
			"id": "relation-owns", "doc_id": "d1", "compile_kwd": "knowledge_graph",
			"content_with_weight": `{"from":"Acme Corp","to":"Beta Ltd","type":"owns","description":"ownership"}`,
			"knowledge_graph_kwd": "graph", "type_kwd": "relation",
			"from_entity_kwd": " ACME CORP ", "to_entity_kwd": "BETA LTD ",
		},
	}
	products := make([]kccommon.Product, 0, len(rows))
	for _, row := range rows {
		product, ok := productFromChunkMap(row, "t1", kccommon.VariantStructure)
		if !ok {
			t.Fatalf("row %q should reconstruct", row["id"])
		}
		products = append(products, product)
	}

	c := &Consumer{writer: &fakeWriter{}}
	if err := c.mergeStructureDataset(context.Background(), "t1", "kb1", products, StructureMergeScope{}); err != nil {
		t.Fatalf("mergeStructureDataset: %v", err)
	}
	buckets := c.writer.(*fakeWriter).buckets
	if len(buckets) != 4 {
		t.Fatalf("want 2 entities and 2 typed relations, got %d: %+v", len(buckets), buckets)
	}
	entities := map[string]bool{}
	relations := map[string]bool{}
	for _, bucket := range buckets {
		if bucket.Type == "relation" {
			relations[bucket.RelationType] = true
			if bucket.FromEntity != "Acme Corp" || bucket.ToEntity != "Beta Ltd" {
				t.Errorf("relation endpoints = %q -> %q, want trimmed entity spellings", bucket.FromEntity, bucket.ToEntity)
			}
			continue
		}
		entities[bucket.Name] = true
	}
	if !entities["Acme Corp"] || !entities["Beta Ltd"] {
		t.Errorf("entity display names = %v, want extracted spelling", entities)
	}
	if !relations["supplies"] || !relations["owns"] {
		t.Errorf("relation types = %v, want supplies and owns", relations)
	}
}

func TestMergeStructureDataset_UnionsAliasesAndRedirectsRelations(t *testing.T) {
	c := &Consumer{writer: &fakeWriter{}}
	products := []kccommon.Product{
		{Variant: kccommon.VariantStructure, DocID: "d1",
			Content: `{"name":"桃曲坡水库灌溉中心","type":"organization","description":"中心简介","aliases":["中心","灌溉中心"]}`,
			Meta:    map[string]any{"kind": "entity", "name": "桃曲坡水库灌溉中心", "entity_type": "organization"}},
		{Variant: kccommon.VariantStructure, DocID: "d2",
			Content: `{"name":"陕西省桃曲坡水库灌溉中心","type":"organization","description":"全称简介"}`,
			Meta:    map[string]any{"kind": "entity", "name": "陕西省桃曲坡水库灌溉中心", "entity_type": "organization"}},
		{Variant: kccommon.VariantStructure, DocID: "d1",
			Content: `{"name":"枢纽站","type":"organization","description":"管理机构","aliases":["枢纽管理站"]}`,
			Meta:    map[string]any{"kind": "entity", "name": "枢纽站", "entity_type": "organization"}},
		{Variant: kccommon.VariantStructure, DocID: "d1",
			Content: `{"from":"灌溉中心","to":"枢纽站","type":"manages","description":"负责管理"}`,
			Meta:    map[string]any{"kind": "relation", "from": "灌溉中心", "to": "枢纽站", "relation_type": "manages"}},
		{Variant: kccommon.VariantStructure, DocID: "d2",
			Content: `{"from":"陕西省桃曲坡水库灌溉中心","to":"桃曲坡水库枢纽管理站","type":"manages","description":"负责管理枢纽"}`,
			Meta:    map[string]any{"kind": "relation", "from": "陕西省桃曲坡水库灌溉中心", "to": "桃曲坡水库枢纽管理站", "relation_type": "manages"}},
	}
	if err := c.mergeStructureDataset(context.Background(), "t1", "kb1", products, StructureMergeScope{}); err != nil {
		t.Fatalf("mergeStructureDataset: %v", err)
	}
	buckets := c.writer.(*fakeWriter).buckets
	var center, hub, relation *StructureBucket
	for i := range buckets {
		switch {
		case buckets[i].Type == "relation":
			relation = &buckets[i]
		case buckets[i].Name == "陕西省桃曲坡水库灌溉中心":
			center = &buckets[i]
		case buckets[i].Name == "桃曲坡水库枢纽管理站":
			hub = &buckets[i]
		}
	}
	if center == nil || hub == nil || relation == nil {
		t.Fatalf("expected aligned entity+relation buckets, got %+v", buckets)
	}
	if !containsString(center.Aliases, "桃曲坡水库灌溉中心") || !containsString(center.Aliases, "灌溉中心") {
		t.Fatalf("center aliases not preserved: %v", center.Aliases)
	}
	if !containsString(hub.Aliases, "枢纽站") {
		t.Fatalf("hub aliases not preserved: %v", hub.Aliases)
	}
	if relation.FromEntity != "陕西省桃曲坡水库灌溉中心" || relation.ToEntity != "桃曲坡水库枢纽管理站" {
		t.Fatalf("relation endpoints = %s -> %s", relation.FromEntity, relation.ToEntity)
	}
	if len(relation.SourceDocIDs) != 2 {
		t.Fatalf("relation docs not merged: %v", relation.SourceDocIDs)
	}
	if !containsString(relation.OriginalFromEntities, "灌溉中心") || !containsString(relation.OriginalToEntities, "枢纽站") {
		t.Fatalf("original relation endpoints not recorded: from=%v to=%v", relation.OriginalFromEntities, relation.OriginalToEntities)
	}
}

func TestMergeStructureDataset_DoesNotMergeDistinctPersonNames(t *testing.T) {
	c := &Consumer{writer: &fakeWriter{}}
	products := []kccommon.Product{
		{Variant: kccommon.VariantStructure, DocID: "d1", Content: "a1", Meta: map[string]any{"kind": "entity", "name": "王伟", "entity_type": "person"}},
		{Variant: kccommon.VariantStructure, DocID: "d2", Content: "a2", Meta: map[string]any{"kind": "entity", "name": "王伟东", "entity_type": "person"}},
		{Variant: kccommon.VariantStructure, DocID: "d1", Content: "b1", Meta: map[string]any{"kind": "entity", "name": "张伟民", "entity_type": "person"}},
		{Variant: kccommon.VariantStructure, DocID: "d2", Content: "b2", Meta: map[string]any{"kind": "entity", "name": "张伟明", "entity_type": "person"}},
	}
	if err := c.mergeStructureDataset(context.Background(), "t1", "kb1", products, StructureMergeScope{}); err != nil {
		t.Fatalf("mergeStructureDataset: %v", err)
	}
	buckets := c.writer.(*fakeWriter).buckets
	names := map[string]bool{}
	for _, b := range buckets {
		names[b.Name] = true
	}
	for _, want := range []string{"王伟", "王伟东", "张伟民", "张伟明"} {
		if !names[want] {
			t.Fatalf("distinct person %q was merged away: %+v", want, names)
		}
	}
	if len(buckets) != 4 {
		t.Fatalf("person buckets = %d, want 4 distinct people: %+v", len(buckets), buckets)
	}
}

func TestMergeStructureDataset_GenericAliasDoesNotCollapseEntities(t *testing.T) {
	c := &Consumer{writer: &fakeWriter{}}
	products := []kccommon.Product{
		{Variant: kccommon.VariantStructure, DocID: "d1",
			Content: `{"name":"甲中心","type":"organization","description":"甲","aliases":["中心"]}`,
			Meta:    map[string]any{"kind": "entity", "name": "甲中心", "entity_type": "organization"}},
		{Variant: kccommon.VariantStructure, DocID: "d1",
			Content: `{"name":"乙中心","type":"organization","description":"乙","aliases":["中心"]}`,
			Meta:    map[string]any{"kind": "entity", "name": "乙中心", "entity_type": "organization"}},
		{Variant: kccommon.VariantStructure, DocID: "d1",
			Content: `{"name":"中心","type":"organization","description":"泛称中心"}`,
			Meta:    map[string]any{"kind": "entity", "name": "中心", "entity_type": "organization"}},
	}
	if err := c.mergeStructureDataset(context.Background(), "t1", "kb1", products, StructureMergeScope{}); err != nil {
		t.Fatalf("mergeStructureDataset: %v", err)
	}
	buckets := c.writer.(*fakeWriter).buckets
	names := map[string]bool{}
	for _, b := range buckets {
		names[b.Name] = true
	}
	for _, want := range []string{"甲中心", "乙中心", "中心"} {
		if !names[want] {
			t.Fatalf("generic alias collapsed entity %q: %+v", want, names)
		}
	}
}

func TestStructureAliasResolverSkipsCompoundActions(t *testing.T) {
	products := []kccommon.Product{
		{Variant: kccommon.VariantStructure, TemplateID: "tpl1",
			Content: `{"name":"全开低放水洞并逐步开启溢洪道闸门泄洪","type":"response","aliases":["开闸泄洪"]}`,
			Meta:    map[string]any{"kind": "entity", "name": "全开低放水洞并逐步开启溢洪道闸门泄洪", "entity_type": "response"}},
		{Variant: kccommon.VariantStructure, TemplateID: "tpl1",
			Content: `{"name":"开闸泄洪","type":"response"}`,
			Meta:    map[string]any{"kind": "entity", "name": "开闸泄洪", "entity_type": "response"}},
	}
	resolver := buildStructureAliasResolver(products, func(string) NormalizationConfig {
		return NormalizationConfig{DropCompoundActions: true}
	})
	group := structureAliasGroup{template: "tpl1", ckwd: compileKwdForVariant(kccommon.VariantStructure)}
	if got := resolver.canonicalName(group, "开闸泄洪"); got != "开闸泄洪" {
		t.Fatalf("compound action leaked into resolver: canonical = %q", got)
	}
}

func TestMergeStructureDataset_PersonWhitespaceAndTypoCanonicalization(t *testing.T) {
	c := &Consumer{writer: &fakeWriter{}}
	products := []kccommon.Product{
		{Variant: kccommon.VariantStructure, DocID: "d1", Content: "t1", Meta: map[string]any{"kind": "entity", "name": "田 荣", "entity_type": "person"}},
		{Variant: kccommon.VariantStructure, DocID: "d2", Content: "t2", Meta: map[string]any{"kind": "entity", "name": "田荣", "entity_type": "person"}},
		{Variant: kccommon.VariantStructure, DocID: "d1", Content: "y1", Meta: map[string]any{"kind": "entity", "name": "叶绥鹏", "entity_type": "person"}},
		{Variant: kccommon.VariantStructure, DocID: "d2", Content: "y2", Meta: map[string]any{"kind": "entity", "name": "叶绥鹏", "entity_type": "person"}},
		{Variant: kccommon.VariantStructure, DocID: "d1", Content: "y3", Meta: map[string]any{"kind": "entity", "name": "绥鹏", "entity_type": "person"}},
		{Variant: kccommon.VariantStructure, DocID: "d1", Content: "d1", Meta: map[string]any{"kind": "entity", "name": "党焕宁", "entity_type": "person"}},
		{Variant: kccommon.VariantStructure, DocID: "d2", Content: "d2", Meta: map[string]any{"kind": "entity", "name": "政党焕", "entity_type": "person"}},
	}
	if err := c.mergeStructureDataset(context.Background(), "t1", "kb1", products, StructureMergeScope{}); err != nil {
		t.Fatalf("mergeStructureDataset: %v", err)
	}
	buckets := c.writer.(*fakeWriter).buckets
	names := map[string]bool{}
	for _, b := range buckets {
		names[b.Name] = true
	}
	if len(buckets) != 3 || !names["田荣"] || !names["叶绥鹏"] || !names["党焕宁"] {
		t.Fatalf("person buckets = %+v, want 田荣/叶绥鹏/党焕宁", buckets)
	}
	for _, b := range buckets {
		switch b.Name {
		case "田荣":
			if !containsString(b.OriginalNames, "田 荣") {
				t.Fatalf("spaced name not recorded as original: %v", b.OriginalNames)
			}
		case "叶绥鹏":
			if !containsString(b.Aliases, "绥鹏") {
				t.Fatalf("typo alias not retained: %v", b.Aliases)
			}
		case "党焕宁":
			if !containsString(b.Aliases, "政党焕") {
				t.Fatalf("alignment typo alias not retained: %v", b.Aliases)
			}
		}
	}
}

func TestStructureAliasResolverRejectsExcludedAlias(t *testing.T) {
	products := []kccommon.Product{
		{Variant: kccommon.VariantStructure, TemplateID: "tpl1",
			Content: `{"name":"耀州区防汛抗旱指挥部","type":"organization","aliases":["区防汛办"]}`,
			Meta:    map[string]any{"kind": "entity", "name": "耀州区防汛抗旱指挥部", "entity_type": "organization"}},
		{Variant: kccommon.VariantStructure, TemplateID: "tpl1",
			Content: `{"name":"区防汛办","type":"organization"}`,
			Meta:    map[string]any{"kind": "entity", "name": "区防汛办", "entity_type": "organization"}},
	}
	resolver := buildStructureAliasResolver(products, func(string) NormalizationConfig { return NormalizationConfig{} })
	group := structureAliasGroup{template: "tpl1", ckwd: compileKwdForVariant(kccommon.VariantStructure)}
	if got := resolver.canonicalName(group, "区防汛办"); got != "区防汛办" {
		t.Fatalf("excluded alias merged entities: canonicalName(区防汛办) = %q", got)
	}
	if got := resolver.canonicalName(group, "耀州区防汛抗旱指挥部"); got != "耀州区防汛抗旱指挥部" {
		t.Fatalf("canonicalName(耀州区防汛抗旱指挥部) = %q", got)
	}
}
