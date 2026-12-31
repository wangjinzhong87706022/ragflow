package structure

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

const evidenceQuoteRuneLimit = 480

// backfillProductEvidence fills a missing evidence entry for final entity and
// relation products after deterministic post-processing has synthesized rows
// (alignment anchors, heading-orphan repairs). The template's output_fields
// decide whether the kind requires evidence. A quote is always sliced from a
// cited source chunk and located with locateEvidence so the stored offsets are
// exact; rows whose content changes are re-embedded.
func backfillProductEvidence(ctx context.Context, deps common.Deps, cfg CompileConfig, prods []common.Product, chunkTexts map[string]string) ([]common.Product, error) {
	if len(prods) == 0 || len(chunkTexts) == 0 {
		return prods, nil
	}
	wantEntity := EntityExpectsEvidence(cfg.ParserConfig)
	wantRelation := RelationExpectsEvidence(cfg.ParserConfig)
	if !wantEntity && !wantRelation {
		return prods, nil
	}
	allChunkIDs := sortedChunkIDs(chunkTexts)
	changedIdx := make([]int, 0)
	reembedTexts := make([]string, 0)

	for i := range prods {
		kind := common.MetaString(prods[i].Meta, "kind")
		if kind != "entity" && kind != "relation" {
			continue
		}
		if (kind == "entity" && !wantEntity) || (kind == "relation" && !wantRelation) {
			continue
		}
		payload := parsePayload(prods[i].Content)
		if payload == nil || hasEvidenceEntries(payload) {
			continue
		}
		citedIDs := payloadCitationIDs(payload, prods[i].Meta, chunkTexts)
		entry, chunkID := buildEvidenceEntry(payload, kind, cfg, citedIDs, allChunkIDs, chunkTexts)
		if entry == nil || chunkID == "" {
			continue
		}
		payload["evidence"] = []any{entry}
		if !containsString(citedIDs, chunkID) {
			citedIDs = append(citedIDs, chunkID)
		}
		payload["source_chunk_ids"] = citedIDs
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
		prods[i].Meta["source_chunk_ids"] = citedIDs
		changedIdx = append(changedIdx, i)
		reembedTexts = append(reembedTexts, payloadDescription(payload))
	}
	if len(changedIdx) == 0 || deps.Embed == nil {
		return prods, nil
	}
	vectors, err := deps.Embed.Encode(ctx, reembedTexts)
	if err != nil {
		return nil, err
	}
	if len(vectors) != len(changedIdx) {
		return nil, fmt.Errorf("knowledge_compiler: evidence backfill embedding count mismatch (%d vs %d)", len(vectors), len(changedIdx))
	}
	for k, idx := range changedIdx {
		prods[idx].Vector = vectors[k]
	}
	return prods, nil
}

func hasEvidenceEntries(payload map[string]any) bool {
	switch list := payload["evidence"].(type) {
	case []any:
		return len(list) > 0
	case []map[string]any:
		return len(list) > 0
	}
	return false
}

func payloadCitationIDs(payload map[string]any, meta map[string]any, chunkTexts map[string]string) []string {
	ids := make([]string, 0)
	seen := map[string]bool{}
	add := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] || strings.TrimSpace(chunkTexts[id]) == "" {
			return
		}
		seen[id] = true
		ids = append(ids, id)
	}
	raw := payload["source_chunk_ids"]
	if raw == nil {
		raw = meta["source_chunk_ids"]
	}
	for _, id := range rawChunkIDList(raw) {
		add(id)
	}
	return ids
}

func buildEvidenceEntry(payload map[string]any, kind string, cfg CompileConfig, citedIDs, allChunkIDs []string, chunkTexts map[string]string) (map[string]any, string) {
	candidates := make([]string, 0, len(allChunkIDs))
	seen := map[string]bool{}
	for _, id := range append(append([]string{}, citedIDs...), allChunkIDs...) {
		if seen[id] || strings.TrimSpace(chunkTexts[id]) == "" {
			continue
		}
		seen[id] = true
		candidates = append(candidates, id)
	}
	for _, id := range candidates {
		text := chunkTexts[id]
		quote, ok := selectEvidenceQuote(payload, kind, cfg, text)
		if !ok {
			continue
		}
		start, end, ok := locateEvidence(quote, text)
		if !ok {
			continue
		}
		return map[string]any{
			"quote":    quote,
			"chunk_id": id,
			"start":    start,
			"end":      end,
		}, id
	}
	return nil, ""
}

func selectEvidenceQuote(payload map[string]any, kind string, cfg CompileConfig, text string) (string, bool) {
	sentences := make([]string, 0)
	for _, part := range splitSentences(text) {
		if snippet := strings.TrimSpace(part); snippet != "" {
			sentences = append(sentences, snippet)
		}
	}
	if len(sentences) == 0 {
		return "", false
	}

	var score func(string) int
	var needles []string
	if kind == "entity" {
		entityType := strings.ToLower(strings.TrimSpace(stringOf(payload["type"])))
		name := strings.TrimSpace(stringOf(payload[entityNameField(payload)]))
		if name == "" {
			name = strings.TrimSpace(entityName(payload))
		}
		aliases := rawAliases(payload["aliases"])
		needles = append(needles, name)
		needles = append(needles, aliases...)
		var row *alignmentRow
		if entityType != "" && name != "" {
			row = alignmentRowFor(entityType, name)
		}
		if row == nil {
			for _, alias := range aliases {
				if r := alignmentRowFor(entityType, alias); r != nil {
					row = r
					break
				}
			}
		}
		var matchAny, require []string
		if row != nil {
			matchAny = append(matchAny, row.matchAny...)
			require = append(require, row.require...)
		}
		needles = append(needles, matchAny...)
		needles = append(needles, require...)
		score = func(sentence string) int {
			if len(matchAny) > 0 || len(require) > 0 {
				allReq := len(require) > 0
				for _, token := range require {
					if !evidenceTokenInSentence(sentence, token) {
						allReq = false
						break
					}
				}
				anyMatch := len(matchAny) == 0
				for _, token := range matchAny {
					if evidenceTokenInSentence(sentence, token) {
						anyMatch = true
						break
					}
				}
				if allReq && anyMatch {
					return 6
				}
				if anyMatch && len(require) == 0 {
					return 4
				}
			}
			for _, alias := range aliases {
				if mentionGroundedInText(alias, sentence) {
					return 4
				}
			}
			if name != "" && mentionGroundedInText(name, sentence) {
				return 5
			}
			return 0
		}
	} else {
		srcField, tgtField := RelationMemberFields(cfg.ParserConfig)
		from := relationEndpoint(payload, srcField, sourceEndpointAliases...)
		to := relationEndpoint(payload, tgtField, targetEndpointAliases...)
		needles = append(needles, from, to)
		if desc := strings.TrimSpace(stringOf(payload["description"])); desc != "" {
			needles = append(needles, desc)
		}
		score = func(sentence string) int {
			hasFrom := from != "" && mentionGroundedInText(from, sentence)
			hasTo := to != "" && mentionGroundedInText(to, sentence)
			if hasFrom && hasTo {
				return 5
			}
			if hasFrom || hasTo {
				return 3
			}
			if desc := strings.TrimSpace(stringOf(payload["description"])); desc != "" && mentionGroundedInText(desc, sentence) {
				return 2
			}
			return 0
		}
	}

	best := ""
	bestScore := 0
	for _, sentence := range sentences {
		s := score(sentence)
		if s > bestScore {
			bestScore = s
			best = sentence
		}
	}
	if best == "" {
		best = sentences[0]
	}
	return clipEvidenceQuote(best, needles...), true
}

func entityNameField(payload map[string]any) string {
	for _, key := range []string{"name", "text", "term", "title", "entity", "entity_name", "id"} {
		if s := strings.TrimSpace(stringOf(payload[key])); s != "" && s != "-1" {
			return key
		}
	}
	return "name"
}

func evidenceTokenInSentence(sentence, token string) bool {
	token = strings.TrimSpace(token)
	if token == "" {
		return false
	}
	return strings.Contains(normMention(sentence), normMention(token)) ||
		strings.Contains(groundingNorm(sentence), groundingNorm(token))
}

func clipEvidenceQuote(quote string, needles ...string) string {
	if utf8.RuneCountInString(quote) <= evidenceQuoteRuneLimit {
		return quote
	}
	rs := []rune(quote)
	start := 0
	for _, needle := range needles {
		needle = strings.TrimSpace(needle)
		if needle == "" {
			continue
		}
		if idx := strings.Index(quote, needle); idx >= 0 {
			start = utf8.RuneCountInString(quote[:idx]) - 80
			break
		}
	}
	if start < 0 {
		start = 0
	}
	end := start + evidenceQuoteRuneLimit
	if end > len(rs) {
		end = len(rs)
	}
	return strings.TrimSpace(string(rs[start:end]))
}
