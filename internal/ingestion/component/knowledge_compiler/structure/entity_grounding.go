package structure

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

// groundEntityProducts repairs or prunes entity products whose names are not
// grounded in their cited chunks after anchor and heading post-processing.
// Each ungrounded entity is handled in order:
//  1. repair its source_chunk_ids when another chunk contains the name;
//  2. rename it to a grounded alias/alignment form when one exists;
//  3. drop it otherwise.
//
// Renamed entities have their relation endpoints rewritten, and the caller
// runs FilterOrphanRelations so edges to dropped entities disappear.
func groundEntityProducts(ctx context.Context, deps common.Deps, cfg CompileConfig, prods []common.Product, chunkTexts map[string]string) ([]common.Product, error) {
	if len(chunkTexts) == 0 || len(prods) == 0 {
		return prods, nil
	}
	chunkIDs := sortedChunkIDs(chunkTexts)
	nameField := EntityIDField(cfg.ParserConfig)
	renames := map[string]string{}

	out := make([]common.Product, 0, len(prods))
	reembedIdx := make([]int, 0)
	reembedTexts := make([]string, 0)

	for _, prod := range prods {
		if common.MetaString(prod.Meta, "kind") != "entity" {
			out = append(out, prod)
			continue
		}
		payload := parsePayload(prod.Content)
		if payload == nil {
			out = append(out, prod)
			continue
		}
		name := strings.TrimSpace(stringOf(payload[nameField]))
		if name == "" {
			name = strings.TrimSpace(entityName(payload))
		}
		typ := strings.ToLower(strings.TrimSpace(stringOf(payload["type"])))
		if name == "" {
			out = append(out, prod)
			continue
		}
		citedChunks := citedChunkTexts(payload, chunkTexts)
		cited := strings.Join(citedChunks, "\n")
		if entityNameGroundedInChunks(name, typ, citedChunks) {
			out = append(out, prod)
			continue
		}

		// 1. Repair citations when another chunk in the document grounds the
		// existing name (including matchAny/require special anchor rows).
		allowedChunks := chunkTextSet(chunkTexts)
		if support := entitySupportingChunkIDs(name, typ, chunkIDs, chunkTexts, 3); len(support) > 0 {
			cited := unionChunkIDs(support, payloadEvidenceChunkIDs(payload, allowedChunks))
			payload["source_chunk_ids"] = cited
			updated := rebuildEntityProduct(prod, payload, cfg, cited)
			out = append(out, updated)
			continue
		}

		// 2. Rename to a grounded alias or alignment form.
		newName, support := chooseGroundedEntityName(payload, name, typ, cited, chunkIDs, chunkTexts)
		if newName == "" {
			// 3. No grounded surface form exists: prune the entity.
			continue
		}
		oldName := name
		payload["name"] = newName
		if nameField != "name" {
			payload[nameField] = newName
		}
		finalIDs := unionChunkIDs(payload["source_chunk_ids"], payloadEvidenceChunkIDs(payload, allowedChunks))
		if support != nil {
			finalIDs = unionChunkIDs(support, finalIDs)
		}
		payload["source_chunk_ids"] = finalIDs
		if oldName != "" && oldName != newName && mentionGroundedInText(oldName, cited) {
			appendAliasPayload(payload, oldName)
		}
		renames[oldName] = newName
		updated := rebuildEntityProduct(prod, payload, cfg, finalIDs)
		out = append(out, updated)
		reembedIdx = append(reembedIdx, len(out)-1)
		reembedTexts = append(reembedTexts, payloadDescription(payload))
	}

	if len(reembedIdx) > 0 && deps.Embed != nil {
		vectors, err := deps.Embed.Encode(ctx, reembedTexts)
		if err != nil {
			return nil, err
		}
		if len(vectors) != len(reembedIdx) {
			return nil, fmt.Errorf("knowledge_compiler: entity grounding embedding count mismatch (%d vs %d)", len(vectors), len(reembedIdx))
		}
		for k, idx := range reembedIdx {
			out[idx].Vector = vectors[k]
		}
	}
	if len(renames) > 0 {
		var err error
		out, err = rewriteRelationProducts(ctx, deps, cfg, out, renames)
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func rebuildEntityProduct(prod common.Product, payload map[string]any, cfg CompileConfig, chunkIDs []string) common.Product {
	content := payloadJSON(payload)
	prod.Content = content
	idParts := []string{content, cfg.DocID}
	if cfg.TemplateID != "" {
		idParts = append(idParts, cfg.TemplateID)
	}
	prod.ID = common.StableRowID(idParts...)
	if prod.Meta == nil {
		prod.Meta = map[string]any{}
	}
	if name := strings.TrimSpace(entityName(payload)); name != "" {
		prod.Meta["name"] = name
	}
	if description := strings.TrimSpace(stringOf(payload["description"])); description != "" {
		prod.Meta["description"] = description
	}
	if chunkIDs != nil {
		cleaned := make([]string, 0, len(chunkIDs))
		for _, id := range chunkIDs {
			if id = strings.TrimSpace(id); id != "" {
				cleaned = append(cleaned, id)
			}
		}
		prod.Meta["source_chunk_ids"] = cleaned
	}
	return prod
}

func chunkTextSet(chunkTexts map[string]string) map[string]bool {
	allowed := make(map[string]bool, len(chunkTexts))
	for id := range chunkTexts {
		allowed[id] = true
	}
	return allowed
}

func citedChunkTexts(payload map[string]any, chunkTexts map[string]string) []string {
	ids := rawChunkIDList(payload["source_chunk_ids"])
	texts := make([]string, 0, len(ids))
	for _, id := range ids {
		if text := chunkTexts[strings.TrimSpace(id)]; strings.TrimSpace(text) != "" {
			texts = append(texts, text)
		}
	}
	return texts
}

func entityNameGroundedInChunks(name, entityType string, citedTexts []string) bool {
	if strings.TrimSpace(name) == "" {
		return false
	}
	if mentionGroundedInText(name, strings.Join(citedTexts, "\n")) {
		return true
	}
	row := alignmentRowFor(entityType, name)
	if row == nil || (len(row.matchAny) == 0 && len(row.require) == 0) {
		return false
	}
	// A special anchor row synthesizes its canonical name from matchAny and
	// require tokens; treat the row as grounded when a cited chunk satisfies
	// the same predicate matchAlignmentAnchor uses.
	for _, text := range citedTexts {
		if alignmentAnchorSpecialMatches(*row, text) {
			return true
		}
	}
	return false
}

func alignmentAnchorSpecialMatches(row alignmentRow, text string) bool {
	if len(row.matchAny) == 0 && len(row.require) == 0 {
		return false
	}
	if strings.TrimSpace(text) == "" {
		return false
	}
	normText := normMention(text)
	if len(row.matchAny) > 0 {
		matched := false
		for _, token := range row.matchAny {
			if alignmentAnchorTokenPresent(token, text, normText) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	for _, required := range row.require {
		if !alignmentAnchorTokenPresent(required, text, normText) {
			return false
		}
	}
	return true
}

func entityNameGroundedInChunk(name, entityType, text string) bool {
	if mentionGroundedInText(name, text) {
		return true
	}
	row := alignmentRowFor(entityType, name)
	if row == nil || (len(row.matchAny) == 0 && len(row.require) == 0) {
		return false
	}
	return alignmentAnchorSpecialMatches(*row, text)
}

func entitySupportingChunkIDs(name, entityType string, chunkIDs []string, chunkTexts map[string]string, limit int) []string {
	var support []string
	for _, id := range chunkIDs {
		text := chunkTexts[id]
		if strings.TrimSpace(text) == "" {
			continue
		}
		if entityNameGroundedInChunk(name, entityType, text) {
			support = append(support, id)
			if limit > 0 && len(support) >= limit {
				break
			}
		}
	}
	return support
}

func entityGroundingCandidates(payload map[string]any, name, entityType string) []string {
	var candidates []string
	seen := map[string]bool{}
	add := func(value string) {
		value = strings.TrimSpace(value)
		if value == "" {
			return
		}
		key := groundingNorm(value)
		if key == "" || key == groundingNorm(name) || seen[key] {
			return
		}
		seen[key] = true
		candidates = append(candidates, value)
	}
	for _, alias := range rawAliases(payload["aliases"]) {
		add(alias)
	}
	rows := []*alignmentRow{}
	if row := alignmentRowFor(entityType, name); row != nil {
		rows = append(rows, row)
	}
	for _, alias := range rawAliases(payload["aliases"]) {
		if row := alignmentRowFor(entityType, alias); row != nil {
			rows = append(rows, row)
		}
	}
	for _, row := range rows {
		add(row.canonical)
		for _, form := range row.forms {
			add(form)
		}
	}
	return candidates
}

func chooseGroundedEntityName(payload map[string]any, name, entityType, cited string, chunkIDs []string, chunkTexts map[string]string) (string, []string) {
	candidates := entityGroundingCandidates(payload, name, entityType)
	if len(candidates) == 0 {
		return "", nil
	}
	best := ""
	bestLen := -1
	for _, candidate := range candidates {
		if !mentionGroundedInText(candidate, cited) {
			continue
		}
		if l := utf8.RuneCountInString(groundingNorm(candidate)); l > bestLen {
			best = candidate
			bestLen = l
		}
	}
	if best != "" {
		return best, nil
	}
	var bestSupport []string
	for _, candidate := range candidates {
		support := entitySupportingChunkIDs(candidate, entityType, chunkIDs, chunkTexts, 3)
		if len(support) == 0 {
			continue
		}
		if l := utf8.RuneCountInString(groundingNorm(candidate)); l > bestLen {
			best = candidate
			bestLen = l
			bestSupport = support
		}
	}
	if best != "" {
		return best, bestSupport
	}
	return "", nil
}
