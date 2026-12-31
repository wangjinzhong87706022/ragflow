package structure

import (
	"context"
	"fmt"
	"strings"

	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

// alignmentAnchorExisting captures the entity coverage already present in the
// compiled products so anchor extraction only adds entities the model missed.
type alignmentAnchorExisting struct {
	prodIndex  int
	entityType string
	key        string
	names      []string
}

func collectAlignmentAnchorExisting(prods []common.Product) []alignmentAnchorExisting {
	existing := make([]alignmentAnchorExisting, 0, len(prods))
	for idx, prod := range prods {
		if common.MetaString(prod.Meta, "kind") != "entity" {
			continue
		}
		payload := parsePayload(prod.Content)
		if payload == nil {
			continue
		}
		entityType := strings.ToLower(strings.TrimSpace(stringOf(payload["type"])))
		name := strings.TrimSpace(entityName(payload))
		if entityType == "" || name == "" {
			continue
		}
		names := []string{name}
		for _, alias := range rawAliases(payload["aliases"]) {
			if alias = strings.TrimSpace(alias); alias != "" {
				names = append(names, alias)
			}
		}
		if metaName := strings.TrimSpace(common.MetaString(prod.Meta, "name")); metaName != "" && metaName != name {
			names = append(names, metaName)
		}
		existing = append(existing, alignmentAnchorExisting{
			prodIndex:  idx,
			entityType: entityType,
			key:        alignmentKey(entityType, name, stringOf(payload["description"])),
			names:      names,
		})
	}
	return existing
}

func alignmentRowCovered(row alignmentRow, existing []alignmentAnchorExisting) bool {
	canonicalNorm := normMention(row.canonical)
	formNorms := make([]string, 0, len(row.forms))
	for _, form := range row.forms {
		if norm := normMention(form); norm != "" {
			formNorms = append(formNorms, norm)
		}
	}
	rowKey := row.entityType + ":" + row.key
	special := len(row.matchAny) > 0 || len(row.require) > 0
	for _, item := range existing {
		if item.entityType != row.entityType {
			continue
		}
		for _, name := range item.names {
			norm := normMention(name)
			if norm == "" {
				continue
			}
			if norm == canonicalNorm || containsString(formNorms, norm) {
				return true
			}
		}
		// Special anchor rows synthesize a canonical spelling that is not
		// literal in the source (e.g. 主汛期汛限水位). A same-key heuristic
		// surface entity (主汛期) does not cover the row; anchorAlignmentEntities
		// replaces it with the canonical row and keeps the surface form as an
		// alias instead of appending a duplicate entity.
		if !special && item.key != "" && item.key == rowKey {
			return true
		}
	}
	return false
}

func findAlignmentAnchorTargets(existing []alignmentAnchorExisting, row alignmentRow, prodCount int) []alignmentAnchorExisting {
	rowKey := row.entityType + ":" + row.key
	var targets []alignmentAnchorExisting
	for _, item := range existing {
		if item.prodIndex < 0 || item.prodIndex >= prodCount {
			continue
		}
		if item.entityType == row.entityType && item.key == rowKey {
			targets = append(targets, item)
		}
	}
	return targets
}

func anchorReplacementPayload(row alignmentRow, targets []alignmentAnchorExisting, prods []common.Product, chunkIDs, matchedAliases []string, snippet string, chunkTexts map[string]string) (map[string]any, map[string]string) {
	base := map[string]any{}
	var oldNames []string
	allChunkIDs := append([]string{}, chunkIDs...)
	mentionCount := 0
	for ti, target := range targets {
		prod := prods[target.prodIndex]
		payload := parsePayload(prod.Content)
		if payload != nil {
			if ti == 0 {
				base = clonePayload(payload)
			}
			for _, alias := range rawAliases(payload["aliases"]) {
				oldNames = append(oldNames, strings.TrimSpace(alias))
			}
			if name := strings.TrimSpace(entityName(payload)); name != "" {
				oldNames = append(oldNames, name)
			}
			if metaName := strings.TrimSpace(common.MetaString(prod.Meta, "name")); metaName != "" {
				oldNames = append(oldNames, metaName)
			}
			count := mentionCountOf(payload)
			if _, hasCount := payload["mention_count"]; !hasCount {
				if metaCount, ok := common.MetaInt(prod.Meta, "mention_count"); ok && int(metaCount) > count {
					count = int(metaCount)
				}
			}
			mentionCount += count
			allChunkIDs = append(allChunkIDs, rawChunkIDList(payload["source_chunk_ids"])...)
			allChunkIDs = append(allChunkIDs, common.MetaStringSlice(prod.Meta, "source_chunk_ids")...)
		}
		oldNames = append(oldNames, target.names...)
	}
	allChunkIDs = cleanCitedIDs(allChunkIDs, chunkTexts)
	citedText := ""
	{
		var parts []string
		for _, cid := range allChunkIDs {
			if text := chunkTexts[cid]; text != "" {
				parts = append(parts, text)
			}
		}
		citedText = strings.Join(parts, "\n")
	}
	// Special rows synthesize a canonical name from match_any/require tokens,
	// so the grounded snippet is authoritative; a long model description that
	// happens to contain the required number would mix unrelated sentences into
	// the canonical entity.
	desc := strings.TrimSpace(snippet)
	if desc == "" {
		desc = strings.TrimSpace(stringOf(base["description"]))
	}
	aliases := make([]string, 0)
	addAlias := func(alias string) {
		alias = strings.TrimSpace(alias)
		if alias == "" || normMention(alias) == normMention(row.canonical) || AlignmentAliasExcluded(row.entityType, row.canonical, alias) {
			return
		}
		if citedText != "" && !mentionInText(alias, citedText) {
			return
		}
		aliases = addAlignmentAlias(aliases, row.canonical, alias)
	}
	for _, alias := range rawAliases(base["aliases"]) {
		addAlias(alias)
	}
	for _, alias := range oldNames {
		addAlias(alias)
	}
	for _, alias := range matchedAliases {
		addAlias(alias)
	}
	base["type"] = row.entityType
	base["name"] = row.canonical
	base["description"] = desc
	base["source_chunk_ids"] = allChunkIDs
	base["aliases"] = aliases
	if mentionCount > 1 {
		base["mention_count"] = mentionCount
	}
	renames := map[string]string{}
	for _, old := range oldNames {
		old = strings.TrimSpace(old)
		if old == "" || normMention(old) == normMention(row.canonical) {
			continue
		}
		if citedText != "" && !mentionInText(old, citedText) {
			continue
		}
		renames[old] = row.canonical
	}
	return base, renames
}

func rewriteRelationProducts(ctx context.Context, deps common.Deps, cfg CompileConfig, prods []common.Product, renames map[string]string) ([]common.Product, error) {
	if len(renames) == 0 {
		return prods, nil
	}
	srcField, tgtField := RelationMemberFields(cfg.ParserConfig)
	changedIdx := make([]int, 0)
	texts := make([]string, 0)
	for i := range prods {
		if common.MetaString(prods[i].Meta, "kind") != "relation" {
			continue
		}
		payload := parsePayload(prods[i].Content)
		if payload == nil || !rewriteRelationPayload(payload, renames, srcField, tgtField) {
			continue
		}
		content := payloadJSON(payload)
		prods[i].Content = content
		idParts := []string{content, cfg.DocID}
		if cfg.TemplateID != "" {
			idParts = append(idParts, cfg.TemplateID)
		}
		prods[i].ID = common.StableRowID(idParts...)
		if prods[i].Meta == nil {
			prods[i].Meta = map[string]any{}
		}
		if from := relationEndpoint(payload, srcField, sourceEndpointAliases...); from != "" {
			prods[i].Meta["from"] = from
		}
		if to := relationEndpoint(payload, tgtField, targetEndpointAliases...); to != "" {
			prods[i].Meta["to"] = to
		}
		changedIdx = append(changedIdx, i)
		texts = append(texts, payloadDescription(payload))
	}
	if len(changedIdx) == 0 {
		return prods, nil
	}
	vectors, err := deps.Embed.Encode(ctx, texts)
	if err != nil {
		return nil, err
	}
	if len(vectors) != len(changedIdx) {
		return nil, fmt.Errorf("knowledge_compiler: anchor relation embedding count mismatch (%d vs %d)", len(vectors), len(changedIdx))
	}
	for k, idx := range changedIdx {
		prods[idx].Vector = vectors[k]
	}
	return prods, nil
}

type alignmentAnchorChunk struct {
	id      string
	aliases []string
	snippet string
}

func alignmentAnchorTokenPresent(token, text, normText string) bool {
	norm := normMention(token)
	if norm == "" {
		return false
	}
	if strings.Contains(normText, norm) {
		return true
	}
	return mentionInText(token, text)
}

func addAlignmentAlias(aliases []string, canonical, alias string) []string {
	alias = strings.TrimSpace(alias)
	if alias == "" || normMention(alias) == normMention(canonical) {
		return aliases
	}
	for _, existing := range aliases {
		if normMention(existing) == normMention(alias) {
			return aliases
		}
	}
	return append(aliases, alias)
}

func alignmentAnchorSnippet(row alignmentRow, text string) string {
	tokens := []string{row.canonical}
	tokens = append(tokens, row.forms...)
	if len(row.matchAny) > 0 {
		tokens = append(tokens, row.matchAny...)
	}
	for _, sentence := range splitSentences(text) {
		snippet := strings.TrimSpace(sentence)
		if snippet == "" {
			continue
		}
		norm := normMention(snippet)
		matched := false
		for _, token := range tokens {
			tokenNorm := normMention(token)
			if tokenNorm != "" && strings.Contains(norm, tokenNorm) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		requireOK := true
		for _, required := range row.require {
			requiredNorm := normMention(required)
			if requiredNorm != "" && !strings.Contains(norm, requiredNorm) {
				requireOK = false
				break
			}
		}
		if !requireOK {
			continue
		}
		return strings.TrimSpace(truncateRunes(snippet, 480))
	}
	return strings.TrimSpace(truncateRunes(text, 320))
}

// matchAlignmentAnchor returns up to three matching chunks for row, the
// grounded aliases present in those chunks, and a verbatim description snippet.
func matchAlignmentAnchor(row alignmentRow, chunkTexts map[string]string) ([]string, []string, string) {
	ids := sortedChunkIDs(chunkTexts)
	special := len(row.matchAny) > 0 || len(row.require) > 0
	canonicalNorm := normMention(row.canonical)
	var matches []alignmentAnchorChunk
	for _, chunkID := range ids {
		text := chunkTexts[chunkID]
		if strings.TrimSpace(text) == "" {
			continue
		}
		normText := normMention(text)
		if special {
			if len(row.matchAny) > 0 {
				anyOK := false
				for _, token := range row.matchAny {
					if alignmentAnchorTokenPresent(token, text, normText) {
						anyOK = true
						break
					}
				}
				if !anyOK {
					continue
				}
			}
			requireOK := true
			for _, required := range row.require {
				if !alignmentAnchorTokenPresent(required, text, normText) {
					requireOK = false
					break
				}
			}
			if !requireOK {
				continue
			}
		} else {
			present := canonicalNorm != "" && strings.Contains(normText, canonicalNorm)
			if !present {
				for _, form := range row.forms {
					formNorm := normMention(form)
					if formNorm != "" && strings.Contains(normText, formNorm) {
						present = true
						break
					}
				}
			}
			if !present {
				continue
			}
		}
		var aliases []string
		if special {
			for _, token := range row.matchAny {
				if alignmentAnchorTokenPresent(token, text, normText) {
					aliases = addAlignmentAlias(aliases, row.canonical, token)
				}
			}
		}
		for _, form := range row.forms {
			if alignmentAnchorTokenPresent(form, text, normText) {
				aliases = addAlignmentAlias(aliases, row.canonical, form)
			}
		}
		matches = append(matches, alignmentAnchorChunk{
			id:      chunkID,
			aliases: aliases,
			snippet: alignmentAnchorSnippet(row, text),
		})
	}
	if len(matches) == 0 {
		return nil, nil, ""
	}
	if len(matches) > 3 {
		matches = matches[:3]
	}
	chunkIDs := make([]string, 0, len(matches))
	var aliases []string
	for _, match := range matches {
		chunkIDs = append(chunkIDs, match.id)
		for _, alias := range match.aliases {
			aliases = addAlignmentAlias(aliases, row.canonical, alias)
		}
	}
	return chunkIDs, aliases, matches[0].snippet
}

// anchorAlignmentEntities deterministically recovers entities named by the
// embedded alignment table when the extraction model missed them. Canonical
// names and forms are matched against the cited chunk text; special rows with
// match_any/require synthesize a canonical label (flood-limit levels) while
// keeping the grounded surface token as an alias.
func anchorAlignmentEntities(ctx context.Context, deps common.Deps, cfg CompileConfig, prods []common.Product, chunkTexts map[string]string) ([]common.Product, error) {
	if len(chunkTexts) == 0 {
		return prods, nil
	}
	globalRules := common.Localize(common.Get(cfg.ParserConfig, "global_rules"), cfg.Lang)
	if !alignmentRulesReferenced(globalRules) {
		return prods, nil
	}
	rows := alignmentRows()
	if len(rows) == 0 {
		return prods, nil
	}
	existing := collectAlignmentAnchorExisting(prods)
	replaced := map[int]bool{}
	renames := map[string]string{}
	var payloads []map[string]any
	var sources []string
	for _, row := range rows {
		if row.entityType == "response_stage" {
			// Generic row anchoring would inject cross-document response levels;
			// response stages stay governed by the document's own extraction.
			continue
		}
		if alignmentRowCovered(row, existing) {
			continue
		}
		chunkIDs, aliases, snippet := matchAlignmentAnchor(row, chunkTexts)
		if len(chunkIDs) == 0 {
			continue
		}
		special := len(row.matchAny) > 0 || len(row.require) > 0
		if special {
			if targets := findAlignmentAnchorTargets(existing, row, len(prods)); len(targets) > 0 {
				payload, repl := anchorReplacementPayload(row, targets, prods, chunkIDs, aliases, snippet, chunkTexts)
				for _, target := range targets {
					replaced[target.prodIndex] = true
				}
				for old, canonical := range repl {
					renames[old] = canonical
				}
				payloads = append(payloads, payload)
				for _, chunkID := range chunkIDs {
					if text := chunkTexts[chunkID]; text != "" {
						sources = append(sources, text)
					}
				}
				existing = append(existing, alignmentAnchorExisting{
					prodIndex:  -1,
					entityType: row.entityType,
					key:        row.entityType + ":" + row.key,
					names:      append([]string{row.canonical}, aliases...),
				})
				continue
			}
		}
		payload := map[string]any{
			"type":             row.entityType,
			"name":             row.canonical,
			"description":      snippet,
			"source_chunk_ids": chunkIDs,
			"aliases":          aliases,
		}
		payloads = append(payloads, payload)
		for _, chunkID := range chunkIDs {
			if text := chunkTexts[chunkID]; text != "" {
				sources = append(sources, text)
			}
		}
		existing = append(existing, alignmentAnchorExisting{
			prodIndex:  -1,
			entityType: row.entityType,
			key:        row.entityType + ":" + row.key,
			names:      append([]string{row.canonical}, aliases...),
		})
	}
	if len(payloads) == 0 {
		return prods, nil
	}
	batchIDs := sortedChunkIDs(chunkTexts)
	rowsBuilt, err := buildRows(ctx, deps, cfg, payloads, nil, batchIDs, batchIDs, strings.Join(sources, "\n"))
	if err != nil {
		return nil, err
	}
	out := make([]common.Product, 0, len(prods)-len(replaced)+len(rowsBuilt))
	for idx, prod := range prods {
		if replaced[idx] {
			continue
		}
		out = append(out, prod)
	}
	out, err = rewriteRelationProducts(ctx, deps, cfg, out, renames)
	if err != nil {
		return nil, err
	}
	out = append(out, rowsBuilt...)
	return out, nil
}
