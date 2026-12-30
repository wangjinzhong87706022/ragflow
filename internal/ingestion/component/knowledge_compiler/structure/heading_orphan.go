package structure

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

type headingLinkKey struct {
	orphan  string
	heading string
}

// FLOOD_HEADING_LINKS mirrors the business predicate table used when an
// otherwise isolated flood-dispatch entity is attached to its heading entity.
var floodHeadingLinks = map[headingLinkKey][2]any{
	{"constraint", "response_stage"}:   {"triggers", false},
	{"constraint", "measure"}:          {"constrains", false},
	{"measure", "response_stage"}:      {"applies_to", true},
	{"response_stage", "measure"}:      {"applies_to", false},
	{"event", "response_stage"}:        {"triggers", false},
	{"response_stage", "event"}:        {"applies_to", false},
	{"organization", "response_stage"}: {"responsible_for", false},
	{"organization", "measure"}:        {"responsible_for", false},
	{"organization", "dispatch"}:       {"responsible_for", false},
	{"engineering_object", "measure"}:  {"acts_on", true},
	{"resource", "measure"}:            {"requires", true},
	{"hazard", "engineering_object"}:   {"threatens", false},
	{"hazard", "response_stage"}:       {"triggers", false},
	{"dispatch", "measure"}:            {"governs", false},
	{"dispatch", "constraint"}:         {"governs", false},
}

// floodIsolateLinks mirrors the host types and predicates allowed for the
// flood-dispatch ontology families. A type present here never receives the
// generic heading part_of link.
var floodIsolateLinks = map[string][][3]any{
	"constraint": {
		{"measure", "constrains", true},
		{"engineering_object", "applies_to", true},
	},
	"measure": {
		{"engineering_object", "acts_on", true},
		{"response_stage", "applies_to", false},
	},
	"event": {{"response_stage", "triggers", true}},
	"response_stage": {
		{"event", "applies_to", true},
		{"measure", "applies_to", true},
	},
	"organization": {
		{"measure", "responsible_for", true},
		{"response_stage", "responsible_for", true},
		{"dispatch", "responsible_for", true},
	},
	"engineering_object": {{"measure", "acts_on", false}},
	"resource":           {{"measure", "requires", false}},
	"hazard": {
		{"engineering_object", "threatens", true},
		{"response_stage", "triggers", true},
	},
	"dispatch": {
		{"measure", "governs", true},
		{"constraint", "governs", true},
	},
}

var isolateHost = map[string][2]string{
	"indicator":           {"reservoir", "part_of"},
	"hydraulic_structure": {"reservoir", "part_of"},
	"monitoring_facility": {"reservoir", "monitors"},
	"org":                 {"reservoir", "manages"},
	"regulation":          {"reservoir", "regulates"},
	"response_level":      {"regulation", "part_of"},
	"dispatch":            {"reservoir", "schedules"},
	"flood_season":        {"indicator", "constrains"},
	"hazard":              {"reservoir", "threatens"},
	"person":              {"organization", "member_of"},
	"project":             {"reservoir", "reinforces"},
	"location":            {"reservoir", "located_in"},
}

var clauseHeadingTails = map[string]bool{
	"": true, "任务": true, "原则": true, "权限": true, "方式": true, "时期": true,
	"措施": true, "条件": true, "调度任务": true, "调度原则": true,
	"调度权限": true, "调度方式": true, "调度时期": true,
}

type headingCatalogItem struct {
	norm   string
	name   string
	entity map[string]any
}

func sortedChunkIDs(chunkTexts map[string]string) []string {
	ids := make([]string, 0, len(chunkTexts))
	for id := range chunkTexts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// headingOwnerName mirrors _struct_heading_owner_name: longest owner first,
// matching the bare heading or a heading with a known clause tail.
func headingOwnerName(cleaned string, owners []string) string {
	unique := map[string]bool{}
	var ranked []string
	for _, name := range owners {
		if name != "" && !unique[name] {
			unique[name] = true
			ranked = append(ranked, name)
		}
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		li, lj := utf8.RuneCountInString(ranked[i]), utf8.RuneCountInString(ranked[j])
		if li != lj {
			return li > lj
		}
		return ranked[i] < ranked[j]
	})
	cleanedNorm := normMention(cleaned)
	cleanedRunes := []rune(cleaned)
	for _, owner := range ranked {
		if cleanedNorm == normMention(owner) {
			return owner
		}
		if !strings.HasPrefix(cleaned, owner) {
			continue
		}
		ownerLen := utf8.RuneCountInString(owner)
		if ownerLen > len(cleanedRunes) {
			continue
		}
		tail := strings.Trim(string(cleanedRunes[ownerLen:]), "的 ")
		if clauseHeadingTails[tail] {
			return owner
		}
	}
	return ""
}

// nearestHeadingOwner mirrors _struct_nearest_heading_owner: dispatch or
// response level on the heading path above the mention.
func nearestHeadingOwner(text, mention string, owners []string) string {
	mentionNorm := normMention(mention)
	last := ""
	found := ""
	for _, rawLine := range splitLines(text) {
		cleaned := headingLine(rawLine)
		if cleaned != "" {
			if matched := headingOwnerName(cleaned, owners); matched != "" {
				last = matched
			}
		}
		if mentionNorm == "" || !strings.Contains(normMention(rawLine), mentionNorm) {
			continue
		}
		cleanedNorm := normMention(cleaned)
		if cleaned != "" && cleanedNorm == mentionNorm {
			if last != "" && normMention(last) != mentionNorm {
				return last
			}
			continue
		}
		if last != "" && normMention(last) != mentionNorm {
			found = last
			break
		}
	}
	return found
}

// nearestSourceHeadingAbove mirrors _struct_nearest_source_heading_above:
// last short heading line on the path above the first mention line.
func nearestSourceHeadingAbove(text, mention string) string {
	mentionNorm := normMention(mention)
	last := ""
	for _, rawLine := range splitLines(text) {
		cleaned := headingLine(rawLine)
		if cleaned != "" {
			last = cleaned
		}
		if mentionNorm != "" && strings.Contains(normMention(rawLine), mentionNorm) {
			return last
		}
	}
	return last
}

func resolveCatalogHeadingHost(headingCleaned string, catalog []headingCatalogItem) *headingCatalogItem {
	if headingCleaned == "" {
		return nil
	}
	owners := make([]string, 0, len(catalog))
	for _, item := range catalog {
		owners = append(owners, item.name)
	}
	if matched := headingOwnerName(headingCleaned, owners); matched != "" {
		for i := range catalog {
			if catalog[i].name == matched {
				return &catalog[i]
			}
		}
	}
	headingNorm := normMention(headingCleaned)
	for i := range catalog {
		if catalog[i].norm == headingNorm {
			return &catalog[i]
		}
	}
	return nil
}

func stageForHeadingLine(line string, stages []string) string {
	level := stageLevel(line)
	if level == "" {
		return ""
	}
	var matches []string
	for _, stage := range stages {
		if strings.Contains(stage, level) &&
			(strings.Contains(stage, "响应") || strings.Contains(stage, "防御") || strings.Contains(stage, "预警")) {
			matches = append(matches, stage)
		}
	}
	if len(matches) == 1 {
		return matches[0]
	}
	return ""
}

func dispatchForHeadingLine(line string, dispatches []string) string {
	cleaned := strings.TrimSpace(line)
	if cleaned == "" || len(dispatches) == 0 {
		return ""
	}
	unique := map[string]bool{}
	var ranked []string
	for _, name := range dispatches {
		if name != "" && !unique[name] {
			unique[name] = true
			ranked = append(ranked, name)
		}
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		li, lj := utf8.RuneCountInString(ranked[i]), utf8.RuneCountInString(ranked[j])
		if li != lj {
			return li > lj
		}
		return ranked[i] < ranked[j]
	})
	for _, dispatch := range ranked {
		if strings.Contains(cleaned, dispatch) || strings.HasSuffix(cleaned, dispatch) {
			return dispatch
		}
	}
	if !strings.Contains(cleaned, "调度") {
		return ""
	}
	var matches []string
	for _, name := range ranked {
		stem := strings.TrimRight(name, "调度")
		if stem != "" && strings.Contains(cleaned, stem) {
			matches = append(matches, name)
		}
	}
	if len(matches) == 1 {
		return matches[0]
	}
	return ""
}

func headingHostForLine(cleaned, hostType string, candidates []string) string {
	if cleaned == "" || len(candidates) == 0 {
		return ""
	}
	if matched := headingOwnerName(cleaned, candidates); matched != "" {
		return matched
	}
	if hostType == "response_stage" {
		return stageForHeadingLine(cleaned, candidates)
	}
	if hostType == "dispatch" {
		return dispatchForHeadingLine(cleaned, candidates)
	}
	return ""
}

// nearestContextHost mirrors _struct_nearest_context_host: exact heading or
// inferred heading on the path above the mention. It intentionally does not
// fall back to the last heading in the document or a sole co-mentioned host,
// which manufactured spurious links for unrelated entities.
func nearestContextHost(name, text, hostType string, candidates, entityNames []string) string {
	if text == "" || len(candidates) == 0 {
		return ""
	}
	owners := make([]string, 0, len(candidates))
	for _, item := range candidates {
		if item != "" {
			owners = append(owners, item)
		}
	}
	if direct := nearestHeadingOwner(text, name, owners); direct != "" {
		return direct
	}
	nameNorm := normMention(name)
	lastHost := ""
	for _, rawLine := range splitLines(text) {
		cleaned := headingLine(rawLine)
		if cleaned != "" {
			if inferred := headingHostForLine(cleaned, hostType, owners); inferred != "" {
				lastHost = inferred
			}
		}
		if nameNorm != "" && strings.Contains(normMention(rawLine), nameNorm) {
			if lastHost != "" {
				return lastHost
			}
			break
		}
	}
	_ = entityNames
	return ""
}

// headingLink mirrors _struct_heading_link: the predicate tying an otherwise
// isolated entity to the business node named by its source heading. The bool
// is true when the heading is the relation source.
func headingLink(orphanType, headingType string) (string, bool) {
	if row, ok := floodHeadingLinks[headingLinkKey{orphanType, headingType}]; ok {
		relType, _ := row[0].(string)
		headingIsSource, _ := row[1].(bool)
		return relType, headingIsSource
	}
	if _, isolated := floodIsolateLinks[orphanType]; isolated {
		return "", false
	}
	if orphanType == "person" {
		if headingType == "organization" {
			return "member_of", false
		}
		return "", false
	}
	host, relType := "", "part_of"
	if entry, ok := isolateHost[orphanType]; ok {
		host, relType = entry[0], entry[1]
	}
	headingIsSource := orphanType == "location" && host == "reservoir"
	if headingType == host {
		if relType == "part_of" && !hasFloodHeadingLink(orphanType, headingType) {
			return "associated_with", false
		}
		return relType, headingIsSource
	}
	if orphanType == "monitoring_facility" && headingType == "indicator" {
		return "monitors", false
	}
	return "associated_with", false
}

func relTypeForHeadingOrphan(orphanType, headingType string, allow func(string) string) (string, bool) {
	relType, headingIsSource := headingLink(orphanType, headingType)
	if relType == "" {
		return "", false
	}
	if relType == "part_of" && !hasFloodHeadingLink(orphanType, headingType) {
		relType = allow("associated_with")
		if relType == "" {
			relType = allow("applies_to")
		}
		if relType == "" {
			relType = "associated_with"
		}
		headingIsSource = false
	}
	allowed := allow(relType)
	if allowed == "" {
		allowed = allow("associated_with")
	}
	return allowed, headingIsSource
}

func hasFloodHeadingLink(orphanType, headingType string) bool {
	_, ok := floodHeadingLinks[headingLinkKey{orphanType, headingType}]
	return ok
}

func catalogByName(name string, catalog []headingCatalogItem) *headingCatalogItem {
	for i := range catalog {
		if catalog[i].name == name {
			return &catalog[i]
		}
	}
	return nil
}

func catalogPoolByType(entityType string, catalog []headingCatalogItem) []string {
	var names []string
	for _, item := range catalog {
		if strings.ToLower(strings.TrimSpace(stringOf(item.entity["type"]))) == entityType {
			names = append(names, item.name)
		}
	}
	return names
}

func headingOrphanNeedsProximity(relType string) bool {
	switch strings.ToLower(strings.TrimSpace(relType)) {
	case "responsible_for", "requires", "acts_on":
		return true
	}
	return false
}

func headingHostForms(host *headingCatalogItem) []string {
	if host == nil {
		return nil
	}
	forms := []string{host.name}
	add := func(value string) {
		value = strings.TrimSpace(value)
		if value == "" || containsString(forms, value) {
			return
		}
		forms = append(forms, value)
	}
	for _, alias := range rawAliases(host.entity["aliases"]) {
		add(alias)
	}
	entityType := strings.ToLower(strings.TrimSpace(stringOf(host.entity["type"])))
	if row := alignmentRowFor(entityType, host.name); row != nil {
		for _, form := range row.forms {
			add(form)
		}
	}
	return forms
}

// headingProximityEvidence reports whether name and one of the host forms occur
// within limit runes of each other in the normalized chunk text. This keeps
// heading-composition edges from attaching distant entities merely sharing a
// broad section.
func headingProximityEvidence(text, name string, hosts []string, limit int) bool {
	textNorm := []rune(normMention(text))
	nameNorm := []rune(normMention(name))
	if len(nameNorm) == 0 || len(textNorm) == 0 {
		return false
	}
	if limit <= 0 {
		limit = 160
	}
	occurrences := func(needle []rune) []int {
		if len(needle) == 0 || len(needle) > len(textNorm) {
			return nil
		}
		var positions []int
		for i := 0; i+len(needle) <= len(textNorm); i++ {
			match := true
			for j := range needle {
				if textNorm[i+j] != needle[j] {
					match = false
					break
				}
			}
			if match {
				positions = append(positions, i)
			}
		}
		return positions
	}
	namePositions := occurrences(nameNorm)
	if len(namePositions) == 0 {
		return false
	}
	for _, host := range hosts {
		hostNorm := []rune(normMention(host))
		hostPositions := occurrences(hostNorm)
		for _, np := range namePositions {
			for _, hp := range hostPositions {
				distance := np - hp
				if distance < 0 {
					distance = -distance
				}
				if distance <= limit {
					return true
				}
			}
		}
	}
	return false
}

// tryHeadingOrphanEdge mirrors _struct_try_heading_orphan_edge: connect an
// isolated entity to the business node named by its source heading.
func tryHeadingOrphanEdge(norm, name string, entity map[string]any, catalog []headingCatalogItem, chunks map[string]string, allow func(string) string) map[string]any {
	entityNames := make([]string, 0, len(catalog))
	for _, item := range catalog {
		entityNames = append(entityNames, item.name)
	}
	etype := strings.ToLower(strings.TrimSpace(stringOf(entity["type"])))
	cited := rawChunkIDList(entity["source_chunk_ids"])
	var chunkIDs []string
	for _, chunkID := range cited {
		chunkID = strings.TrimSpace(chunkID)
		if chunkID != "" && chunks[chunkID] != "" {
			chunkIDs = append(chunkIDs, chunkID)
		}
	}
	if len(chunkIDs) == 0 {
		for _, chunkID := range sortedChunkIDs(chunks) {
			if mentionInText(name, chunks[chunkID]) {
				chunkIDs = append(chunkIDs, chunkID)
			}
		}
	}
	for _, chunkID := range chunkIDs {
		text := chunks[chunkID]
		if text == "" {
			continue
		}
		heading := nearestSourceHeadingAbove(text, name)
		host := resolveCatalogHeadingHost(heading, catalog)
		if host == nil && heading != "" {
			for _, hostType := range []string{"response_stage", "dispatch", "measure", "event", "organization"} {
				pool := catalogPoolByType(hostType, catalog)
				inferred := headingHostForLine(heading, hostType, pool)
				if inferred == "" {
					continue
				}
				host = catalogByName(inferred, catalog)
				if host != nil {
					break
				}
			}
		}
		if host == nil {
			if owner := nearestHeadingOwner(text, name, entityNames); owner != "" {
				host = catalogByName(owner, catalog)
			}
		}
		if host == nil {
			for _, hostType := range []string{"response_stage", "dispatch", "measure", "event"} {
				pool := catalogPoolByType(hostType, catalog)
				inferred := nearestContextHost(name, text, hostType, pool, entityNames)
				if inferred == "" {
					continue
				}
				host = catalogByName(inferred, catalog)
				if host != nil {
					break
				}
			}
		}
		if host == nil || host.norm == norm {
			continue
		}
		headingType := strings.ToLower(strings.TrimSpace(stringOf(host.entity["type"])))
		relType, headingIsSource := relTypeForHeadingOrphan(etype, headingType, allow)
		if relType == "" {
			continue
		}
		hostForms := headingHostForms(host)
		if headingOrphanNeedsProximity(relType) && !headingProximityEvidence(text, name, hostForms, 160) {
			continue
		}
		window := passageWindow(text, []string{name}, hostForms, 800)
		if window == "" {
			continue
		}
		source, target := name, host.name
		if headingIsSource {
			source, target = host.name, name
		}
		return map[string]any{
			"source":              source,
			"target":              target,
			"type":                relType,
			"description":         strings.TrimSpace(truncateRunes(window, 200)),
			"source_chunk_ids":    []string{chunkID},
			"confidence":          "grounded",
			"heading_composition": true,
		}
	}
	return nil
}

// repairHeadingOrphanRelations gives each still-isolated entity one relation
// grounded in its source heading. It is the final fallback of the Python
// attachment pass; the broader same-clause / ordered-step / duty-zone /
// member / unlinked repair rules are intentionally out of scope for the Go
// single-path port.
func repairHeadingOrphanRelations(ctx context.Context, deps common.Deps, cfg CompileConfig, prods []common.Product, chunkTexts map[string]string) ([]common.Product, error) {
	if len(prods) == 0 || len(chunkTexts) == 0 {
		return prods, nil
	}
	var catalog []headingCatalogItem
	seen := map[string]bool{}
	for _, prod := range prods {
		if common.MetaString(prod.Meta, "kind") != "entity" {
			continue
		}
		payload := parsePayload(prod.Content)
		if payload == nil {
			continue
		}
		name := strings.TrimSpace(entityName(payload))
		norm := normMention(name)
		if utf8.RuneCountInString(norm) < 2 || seen[norm] {
			continue
		}
		seen[norm] = true
		catalog = append(catalog, headingCatalogItem{norm: norm, name: name, entity: payload})
	}
	if len(catalog) < 2 {
		return prods, nil
	}
	linked := map[string]bool{}
	for _, prod := range prods {
		if common.MetaString(prod.Meta, "kind") != "relation" {
			continue
		}
		payload := parsePayload(prod.Content)
		if payload == nil {
			continue
		}
		for _, field := range sourceEndpointAliases {
			if norm := normMention(scalarString(payload[field])); norm != "" {
				linked[norm] = true
			}
		}
		for _, field := range targetEndpointAliases {
			if norm := normMention(scalarString(payload[field])); norm != "" {
				linked[norm] = true
			}
		}
	}
	allowed := allowedTypeCodes(cfg.ParserConfig, "relation")
	allow := func(relType string) string {
		relType = strings.ToLower(strings.TrimSpace(relType))
		if len(allowed) == 0 || allowed[relType] {
			return relType
		}
		if allowed["other"] {
			return "other"
		}
		return ""
	}

	var attachments []map[string]any
	for _, item := range catalog {
		etype := strings.ToLower(strings.TrimSpace(stringOf(item.entity["type"])))
		if etype == "other" || linked[item.norm] {
			continue
		}
		chosen := tryHeadingOrphanEdge(item.norm, item.name, item.entity, catalog, chunkTexts, allow)
		if chosen == nil {
			continue
		}
		src := strings.TrimSpace(stringOf(chosen["source"]))
		tgt := strings.TrimSpace(stringOf(chosen["target"]))
		typ := strings.TrimSpace(stringOf(chosen["type"]))
		duplicate := false
		for _, existing := range attachments {
			if strings.TrimSpace(stringOf(existing["source"])) == src &&
				strings.TrimSpace(stringOf(existing["type"])) == typ &&
				strings.TrimSpace(stringOf(existing["target"])) == tgt {
				duplicate = true
				break
			}
		}
		linked[item.norm] = true
		if _, isolated := floodIsolateLinks[etype]; !isolated {
			linked[normMention(src)] = true
			linked[normMention(tgt)] = true
		}
		if !duplicate {
			attachments = append(attachments, chosen)
		}
	}
	if len(attachments) == 0 {
		return prods, nil
	}
	texts := make([]string, len(attachments))
	for i, payload := range attachments {
		texts[i] = payloadDescription(payload)
	}
	vecs, err := deps.Embed.Encode(ctx, texts)
	if err != nil {
		return nil, err
	}
	if len(vecs) != len(attachments) {
		return nil, fmt.Errorf("knowledge_compiler: heading orphan embedding count mismatch (%d vs %d)", len(vecs), len(attachments))
	}
	srcField, tgtField := RelationMemberFields(cfg.ParserConfig)
	out := append([]common.Product{}, prods...)
	for i, payload := range attachments {
		content := payloadJSON(payload)
		idParts := []string{content, cfg.DocID}
		if cfg.TemplateID != "" {
			idParts = append(idParts, cfg.TemplateID)
		}
		meta := map[string]any{
			"kind":             "relation",
			"source_chunk_ids": rawChunkIDList(payload["source_chunk_ids"]),
			"mention_count":    mentionCountOf(payload),
			"confidence":       stringOf(payload["confidence"]),
			"from":             scalarString(payload["source"]),
			"to":               scalarString(payload["target"]),
			"relation_type":    scalarString(payload["type"]),
		}
		if srcField != "" && srcField != "source" {
			meta["from"] = scalarString(payload[srcField])
		}
		if tgtField != "" && tgtField != "target" {
			meta["to"] = scalarString(payload[tgtField])
		}
		out = append(out, common.Product{
			ID:       common.StableRowID(idParts...),
			DocID:    cfg.DocID,
			TenantID: cfg.TenantID,
			Variant:  cfg.Variant,
			Content:  content,
			Vector:   vecs[i],
			Meta:     meta,
		})
	}
	return out, nil
}
