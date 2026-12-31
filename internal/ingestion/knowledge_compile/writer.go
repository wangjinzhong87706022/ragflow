//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.

package knowledge_compile

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/cespare/xxhash/v2"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/tokenizer"
)

// Writer persists dataset-level merged products and removes them on document
// deletion (§11.7).
type Writer interface {
	// WriteMerged upserts the dataset-level merged products (available_int=1).
	WriteMerged(ctx context.Context, tenant, kb string, products []kccommon.Product) error
	// DeleteDocLevelForDocs drops every per-document (doc-level, available_int=0)
	// product of the deleted docs in a single DocEngine call. Dataset-level
	// merged rows are not targeted because their doc_id equals the kb, never a
	// deleted source doc id.
	DeleteDocLevelForDocs(ctx context.Context, tenant, kb string, deletedDocIDs []string) error
	// StripMergedSources removes deletedDocIDs from the source_doc_ids array of
	// every dataset-level (available_int=1) product for the dataset. It searches the
	// merged set once, rewrites the source array of every non-empty survivor in a
	// single update pass, and deletes (in one call) any product whose array
	// became empty.
	StripMergedSources(ctx context.Context, tenant, kb string, deletedDocIDs []string) error
	// ProjectWikiGraph reads every merged wiki_page product for the dataset and
	// re-materializes the wiki page graph (entities + relations) as
	// wiki_entity / wiki_relation compiled rows. It is a delete-then-insert
	// replacement: the DocEngine has no cross-delete/insert transaction boundary,
	// so the graph is rebuilt from a consistent read and the old graph is dropped
	// first. The graph is reconstructible, so the lack of atomicity is accepted.
	ProjectWikiGraph(ctx context.Context, tenant, kb string) error
	// DropWikiGraph deletes every wiki_entity / wiki_relation row for the dataset.
	DropWikiGraph(ctx context.Context, tenant, kb string) error
	// WriteMergedStructure reconciles the dataset-level structure rows
	// (scope_kwd="dataset") touched by the batch. New buckets are merged with
	// other source documents' current document-level rows; contributions of the
	// affected documents/variants that the new subgraph no longer supports are
	// retracted (G1/G4).
	WriteMergedStructure(ctx context.Context, tenant, kb string, buckets []StructureBucket, scope StructureMergeScope) error
	// DeleteStructureForDocs removes dataset-level structure rows (scope_kwd=
	// "dataset", compile_kwd="structure") that reference a deleted doc and no
	// longer have any remaining source doc (G3 ghost cleanup). Rows that still
	// have other source docs are kept; their source_doc_ids are NOT stripped here
	// (StripMergedSources handles the union-preserving edit).
	DeleteStructureForDocs(ctx context.Context, tenant, kb string, deletedDocIDs []string) error
	// DeleteMergedForVariant removes the dataset-level merged rows for a KB whose
	// compile type is in variants (B4): structure (scope_kwd="dataset"),
	// wiki (compile_kwd wiki_page/wiki_section), and nav (compile_kwd
	// dataset_nav) as applicable. A full rebuild clears every variant the
	// consumer manages (B1b: fixed full-set, empty set also clears all) so
	// removed-template ghosts cannot survive.
	DeleteMergedForVariant(ctx context.Context, tenant, kb string, variants []kccommon.Variant) error
	// DeleteMerged removes the dataset-level merged rows for a KB so an
	// incremental build can start from a clean slate. The structural filter
	// deletes only rows produced by the dataset-level merge — kb_id == kb AND
	// available_int == 1 AND compile_kwd is a wiki variant (wiki_page/
	// wiki_section). Per-document rows (doc_id == doc, available_int == 0) and
	// rows for other tenants / variants are untouched. The match_kwd guard is the
	// in-memory safety net; the structural filter is the source of truth.
	DeleteMerged(ctx context.Context, tenant, kb string) error
}

// StructureBucket is one dataset-level structure merge unit (G1/G4): a group of
// a structure entity (Name/Type) OR a relation (FromEntity/ToEntity) with its
// folded descriptions and the union of source docs/chunks. It is written as a
// scope_kwd="dataset" row. Relations carry FromEntity/ToEntity instead of Name.
type StructureBucket struct {
	Name           string
	Type           string
	Description    string   // folded entity descriptions
	Aliases        []string // entity surface forms preserved across the merge
	SourceDocIDs   []string // union of source doc ids
	SourceChunkIDs []string // union of source chunk ids
	Vector         []float32
	VecCount       int    // number of vectors folded into Vector (for true mean)
	FromEntity     string // relation only
	ToEntity       string // relation only
	// CompileKwd is the canonical knowledge compilation kind for this bucket.
	CompileKwd string
	// TemplateID is the compilation template id (compilation_template_ids[0]) that
	// produced this bucket. Stamped on the dataset row so read/delete paths can
	// filter per template (mirror get_dataset_structure)
	TemplateID string
	// TemplateKind identifies the producing template and determines CompileKwd.
	TemplateKind string
	// RelationType is the relation type ( default "related"), persisted as
	// relation_type_kwd and part of the relation bucket/ID identity.
	RelationType string
	// MentionCount is the entity mention count (mention_count_int); 0 when unset.
	MentionCount int
	// MentionByDoc records each source document's contribution so a dataset
	// re-merge can recompute MentionCount idempotently instead of accumulating
	// once per merge pass.
	MentionByDoc map[string]int
	// OriginalNames carries pre-normalization entity names / relation endpoints.
	// The dataset merger uses them to retire stale rows whose identity changed
	// after canonicalization (otherwise those rows would survive forever).
	OriginalNames []string
	// OriginalFromEntities / OriginalToEntities carry every pre-canonical
	// endpoint spelling seen for a relation bucket, so a stored row using an
	// older endpoint alias can be matched and retired deterministically.
	OriginalFromEntities []string
	OriginalToEntities   []string
	// OriginalRelationTypes records predicates replaced at merge time so the
	// superseded dataset rows can be retired (identity includes the predicate).
	OriginalRelationTypes []string
	// Confidence is the strongest grounding level seen across the products
	// folded into this bucket: verified beats grounded.
	Confidence string
	// CreateTime / CreateTimestamp preserve the original creation timestamp of
	// an existing dataset row across merges; empty/zero means this is the first
	// write and WriteMergedStructure stamps now.
	CreateTime      string
	CreateTimestamp float64
}

// StructureMergeScope identifies the documents whose previous dataset-level
// structure contribution is being replaced, and which variants were rebuilt.
// An empty variant list means every structure/mindmap variant of the document
// is in scope; an empty AffectedDocs map leaves unrelated rows untouched.
type StructureMergeScope struct {
	AffectedDocs map[string][]string
}

// engineWriter persists dataset-level merged products through the injected
// DocEngine (§11.7). The engine is wired by the server assembly point (see
// WithDocEngine); the storage schema lives behind the engine abstraction
// rather than in this package. A writer without an engine fails fast instead
// of silently reporting successful writes.
type engineWriter struct {
	eng engine.DocEngine
	db  *gorm.DB
	// pageVersionRecorder is the edition's wiki page history recorder. Nil lets
	// versionRecorder() ask the build; tests may inject a fake.
	pageVersionRecorder pageVersionRecorder
	// artifactVersionRecorder and artifactRemovalRecorder keep the history of the
	// dataset-level compiled rows a merge writes and retracts. Nil falls back to
	// the build's recorders (see artifact_version.go); tests may inject fakes.
	artifactVersionRecorder ArtifactVersionRecorder
	artifactRemovalRecorder ArtifactRemovalRecorder
	// resolveLanguage returns the dataset language the dataset-level rows are
	// tokenized with; nil reads it from the dataset row via db, defaulting to
	// English when db is nil.
	resolveLanguage func(ctx context.Context, datasetID string) (string, error)
}

// datasetTokenizer returns a tokenizer in kb's language. Dataset-level rows
// share the dataset's chunk table with the parsed chunks and are retrieved by
// the same queries, so they tokenize like them.
func (w engineWriter) datasetTokenizer(ctx context.Context, kb string) (tokenizer.Tokenizer, error) {
	resolveLanguage := w.resolveLanguage
	if resolveLanguage == nil {
		resolveLanguage = func(ctx context.Context, datasetID string) (string, error) {
			return datasetLanguageByID(ctx, w.db, datasetID)
		}
	}
	language, err := resolveLanguage(ctx, kb)
	if err != nil {
		return tokenizer.Tokenizer{}, fmt.Errorf("resolve dataset language: %w", err)
	}
	return tokenizer.New(language), nil
}

func (w engineWriter) DeleteMergedWikiPages(ctx context.Context, tenant, kb string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	if w.eng == nil {
		return errEngineNotConfigured
	}
	eng := w.eng
	baseName := fmt.Sprintf("ragflow_%s", tenant)
	// The pages are named before they go: a delete leaves nothing behind to say
	// which page it was. The enterprise page history records them first; the
	// community build has no recorder and skips this.
	if recorder := w.versionRecorder(); recorder != nil {
		recorder.RecordRemovals(ctx, tenant, kb, ids, pageRemovalByCompilation)
	}
	_, err := eng.DeleteChunks(ctx, map[string]interface{}{
		"id": ids, "kb_id": kb, "available_int": 1, "scope_kwd": "dataset", "type_kwd": compileKwdWikiPage,
	}, baseName, kb)
	return err
}

var wikiMarkdownLink = regexp.MustCompile(`\[([^\]]+)\]\(([^)]+)\)`)

// removeMergedWikiLinksToPages turns links to deleted dataset pages into plain
// text and removes the corresponding graph metadata from the surviving pages.
func (w engineWriter) removeMergedWikiLinksToPages(ctx context.Context, tenant, kb string, pages []kccommon.Product) error {
	if w.eng == nil {
		return errEngineNotConfigured
	}
	if len(pages) == 0 {
		return nil
	}
	deleted := make(map[string]struct{}, len(pages))
	for _, page := range pages {
		slug := strings.TrimSpace(kccommon.MetaString(page.Meta, "slug"))
		if slug != "" {
			slug = normalizeWikiLinkSlug(slug)
			deleted[slug] = struct{}{}
			if lastSlash := strings.LastIndexByte(slug, '/'); lastSlash >= 0 {
				deleted[slug[lastSlash+1:]] = struct{}{}
			}
		}
	}
	if len(deleted) == 0 {
		return nil
	}

	baseName := fmt.Sprintf("ragflow_%s", tenant)
	targets := make([]string, 0, len(deleted))
	for slug := range deleted {
		targets = append(targets, slug)
	}
	sort.Strings(targets)
	for _, field := range []string{"outlinks_kwd", "related_kb_pages_kwd"} {
		for {
			result, err := w.eng.Search(ctx, &types.SearchRequest{
				IndexNames: []string{baseName},
				KbIDs:      []string{kb},
				Filter: map[string]interface{}{
					"type_kwd":      compileKwdWikiPage,
					"available_int": 1,
					"kb_id":         kb,
					field:           targets,
				},
				SelectFields: []string{
					"id", "slug_kwd", "title_kwd", "entity_type_kwd", "topic_kwd", "summary_with_weight",
					"entity_names_kwd", "source_doc_ids", "source_chunk_ids", "content_with_weight",
					"outlinks_kwd", "related_kb_pages_kwd",
				},
				Limit: 1000,
			})
			if err != nil {
				return err
			}
			if result == nil || len(result.Chunks) == 0 {
				break
			}
			for _, row := range result.Chunks {
				id := kccommon.MetaString(row, "id")
				if id == "" {
					return fmt.Errorf("remove links to deleted Wiki page: matching row has no id")
				}
				update := make(map[string]interface{})
				if content := kccommon.MetaString(row, "content_with_weight"); content != "" {
					if rewritten := unlinkWikiMarkdown(content, kb, deleted); rewritten != content {
						update["content_with_weight"] = rewritten
					}
				}
				for _, linkField := range []string{"outlinks_kwd", "related_kb_pages_kwd"} {
					links := kccommon.MetaStringSlice(row, linkField)
					filtered := make([]string, 0, len(links))
					for _, link := range links {
						if _, isDeleted := deleted[normalizeWikiLinkSlug(link)]; !isDeleted {
							filtered = append(filtered, link)
						}
					}
					if len(filtered) != len(links) {
						update[linkField] = filtered
					}
				}
				if len(update) == 0 {
					return fmt.Errorf("remove links to deleted Wiki page: search matched %s but found no matching link", id)
				}
				if err := w.eng.UpdateChunks(ctx, map[string]interface{}{"id": id, "kb_id": kb}, update, baseName, kb); err != nil {
					return fmt.Errorf("remove links to deleted Wiki page from %s: %w", id, err)
				}
				if recorder := w.versionRecorder(); recorder != nil {
					oldContent := kccommon.MetaString(row, "content_with_weight")
					newContent, _ := update["content_with_weight"].(string)
					if newContent == "" {
						newContent = oldContent
					}
					page := kccommon.Product{
						ID: id, DocID: kb, TenantID: tenant, Variant: kccommon.VariantWiki, Merged: true,
						Content: newContent,
						Meta: map[string]any{
							"kind":             "page",
							"slug":             kccommon.MetaString(row, "slug_kwd"),
							"title":            kccommon.MetaString(row, "title_kwd"),
							"page_type":        types.WikiPageCategory(row),
							"topic":            kccommon.MetaString(row, "topic_kwd"),
							"summary":          kccommon.MetaString(row, "summary_with_weight"),
							"entity_names":     kccommon.MetaStringSlice(row, "entity_names_kwd"),
							"source_doc_ids":   kccommon.MetaStringSlice(row, "source_doc_ids"),
							"source_chunk_ids": kccommon.MetaStringSlice(row, "source_chunk_ids"),
							"outlinks":         updateOrExisting(update, row, "outlinks_kwd"),
							"related_kb_pages": updateOrExisting(update, row, "related_kb_pages_kwd"),
						},
					}
					recorder.RecordGenerated(ctx, kb, []kccommon.Product{page}, map[string]string{id: oldContent})
				}
			}
		}
	}
	return nil
}

func updateOrExisting(update map[string]interface{}, row map[string]any, field string) any {
	if value, exists := update[field]; exists {
		return value
	}
	return row[field]
}

func unlinkWikiMarkdown(content, kb string, deleted map[string]struct{}) string {
	return wikiMarkdownLink.ReplaceAllStringFunc(content, func(match string) string {
		parts := wikiMarkdownLink.FindStringSubmatch(match)
		if len(parts) != 3 {
			return match
		}
		target := wikiArtifactTarget(parts[2], kb)
		if _, isDeleted := deleted[target]; isDeleted {
			return parts[1]
		}
		return match
	})
}

func wikiArtifactTarget(href, kb string) string {
	parsed, err := url.Parse(href)
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(parsed.EscapedPath(), "/"), "/")
	if len(parts) < 4 || parts[0] != "artifact" || parts[1] != kb {
		return ""
	}
	target, err := url.PathUnescape(strings.Join(parts[2:], "/"))
	if err != nil {
		return ""
	}
	return normalizeWikiLinkSlug(target)
}

func normalizeWikiLinkSlug(slug string) string {
	slug = strings.Trim(strings.TrimSpace(slug), "/")
	slug = strings.ReplaceAll(slug, "_", "-")
	return strings.ToLower(slug)
}

// Comments put on the commits that record a page leaving the dataset. They are
// what tells a removal apart from an edit in the page history.
const (
	pageRemovalByCompilation = "Removed by artifact compilation"
	pageRemovalByDocDelete   = "Removed because its source document was deleted"
)

// datasetStructureSupported reports whether the running doc engine can filter
// the dataset-structure fields (type_kwd + scope_kwd + raw
// compile_kwd) this feature writes/deletes. Infinity, Elasticsearch, and
// OpenSearch support them today; OceanBase/SeekDB/SereneDB have explicit schemas that lack
// these filter keys and would reject the query or silently drop unknown fields.
// The guard is checked at every dataset-structure write/delete/rebuild entry so
// those engines never leave partial state or hit an unknown-filter error (plan §5).
// It reads the engine injected via engineWriter.eng rather than the process
// global, so the dependency is explicit.
func (w engineWriter) datasetStructureSupported() bool {
	if w.eng == nil {
		// Engine not initialized (unit tests inject a fake engine directly via
		// engineWriter.eng). The guard is only meaningful against a real engine
		// type, so an empty type is treated as supported.
		return true
	}
	switch w.eng.GetType() {
	case "infinity", "elasticsearch", "opensearch", "":
		return true
	default:
		return false
	}
}

// errDatasetStructureUnsupported returns an error (not a silent no-op) naming
// the engine when a dataset-structure operation runs on an unsupported engine.
func (w engineWriter) errDatasetStructureUnsupported() error {
	engineType := ""
	if w.eng != nil {
		engineType = w.eng.GetType()
	}
	return fmt.Errorf("dataset structure graph unsupported on doc engine %q", engineType)
}

// writeMergedBatchSize bounds how many rows each parallel InsertChunks call
// carries, so the DocEngine write fan-out stays granular under the shared pool.
const writeMergedBatchSize = 200

func (w engineWriter) WriteMerged(ctx context.Context, tenant, kb string, products []kccommon.Product) error {
	if len(products) == 0 {
		return nil
	}
	var existingWikiPageContent map[string]string
	recorder := w.versionRecorder()
	if recorder != nil {
		var err error
		existingWikiPageContent, err = recorder.ExistingContent(ctx, tenant, kb, products)
		if err != nil {
			// The compiled page write must not fail because the audit lookup is
			// unavailable. Skip auditing this batch rather than recording an
			// incorrect add commit for a page whose old content is unknown.
			common.Warn("knowledge_compile: failed to load Wiki page content for version history",
				zap.String("kb_id", kb), zap.Error(err))
			recorder = nil
		}
	}
	// Dataset-level telemetry: break the merged set down by compile_kwd so a
	// missing wiki_page at query time can be traced to "WriteMerged never
	// received any wiki_page products" (generation/merge bug) rather than
	// "received then dropped" (downstream delete bug).
	byKwd := map[string]int{}
	for _, p := range products {
		byKwd[compileKwdForVariant(p.Variant)]++
	}
	common.Info("knowledge_compile: WriteMerged dataset-level products",
		zap.String("kb_id", kb),
		zap.String("tenant_id", tenant),
		zap.Int("total", len(products)),
		zap.Any("by_compile_kwd", byKwd),
	)
	if w.eng == nil {
		return errEngineNotConfigured
	}
	eng := w.eng
	baseName := fmt.Sprintf("ragflow_%s", tenant)
	// Source-tracing fields (tasks/2026-08-07-wiki-duplicates-research.md §5.1):
	// one runID + inputHash + timestamp per WriteMerged call, shared by every
	// shard, so rows from the same execution share plan_kwd and reruns of the
	// same plan share input_hash_kwd.
	now := time.Now()
	runID := common.GenerateUUID()
	inputHash := mergedInputHash(products)
	// Diagnostics: before building merged rows, confirm the incoming products
	// actually carry an embedding. mergedChunkMap only writes q_<dim>_vec when
	// len(p.Vector)>0; if this reports 0 vectors while LoadDocProducts/dedup
	// audits reported vectors, the vector is being dropped somewhere between
	// dedup and WriteMerged.
	{
		vecCount, dims := 0, map[int]int{}
		for _, p := range products {
			if dim := len(p.Vector); dim > 0 {
				vecCount++
				dims[dim]++
			}
		}
		common.Info("knowledge_compile: WriteMerged vector audit",
			zap.String("kb_id", kb),
			zap.Int("products", len(products)),
			zap.Int("with_vector", vecCount),
			zap.Any("vector_dims", dims))
	}
	// Shard the rows and drive the inserts through the shared global pool
	// (docengine-bounded) instead of one monolithic InsertChunks call.
	jobs := make([]CompilerJob, 0, (len(products)+writeMergedBatchSize-1)/writeMergedBatchSize)
	// written holds the rows each job hands to the engine, so they can be recorded
	// in the version history once every shard is in. The shards run concurrently,
	// so each job writes its own slot rather than appending to a shared slice.
	written := make([][]map[string]interface{}, 0, len(jobs))
	for start := 0; start < len(products); start += writeMergedBatchSize {
		end := start + writeMergedBatchSize
		if end > len(products) {
			end = len(products)
		}
		batch := products[start:end]
		written = append(written, nil)
		slot := len(written) - 1
		jobs = append(jobs, func() error {
			chunks := make([]map[string]interface{}, 0, len(batch))
			for _, p := range batch {
				chunks = append(chunks, mergedChunkMap(tenant, kb, runID, inputHash, now, p))
			}
			written[slot] = chunks
			// Telemetry: confirm the bytes actually handed to InsertChunks carry
			// compile_kwd=wiki_page (vs the WriteMerged stats that only reflect
			// the in-memory Variant). If this shows wiki_page but ES returns "",
			// the engine drops the field; if this shows "" too, the map is wrong.
			if len(chunks) > 0 {
				common.Info("knowledge_compile: WriteMerged chunk sample",
					zap.String("kb_id", kb),
					zap.String("compile_kwd", kccommon.MetaString(chunks[0], "compile_kwd")),
					zap.String("variant", string(batch[0].Variant)),
					zap.String("id", kccommon.MetaString(chunks[0], "id")),
				)
			}
			_, err := eng.InsertChunks(ctx, chunks, baseName, kb, "")
			return err
		})
	}
	if err := runCompilerJobs(ctx, jobs); err != nil {
		return err
	}
	if recorder != nil {
		recorder.RecordGenerated(ctx, kb, products, existingWikiPageContent)
	}
	// The merged rows are outside every document, so the chunk history that makes
	// a document restorable does not reach them. Record what this merge wrote, at
	// the version it belongs to, or a restore to this version has no way to know
	// the rows existed.
	for _, rows := range written {
		w.recordArtifactVersions(ctx, kb, rows)
	}
	return nil
}

// WriteMergedStructure reconciles the dataset-level structure rows touched by
// a batch. A document's new subgraph replaces that document's previous
// contribution; entities/relations only it contributed are deleted, while
// shared rows are recomputed from the other documents' current document-level
// rows. When another source document has no document-level row left for an
// identity, its source id stays on the dataset row and the old dataset
// description is preserved so the shared node is not degraded to one document's
// extraction. Rows this batch does not touch are left verbatim.
func (w engineWriter) WriteMergedStructure(ctx context.Context, tenant, kb string, buckets []StructureBucket, scope StructureMergeScope) error {
	if len(buckets) == 0 && len(scope.AffectedDocs) == 0 {
		return nil
	}
	if !w.datasetStructureSupported() {
		return w.errDatasetStructureUnsupported()
	}
	if w.eng == nil {
		return errEngineNotConfigured
	}
	eng := w.eng
	baseName := fmt.Sprintf("ragflow_%s", tenant)
	now := time.Now()
	results, deleteIDs, err := planStructureMerge(ctx, eng, baseName, tenant, kb, buckets, scope)
	if err != nil {
		return err
	}
	var rows []map[string]interface{}
	if len(results) > 0 {
		tok, err := w.datasetTokenizer(ctx, kb)
		if err != nil {
			return err
		}
		rows = make([]map[string]interface{}, 0, len(results))
		for _, b := range results {
			if !structureBucketWritable(b) {
				continue
			}
			desc := kccommon.SanitizeGraphDescription(b.Description)
			if desc == "" {
				continue
			}
			template := structureTemplateIdentity(b.TemplateID, b.TemplateKind)
			bid := datasetLevelStructureID(tenant, kb, template, b.Name, b.Type, b.CompileKwd, b.RelationType)
			ckwd := b.CompileKwd
			if ckwd == "" {
				ckwd = compileKwdStructure
			}
			// content_with_weight is a JSON payload. Structured fields (from/to/type
			// for relations, name/type for entities) live inside the payload, while
			// from/to are also copied to top-level keyword columns for filtering.
			var payloadMap map[string]any
			if b.FromEntity != "" || b.ToEntity != "" {
				relType := b.RelationType
				if relType == "" {
					relType = "related"
				}
				payloadMap = map[string]any{
					"from":        b.FromEntity,
					"to":          b.ToEntity,
					"type":        relType,
					"description": desc,
				}
			} else {
				typ := b.Type
				if typ == "" {
					typ = "other"
				}
				payloadMap = map[string]any{
					"name":        b.Name,
					"type":        typ,
					"description": desc,
				}
				if len(b.Aliases) > 0 {
					payloadMap["aliases"] = b.Aliases
				}
				if len(b.MentionByDoc) > 0 {
					payloadMap["source_doc_mention_counts"] = b.MentionByDoc
				}
			}
			if b.Confidence != "" {
				payloadMap["confidence"] = b.Confidence
			}
			payloadBytes, err := json.Marshal(payloadMap)
			if err != nil {
				return err
			}
			payload := string(payloadBytes)
			contentLTKS, contentSMLTKS := tokenizeWikiGraphContent(tok, "", kccommon.PayloadDescription(payloadMap, nil))
			createTime, createTS := structureBucketCreateTime(b, now)
			row := map[string]interface{}{
				"id":                   bid,
				"doc_id":               kb,
				"kb_id":                kb,
				"available_int":        1,
				"compile_kwd":          types.CanonicalCompilationKind(kccommon.FirstNonEmpty(b.TemplateKind, ckwd)),
				"scope_kwd":            "dataset",
				"content_with_weight":  payload,
				"content_ltks":         contentLTKS,
				"content_sm_ltks":      contentSMLTKS,
				"source_doc_ids":       b.SourceDocIDs,
				"source_chunk_ids":     b.SourceChunkIDs,
				"create_time":          createTime,
				"create_timestamp_flt": createTS,
				"update_time":          now.Format("2006-01-02 15:04:05"),
			}
			if b.TemplateID != "" {
				row["compilation_template_ids"] = []string{b.TemplateID}
			}
			if b.Confidence != "" {
				row["graph_confidence_kwd"] = b.Confidence
			}
			if b.FromEntity != "" || b.ToEntity != "" {
				row["type_kwd"] = "relation"
				row["from_entity_kwd"] = b.FromEntity
				row["to_entity_kwd"] = b.ToEntity
			} else {
				row["type_kwd"] = "entity"
				row["name_kwd"] = strings.ToLower(b.Name)
				row["entity_type_kwd"] = b.Type
				mentionCount := b.MentionCount
				if len(b.MentionByDoc) > 0 {
					mentionCount = 0
					for _, n := range b.MentionByDoc {
						mentionCount += n
					}
				}
				if mentionCount > 0 {
					row["mention_count_int"] = mentionCount
				}
			}
			if len(b.Vector) > 0 {
				row[common.VectorColumnName(len(b.Vector))] = f32ToF64Slice(b.Vector)
			}
			rows = append(rows, row)
		}
		// Write one kg_build_meta marker per raw compile kind present in the
		// reconciled result set.
		seenKwd := map[string]bool{}
		for _, b := range results {
			ckwd := b.CompileKwd
			if ckwd == "" {
				ckwd = compileKwdStructure
			}
			if seenKwd[ckwd] {
				continue
			}
			seenKwd[ckwd] = true
			metaRow := map[string]interface{}{
				"id":                   "dataset_build_meta_" + hashStr(tenant+"\x00"+kb+"\x00"+ckwd),
				"doc_id":               kb,
				"kb_id":                kb,
				"available_int":        0,
				"compile_kwd":          types.CanonicalCompilationKind(kccommon.FirstNonEmpty(b.TemplateKind, ckwd)),
				"scope_kwd":            "dataset",
				"type_kwd":             "kg_build_meta",
				"create_time":          now.Format("2006-01-02 15:04:05"),
				"create_timestamp_flt": float64(now.Unix()),
				"update_time":          now.Format("2006-01-02 15:04:05"),
			}
			if b.TemplateID != "" {
				metaRow["compilation_template_ids"] = []string{b.TemplateID}
			}
			rows = append(rows, metaRow)
		}
	}
	writtenIDs := make(map[string]bool, len(rows))
	for _, row := range rows {
		if id, _ := row["id"].(string); id != "" {
			writtenIDs[id] = true
		}
	}
	keptDeletes := make([]string, 0, len(deleteIDs))
	for _, id := range deleteIDs {
		if id == "" || writtenIDs[id] {
			continue
		}
		keptDeletes = append(keptDeletes, id)
	}
	if len(rows) > 0 {
		jobs := make([]CompilerJob, 0, (len(rows)+writeMergedBatchSize-1)/writeMergedBatchSize)
		for start := 0; start < len(rows); start += writeMergedBatchSize {
			end := start + writeMergedBatchSize
			if end > len(rows) {
				end = len(rows)
			}
			batch := rows[start:end]
			jobs = append(jobs, func() error {
				_, err := eng.InsertChunks(ctx, batch, baseName, kb, "")
				return err
			})
		}
		if err := runCompilerJobs(ctx, jobs); err != nil {
			return err
		}
	}
	if len(keptDeletes) > 0 {
		if _, err := eng.DeleteChunks(ctx, map[string]interface{}{"id": keptDeletes, "kb_id": kb}, baseName, kb); err != nil {
			return fmt.Errorf("structure merge remove superseded rows: %w", err)
		}
		w.recordArtifactRemovals(ctx, kb, keptDeletes)
	}
	if len(rows) > 0 {
		w.recordArtifactVersions(ctx, kb, rows)
	}
	return nil
}

// planStructureMerge loads only the dataset rows with a new bucket identity or
// with an affected document in their source list, then recomputes each touched
// row. It returns the buckets to write and the ids to remove.
func planStructureMerge(ctx context.Context, eng engine.DocEngine, baseName, tenant, kb string, buckets []StructureBucket, scope StructureMergeScope) ([]StructureBucket, []string, error) {
	newIndex := make(map[string]int, len(buckets))
	aliasIndex := make(map[string]int)
	// Endpoint alias maps are keyed by (template, compile kind), matching the
	// bucket identity group. They let old dataset rows whose endpoints still
	// carry a pre-canonical alias retire into the canonical relation bucket.
	endpointAliases := map[structureAliasGroup]map[string]string{}
	endpointForms := map[structureAliasGroup]map[string][]string{}
	structureBucketGroup := func(bucket StructureBucket) structureAliasGroup {
		return structureAliasGroup{
			template: structureTemplateIdentity(bucket.TemplateID, bucket.TemplateKind),
			ckwd:     structureCompileKind(bucket.CompileKwd),
		}
	}
	registerEndpointForm := func(group structureAliasGroup, canonical string, form string) {
		canonical = strings.TrimSpace(canonical)
		form = strings.TrimSpace(form)
		if canonical == "" || form == "" {
			return
		}
		table := endpointAliases[group]
		if table == nil {
			table = map[string]string{}
			endpointAliases[group] = table
		}
		canonicalKey := normalizedStructureEntityName(canonical)
		forms := endpointForms[group]
		if forms == nil {
			forms = map[string][]string{}
			endpointForms[group] = forms
		}
		forms[canonicalKey] = common.AppendUnique(forms[canonicalKey], []string{form})
		for _, key := range structureAliasLookupKeys(form) {
			if existing, ok := table[key]; ok && existing != canonical {
				continue
			}
			table[key] = canonical
		}
	}
	for i := range buckets {
		bucket := buckets[i]
		if !structureBucketWritable(bucket) || bucket.FromEntity != "" || bucket.ToEntity != "" {
			continue
		}
		group := structureBucketGroup(bucket)
		registerEndpointForm(group, bucket.Name, bucket.Name)
		for _, alias := range append(append([]string{}, bucket.Aliases...), bucket.OriginalNames...) {
			registerEndpointForm(group, bucket.Name, alias)
		}
	}
	resolveEndpointAlias := func(group structureAliasGroup, name string) string {
		table := endpointAliases[group]
		if table == nil {
			return name
		}
		for _, key := range structureAliasLookupKeys(name) {
			if canonical := table[key]; canonical != "" {
				return canonical
			}
		}
		return name
	}

	for i := range buckets {
		if !structureBucketWritable(buckets[i]) {
			continue
		}
		newIndex[structureBucketIdentity(buckets[i])] = i
		setAliasIndex := func(identity string, idx int) {
			if _, exists := aliasIndex[identity]; !exists {
				aliasIndex[identity] = idx
			}
		}
		isRelation := buckets[i].FromEntity != "" || buckets[i].ToEntity != ""
		if isRelation {
			group := structureBucketGroup(buckets[i])
			fromForms := common.AppendUnique([]string{buckets[i].FromEntity}, buckets[i].OriginalFromEntities)
			fromForms = common.AppendUnique(fromForms, endpointForms[group][normalizedStructureEntityName(buckets[i].FromEntity)])
			toForms := common.AppendUnique([]string{buckets[i].ToEntity}, buckets[i].OriginalToEntities)
			toForms = common.AppendUnique(toForms, endpointForms[group][normalizedStructureEntityName(buckets[i].ToEntity)])
			types := common.AppendUnique([]string{structureRelationType(buckets[i].RelationType)}, buckets[i].OriginalRelationTypes)
			for ti, relType := range types {
				for _, fromForm := range fromForms {
					for _, toForm := range toForms {
						probe := buckets[i]
						probe.RelationType = relType
						probe.FromEntity = fromForm
						probe.ToEntity = toForm
						setAliasIndex(structureBucketIdentity(probe), i)
					}
				}
				if ti > 0 {
					for _, fromForm := range fromForms {
						for _, toForm := range toForms {
							probe := buckets[i]
							probe.RelationType = relType
							probe.FromEntity = toForm
							probe.ToEntity = fromForm
							setAliasIndex(structureBucketIdentity(probe), i)
						}
					}
				}
			}
			continue
		}
		for _, old := range buckets[i].OriginalNames {
			setAliasIndex(structureBucketIdentityWith(buckets[i], old, "", ""), i)
		}
		for _, alias := range buckets[i].Aliases {
			if strings.TrimSpace(alias) == "" {
				continue
			}
			setAliasIndex(structureBucketIdentityWith(buckets[i], alias, "", ""), i)
		}
	}
	if len(newIndex) == 0 && len(scope.AffectedDocs) == 0 {
		return nil, nil, nil
	}

	const pageSize = 500
	deleteSet := map[string]bool{}
	existingByIdentity := map[string][]map[string]interface{}{}
	var loadedEntityRows []map[string]interface{}
	for offset := 0; ; offset += pageSize {
		res, err := eng.Search(ctx, &types.SearchRequest{
			IndexNames: []string{baseName},
			KbIDs:      []string{kb},
			SelectFields: []string{
				"id", "compile_kwd", "compilation_template_ids", "compilation_template_kind_kwd",
				"type_kwd", "knowledge_graph_kwd", "scope_kwd", "available_int",
				"name_kwd", "entity_type_kwd", "from_entity_kwd", "to_entity_kwd",
				"content_with_weight", "source_doc_ids", "source_chunk_ids",
				"mention_count_int", "graph_confidence_kwd",
				"create_time", "create_timestamp_flt",
			},
			Filter: map[string]interface{}{
				"kb_id":     kb,
				"scope_kwd": "dataset",
				"type_kwd":  []string{"entity", "relation"},
			},
			Offset: offset,
			Limit:  pageSize,
		})
		if err != nil {
			return nil, nil, fmt.Errorf("structure merge load existing rows: %w", err)
		}
		if res == nil || len(res.Chunks) == 0 {
			break
		}
		for _, row := range res.Chunks {
			if !isDatasetStructureRow(row) {
				continue
			}
			if strings.EqualFold(structureRowType(row), "entity") {
				loadedEntityRows = append(loadedEntityRows, row)
			}
			identity := structureRowIdentity(row)
			if _, ok := newIndex[identity]; ok {
				existingByIdentity[identity] = append(existingByIdentity[identity], row)
				continue
			}
			targetIdx, matchedAlias := aliasIndex[identity]
			if !matchedAlias && strings.EqualFold(structureRowType(row), "relation") {
				rowPayload := structureRowPayload(row)
				from := structureString(row["from_entity_kwd"])
				if from == "" {
					from = structureString(rowPayload["from"])
				}
				to := structureString(row["to_entity_kwd"])
				if to == "" {
					to = structureString(rowPayload["to"])
				}
				group := structureAliasGroup{
					template: structureTemplateIdentity(firstStructureTemplateID(row), types.CompilationKind(row)),
					ckwd:     structureCompileKind(types.CompilationKind(row)),
				}
				canonicalFrom := resolveEndpointAlias(group, from)
				canonicalTo := resolveEndpointAlias(group, to)
				if canonicalFrom != from || canonicalTo != to {
					probe := structureBucketFromRow(row)
					probe.FromEntity = canonicalFrom
					probe.ToEntity = canonicalTo
					probe.Name = canonicalFrom + " -> " + canonicalTo
					if idx, ok := newIndex[structureBucketIdentity(probe)]; ok {
						targetIdx, matchedAlias = idx, true
					} else if idx, ok := aliasIndex[structureBucketIdentity(probe)]; ok {
						targetIdx, matchedAlias = idx, true
					}
				}
			}
			if matchedAlias {
				bucket := &buckets[targetIdx]
				if !structureBucketWritable(*bucket) {
					continue
				}
				rowVariant := structureRowVariant(row)
				oldSources := firstStringSlice(row["source_doc_ids"])
				unaffectedSources := make([]string, 0, len(oldSources))
				unaffectedSet := map[string]bool{}
				hadAffectedSource := false
				for _, docID := range oldSources {
					if docID == "" {
						continue
					}
					if variants, ok := scope.AffectedDocs[docID]; ok && scopeVariantMatches(variants, rowVariant) {
						hadAffectedSource = true
						continue
					}
					unaffectedSources = append(unaffectedSources, docID)
					unaffectedSet[docID] = true
				}
				// A row contributed only by documents this batch rebuilt is fully
				// superseded by the new bucket; keeping its old description, chunks
				// or mention counts would duplicate the fresh contribution.
				if len(oldSources) > 0 && len(unaffectedSources) == 0 {
					if id := structureString(row["id"]); id != "" {
						deleteSet[id] = true
					}
					continue
				}
				bucket.SourceDocIDs = common.AppendUnique(bucket.SourceDocIDs, unaffectedSources)
				rowPayload := structureRowPayload(row)
				if bucket.FromEntity == "" && bucket.ToEntity == "" {
					oldName := structureString(row["name_kwd"])
					if oldName == "" {
						oldName = structureString(rowPayload["name"])
					}
					if oldName != "" && normalizedStructureEntityName(oldName) != normalizedStructureEntityName(bucket.Name) {
						bucket.Aliases = common.AppendUnique(bucket.Aliases, []string{oldName})
					}
					bucket.Aliases = common.AppendUnique(bucket.Aliases, structurePayloadAliases(rowPayload))
				}
				bucket.SourceChunkIDs = common.AppendUnique(bucket.SourceChunkIDs, firstStringSlice(row["source_chunk_ids"]))
				if desc := structureRowDescription(row); desc != "" && !containsDescriptionSegment([]string{bucket.Description}, desc) {
					if bucket.Description != "" {
						bucket.Description += "\n"
					}
					bucket.Description += desc
				}
				bucket.Confidence = strongerStructureConfidence(bucket.Confidence, structureRowConfidence(row))
				mergeStructureCreateTime(bucket, row)
				if hadAffectedSource {
					mergeMentionCountsForDocs(bucket, rowPayload, unaffectedSet)
				} else {
					mergeMentionCounts(bucket, rowPayload)
				}
				if id := structureString(row["id"]); id != "" {
					deleteSet[id] = true
				}
				continue
			}
			if structureRowTouchedByScope(row, scope) {
				existingByIdentity[identity] = append(existingByIdentity[identity], row)
			}
		}
		if len(res.Chunks) < pageSize {
			break
		}
	}

	// Collect other source documents whose current document-level rows may be
	// used to recompute shared dataset rows.
	otherDocSet := map[string]bool{}
	for _, rows := range existingByIdentity {
		for _, row := range rows {
			for _, docID := range firstStringSlice(row["source_doc_ids"]) {
				if docID != "" {
					otherDocSet[docID] = true
				}
			}
		}
	}
	otherDocIDs := make([]string, 0, len(otherDocSet))
	for docID := range otherDocSet {
		otherDocIDs = append(otherDocIDs, docID)
	}
	sort.Strings(otherDocIDs)
	docRowsByIdentity, err := loadStructureDocumentRows(ctx, eng, baseName, kb, otherDocIDs)
	if err != nil {
		return nil, nil, err
	}

	ordered := make([]string, 0, len(newIndex)+len(existingByIdentity))
	seenIdentity := map[string]bool{}
	for i := range buckets {
		if !structureBucketWritable(buckets[i]) {
			continue
		}
		identity := structureBucketIdentity(buckets[i])
		if !seenIdentity[identity] {
			seenIdentity[identity] = true
			ordered = append(ordered, identity)
		}
	}
	existingIdentities := make([]string, 0, len(existingByIdentity))
	for identity := range existingByIdentity {
		if !seenIdentity[identity] {
			existingIdentities = append(existingIdentities, identity)
		}
	}
	sort.Strings(existingIdentities)
	ordered = append(ordered, existingIdentities...)

	results := make([]StructureBucket, 0, len(ordered))
	for _, identity := range ordered {
		var newBucket *StructureBucket
		if idx, ok := newIndex[identity]; ok {
			copyBucket := buckets[idx]
			newBucket = &copyBucket
		}
		rows := existingByIdentity[identity]
		if len(rows) == 0 {
			if newBucket != nil {
				results = append(results, *newBucket)
			}
			continue
		}
		primary := selectPrimaryExistingRow(rows, tenant, kb, newBucket)
		for _, row := range rows {
			if id := structureString(row["id"]); id != "" && id != structureString(primary["id"]) {
				deleteSet[id] = true
			}
		}
		survivor, remove := recomputeStructureRow(primary, newBucket, docRowsByIdentity, scope, tenant, kb)
		if remove {
			if id := structureString(primary["id"]); id != "" {
				deleteSet[id] = true
			}
			continue
		}
		if survivor == nil {
			continue
		}
		if id := structureString(primary["id"]); id != "" {
			newID := datasetLevelStructureID(tenant, kb,
				structureTemplateIdentity(survivor.TemplateID, survivor.TemplateKind),
				survivor.Name, survivor.Type, survivor.CompileKwd, survivor.RelationType)
			if id != newID {
				deleteSet[id] = true
			}
		}
		results = append(results, *survivor)
	}

	// Clean descriptions on the final result set before validation and
	// persistence. A bucket that becomes non-writable (empty name or
	// description) is dropped and its superseded rows are retired.
	cleanedResults := make([]StructureBucket, 0, len(results))
	for _, bucket := range results {
		bucket.Description = kccommon.SanitizeGraphDescription(bucket.Description)
		if !structureBucketWritable(bucket) {
			for _, row := range existingByIdentity[structureBucketIdentity(bucket)] {
				if id := structureString(row["id"]); id != "" {
					deleteSet[id] = true
				}
			}
			continue
		}
		cleanedResults = append(cleanedResults, bucket)
	}
	results = cleanedResults

	// Validate relation endpoints against the final writable entity set in the
	// same template + compile-kind group. Endpoints may match canonical names or
	// aliases of final entities and unaffected existing entity rows. Relations
	// that still dangle after reconciliation are removed together with every old
	// row id they owned.
	entityEndpoints := map[structureAliasGroup]map[string]bool{}
	addEndpointName := func(group structureAliasGroup, name string) {
		for _, key := range structureAliasLookupKeys(name) {
			set := entityEndpoints[group]
			if set == nil {
				set = map[string]bool{}
				entityEndpoints[group] = set
			}
			set[key] = true
		}
	}
	resultEntityIdentities := map[string]bool{}
	for _, bucket := range results {
		if bucket.FromEntity != "" || bucket.ToEntity != "" {
			continue
		}
		resultEntityIdentities[structureBucketIdentity(bucket)] = true
		group := structureAliasGroup{
			template: structureTemplateIdentity(bucket.TemplateID, bucket.TemplateKind),
			ckwd:     structureCompileKind(bucket.CompileKwd),
		}
		addEndpointName(group, bucket.Name)
		for _, alias := range append(append([]string{}, bucket.Aliases...), bucket.OriginalNames...) {
			addEndpointName(group, alias)
		}
	}
	for _, row := range loadedEntityRows {
		if id := structureString(row["id"]); id != "" && deleteSet[id] {
			continue
		}
		if resultEntityIdentities[structureRowIdentity(row)] {
			continue
		}
		group := structureAliasGroup{
			template: structureTemplateIdentity(firstStructureTemplateID(row), types.CompilationKind(row)),
			ckwd:     structureCompileKind(types.CompilationKind(row)),
		}
		payload := structureRowPayload(row)
		name := structureString(row["name_kwd"])
		if name == "" {
			name = structureString(payload["name"])
		}
		addEndpointName(group, name)
		for _, alias := range structurePayloadAliases(payload) {
			addEndpointName(group, alias)
		}
	}
	hasEndpoint := func(group structureAliasGroup, name string) bool {
		set := entityEndpoints[group]
		if len(set) == 0 {
			return false
		}
		for _, key := range structureAliasLookupKeys(name) {
			if set[key] {
				return true
			}
		}
		return false
	}
	validatedResults := make([]StructureBucket, 0, len(results))
	for _, bucket := range results {
		if bucket.FromEntity != "" || bucket.ToEntity != "" {
			group := structureAliasGroup{
				template: structureTemplateIdentity(bucket.TemplateID, bucket.TemplateKind),
				ckwd:     structureCompileKind(bucket.CompileKwd),
			}
			if !hasEndpoint(group, bucket.FromEntity) || !hasEndpoint(group, bucket.ToEntity) {
				for _, row := range existingByIdentity[structureBucketIdentity(bucket)] {
					if id := structureString(row["id"]); id != "" {
						deleteSet[id] = true
					}
				}
				continue
			}
		}
		validatedResults = append(validatedResults, bucket)
	}
	results = validatedResults

	ids := make([]string, 0, len(deleteSet))
	for id := range deleteSet {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return results, ids, nil
}

func isDatasetStructureRow(row map[string]interface{}) bool {
	if scope := structureString(row["scope_kwd"]); scope != "" && !strings.EqualFold(scope, "dataset") {
		return false
	}
	if n, ok := kccommon.MetaInt(row, "available_int"); ok && n == 0 {
		return false
	}
	kind := strings.ToLower(structureRowType(row))
	return kind == "entity" || kind == "relation"
}

func structureRowVariant(row map[string]interface{}) string {
	kind := types.CompilationKind(row)
	if kind == "" {
		kind = structureString(row["compile_kwd"])
	}
	variant, err := KwdToVariant(kind)
	if err != nil {
		return ""
	}
	return string(variant)
}

func scopeVariantMatches(variants []string, rowVariant string) bool {
	if len(variants) == 0 {
		return true
	}
	if rowVariant == "" {
		return false
	}
	for _, variant := range variants {
		if strings.EqualFold(strings.TrimSpace(variant), rowVariant) {
			return true
		}
	}
	return false
}

func structureRowTouchedByScope(row map[string]interface{}, scope StructureMergeScope) bool {
	if len(scope.AffectedDocs) == 0 {
		return false
	}
	rowVariant := structureRowVariant(row)
	for _, docID := range firstStringSlice(row["source_doc_ids"]) {
		variants, ok := scope.AffectedDocs[docID]
		if !ok {
			continue
		}
		if scopeVariantMatches(variants, rowVariant) {
			return true
		}
	}
	return false
}

func loadStructureDocumentRows(ctx context.Context, eng engine.DocEngine, baseName, kb string, docIDs []string) (map[string]map[string][]map[string]interface{}, error) {
	out := map[string]map[string][]map[string]interface{}{}
	if len(docIDs) == 0 {
		return out, nil
	}
	wanted := make(map[string]bool, len(docIDs))
	for _, docID := range docIDs {
		wanted[docID] = true
	}
	const pageSize = 500
	fields := []string{
		"id", "doc_id", "compile_kwd", "compilation_template_ids", "compilation_template_kind_kwd",
		"scope_kwd", "type_kwd", "knowledge_graph_kwd", "name_kwd", "entity_type_kwd",
		"from_entity_kwd", "to_entity_kwd", "content_with_weight", "source_chunk_ids",
		"mention_count_int", "graph_confidence_kwd",
	}
	for offset := 0; ; offset += pageSize {
		res, err := eng.Search(ctx, &types.SearchRequest{
			IndexNames:   []string{baseName},
			KbIDs:        []string{kb},
			Filter:       map[string]interface{}{"doc_id": docIDs, "exists": "compile_kwd"},
			SelectFields: fields,
			Offset:       offset,
			Limit:        pageSize,
		})
		if err != nil {
			return nil, fmt.Errorf("structure merge load document rows: %w", err)
		}
		if res == nil || len(res.Chunks) == 0 {
			break
		}
		for _, row := range res.Chunks {
			docID := structureString(row["doc_id"])
			if !wanted[docID] {
				continue
			}
			if _, ok := row["compile_kwd"]; !ok {
				continue
			}
			kind := strings.ToLower(structureRowType(row))
			if kind != "entity" && kind != "relation" {
				continue
			}
			identity := structureRowIdentity(row)
			if out[identity] == nil {
				out[identity] = map[string][]map[string]interface{}{}
			}
			out[identity][docID] = append(out[identity][docID], row)
		}
		if len(res.Chunks) < pageSize {
			break
		}
	}
	return out, nil
}

func selectPrimaryExistingRow(rows []map[string]interface{}, tenant, kb string, newBucket *StructureBucket) map[string]interface{} {
	if len(rows) == 1 {
		return rows[0]
	}
	if newBucket != nil {
		wantID := datasetLevelStructureID(tenant, kb,
			structureTemplateIdentity(newBucket.TemplateID, newBucket.TemplateKind),
			newBucket.Name, newBucket.Type, newBucket.CompileKwd, newBucket.RelationType)
		for _, row := range rows {
			if structureString(row["id"]) == wantID {
				return row
			}
		}
	}
	sorted := append([]map[string]interface{}(nil), rows...)
	sort.Slice(sorted, func(i, j int) bool {
		return structureString(sorted[i]["id"]) < structureString(sorted[j]["id"])
	})
	return sorted[0]
}

type structureDocContribution struct {
	description  string
	chunkIDs     []string
	aliases      []string
	mentionCount int
	confidence   string
	entityType   string
}

func aggregateStructureDocRows(rows []map[string]interface{}, isRelation bool) (structureDocContribution, bool) {
	var out structureDocContribution
	descriptions := make([]string, 0, len(rows))
	for _, row := range rows {
		confidence := structureRowConfidence(row)
		if desc := structureRowDescription(row); desc != "" {
			descriptions = append(descriptions, desc)
		}
		out.chunkIDs = common.AppendUnique(out.chunkIDs, firstStringSlice(row["source_chunk_ids"]))
		out.mentionCount += structureRowMentionCount(row)
		out.confidence = strongerStructureConfidence(out.confidence, confidence)
		if !isRelation {
			out.entityType = preferredStructureEntityType(out.entityType, structureRowEntityType(row))
			out.aliases = common.AppendUnique(out.aliases, structurePayloadAliases(structureRowPayload(row)))
		}
	}
	if len(rows) == 0 {
		return structureDocContribution{}, false
	}
	out.description = strings.Join(descriptions, "\n")
	return out, true
}

func recomputeStructureRow(primary map[string]interface{}, newBucket *StructureBucket, docRows map[string]map[string][]map[string]interface{}, scope StructureMergeScope, tenant, kb string) (*StructureBucket, bool) {
	rowVariant := structureRowVariant(primary)
	if rowVariant == "" && newBucket != nil {
		if variant, err := KwdToVariant(structureCompileKind(newBucket.CompileKwd)); err == nil {
			rowVariant = string(variant)
		}
	}
	affected := map[string]bool{}
	for docID, variants := range scope.AffectedDocs {
		if scopeVariantMatches(variants, rowVariant) {
			affected[docID] = true
		}
	}
	newDocSet := map[string]bool{}
	if newBucket != nil {
		for _, docID := range newBucket.SourceDocIDs {
			affected[docID] = true
			newDocSet[docID] = true
		}
	}

	existingDesc := structureRowDescription(primary)
	existingSources := firstStringSlice(primary["source_doc_ids"])
	existingChunks := firstStringSlice(primary["source_chunk_ids"])
	existingPayload := structureRowPayload(primary)
	existingAliases := structurePayloadAliases(existingPayload)
	existingMentionByDoc := mentionCountsFromPayload(existingPayload)
	existingMentionCount := structureRowMentionCount(primary)
	existingConfidence := structureRowConfidence(primary)
	existingType := structureRowEntityType(primary)
	isRelation := strings.EqualFold(structureRowType(primary), "relation")

	finalDocs := make([]string, 0, len(existingSources)+len(newDocSet))
	missingSet := map[string]bool{}
	presentDocs := map[string]bool{}
	type docContrib struct {
		docID string
		c     structureDocContribution
	}
	present := make([]docContrib, 0, len(existingSources))
	identity := structureRowIdentity(primary)
	identityRows := docRows[identity]
	for _, docID := range existingSources {
		if affected[docID] || newDocSet[docID] {
			continue
		}
		rows := identityRows[docID]
		if len(rows) == 0 {
			missingSet[docID] = true
			finalDocs = append(finalDocs, docID)
			continue
		}
		contrib, ok := aggregateStructureDocRows(rows, isRelation)
		if !ok {
			continue
		}
		presentDocs[docID] = true
		finalDocs = append(finalDocs, docID)
		present = append(present, docContrib{docID: docID, c: contrib})
	}
	if newBucket != nil {
		for _, docID := range newBucket.SourceDocIDs {
			if docID == "" {
				continue
			}
			if !containsString(finalDocs, docID) {
				finalDocs = append(finalDocs, docID)
			}
		}
		if len(newBucket.SourceDocIDs) == 0 {
			// Direct writer calls may omit source ids; keep writing the bucket.
		}
	}
	if newBucket == nil && len(finalDocs) == 0 {
		return nil, true
	}

	var result StructureBucket
	if newBucket != nil {
		result = *newBucket
	} else {
		result = structureBucketFromRow(primary)
	}
	mergeStructureCreateTime(&result, primary)
	if result.TemplateID == "" {
		if ids := firstStringSlice(primary["compilation_template_ids"]); len(ids) > 0 {
			result.TemplateID = ids[0]
		}
	}
	if result.TemplateKind == "" {
		result.TemplateKind = types.CompilationKind(primary)
	}
	result.SourceDocIDs = finalDocs
	for _, pc := range present {
		if pc.c.entityType != "" && !isRelation {
			result.Type = preferredStructureEntityType(result.Type, pc.c.entityType)
		}
	}

	parts := make([]string, 0, len(present)+2)
	appendDesc := func(desc string) {
		desc = strings.TrimSpace(desc)
		if desc == "" {
			return
		}
		if len(missingSet) > 0 && containsDescriptionSegment(parts, desc) {
			return
		}
		parts = append(parts, desc)
	}
	if len(missingSet) > 0 && existingDesc != "" {
		appendDesc(existingDesc)
	}
	for _, pc := range present {
		appendDesc(pc.c.description)
	}
	if newBucket != nil {
		appendDesc(newBucket.Description)
	}
	result.Description = strings.Join(parts, "\n")

	chunks := make([]string, 0, len(existingChunks))
	if len(missingSet) > 0 {
		chunks = common.AppendUnique(chunks, existingChunks)
	}
	for _, pc := range present {
		chunks = common.AppendUnique(chunks, pc.c.chunkIDs)
	}
	if newBucket != nil {
		chunks = common.AppendUnique(chunks, newBucket.SourceChunkIDs)
	}
	result.SourceChunkIDs = chunks

	if !isRelation {
		aliases := []string{}
		if len(missingSet) > 0 {
			aliases = common.AppendUnique(aliases, existingAliases)
		}
		for _, pc := range present {
			aliases = common.AppendUnique(aliases, pc.c.aliases)
		}
		if newBucket != nil {
			aliases = common.AppendUnique(aliases, newBucket.Aliases)
		}
		nameNorm := normalizedStructureEntityName(result.Name)
		nameCompact := normalizedStructureEntityName(structureCompactName(result.Name))
		filtered := make([]string, 0, len(aliases))
		for _, alias := range aliases {
			if normalizedStructureEntityName(alias) == nameNorm ||
				normalizedStructureEntityName(structureCompactName(alias)) == nameCompact {
				continue
			}
			filtered = append(filtered, alias)
		}
		result.Aliases = filtered
	}

	mentions := map[string]int{}
	if len(missingSet) > 0 {
		for docID, n := range existingMentionByDoc {
			if missingSet[docID] && n > 0 {
				mentions[docID] = n
			}
		}
	}
	for _, pc := range present {
		if pc.c.mentionCount > 0 {
			mentions[pc.docID] = pc.c.mentionCount
		}
	}
	if newBucket != nil && len(newBucket.MentionByDoc) > 0 {
		for docID, n := range newBucket.MentionByDoc {
			if n > 0 {
				mentions[docID] = n
			}
		}
	}
	if len(mentions) > 0 {
		result.MentionByDoc = mentions
		result.MentionCount = 0
		for _, n := range mentions {
			result.MentionCount += n
		}
	} else {
		result.MentionByDoc = nil
		if newBucket != nil && newBucket.MentionCount > 0 {
			result.MentionCount = newBucket.MentionCount
		} else if len(missingSet) > 0 && existingMentionCount > 0 {
			result.MentionCount = existingMentionCount
		} else {
			result.MentionCount = 0
		}
	}
	if newBucket != nil && newBucket.MentionCount > 0 && len(newBucket.MentionByDoc) == 0 {
		result.MentionCount += newBucket.MentionCount
	}

	confidence := ""
	if newBucket != nil {
		confidence = newBucket.Confidence
	}
	if len(missingSet) > 0 {
		confidence = strongerStructureConfidence(confidence, existingConfidence)
	}
	for _, pc := range present {
		confidence = strongerStructureConfidence(confidence, pc.c.confidence)
	}
	result.Confidence = confidence

	if !isRelation {
		if existingType != "" && newBucket != nil {
			result.Type = preferredStructureEntityType(existingType, result.Type)
		}
		if result.Type == "" {
			result.Type = existingType
		}
	}
	if strings.TrimSpace(result.Description) == "" {
		result.Description = existingDesc
	}
	return &result, false
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func containsDescriptionSegment(parts []string, desc string) bool {
	for _, part := range parts {
		if strings.Contains(part, desc) {
			return true
		}
	}
	return false
}

func strongerStructureConfidence(current, incoming string) string {
	current = strings.ToLower(strings.TrimSpace(current))
	incoming = strings.ToLower(strings.TrimSpace(incoming))
	rank := func(value string) int {
		switch value {
		case "verified":
			return 2
		case "grounded":
			return 1
		default:
			return 0
		}
	}
	if rank(incoming) > rank(current) {
		return incoming
	}
	return current
}

func structureBucketFromRow(row map[string]interface{}) StructureBucket {
	payload := structureRowPayload(row)
	compileKind := types.CompilationKind(row)
	templateID := ""
	if ids := firstStringSlice(row["compilation_template_ids"]); len(ids) > 0 {
		templateID = ids[0]
	}
	bucket := StructureBucket{
		Description:  structureRowDescription(row),
		CompileKwd:   structureCompileKind(compileKind),
		TemplateID:   templateID,
		TemplateKind: compileKind,
		Confidence:   structureRowConfidence(row),
		MentionCount: structureRowMentionCount(row),
		MentionByDoc: mentionCountsFromPayload(payload),
		Aliases:      structurePayloadAliases(payload),
	}
	if strings.EqualFold(structureRowType(row), "relation") {
		from := structureString(row["from_entity_kwd"])
		if from == "" {
			from = structureString(payload["from"])
		}
		to := structureString(row["to_entity_kwd"])
		if to == "" {
			to = structureString(payload["to"])
		}
		relType := structureRelationType(structureString(payload["type"]))
		bucket.Type = "relation"
		bucket.FromEntity = from
		bucket.ToEntity = to
		bucket.RelationType = relType
		bucket.Name = from + " -> " + to
		return bucket
	}
	name := structureString(payload["name"])
	if name == "" {
		name = structureString(payload["text"])
	}
	if name == "" {
		name = structureString(row["name_kwd"])
	}
	bucket.Name = name
	bucket.Type = structureRowEntityType(row)
	return bucket
}

func structureRowDescription(row map[string]interface{}) string {
	payload := structureRowPayload(row)
	if desc := structureString(payload["description"]); desc != "" {
		return desc
	}
	if strings.EqualFold(structureRowType(row), "relation") {
		from := structureString(row["from_entity_kwd"])
		if from == "" {
			from = structureString(payload["from"])
		}
		to := structureString(row["to_entity_kwd"])
		if to == "" {
			to = structureString(payload["to"])
		}
		relType := structureRelationType(structureString(payload["type"]))
		return strings.TrimSpace(strings.Join([]string{from, relType, to}, " "))
	}
	name := structureString(payload["name"])
	if name == "" {
		name = structureString(payload["text"])
	}
	if name == "" {
		name = structureString(row["name_kwd"])
	}
	return name
}

func structureRowEntityType(row map[string]interface{}) string {
	if value := structureString(row["entity_type_kwd"]); value != "" {
		return value
	}
	return structureString(structureRowPayload(row)["type"])
}

func structureRowConfidence(row map[string]interface{}) string {
	if value := structureString(row["graph_confidence_kwd"]); value != "" {
		return value
	}
	return structureString(structureRowPayload(row)["confidence"])
}

func structureRowMentionCount(row map[string]interface{}) int {
	if n, ok := kccommon.MetaInt(row, "mention_count_int"); ok {
		return int(n)
	}
	if n, ok := kccommon.MetaInt(structureRowPayload(row), "mention_count"); ok {
		return int(n)
	}
	return 0
}

// mergeStructureCreateTime carries an existing dataset row's creation time onto
// the bucket so a later merge preserves it while refreshing update_time.
func mergeStructureCreateTime(bucket *StructureBucket, row map[string]interface{}) {
	if bucket == nil || bucket.CreateTime != "" {
		return
	}
	created := structureString(row["create_time"])
	if created == "" {
		return
	}
	bucket.CreateTime = created
	if bucket.CreateTimestamp == 0 {
		if raw, ok := row["create_timestamp_flt"].(float64); ok && raw > 0 {
			bucket.CreateTimestamp = raw
		} else if parsed, err := time.Parse("2006-01-02 15:04:05", created); err == nil {
			bucket.CreateTimestamp = float64(parsed.Unix())
		}
	}
}

func structureBucketCreateTime(bucket StructureBucket, now time.Time) (string, float64) {
	created := strings.TrimSpace(bucket.CreateTime)
	ts := bucket.CreateTimestamp
	if created == "" {
		created = now.Format("2006-01-02 15:04:05")
	}
	if ts <= 0 {
		if parsed, err := time.Parse("2006-01-02 15:04:05", created); err == nil {
			ts = float64(parsed.Unix())
		} else {
			ts = float64(now.Unix())
		}
	}
	return created, ts
}

func structureCompileKind(compileKwd string) string {
	if compileKwd = strings.TrimSpace(compileKwd); compileKwd != "" {
		return types.CanonicalCompilationKind(compileKwd)
	}
	return "graph"
}

func structureRelationType(value string) string {
	value = strings.ToLower(strings.Join(strings.Fields(value), " "))
	if value == "" {
		return "related"
	}
	return value
}

func structureBucketWritable(bucket StructureBucket) bool {
	return strings.TrimSpace(bucket.Name) != "" && strings.TrimSpace(bucket.Description) != ""
}

func structureBucketIdentity(bucket StructureBucket) string {
	return structureBucketIdentityWith(bucket, bucket.Name, bucket.FromEntity, bucket.ToEntity)
}

// structureBucketIdentityWith computes a bucket identity with explicit
// name/endpoints, used to retire rows superseded by deterministic renaming.
func structureBucketIdentityWith(bucket StructureBucket, name, from, to string) string {
	template := structureTemplateIdentity(bucket.TemplateID, bucket.TemplateKind)
	compileKwd := structureCompileKind(bucket.CompileKwd)
	if bucket.FromEntity != "" || bucket.ToEntity != "" || from != "" || to != "" {
		return "relation\x00" + template + "\x00" + compileKwd + "\x00" + normalizedStructureEntityName(from) + "\x00" + structureRelationType(bucket.RelationType) + "\x00" + normalizedStructureEntityName(to)
	}
	return "entity\x00" + template + "\x00" + compileKwd + "\x00" + normalizedStructureEntityName(name)
}

func firstStructureTemplateID(row map[string]interface{}) string {
	if ids := firstStringSlice(row["compilation_template_ids"]); len(ids) > 0 {
		return ids[0]
	}
	return ""
}

func structureRowIdentity(row map[string]interface{}) string {
	templateID := firstStructureTemplateID(row)
	template := structureTemplateIdentity(templateID, types.CompilationKind(row))
	compileKwd := structureCompileKind(types.CompilationKind(row))
	payload := structureRowPayload(row)
	if strings.EqualFold(structureRowType(row), "relation") {
		from := structureString(row["from_entity_kwd"])
		to := structureString(row["to_entity_kwd"])
		if from == "" {
			from = structureString(payload["from"])
		}
		if to == "" {
			to = structureString(payload["to"])
		}
		return "relation\x00" + template + "\x00" + compileKwd + "\x00" + normalizedStructureEntityName(from) + "\x00" + structureRelationType(structureString(payload["type"])) + "\x00" + normalizedStructureEntityName(to)
	}
	name := structureString(row["name_kwd"])
	if name == "" {
		name = structureString(payload["name"])
	}
	return "entity\x00" + template + "\x00" + compileKwd + "\x00" + normalizedStructureEntityName(name)
}

func structureRowType(row map[string]interface{}) string {
	if value := structureString(row["type_kwd"]); value != "" {
		return value
	}
	return structureString(row["knowledge_graph_kwd"])
}

func structureRowPayload(row map[string]interface{}) map[string]interface{} {
	// The payload is content_with_weight verbatim ( json.dumps's it there)
	// there is no separate payload column.
	if value := structureString(row["content_with_weight"]); value != "" {
		var payload map[string]interface{}
		if json.Unmarshal([]byte(value), &payload) == nil {
			return payload
		}
	}
	return map[string]interface{}{}
}

// mentionCountsFromPayload reads the per-document contribution map written by
// WriteMergedStructure. It is intentionally payload-only: no engine schema
// change is needed, and legacy rows without the map simply contribute nothing.
func mentionCountsFromPayload(payload map[string]any) map[string]int {
	out := map[string]int{}
	raw, ok := payload["source_doc_mention_counts"]
	if !ok {
		return out
	}
	switch values := raw.(type) {
	case map[string]any:
		for docID, value := range values {
			switch n := value.(type) {
			case float64:
				out[docID] = int(n)
			case int:
				out[docID] = n
			case int64:
				out[docID] = int(n)
			}
		}
	case map[string]int:
		for docID, n := range values {
			out[docID] = n
		}
	}
	return out
}

func mergeMentionCounts(bucket *StructureBucket, payload map[string]any) {
	for docID, n := range mentionCountsFromPayload(payload) {
		if n <= 0 {
			continue
		}
		if bucket.MentionByDoc == nil {
			bucket.MentionByDoc = map[string]int{}
		}
		bucket.MentionByDoc[docID] += n
	}
}

func mergeMentionCountsForDocs(bucket *StructureBucket, payload map[string]any, docs map[string]bool) {
	for docID, n := range mentionCountsFromPayload(payload) {
		if n <= 0 || !docs[docID] {
			continue
		}
		if bucket.MentionByDoc == nil {
			bucket.MentionByDoc = map[string]int{}
		}
		bucket.MentionByDoc[docID] += n
	}
}

func structureString(value interface{}) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case []string:
		if len(typed) > 0 {
			return strings.TrimSpace(typed[0])
		}
	case []interface{}:
		if len(typed) > 0 {
			if text, ok := typed[0].(string); ok {
				return strings.TrimSpace(text)
			}
		}
	}
	return ""
}

// DeleteStructureForDocs removes dataset-level structure rows whose source docs
// are all gone (G3, mirroring dataset_structure_merger._cleanup_deleted_docs)
// A structure dataset row that still has any non-deleted source doc survives; a
// row whose source_doc_ids are a subset of the deleted set is a ghost and is
// removed. This is best-effort in the sense that rows without any source_doc_ids
// are untouched (they may predate source tracking).
func (w engineWriter) DeleteStructureForDocs(ctx context.Context, tenant, kb string, deletedDocIDs []string) error {
	if len(deletedDocIDs) == 0 {
		return nil
	}
	if !w.datasetStructureSupported() {
		return w.errDatasetStructureUnsupported()
	}
	if w.eng == nil {
		return errEngineNotConfigured
	}
	eng := w.eng
	baseName := fmt.Sprintf("ragflow_%s", tenant)
	deleted := make(map[string]bool, len(deletedDocIDs))
	for _, d := range deletedDocIDs {
		deleted[d] = true
	}
	// Page through structure dataset rows (mirroring StripMergedSources) so a
	// dataset with more than one page of rows does not leave ghosts past the cap
	// surviving silently (review Minor).
	const pageSize = 500
	var ghostIDs []string
	// Raw compile kinds whose entity/relation rows were declared ghosts; used to
	// drop a now-empty kind's kg_build_meta build marker after cleanup.
	affectedKinds := map[string]bool{}
	for offset := 0; ; offset += pageSize {
		res, err := eng.Search(ctx, &types.SearchRequest{
			IndexNames:   []string{baseName},
			KbIDs:        []string{kb},
			SelectFields: []string{"id", "source_doc_ids", "compile_kwd"},
			// Match dataset-scope entity/relation rows across ALL structure kinds
			// (timeline/graph/session_graph/mindmap), which now each stamp their
			// raw compile_kwd; type_kwd ∈ {entity,relation} + scope_kwd
			// =dataset is the kind-agnostic predicate (plan §1, §4.2).
			Filter: map[string]interface{}{
				"kb_id":     kb,
				"scope_kwd": "dataset",
				"type_kwd":  []string{"entity", "relation"},
			},
			Offset: offset,
			Limit:  pageSize,
		})
		if err != nil {
			return fmt.Errorf("structure ghost scan: %w", err)
		}
		if len(res.Chunks) == 0 {
			break
		}
		for _, c := range res.Chunks {
			id, _ := c["id"].(string)
			if id == "" {
				continue
			}
			srcs := firstStringSlice(c["source_doc_ids"])
			if len(srcs) == 0 {
				continue // no source tracking; not safe to declare a ghost
			}
			allGone := true
			for _, s := range srcs {
				if !deleted[s] {
					allGone = false
					break
				}
			}
			if allGone {
				ghostIDs = append(ghostIDs, id)
				if ckwd, _ := c["compile_kwd"].(string); ckwd != "" {
					affectedKinds[ckwd] = true
				}
			}
		}
		if len(res.Chunks) < pageSize {
			break
		}
	}
	if len(ghostIDs) == 0 {
		return nil
	}
	if _, err := eng.DeleteChunks(ctx, map[string]interface{}{"id": ghostIDs, "kb_id": kb}, baseName, kb); err != nil {
		return fmt.Errorf("structure ghost cleanup: %w", err)
	}
	// The ghost rows are dataset-level artifacts: nothing in a document's chunk
	// history records them, so the retraction is stamped here or a restore brings
	// them back.
	w.recordArtifactRemovals(ctx, kb, ghostIDs)
	// Drop the kg_build_meta build marker for any raw kind that no longer has an
	// entity/relation row (plan §3.1.1 step 4).
	for ckwd := range affectedKinds {
		res, err := eng.Search(ctx, &types.SearchRequest{
			IndexNames:   []string{baseName},
			KbIDs:        []string{kb},
			SelectFields: []string{"id"},
			Filter: map[string]interface{}{
				"kb_id":       kb,
				"scope_kwd":   "dataset",
				"compile_kwd": ckwd,
				"type_kwd":    []string{"entity", "relation"},
			},
			Limit: 1,
		})
		if err != nil {
			return fmt.Errorf("structure meta check (kind %s): %w", ckwd, err)
		}
		if len(res.Chunks) > 0 {
			continue // still has entity/relation rows; keep the marker
		}
		markerFilter := map[string]interface{}{
			"kb_id":       kb,
			"scope_kwd":   "dataset",
			"compile_kwd": ckwd,
			"type_kwd":    "kg_build_meta",
		}
		// The marker is a dataset-level row too: name it before it goes.
		markerIDs := w.datasetArtifactIDs(ctx, tenant, kb, markerFilter)
		if _, err := eng.DeleteChunks(ctx, markerFilter, baseName, kb); err != nil {
			return fmt.Errorf("structure meta cleanup (kind %s): %w", ckwd, err)
		}
		w.recordArtifactRemovals(ctx, kb, markerIDs)
	}
	return nil
}

// datasetLevelStructureID builds the stable dataset-level id for a structure
// bucket, keyed on template, name, compile kind, and relation type. It must be
// deterministic so an incremental merge read-modify-writes the same row (and a
// rebuild clean removes it). Including the raw compile kind keeps
// timeline/graph/mindmap buckets from colliding in the same dataset namespace;
// including the relation type keeps two relation types between the same endpoints
// (e.g. "causes" vs "contradicts") from colliding into one id (review fix).
func datasetLevelStructureID(tenant, kb, template, name, typ, compileKwd, relationType string) string {
	identity := template + "\x00" + normalizedStructureEntityName(name) + "\x00" + structureCompileKind(compileKwd)
	if relationType != "" {
		identity += "\x00" + typ + "\x00" + structureRelationType(relationType)
	}
	return "dataset_structure_" + hashStr(tenant+"\x00"+kb+"\x00"+identity)
}

// f32ToF64Slice converts a float32 vector to float64 for the engine's dense
// vector column (the engine stores q_*_vec as float64).
func f32ToF64Slice(v []float32) []float64 {
	out := make([]float64, len(v))
	for i, x := range v {
		out[i] = float64(x)
	}
	return out
}

// mergedChunkMap builds the chunk-index document for a dataset-level merged
// product. It uses the dataset-level idempotency key (§11.6) as `id`, never the
// per-doc key, and is always available_int=1 (searchable).
//
// runID and inputHash carry the minimal source-tracing fields (see
// tasks/2026-08-07-wiki-duplicates-research.md §5.1): runID is the execution
// identifier shared by every row of one WriteMerged call (plan_kwd), inputHash
// is the canonical input fingerprint shared by reruns of the same plan
// (input_hash_kwd), and now stamps both wall-clock audit fields. We deliberately
// do not write the full PLAN JSON into the engine.
func mergedChunkMap(tenant, kb, runID, inputHash string, now time.Time, p kccommon.Product) map[string]interface{} {
	srcDocIDs := kccommon.MetaStringSlice(p.Meta, "source_doc_ids")
	srcChunkIDs := kccommon.MetaStringSlice(p.Meta, "source_chunk_ids")
	m := map[string]interface{}{
		"id":            datasetLevelID(tenant, kb, p),
		"doc_id":        kb,
		"kb_id":         kb,
		"available_int": 1,
		// scope_kwd marks this row as dataset-level (O1=B). It is the unified
		// doc/dataset discriminator across all compile types; wiki merged rows now
		// carry scope_kwd="dataset" alongside available_int=1 so the consumer and
		// clean paths can filter by scope instead of (only) available_int.
		"scope_kwd":            "dataset",
		"compile_kwd":          types.CanonicalCompilationKind(kccommon.FirstNonEmpty(p.Kind, string(p.Variant))),
		"content_with_weight":  p.Content,
		"source_doc_ids":       srcDocIDs,
		"source_chunk_ids":     srcChunkIDs,
		"plan_kwd":             runID,
		"input_hash_kwd":       inputHash,
		"create_time":          now.Format("2006-01-02 15:04:05"),
		"create_timestamp_flt": float64(now.Unix()),
	}
	if p.Variant == kccommon.VariantWiki {
		m["type_kwd"] = "wiki_" + kccommon.FirstNonEmpty(kccommon.MetaString(p.Meta, "kind"), "page")
	}
	// wiki_incremental port: preserve the original creation timestamp across a
	// page merge. If the incoming merged product already carries
	// created_at_unix (restored by the Reader from create_timestamp_flt), reuse
	// it; otherwise stamp a fresh now() (first creation). This is what stops every
	// rebuild from re-stamping the creation time.
	if v, ok := metaFloat(p.Meta, "created_at_unix"); ok {
		m["create_timestamp_flt"] = v
		// Rebuild the human-readable form from the preserved unix time.
		m["create_time"] = time.Unix(int64(v), 0).Format("2006-01-02 15:04:05")
	}
	// Carry wiki metadata onto the merged row so the dataset-level
	// products retain their category, topic, title, and rendered page body.
	//
	// slug_kwd follows the writer contract: it is
	// stored as the full "<page_type>/<slug>" form so GetWikiPage's filter
	// (page_type + "/" + slug) matches directly.
	pageType := kccommon.MetaString(p.Meta, "page_type")
	if slug := kccommon.MetaString(p.Meta, "slug"); slug != "" {
		// Normalize to the full "<page_type>/<slug>" form ( writer
		// contract). Idempotent: slugs that already carry the prefix are kept.
		fullSlug := slug
		if pageType != "" && !strings.Contains(slug, "/") {
			fullSlug = pageType + "/" + slug
		}
		m["slug_kwd"] = fullSlug
	}
	if v := kccommon.MetaString(p.Meta, "title"); v != "" {
		m["title_kwd"] = v
	}
	if pageType != "" {
		m["entity_type_kwd"] = pageType
	}
	if v := kccommon.NormalizeWikiTopicPath(kccommon.MetaString(p.Meta, "topic")); v != "" {
		m["topic_kwd"] = v
	}
	if v := kccommon.MetaString(p.Meta, "plan_group"); v != "" {
		m["plan_group_kwd"] = v
	}
	if v := kccommon.MetaString(p.Meta, "generation"); v != "" {
		m["generation_kwd"] = v
	}
	if v := kccommon.MetaString(p.Meta, "summary"); v != "" {
		m["summary_with_weight"] = v
	}
	if v := kccommon.MetaStringSlice(p.Meta, "entity_names"); len(v) > 0 {
		m["entity_names_kwd"] = v
	}
	if v := kccommon.MetaStringSlice(p.Meta, "related_kb_pages"); len(v) > 0 {
		m["related_kb_pages_kwd"] = v
	}
	if v := kccommon.MetaStringSlice(p.Meta, "outlinks"); len(v) > 0 {
		m["outlinks_kwd"] = v
	}
	// Persist the merged product's embedding under the dimension-suffixed column
	// used elsewhere in the index, so dataset-level rows remain vector-searchable
	// and the Reader can reconstruct them (otherwise the vector is silently
	// dropped and KNN search returns nothing for merged rows).
	if dim := len(p.Vector); dim > 0 {
		m[common.VectorColumnName(dim)] = p.Vector
	}
	return m
}

// DeleteDocLevelForDocs removes the per-document (doc-level) products of every
// deleted doc in a single DocEngine call. The table is scoped to the dataset
// (kb), and merged rows carry doc_id == kb, so filtering on doc_id IN
// deletedDocIDs can only match the per-document products of the deleted docs.
func (w engineWriter) DeleteDocLevelForDocs(ctx context.Context, tenant, kb string, deletedDocIDs []string) error {
	if len(deletedDocIDs) == 0 {
		return nil
	}
	if w.eng == nil {
		return errEngineNotConfigured
	}
	eng := w.eng
	baseName := fmt.Sprintf("ragflow_%s", tenant)
	_, err := eng.DeleteChunks(ctx, map[string]interface{}{
		"doc_id": deletedDocIDs,
	}, baseName, kb)
	return err
}

// StripMergedSources removes deletedDocIDs from the source_doc_ids array of
// every dataset-level (available_int=1) product for the dataset. The query filters
// on source_doc_ids IN deletedDocIDs so the engine only returns rows that
// actually reference a deleted doc (intersection pushed down); the survivors'
// source arrays are rewritten in a single update pass driven by the shared
// pool, and any product whose array became empty is deleted in one call. The
// deleted docs' products themselves are never loaded into memory.
func (w engineWriter) StripMergedSources(ctx context.Context, tenant, kb string, deletedDocIDs []string) error {
	if len(deletedDocIDs) == 0 {
		return nil
	}
	if w.eng == nil {
		return errEngineNotConfigured
	}
	eng := w.eng
	baseName := fmt.Sprintf("ragflow_%s", tenant)
	delSet := make(map[string]bool, len(deletedDocIDs))
	for _, d := range deletedDocIDs {
		delSet[d] = true
	}

	const batchSize = 2000
	var toDeleteIDs []string
	var artifactDeleteIDs []string
	var jobs []CompilerJob
	offset := 0
	for {
		res, err := eng.Search(ctx, &types.SearchRequest{
			IndexNames: []string{baseName},
			KbIDs:      []string{kb},
			// available_int=1 isolates dataset-level rows; source_doc_ids IN
			// deletedDocIDs pushes the intersection test into the engine so only
			// rows that actually reference a deleted doc are returned (Infinity
			// array IN means "contains at least one of").
			Filter: map[string]interface{}{
				"available_int":  1,
				"source_doc_ids": deletedDocIDs,
			},
			SelectFields: []string{"id", "source_doc_ids", "type_kwd", "compile_kwd"},
			// Same reason as the clear sweep: an unordered offset scan can miss a
			// row, and the survivor keeps a deleted document in its sources.
			OrderBy: (&types.OrderByExpr{}).Asc("id"),
			Limit:   batchSize,
			Offset:  offset,
		})
		if err != nil {
			return err
		}
		if len(res.Chunks) == 0 {
			break
		}
		for _, c := range res.Chunks {
			id, _ := c["id"].(string)
			if id == "" {
				continue
			}
			src := kccommon.MetaStringSlice(c, "source_doc_ids")
			kept := make([]string, 0, len(src))
			changed := false
			for _, d := range src {
				if delSet[d] {
					changed = true
					continue
				}
				kept = append(kept, d)
			}
			if !changed {
				continue
			}
			if len(kept) == 0 {
				toDeleteIDs = append(toDeleteIDs, id)
				// A page is retracted in its own commit chain below; any other row
				// is a dataset-level artifact that only this timeline can name.
				if kind := types.CompilationRowType(c); kind != compileKwdWikiPage && kind != compileKwdWikiSection {
					artifactDeleteIDs = append(artifactDeleteIDs, id)
				}
				continue
			}
			keptCopy := append([]string(nil), kept...)
			idCopy := id
			jobs = append(jobs, func() error {
				if err := eng.UpdateChunks(ctx, map[string]interface{}{"id": idCopy},
					map[string]interface{}{"source_doc_ids": keptCopy}, baseName, kb); err != nil {
					return err
				}
				// The row changed without being rewritten, so the history has to
				// record it as it now stands: a snapshot left showing the old source
				// list would hand a restore a row that still points at a deleted
				// document. The row is read back after the update - a partial update
				// only names the fields it moved - and the new source list is what
				// says it moved.
				if row := w.artifactRowAfterUpdate(ctx, baseName, kb, idCopy); row != nil {
					row["source_doc_ids"] = keptCopy
					w.recordArtifactVersions(ctx, kb, []map[string]any{row})
				}
				return nil
			})
		}
		if len(res.Chunks) < batchSize {
			break
		}
		offset += batchSize
	}
	if err := runCompilerJobs(ctx, jobs); err != nil {
		return err
	}
	if len(toDeleteIDs) > 0 {
		// A page that lost its last source document leaves the dataset here, so the
		// timeline has to record the removal with the same fidelity as a delete.
		if recorder := w.versionRecorder(); recorder != nil {
			recorder.RecordRemovals(ctx, tenant, kb, toDeleteIDs, pageRemovalByDocDelete)
		}
		if _, err := eng.DeleteChunks(ctx, map[string]interface{}{
			"id":    toDeleteIDs,
			"kb_id": kb,
		}, baseName, kb); err != nil {
			return err
		}
		w.recordArtifactRemovals(ctx, kb, artifactDeleteIDs)
	}
	return nil
}

// artifactRowAfterUpdate reads a row back after a partial update so the history can
// record the whole of it. A partial update only names the fields it moved, and a
// snapshot rebuilt from those alone would carry a body-less row.
//
// A failed read returns nil: the update has already landed, so failing the compile
// would not undo it - it would only stop the rest of the strip and leave the
// history missing a row that is reported.
func (w engineWriter) artifactRowAfterUpdate(ctx context.Context, baseName, kb, id string) map[string]any {
	if w.eng == nil {
		return nil
	}
	raw, err := w.eng.GetChunk(ctx, baseName, id, []string{kb})
	if err != nil {
		common.Warn("knowledge_compile: failed to read a stripped row back for the artifact history",
			zap.String("kb_id", kb), zap.String("id", id), zap.Error(err))
		return nil
	}
	row, ok := raw.(map[string]interface{})
	if !ok || row == nil {
		return nil
	}
	return row
}

// canonicalKey derives a stable cluster key for a merged product.
func canonicalKey(p kccommon.Product) string {
	if slug, ok := p.Meta["slug"].(string); ok && slug != "" {
		return slug
	}
	if p.Meta["name"] != nil {
		name, _ := p.Meta["name"].(string)
		typ, _ := p.Meta["entity_type"].(string)
		if typ == "" {
			typ, _ = p.Meta["type"].(string)
		}
		if name != "" {
			return hashStr(name + "\x00" + typ)
		}
	}
	return hashStr(p.Content)
}

// datasetLevelID is the dataset-level idempotency key (§11.6): a stable hash of
// (tenant, kb, variant, canonical cluster key).
func datasetLevelID(tenant, kb string, p kccommon.Product) string {
	return hashStr(tenant + "\x00" + kb + "\x00" + string(p.Variant) + "\x00" + canonicalKey(p))
}

func hashStr(s string) string {
	return common.SHA256Hex(s)
}

// mergedInputHash derives a canonical SHA-256 fingerprint of a WriteMerged
// batch's input evidence: the union of source_doc_ids across all products,
// sorted and deduped. Reruns of the same plan (same input documents) share the
// fingerprint, so input_hash_kwd distinguishes "same plan content" across
// executions while plan_kwd separates individual runs.
func mergedInputHash(products []kccommon.Product) string {
	seen := make(map[string]struct{}, 16)
	docs := make([]string, 0, 16)
	for _, p := range products {
		for _, d := range kccommon.MetaStringSlice(p.Meta, "source_doc_ids") {
			if _, ok := seen[d]; ok {
				continue
			}
			seen[d] = struct{}{}
			docs = append(docs, d)
		}
	}
	sort.Strings(docs)
	return hashStr(strings.Join(docs, "\n"))
}

// metaFloat extracts a float64 from a map value that may be boxed as float64,
// int64, int, or string — the engine/JSON round-trip does not guarantee a
// single numeric type. Used to recover create_timestamp_flt so the reader can
// preserve the original creation time across a page merge.
func metaFloat(m map[string]any, key string) (float64, bool) {
	switch v := m[key].(type) {
	case float64:
		return v, true
	case int64:
		return float64(v), true
	case int:
		return float64(v), true
	case string:
		var f float64
		if _, err := fmt.Sscanf(v, "%f", &f); err == nil {
			return f, true
		}
	}
	return 0, false
}

// firstStringSlice extracts a []string from an engine row value, tolerating both
// []string and []any forms; it returns nil when the value is not a string slice.
func structurePayloadAliases(payload map[string]any) []string {
	if payload == nil {
		return nil
	}
	var raw []string
	if s, ok := payload["aliases"].(string); ok {
		if s = strings.TrimSpace(s); s != "" {
			raw = []string{s}
		}
	} else {
		raw = firstStringSlice(payload["aliases"])
	}
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, alias := range raw {
		alias = strings.TrimSpace(alias)
		if alias == "" || seen[alias] {
			continue
		}
		seen[alias] = true
		out = append(out, alias)
	}
	return out
}

func firstStringSlice(v any) []string {
	switch s := v.(type) {
	case []string:
		return s
	case []any:
		out := make([]string, 0, len(s))
		for _, x := range s {
			if str, ok := x.(string); ok {
				out = append(out, str)
			}
		}
		return out
	}
	return nil
}

// KwdToVariant maps a stored compilation kind to its execution variant.
func KwdToVariant(kwd string) (kccommon.Variant, error) {
	switch kwd {
	case compileKwdWikiPage, compileKwdWikiSection, compileKwdWikiEntity, compileKwdWikiRelation:
		return kccommon.VariantWiki, nil
	case string(kccommon.VariantTree), string(kccommon.VariantMindmap):
		return kccommon.Variant(kwd), nil
	}
	// Structure products stamp the inferred compile kind verbatim (hypergraph /
	// list / set / timeline / page_index / graph / ... — see structure.InferType),
	// NOT the collapsed "structure" variant. Map the three fixed structure compile
	// kinds plus any whitelisted template kind through KindToVariant (O2a) so the
	// reader reconstructs structure products instead of dropping them as "unknown
	// kwd" (B1a). Unknown kinds hard-fail.
	switch kwd {
	case "list", "set", "hypergraph":
		return kccommon.VariantStructure, nil
	}
	return kccommon.KindToVariant(kwd)
}

// --- Wiki page graph materialization (wiki_entity / wiki_relation) ---

// Wiki row-role values used by readers and graph projection.
const (
	compileKwdWikiPage      = "wiki_page"
	compileKwdWikiSection   = "wiki_section"
	compileKwdWikiEntity    = "wiki_entity"
	compileKwdWikiRelation  = "wiki_relation"
	compileKwdWikiPageGraph = "wiki_page_graph" // keyword for the wiki page-graph blob, swept on drop
	// Structure is the default execution family when no template kind is supplied.
	compileKwdStructure = "structure"
)

// wikiGraphBatchSize bounds how many graph rows each parallel InsertChunks call
// carries, mirroring writeMergedBatchSize.
const wikiGraphBatchSize = 200

// wikiGraphSourceDocCap bounds the source_doc_ids array stored on a graph row so
// a heavily-shared page does not accumulate an unbounded id list.
const wikiGraphSourceDocCap = 64

// compileKwdForVariant returns the canonical storage kind of an execution variant.
func compileKwdForVariant(v kccommon.Variant) string {
	if v == kccommon.VariantWiki {
		return "wiki"
	}
	return types.CanonicalCompilationKind(string(v))
}

// wikiGraphXXHash derives a stable 16-char hex id (matches
// xxh64().hexdigest()) for a graph node/edge namespaced under the kb.
func wikiGraphXXHash(namespace, kb, key string) string {
	return fmt.Sprintf("%016x", xxhash.Sum64String(namespace+":"+kb+":"+key))
}

// wikiGraphBareKey reduces a full "<page_type>/<slug>" identity (or a bare
// slug) to a canonical bare key used by the graph's reverse slug index. It
// strips any "<page_type>/" prefix and normalizes underscores to hyphens so a
// bare outlink ("dong-zhuo") matches the page whose slug_kwd is
// "entity/dong_zhuo" (or "entity/dong-zhuo") regardless of the LLM's
// underscore-vs-hyphen formatting. Empty strings yield "" (never a valid key).
func wikiGraphBareKey(slug string) string {
	s := strings.TrimSpace(slug)
	if s == "" {
		return ""
	}
	if idx := strings.LastIndex(s, "/"); idx >= 0 && idx < len(s)-1 {
		s = s[idx+1:]
	}
	s = strings.ReplaceAll(s, "_", "-")
	return strings.TrimSpace(s)
}

// tokenizeWikiGraphContent tokenizes entity search text
// `slug + " " + description`; the entity row
// gets no title token column.
func tokenizeWikiGraphContent(tok tokenizer.Tokenizer, slug, description string) (string, string) {
	content := strings.TrimSpace(strings.Join([]string{slug, description}, " "))
	if content == "" {
		return "", ""
	}

	contentLTKS, err := tok.Tokenize(content)
	if err != nil || contentLTKS == "" {
		contentLTKS = content
	}
	contentSMLTKS, err := tok.FineGrainedTokenize(contentLTKS)
	if err != nil || contentSMLTKS == "" {
		contentSMLTKS = contentLTKS
	}
	return contentLTKS, contentSMLTKS
}

// wikiPageProjection is the subset of a merged wiki_page row that the graph
// projection needs. It is reconstructed from the stored display columns (the
// same fields GetWikiGraph reads back), not from the JSON payload.
type wikiPageProjection struct {
	Slug     string
	PageType string
	Title    string
	Aliases  []string
	Summary  string
	// Outlinks are the other wiki pages this page links to (by full
	// "<page_type>/<slug>" identity). These inter-page links are the SOLE source
	// of wiki_relation edges: a wiki_relation row exists iff some page lists
	// another page in its Outlinks (and that target page also exists). No edge
	// comes from entity extraction, co-occurrence, or semantic similarity.
	Outlinks []string
	// SourceDocIDs are the originating document ids that produced this page.
	// For a wiki_relation the stored source_doc_ids is the UNION of both
	// endpoints' SourceDocIDs, so the relation is dropped only once neither
	// endpoint traces to a surviving document.
	SourceDocIDs   []string
	SourceChunkIDs []string
}

// ProjectWikiGraph reads every merged wiki_page for the dataset and
// re-materializes the page graph. See the Writer interface doc for the
// delete-then-insert (non-atomic) contract.
func (w engineWriter) ProjectWikiGraph(ctx context.Context, tenant, kb string) error {
	pages, err := w.loadActiveDocumentWikiPages(ctx, tenant, kb)
	if err != nil {
		return err
	}
	common.Info("knowledge_compile: ProjectWikiGraph load",
		zap.String("kb_id", kb),
		zap.Int("merged_wiki_pages_loaded", len(pages)))
	// Zero pages: the dataset has no wiki graph. Drop any stale graph rows and
	// return — a full reprojection of an empty set would only rewrite nothing.
	if len(pages) == 0 {
		return w.dropWikiGraph(ctx, tenant, kb, true)
	}
	rows, err := w.projectWikiGraphRows(ctx, tenant, kb, pages)
	if err != nil {
		return err
	}
	// delete-then-insert: drop the previous graph first, then write the new one.
	// The rows the new projection keeps are about to be written, so only the ones
	// it no longer produces are retracted in the history; recording a tombstone
	// for a row this same projection re-writes would leave two rows of the same
	// version disagreeing about whether the id exists.
	//
	// The ids are only read when a build keeps tombstones: a build without a
	// recorder has no history to retract from, and the lookup would be an extra
	// engine round trip for nothing.
	var dropped []string
	if _, removals := w.artifactRecorders(); removals != nil {
		dropped = w.datasetArtifactIDs(ctx, tenant, kb, wikiGraphDeleteFilter(kb))
	}
	if err := w.dropWikiGraph(ctx, tenant, kb, false); err != nil {
		return err
	}
	if err := w.insertWikiGraphChunks(ctx, tenant, kb, rows); err != nil {
		return err
	}
	written := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		if id, ok := row["id"].(string); ok {
			written[id] = struct{}{}
		}
	}
	gone := make([]string, 0, len(dropped))
	for _, id := range dropped {
		if _, stillThere := written[id]; !stillThere {
			gone = append(gone, id)
		}
	}
	w.recordArtifactRemovals(ctx, kb, gone)
	return nil
}

// wikiGraphDeleteFilter selects the graph projection rows DropWikiGraph clears.
func wikiGraphDeleteFilter(kb string) map[string]interface{} {
	return map[string]interface{}{
		"kb_id": kb,
		"compile_kwd": []string{
			compileKwdWikiEntity,
			compileKwdWikiRelation,
			compileKwdWikiPageGraph,
		},
	}
}

// datasetArtifactIDs reads the ids a filter would delete. A delete by filter
// leaves nothing behind to say which rows it removed, and the history needs the
// ids: a row the history still calls present is one a restore would bring back.
// A failed read returns what was collected so far, because a partial tombstone
// set is still better than none.
func (w engineWriter) datasetArtifactIDs(ctx context.Context, tenant, kb string, filter map[string]interface{}) []string {
	ids := make([]string, 0, 64)
	for _, row := range w.datasetArtifactRows(ctx, tenant, kb, filter) {
		if id, ok := row["id"].(string); ok && id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// datasetArtifactRows reads the rows a filter would delete, with the two columns
// that say which history owns them. The caller reads them before deleting, because
// a delete by filter leaves nothing behind to say what went.
func (w engineWriter) datasetArtifactRows(ctx context.Context, tenant, kb string, filter map[string]interface{}) []map[string]interface{} {
	if w.eng == nil {
		return nil
	}
	const pageSize = 1000
	rows := make([]map[string]interface{}, 0, pageSize)
	// Every row is needed: the history has to name each id the delete retracts, so
	// this walks the rows rather than asking the engine to aggregate them. The walk
	// is a cursor where the engine has one - an offset scan of a filter-only set has
	// no total order and cannot pass index.max_result_window.
	//
	// A failed read keeps what was collected: a partial tombstone set still
	// restores better than none.
	err := engine.WalkRows(ctx, w.eng, &types.SearchRequest{
		IndexNames:   []string{fmt.Sprintf("ragflow_%s", tenant)},
		KbIDs:        []string{kb},
		SelectFields: []string{"id", "type_kwd", "compile_kwd"},
		Filter:       filter,
		Limit:        pageSize,
	}, func(page []map[string]interface{}) error {
		rows = append(rows, page...)
		return nil
	})
	if err != nil && len(rows) == 0 {
		return nil
	}
	return rows
}

// datasetArtifactClearIDs scans the dataset-level rows a full clear removes, minus
// the page rows: a page is retracted in its own commit chain (the delete path above
// records it there), and a tombstone here as well would give one row two timelines.
//
// The scan is split per predicate instead of reusing the clear's "or" filter, so it
// does not depend on the engine's boolean-should shape matching the delete's.
func (w engineWriter) datasetArtifactClearIDs(ctx context.Context, tenant, kb string) []string {
	ids := make([]string, 0, 128)
	seen := make(map[string]struct{}, 128)
	collect := func(filter map[string]interface{}) {
		for _, row := range w.datasetArtifactRows(ctx, tenant, kb, filter) {
			id, _ := row["id"].(string)
			if id == "" {
				continue
			}
			kind := types.CompilationRowType(row)
			if kind == compileKwdWikiPage || kind == compileKwdWikiSection {
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			ids = append(ids, id)
		}
	}
	collect(map[string]interface{}{"kb_id": kb, "type_kwd": []string{"nav_doc", "nav_cluster"}})
	collect(map[string]interface{}{"kb_id": kb, "scope_kwd": "dataset"})
	return ids
}

// loadActiveDocumentWikiPages loads the immutable document-level page
// contributions that are currently enabled and folds equal slugs without
// touching their content. Graph projection must use these rows instead of the
// LLM-composed dataset page, otherwise disabling one of several contributors
// would leave that contributor's entities and edges in the graph.
func (w engineWriter) loadActiveDocumentWikiPages(ctx context.Context, tenant, kb string) ([]wikiPageProjection, error) {
	if w.eng == nil {
		return nil, errEngineNotConfigured
	}
	eng := w.eng
	enabledIDs, statusAvailable, err := enabledDocumentIDs(ctx, w.db, kb)
	if err != nil {
		return nil, fmt.Errorf("load enabled Wiki documents for graph: %w", err)
	}
	if statusAvailable && len(enabledIDs) == 0 {
		return nil, nil
	}
	const batchSize = 2000
	bySlug := make(map[string]wikiPageProjection)
	for offset := 0; ; offset += batchSize {
		filter := map[string]interface{}{
			"type_kwd": compileKwdWikiPage, "available_int": 0,
			"scope_kwd": "doc", "kb_id": kb,
		}
		if statusAvailable {
			filter["doc_id"] = enabledIDs
		}
		result, err := eng.Search(ctx, &types.SearchRequest{
			IndexNames: []string{fmt.Sprintf("ragflow_%s", tenant)},
			KbIDs:      []string{kb},
			Filter:     filter,
			SelectFields: []string{
				"slug_kwd", "page_type_kwd", "compile_kwd", "entity_type_kwd", "type_kwd", "title_kwd", "entity_names_kwd",
				"summary_with_weight", "outlinks_kwd", "source_doc_ids", "source_chunk_ids",
			},
			Limit: batchSize, Offset: offset,
			OrderBy: (&types.OrderByExpr{}).Asc("slug_kwd").Asc("doc_id"),
		})
		if err != nil {
			return nil, err
		}
		if result == nil || len(result.Chunks) == 0 {
			break
		}
		for _, row := range result.Chunks {
			slug := kccommon.MetaString(row, "slug_kwd")
			if slug == "" {
				continue
			}
			page := bySlug[slug]
			if page.Slug == "" {
				page.Slug = slug
				page.PageType = types.WikiPageCategory(row)
				page.Title = kccommon.MetaString(row, "title_kwd")
				page.Summary = kccommon.MetaString(row, "summary_with_weight")
			}
			page.Aliases = unionStrs(page.Aliases, kccommon.MetaStringSlice(row, "entity_names_kwd"))
			page.Outlinks = unionStrs(page.Outlinks, kccommon.MetaStringSlice(row, "outlinks_kwd"))
			page.SourceDocIDs = unionStrs(page.SourceDocIDs, kccommon.MetaStringSlice(row, "source_doc_ids"))
			page.SourceChunkIDs = unionStrs(page.SourceChunkIDs, kccommon.MetaStringSlice(row, "source_chunk_ids"))
			bySlug[slug] = page
		}
		if len(result.Chunks) < batchSize {
			break
		}
	}
	slugs := make([]string, 0, len(bySlug))
	for slug := range bySlug {
		slugs = append(slugs, slug)
	}
	sort.Strings(slugs)
	pages := make([]wikiPageProjection, 0, len(slugs))
	for _, slug := range slugs {
		pages = append(pages, bySlug[slug])
	}
	return pages, nil
}

// DropWikiGraph deletes every wiki_entity / wiki_relation row for the dataset.
func (w engineWriter) DropWikiGraph(ctx context.Context, tenant, kb string) error {
	return w.dropWikiGraph(ctx, tenant, kb, true)
}

// DeleteMerged removes the dataset-level (available_int=1) wiki merged rows for
// a KB so an incremental build can start from a clean slate. The structural
// filter (kb_id + available_int=1 + wiki page/section compile_kwd variants) is
// the source of truth; it never targets per-document rows (available_int=0) nor
// rows of other tenants / variants, so a wrong tenantID / kb cannot cascade.
func (w engineWriter) DeleteMerged(ctx context.Context, tenant, kb string) error {
	return w.DeleteMergedForVariant(ctx, tenant, kb, []kccommon.Variant{kccommon.VariantWiki})
}

// DeleteMergedForVariant clears the selected dataset outputs, preserving
// document-level compilation inputs. An empty variant set clears all outputs.
func (w engineWriter) DeleteMergedForVariant(ctx context.Context, tenant, kb string, variants []kccommon.Variant) error {
	if w.eng == nil {
		return errEngineNotConfigured
	}
	eng := w.eng
	baseName := fmt.Sprintf("ragflow_%s", tenant)
	if len(variants) == 0 {
		// Navigation roles and searchable wiki outputs are separate from the
		// dataset-scoped structure sweep.
		if !w.datasetStructureSupported() {
			return w.errDatasetStructureUnsupported()
		}
		if recorder := w.versionRecorder(); recorder != nil {
			recorder.RecordAllRemovals(ctx, tenant, kb, pageRemovalByCompilation, false)
		}
		// Read the rows before they go: the clear removes the dataset-level
		// artifacts by filter, and the history has to name them or a restore hands
		// them back. The page rows are read out of that set - their commit chain
		// recorded them above.
		cleared := w.datasetArtifactClearIDs(ctx, tenant, kb)
		_, err := eng.DeleteChunks(ctx, map[string]interface{}{
			"kb_id": kb,
			"or": []map[string]interface{}{
				{"type_kwd": []string{"nav_doc", "nav_cluster"}},
				{"type_kwd": []string{compileKwdWikiPage, compileKwdWikiSection}, "available_int": 1},
			},
		}, baseName, kb)
		if err != nil {
			return fmt.Errorf("delete merged (all variants): %w", err)
		}
		// Clear dataset-scoped outputs after preserving document inputs.
		_, err = eng.DeleteChunks(ctx, map[string]interface{}{
			"kb_id":     kb,
			"scope_kwd": "dataset",
		}, baseName, kb)
		if err != nil {
			return fmt.Errorf("delete merged (structure scope): %w", err)
		}
		w.recordArtifactRemovals(ctx, kb, cleared)
		return nil
	}
	// Each output family has its own role, scope, and visibility constraints.
	for _, v := range variants {
		switch v {
		case kccommon.VariantWiki:
			// wiki merged rows are tagged available_int=1 (distinct from
			// doc-level available_int=0); scope the wiki delete to them only.
			if recorder := w.versionRecorder(); recorder != nil {
				recorder.RecordAllRemovals(ctx, tenant, kb, pageRemovalByCompilation, false)
			}
			if _, err := eng.DeleteChunks(ctx, map[string]interface{}{
				"kb_id":         kb,
				"available_int": 1,
				"type_kwd":      []string{compileKwdWikiPage, compileKwdWikiSection},
			}, baseName, kb); err != nil {
				return fmt.Errorf("delete merged (wiki): %w", err)
			}
		case kccommon.VariantStructure, kccommon.VariantMindmap:
			if !w.datasetStructureSupported() {
				return w.errDatasetStructureUnsupported()
			}
			// structure/mindmap dataset rows are scope_kwd="dataset" +
			// type_kwd ∈ {entity,relation,kg_build_meta} with a raw
			// compile_kwd (timeline/graph/session_graph/mindmap). type_kwd
			// is required: wiki merged rows ALSO carry scope_kwd="dataset" (W5), so
			// a scope-only sweep would wrongly delete wiki merged rows too (review
			// Major). kg_build_meta (the build marker) is deleted together with the
			// entity/relation rows.
			structureFilter := map[string]interface{}{
				"kb_id":     kb,
				"scope_kwd": "dataset",
				"type_kwd":  []string{"entity", "relation", "kg_build_meta"},
			}
			// These are dataset-level artifacts: their retraction has to reach the
			// history, or a restore of a later version hands them back.
			cleared := w.datasetArtifactIDs(ctx, tenant, kb, structureFilter)
			if _, err := eng.DeleteChunks(ctx, structureFilter, baseName, kb); err != nil {
				return fmt.Errorf("delete merged (structure/mindmap): %w", err)
			}
			w.recordArtifactRemovals(ctx, kb, cleared)
		case kccommon.VariantTree:
			// Navigation rows have available_int=0;
			// do NOT add available_int=1 (that would exclude them).
			navFilter := map[string]interface{}{
				"kb_id":    kb,
				"type_kwd": []string{"nav_doc", "nav_cluster"},
			}
			cleared := w.datasetArtifactIDs(ctx, tenant, kb, navFilter)
			if _, err := eng.DeleteChunks(ctx, navFilter, baseName, kb); err != nil {
				return fmt.Errorf("delete merged (nav): %w", err)
			}
			w.recordArtifactRemovals(ctx, kb, cleared)
		}
	}
	return nil
}

// dropWikiGraph is the shared delete path for both ProjectWikiGraph (when the
// page set is empty, or before re-inserting) and DropWikiGraph. It deletes by
// kb_id + compile_kwd IN (the graph buckets), also sweeping any legacy
// wiki_page_graph blob left by an earlier writer so the index does not
// accumulate stale state. The dataset-wide full delete of merged rows is owned
// by DeleteDocLevelForKb elsewhere and is not repeated here.
func (w engineWriter) dropWikiGraph(ctx context.Context, tenant, kb string, recordRemovals bool) error {
	if w.eng == nil {
		return errEngineNotConfigured
	}
	eng := w.eng
	baseName := fmt.Sprintf("ragflow_%s", tenant)
	var dropped []string
	if recordRemovals {
		// Read the ids before they go: the delete is by filter, and the history
		// needs to name what it retracted.
		dropped = w.datasetArtifactIDs(ctx, tenant, kb, wikiGraphDeleteFilter(kb))
	}
	_, err := eng.DeleteChunks(ctx, wikiGraphDeleteFilter(kb), baseName, kb)
	if err != nil {
		return err
	}
	if recordRemovals {
		w.recordArtifactRemovals(ctx, kb, dropped)
	}
	return nil
}

// loadMergedWikiPages scrolls every merged wiki_page product for the dataset.
// It selects only the display columns the projection needs (slug / page_type /
// title / entity_names_kwd (aliases) / summary_with_weight / outlinks_kwd /
// source_doc_ids / source_chunk_ids), never the JSON payload.
func (w engineWriter) loadMergedWikiPages(ctx context.Context, tenant, kb string) ([]wikiPageProjection, error) {
	if w.eng == nil {
		return nil, errEngineNotConfigured
	}
	eng := w.eng
	baseName := fmt.Sprintf("ragflow_%s", tenant)
	const batchSize = 2000
	var out []wikiPageProjection
	offset := 0
	kwdSeen := map[string]int{}
	for {
		res, err := eng.Search(ctx, &types.SearchRequest{
			IndexNames: []string{baseName},
			KbIDs:      []string{kb},
			Filter: map[string]interface{}{
				"type_kwd":      compileKwdWikiPage,
				"available_int": 1,
				"kb_id":         kb,
			},
			SelectFields: []string{
				"slug_kwd", "page_type_kwd", "entity_type_kwd", "type_kwd", "title_kwd",
				"entity_names_kwd", "summary_with_weight", "outlinks_kwd",
				"source_doc_ids", "source_chunk_ids",
				// compile_kwd is selected purely so the query-result telemetry
				// below can confirm the Search filter is honoured (without it the
				// "compile_kwd_seen" audit would always read as {"":n}).
				"compile_kwd",
			},
			Limit:  batchSize,
			Offset: offset,
			// Stable deterministic ordering so the deep-offset pages (beyond ES's
			// default result window) keep a consistent cursor and the engine can
			// switch to search_after instead of failing on deep offset.
			OrderBy: (&types.OrderByExpr{}).Asc("slug_kwd"),
		})
		if err != nil {
			return nil, err
		}
		// Telemetry: surface whether the Search filter is actually honoured. If
		// the returned rows carry compile_kwd other than wiki_page, the engine's
		// Filter map is being ignored and wiki_entity rows leak into the page
		// projection (which then has nothing under compile_kwd=wiki_page).
		for _, c := range res.Chunks {
			kwdSeen[kccommon.MetaString(c, "compile_kwd")]++
		}
		if len(res.Chunks) == 0 {
			break
		}
		for _, c := range res.Chunks {
			p := wikiPageProjection{
				Slug:           kccommon.MetaString(c, "slug_kwd"),
				PageType:       types.WikiPageCategory(c),
				Title:          kccommon.MetaString(c, "title_kwd"),
				Aliases:        kccommon.MetaStringSlice(c, "entity_names_kwd"),
				Summary:        kccommon.MetaString(c, "summary_with_weight"),
				Outlinks:       kccommon.MetaStringSlice(c, "outlinks_kwd"),
				SourceDocIDs:   kccommon.MetaStringSlice(c, "source_doc_ids"),
				SourceChunkIDs: kccommon.MetaStringSlice(c, "source_chunk_ids"),
			}
			out = append(out, p)
		}
		if len(res.Chunks) < batchSize {
			break
		}
		offset += batchSize
	}
	common.Info("knowledge_compile: loadMergedWikiPages query result",
		zap.String("kb_id", kb),
		zap.Int("rows_returned", len(out)),
		zap.Any("compile_kwd_seen", kwdSeen))
	return out, nil
}

// projectWikiGraphRows builds the wiki_entity / wiki_relation chunk documents
// from a full projection of the dataset's merged wiki pages.
//
// Graph model (mirrors the writer in )
//   - One wiki_entity row per merged wiki page (node = page).
//   - One wiki_relation row per inter-page outlink: a page lists another page
//     in its Outlinks, and that target page also exists in the projection.
//     Thus the EDGES of this graph are exclusively the mutual links BETWEEN
//     wiki pages (page A outlinks to page B => edge A->B). No edge originates
//     from entity extraction, co-occurrence, or semantic similarity.
//
// Both entities and relations are keyed on the full "<page_type>/<slug>"
// identity (matching Go wiki input), so a bare slug collision across page types
// is impossible. A relation whose target page is absent from this projection (a
// dangling edge, e.g. the target was pruned/deleted) is skipped, as is a
// self-loop (src == tgt) — the graph is rebuilt from a consistent read each
// time, so cross-batch dangling edges cannot accumulate.
func (w engineWriter) projectWikiGraphRows(ctx context.Context, tenant, kb string, pages []wikiPageProjection) ([]map[string]interface{}, error) {
	tok, err := w.datasetTokenizer(ctx, kb)
	if err != nil {
		return nil, err
	}
	// Sort pages deterministically by full slug before building the indexes so
	// the outcome is reproducible across reprojections. The engine's row order
	// is otherwise scroll-order dependent, which made bare-slug first-match
	// resolution flip between runs.
	sort.SliceStable(pages, func(i, j int) bool {
		return pages[i].Slug < pages[j].Slug
	})
	bySlug := make(map[string]wikiPageProjection, len(pages))
	// Bare-slug index so inter-page outlinks match regardless of whether they
	// were emitted as a full "<page_type>/<slug>" identity or a bare slug. The
	// LLM writes wikitext links using bare slugs (and may mix "_" vs "-"), so
	// the wiki_page outlinks_kwd in ES is frequently bare; matching only the
	// full slug would silently drop every relation (graph has nodes, no edges).
	//
	// A bare key shared by two pages (e.g. "entity/foo" and "concept/foo" both
	// reduce to "foo") is ambiguous; such links resolve to nothing rather than
	// nondeterministically flipping between pages across runs.
	byBareSlug := make(map[string]wikiPageProjection, len(pages))
	bareAmbiguous := make(map[string]bool, len(pages))
	for _, p := range pages {
		if p.Slug == "" {
			continue
		}
		bySlug[p.Slug] = p
		if b := wikiGraphBareKey(p.Slug); b != "" {
			if prev, ok := byBareSlug[b]; ok {
				if prev.Slug != p.Slug {
					bareAmbiguous[b] = true
				}
			} else {
				byBareSlug[b] = p
			}
		}
	}

	rows := make([]map[string]interface{}, 0, len(bySlug))
	seen := make(map[string]bool, len(bySlug))
	for _, p := range bySlug {
		entityID := wikiGraphXXHash("wiki_entity", kb, p.Slug)
		if seen[entityID] {
			continue
		}
		seen[entityID] = true

		weight := len(p.Outlinks) // raw outlink count; 0 is allowed
		// canvas payload: aliases /
		// description / type live inside it. No such columns exist, and Infinity
		// rejects an insert naming one.
		content, err := json.Marshal(map[string]any{
			"slug":        p.Slug,
			"name":        p.Title,
			"aliases":     p.Aliases,
			"description": p.Summary,
			"type":        p.PageType,
			"weight":      weight,
		})
		if err != nil {
			return nil, err
		}
		contentLTKS, contentSMLTKS := tokenizeWikiGraphContent(tok, p.Slug, p.Summary)
		rows = append(rows, map[string]interface{}{
			"id":                  entityID,
			"doc_id":              kb,
			"kb_id":               kb,
			"available_int":       1,
			"compile_kwd":         "wiki",
			"type_kwd":            compileKwdWikiEntity,
			"scope_kwd":           "dataset",
			"entity_type_kwd":     p.PageType,
			"slug_kwd":            p.Slug,
			"title_kwd":           p.Title,
			"weight_int":          weight,
			"source_chunk_ids":    p.SourceChunkIDs,
			"source_doc_ids":      capSourceDocs(p.SourceDocIDs),
			"content_ltks":        contentLTKS,
			"content_sm_ltks":     contentSMLTKS,
			"content_with_weight": string(content),
		})

		// Relations: one edge per outlink whose target page exists in this
		// projection. A target may be a full "<page_type>/<slug>" identity or a
		// bare slug (the latter is what the LLM emits in wikitext links); resolve
		// both so a bare outlink still produces an edge.
		for _, tgt := range p.Outlinks {
			tp, ok := bySlug[tgt]
			if !ok {
				// Bare-slug outlink: normalize (strip prefix, "_"->"-") and look
				// up the reverse index. Keeps the canonical full slug for the
				// stored relation so from/to are consistent with slug_kwd. An
				// ambiguous bare key (mapped to more than one page) resolves to
				// nothing instead of nondeterministically choosing one.
				if bare := wikiGraphBareKey(tgt); bare != "" && !bareAmbiguous[bare] {
					tp, ok = byBareSlug[bare]
					if ok {
						tgt = tp.Slug
					}
				}
			}
			if !ok {
				continue // dangling edge: target page not in this projection
			}
			if tgt == p.Slug {
				continue // self-loop: skip src == tgt (full or bare slug)
			}
			relID := wikiGraphXXHash("wiki_relation", kb, p.Slug+":"+tgt)
			if seen[relID] {
				continue
			}
			seen[relID] = true
			relContent, err := json.Marshal(map[string]any{
				"from": p.Slug,
				"to":   tgt,
			})
			if err != nil {
				return nil, err
			}
			srcDocs := unionCap(p.SourceDocIDs, tp.SourceDocIDs)
			rows = append(rows, map[string]interface{}{
				"id":                  relID,
				"doc_id":              kb,
				"kb_id":               kb,
				"available_int":       1,
				"compile_kwd":         "wiki",
				"type_kwd":            compileKwdWikiRelation,
				"scope_kwd":           "dataset",
				"from_kwd":            p.Slug,
				"to_kwd":              tgt,
				"source_doc_ids":      srcDocs,
				"content_with_weight": string(relContent),
			})
		}
	}
	var relCount, entCount int
	for _, r := range rows {
		switch r["type_kwd"] {
		case compileKwdWikiRelation:
			relCount++
		case compileKwdWikiEntity:
			entCount++
		}
	}
	common.Info("knowledge_compile: projectWikiGraphRows result",
		zap.String("kb_id", kb),
		zap.Int("pages_projected", len(bySlug)),
		zap.Int("wiki_entity_rows", entCount),
		zap.Int("wiki_relation_rows", relCount))
	return rows, nil
}

// insertWikiGraphChunks shards the graph rows and drives the inserts through the
// shared global pool, mirroring WriteMerged.
func (w engineWriter) insertWikiGraphChunks(ctx context.Context, tenant, kb string, rows []map[string]interface{}) error {
	if len(rows) == 0 {
		return nil
	}
	if w.eng == nil {
		return errEngineNotConfigured
	}
	eng := w.eng
	baseName := fmt.Sprintf("ragflow_%s", tenant)
	jobs := make([]CompilerJob, 0, (len(rows)+wikiGraphBatchSize-1)/wikiGraphBatchSize)
	for start := 0; start < len(rows); start += wikiGraphBatchSize {
		end := start + wikiGraphBatchSize
		if end > len(rows) {
			end = len(rows)
		}
		batch := rows[start:end]
		jobs = append(jobs, func() error {
			_, err := eng.InsertChunks(ctx, batch, baseName, kb, "")
			return err
		})
	}
	if err := runCompilerJobs(ctx, jobs); err != nil {
		return err
	}
	// Graph rows are dataset-level too: nothing else records them, so a restore
	// would lose the projection without this.
	w.recordArtifactVersions(ctx, kb, rows)
	return nil
}

// capSourceDocs returns up to wikiGraphSourceDocCap source doc ids.
func capSourceDocs(ids []string) []string {
	if len(ids) <= wikiGraphSourceDocCap {
		return ids
	}
	return ids[:wikiGraphSourceDocCap]
}

// unionCap returns the union of two doc-id lists, capped at wikiGraphSourceDocCap.
func unionCap(a, b []string) []string {
	seen := make(map[string]bool, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, id := range a {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, id := range b {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return capSourceDocs(out)
}
