package structure

import (
	"context"
	"strings"

	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

// alignmentAnchorExisting captures the entity coverage already present in the
// compiled products so anchor extraction only adds entities the model missed.
type alignmentAnchorExisting struct {
	entityType string
	key        string
	names      []string
}

func collectAlignmentAnchorExisting(prods []common.Product) []alignmentAnchorExisting {
	existing := make([]alignmentAnchorExisting, 0, len(prods))
	for _, prod := range prods {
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
		// surface entity (主汛期) does not cover the row; the anchor adds the
		// canonical row so collapse can merge and keep the grounded surface
		// form as an alias.
		if !special && item.key != "" && item.key == rowKey {
			return true
		}
	}
	return false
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
	if len(prods) == 0 || len(chunkTexts) == 0 {
		return prods, nil
	}
	rows := alignmentRows()
	if len(rows) == 0 {
		return prods, nil
	}
	existing := collectAlignmentAnchorExisting(prods)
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
			entityType: row.entityType,
			key:        row.entityType + ":" + row.key,
			names:      append([]string{row.canonical}, aliases...),
		})
	}
	if len(payloads) == 0 {
		return prods, nil
	}
	batchIDs := sortedChunkIDs(chunkTexts)
	rowsBuilt, err := buildRows(ctx, deps, cfg, payloads, nil, batchIDs, strings.Join(sources, "\n"))
	if err != nil {
		return nil, err
	}
	out := make([]common.Product, 0, len(prods)+len(rowsBuilt))
	out = append(out, prods...)
	out = append(out, rowsBuilt...)
	return out, nil
}
