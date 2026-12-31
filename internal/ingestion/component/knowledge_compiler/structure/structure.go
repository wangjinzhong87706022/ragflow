// Package structure implements the "structure" variant of KnowledgeCompiler:
// document-level structure compilation (list / set / hypergraph — the graph
// kind) as a two-stage entity → relation LLM extraction with template-driven
// prompts, followed by LLM-judged in-run merge dedup. Stage semantics and
// prompts mirror ; the
// Go port keeps all intermediate state in memory (no ES reads/writes).
package structure

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"ragflow/internal/agent/runtime"
	appcommon "ragflow/internal/common"
	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

// batchSubmitter fans out the MAP-stage extraction jobs on the process-wide
// knowledge-compilation pool. It is injected by the knowledge_compiler wiring
// (component.go) so every stage shares one vCPU-sized concurrency bound; when
// nil the batches run sequentially (the historic default).
var batchSubmitter func(ctx context.Context, jobs []func() error) error

// SetBatchSubmitter installs the shared-pool fan-out used by Run's MAP stage.
// Pass nil to revert to serial execution.
func SetBatchSubmitter(submit func(ctx context.Context, jobs []func() error) error) {
	batchSubmitter = submit
}

// runBatches executes the MAP-stage jobs. When a shared-pool submitter is
// wired in, the jobs run concurrently under the single process-wide, vCPU-sized
// compiler-pool concurrency bound; otherwise they run sequentially. On any
// error the first non-nil error is returned after all jobs settle — the global
// pool is never StopWait'd, so an error here does not disrupt other stages.
func runBatches(ctx context.Context, jobs []func() error) error {
	if len(jobs) == 0 {
		return nil
	}
	if batchSubmitter != nil {
		return batchSubmitter(ctx, jobs)
	}
	for _, j := range jobs {
		if err := j(); err != nil {
			return err
		}
	}
	return nil
}

// structureInputBudget mirrors _build_chunk_batches' default mode:
// input_budget = max(int(max_length * INPUT_UTILIZATION) - prompt_overhead, 1024)
// with INPUT_UTILIZATION = 0.5 and prompt_overhead
// the larger of the two stage prompts. A batch is one LLM call's whole input,
// so a budget that ignores the model window changes how many calls a document
// takes — and with it which entities land in which batch.
func structureInputBudget(modelContextLen, promptOverhead int) int {
	const (
		utilization = 0.5
		floor       = 1024
	)
	if modelContextLen <= 0 {
		return 0
	}
	budget := int(float64(modelContextLen)*utilization) - promptOverhead
	if budget < floor {
		budget = floor
	}
	return budget
}

// structureBatchCap returns the optional STRUCT_MAX_CHUNKS_PER_BATCH override
// (0 means off). appcommon.GetEnvInt falls back to 0 on an unset or unparseable
// value, so the caller only needs to check cap > 0.
func structureBatchCap() int {
	v := appcommon.GetEnvInt("STRUCT_MAX_CHUNKS_PER_BATCH", 0)
	if v <= 0 {
		return 0
	}
	return v
}

// structureDefaultBatchTokens caps one extraction batch even when the model
// context window is much larger. Packing a whole 30k-token document into one
// call dilutes attention and risks hitting the model's generation cap; smaller
// batches keep entity/relation output complete and within max_output.
const structureDefaultBatchTokens = 12000

// structureBatchTokenCap returns the per-batch token cap. Defaults to
// structureDefaultBatchTokens; set STRUCT_MAX_TOKENS_PER_BATCH<=0 to disable.
func structureBatchTokenCap() int {
	v := appcommon.GetEnvInt("STRUCT_MAX_TOKENS_PER_BATCH", structureDefaultBatchTokens)
	if v <= 0 {
		return 0
	}
	return v
}

// Run executes the structure variant:
//  1. MAP — per-batch two-stage (node → edge) extraction, parallel across
//     batches, results kept in batch order (mirrors _run_chunked_pipeline).
//  2. DEDUP — sequential LLM-judged merge in batch order, grouped by
//     relation endpoints, then a relation-rewrite pass for entity aliases
//     (mirrors _struct_local_dedup).
//  3. KIND POST-PROCESSING — chain validation and kind-specific cleanup.
//  4. GRAPH — one compact {"entities","relations"} summary row (mirrors
//     _struct_rebuild_graph_json).
//
// It never writes ES; the downstream writer persists the returned products.
func Run(ctx context.Context, deps common.Deps, param common.Param, inputs common.Inputs) (common.Outputs, error) {
	parserConfig, _ := inputs.VariantSpecific["parser_config"].(map[string]any)
	compileType := InferType(parserConfig)
	if err := common.RequireCompilationFeature(string(compileType)); err != nil {
		return common.Outputs{}, err
	}
	switch compileType {
	case TypeList, TypeSet, TypeHypergraph:
	default:
		if _, err := common.KindToVariant(string(compileType)); err != nil {
			return common.Outputs{}, err
		}
	}
	docID := common.FirstNonEmpty(inputs.DocID, deps.DatasetID, "unknown")
	llmID := common.FirstNonEmpty(param.LLMID, inputs.LLMID)
	cfg := CompileConfig{
		LLMID:        llmID,
		Type:         compileType,
		TenantID:     deps.TenantID,
		DocID:        docID,
		Variant:      common.VariantStructure,
		Lang:         param.Language,
		ParserConfig: parserConfig,
		TemplateID:   param.TemplateID,
	}

	nodePrompt, edgePromptTmpl := HypergraphPrompts(parserConfig, param.Language)
	gateMode := EvidenceGateMode(parserConfig)

	// ---- MAP ----
	// Prompt overhead is the larger of the two stage prompts, subtracted from
	// the window-derived input budget. The tokenizer is optional (offline tests
	// wire none); without it both the overhead and PackBatches use the
	// dependency-free estimate.
	promptOverhead := common.EstimateTokens(nodePrompt)
	if t := common.EstimateTokens(edgePromptTmpl); t > promptOverhead {
		promptOverhead = t
	}
	if deps.Tokenizer != nil {
		promptOverhead = deps.Tokenizer.NumTokens(nodePrompt)
		if t := deps.Tokenizer.NumTokens(edgePromptTmpl); t > promptOverhead {
			promptOverhead = t
		}
	}
	budget := structureInputBudget(deps.ModelContextLen, promptOverhead)
	if budget <= 0 {
		// Model window unknown (the wiring did not set it): keep the historic
		// conservative constant rather than guessing a large window.
		budget = 4096
	}
	if cap := structureBatchTokenCap(); cap > 0 && budget > cap {
		budget = cap
	}
	batches := common.PackBatches(inputs.Chunks, budget, deps.Tokenizer)
	// _STRUCT_MAX_CHUNKS_PER_BATCH: optional chunk-count cap
	// per extraction batch (0 = window-packed only — a heading has to see its
	// whole section to own it; the 4-per-batch rule belongs to tree's claim
	// harvesting). Overridable for benchmarking, mirrored verbatim.
	if cap := structureBatchCap(); cap > 0 {
		batches = capBatchChunkCount(batches, cap)
	}
	runtime.ReportProgressMessage(ctx, "Compiler", fmt.Sprintf(
		"%s-template: %d chunk(s) -> %d batch(es)", compileType, len(inputs.Chunks), len(batches)))
	// Extraction and embedding are two phases (upstream): the pool workers only
	// extract; buildRows (which calls Embed.Encode) runs serially afterwards so
	// embedding batch jobs are never nested inside a compiler-pool worker.
	type extractedBatch struct {
		nodes, edges []map[string]any
		batchIDs     []string
		text         string
		chunkTexts   map[string]string
	}
	extracted := make([]extractedBatch, len(batches))
	batchErrors := make([]error, len(batches))
	failedBatchChunks := make([][]string, len(batches))
	perBatch := make([][]common.Product, len(batches))
	jobs := make([]func() error, 0, len(batches))
	// The progress callback is supplied by the caller and is not required to be
	// goroutine-safe; pool workers report out of order, so serialise it.
	var progressMu sync.Mutex
	// LLM extraction owns 80%; the four subsequent phases share the remainder.
	mapWindow := deps.Progress
	mapWindow.Span *= 0.8
	remainingWindow := deps.Progress
	remainingWindow.Base += mapWindow.Span
	remainingWindow.Span -= mapWindow.Span
	mapDone := mapWindow.WithPhase("batch:map").Counter(ctx, len(batches))
	for i, batch := range batches {
		i, batch := i, batch
		jobs = append(jobs, func() error {
			runtime.ReportProgressMessage(ctx, "Compiler", fmt.Sprintf(
				"%s-template: extracting batch %d/%d", compileType, i+1, len(batches)))
			packed, batchIDs := PackBatch(batch)
			if len(batchIDs) == 0 {
				mapDone()
				return nil
			}
			nodes, edges, err := extractHypergraph(ctx, deps, cfg, nodePrompt, edgePromptTmpl, packed)
			if err != nil {
				wrapped := fmt.Errorf("batch %d/%d (%d chunk(s): %s): %w",
					i+1, len(batches), len(batchIDs), strings.Join(batchIDs, ", "), err)
				batchErrors[i] = wrapped
				failedBatchChunks[i] = batchIDs
				progressMu.Lock()
				runtime.ReportProgressMessage(ctx, "Compiler", fmt.Sprintf(
					"%s-template: batch %d/%d failed, %d chunk(s) not compiled (%s): %s",
					compileType, i+1, len(batches), len(batchIDs), strings.Join(batchIDs, ", "), err.Error()))
				progressMu.Unlock()
				return wrapped
			}
			// Evidence gate (mirrors _struct_process_batch): validate
			// quotes while the batch's source text is still in hand. It is
			// pure validation — no embedding — so it stays inside the worker,
			// and the vectors buildRows builds later are computed from the
			// surviving payload. Relations are gated only when the template
			// asked them to carry evidence.
			textByID := batchTextByID(batch)
			if len(textByID) > 0 {
				nodes, _, _ = ValidatePayloadEvidence(nodes, textByID, gateMode)
				if len(edges) > 0 && RelationExpectsEvidence(parserConfig) {
					edges, _, _ = ValidatePayloadEvidence(edges, textByID, gateMode)
				}
			}
			// Keep embedding out of the compiler-pool worker. buildRows calls
			// Embed.Encode, which may submit its own batch jobs to that pool;
			// the serial loop after runBatches owns it.
			sourceText := ""
			for _, text := range textByID {
				sourceText += "\n" + text
			}
			extracted[i] = extractedBatch{nodes: nodes, edges: edges, batchIDs: batchIDs, text: sourceText, chunkTexts: textByID}
			progressMu.Lock()
			runtime.ReportProgressMessage(ctx, "Compiler", fmt.Sprintf(
				"%s-template: batch %d/%d done: %d entities, %d relations",
				compileType, i+1, len(batches), len(nodes), len(edges)))
			progressMu.Unlock()
			mapDone()
			return nil
		})
	}
	// The extraction batches are LLM-bounded, not CPU-bounded: run them on the
	// shared global compiler pool (vCPU-sized) when a submitter is wired in,
	// otherwise fall back to serial execution (historic default).
	if err := runBatches(ctx, jobs); err != nil {
		if summary := summarizeBatchFailures(batchErrors, failedBatchChunks, len(batches), len(inputs.Chunks)); summary != nil {
			return common.Outputs{}, summary
		}
		return common.Outputs{}, err
	}
	mapWindow.Report(ctx, 1)
	// Embed each extracted batch serially after all MAP jobs have returned.
	// This avoids nesting Embed.Encode (and its batch jobs) inside a worker
	// already occupied by the shared compiler pool.
	// Batches whose chunks carried no text never reach buildRows. Count only
	// the batches that will actually embed so the position reaches its total.
	embeddable := 0
	for _, result := range extracted {
		if len(result.batchIDs) > 0 {
			embeddable++
		}
	}
	allChunkTexts := make(map[string]string)
	for _, result := range extracted {
		for chunkID, text := range result.chunkTexts {
			allChunkTexts[chunkID] = text
		}
	}
	rowCount := 0
	embedded := 0
	filterFolded := 0
	for i, result := range extracted {
		if len(result.batchIDs) == 0 {
			continue
		}
		nodes, edges := result.nodes, result.edges
		if compileType == TypeHypergraph && len(result.chunkTexts) > 0 {
			var folded int
			nodes, edges, _, folded = filterGraphCandidates(nodes, edges, parserConfig, allChunkTexts)
			filterFolded += folded
		}
		rows, err := buildRows(ctx, deps, cfg, nodes, edges, result.batchIDs, sortedChunkIDs(allChunkTexts), result.text)
		if err != nil {
			runtime.ReportProgressMessage(ctx, "Compiler", fmt.Sprintf(
				"%s-template: embedding failed, %d chunk(s) not compiled (%s): %s",
				compileType, len(result.batchIDs), strings.Join(result.batchIDs, ", "), err.Error()))
			return common.Outputs{}, fmt.Errorf("embed batch %d/%d (%d chunk(s): %s): %w",
				i+1, len(extracted), len(result.batchIDs), strings.Join(result.batchIDs, ", "), err)
		}
		perBatch[i] = rows
		rowCount += len(rows)
		embedded++
		// Report the embed batch position (not a row count, which is unknown
		// before the loop), counting only batches that actually embed.
		remainingWindow.Sub(0, 4).WithPhase("batch:embed").ReportPosition(ctx, uint32(embedded), uint32(embeddable))
		runtime.ReportProgressMessage(ctx, "Compiler", fmt.Sprintf(
			"%s-template: embedded batch %d/%d (%d rows so far)", compileType, embedded, embeddable, rowCount))
	}
	runtime.ReportProgressMessage(ctx, "Compiler", fmt.Sprintf(
		"%s-template: deduplicating %d row(s)", compileType, rowCount))

	remainingWindow.Sub(0, 4).Report(ctx, 1)
	// ---- DEDUP ----
	// Sequential in batch order so merge outcomes are deterministic and match
	// _struct_local_dedup (which folds docs in list order)
	srcField, tgtField := RelationMemberFields(cfg.ParserConfig)
	decider := NewLLMMergeDecider(deps.Chat, llmID, deps.Embed, param.SimilarityThreshold)
	decider.SetRelationMembers(srcField, tgtField)
	deduper := NewGroupedDeduper(decider)
	dedupDone := remainingWindow.Sub(1, 4).WithPhase("row:dedup").Counter(ctx, rowCount)
	for _, rows := range perBatch {
		for _, row := range rows {
			if err := deduper.Add(ctx, row); err != nil {
				return common.Outputs{}, err
			}
			dedupDone()
		}
	}
	remainingWindow.Sub(1, 4).Report(ctx, 1)
	if err := deduper.RewriteRelations(ctx, decider.Aliases(), deps.Embed); err != nil {
		return common.Outputs{}, err
	}
	remainingWindow.Sub(2, 4).Report(ctx, 1)
	stats := deduper.Stats()
	prods := common.FilterOrphanRelations(filterSelfLoopRelations(deduper.Rows()))
	if compileType == TypeHypergraph {
		var err error
		prods, err = anchorAlignmentEntities(ctx, deps, cfg, prods, allChunkTexts)
		if err != nil {
			return common.Outputs{}, err
		}
		prods, err = repairHeadingOrphanRelations(ctx, deps, cfg, prods, allChunkTexts)
		if err != nil {
			return common.Outputs{}, err
		}
		prods, err = groundEntityProducts(ctx, deps, cfg, prods, allChunkTexts)
		if err != nil {
			return common.Outputs{}, err
		}
		prods = common.FilterOrphanRelations(filterSelfLoopRelations(prods))
	}
	runtime.ReportProgressMessage(ctx, "Compiler", fmt.Sprintf(
		"%s-template: dedup done: %d row(s), %d duplicate(s) dropped",
		compileType, len(prods), stats.DuplicatesDropped))

	// ---- KIND POST-PROCESSING ----
	// Chain relations must form a strict linear chain.
	if isChainKind(compileType) {
		chunksByID := make(map[string]string, len(inputs.Chunks))
		for _, ch := range inputs.Chunks {
			if id := ch.ID; id != "" {
				chunksByID[id] = common.FirstNonEmpty(ch.Text, ch.Content)
			}
		}
		prods = validateAndCorrectChain(ctx, deps, llmID, prods, chunksByID, compileType)
	}
	prods = postprocessAdditionalKind(compileType, prods)
	prods, err := sanitizeProductDescriptions(ctx, deps, cfg, prods)
	if err != nil {
		return common.Outputs{}, err
	}
	prods, err = backfillProductEvidence(ctx, deps, cfg, prods, allChunkTexts)
	if err != nil {
		return common.Outputs{}, err
	}

	// stamps the inferred compile kind (list/set/hypergraph) as each
	// row's compile_kwd; the chunk converter picks it up from Meta.
	for i := range prods {
		prods[i].Meta["compile_kwd"] = string(compileType)
	}

	// The deduplicated entity/relation products are the whole output; the
	// component merges them into the upstream chunk stream. (The compact graph
	// blob was removed: knowledge_graph_kwd="graph" is no longer a storage row,
	// which also saves one embedding call per compile.)
	products := append([]common.Product{}, prods...)
	runtime.ReportProgressMessage(ctx, "Compiler", fmt.Sprintf(
		"%s-template: produced %d row(s)", compileType, len(products)))

	out := common.Outputs{
		Products:          products,
		DuplicatesDropped: stats.DuplicatesDropped + filterFolded,
	}
	return out, nil
}

// summarizeBatchFailures aggregates the failed extraction batches into one
// diagnostic carrying the failure count, the affected chunk count, and the
// first error chain. Successful batches that simply extracted no entities are
// never reported as failures.
func summarizeBatchFailures(batchErrors []error, failedChunks [][]string, totalBatches, totalChunks int) error {
	errs := make([]error, 0, len(batchErrors))
	chunks := make([]string, 0)
	seen := make(map[string]struct{})
	for i, err := range batchErrors {
		if err == nil {
			continue
		}
		errs = append(errs, err)
		for _, id := range failedChunks[i] {
			if id == "" {
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			chunks = append(chunks, id)
		}
	}
	if len(errs) == 0 {
		return nil
	}
	return fmt.Errorf("%d/%d extraction batch(es) failed; %d/%d chunk(s) not compiled (%s): %w",
		len(errs), totalBatches, len(chunks), totalChunks, strings.Join(chunks, ", "), errors.Join(errs...))
}

// capBatchChunkCount splits window-packed batches into sub-batches of at most
// cap chunks ( batch_size_cap greedy mode, chunk-count cutoff). Order is
// preserved; PackBatch labels are per-batch positional so sub-batches renumber
// from C1 exactly like freshly packed batches.
func capBatchChunkCount(batches [][]common.Chunk, cap int) [][]common.Chunk {
	if cap < 1 {
		return batches
	}
	var out [][]common.Chunk
	for _, b := range batches {
		for start := 0; start < len(b); start += cap {
			end := start + cap
			if end > len(b) {
				end = len(b)
			}
			out = append(out, b[start:end])
		}
	}
	return out
}
