package structure

import "strings"

// normalizationConfig is read from the template config key "normalization".
// It is deliberately deterministic: prompt rules alone have historically
// produced volatile entity counts, so canonical naming is applied to compiled
// products instead of being left to the model.
type normalizationConfig struct {
	aliases        map[string]string
	docScopedTypes map[string]bool
}

func loadNormalizationConfig(parserConfig map[string]any) normalizationConfig {
	cfg := normalizationConfig{}
	if parserConfig == nil {
		return cfg
	}
	raw, ok := parserConfig["normalization"].(map[string]any)
	if !ok {
		return cfg
	}
	cfg.aliases = stringMap(raw["aliases"])
	if scoped, ok := raw["doc_scoped_types"].(map[string]any); ok {
		cfg.docScopedTypes = make(map[string]bool, len(scoped))
		for k, v := range scoped {
			if b, ok := v.(bool); ok {
				cfg.docScopedTypes[k] = b
			}
		}
	}
	return cfg
}

func stringMap(v any) map[string]string {
	switch m := v.(type) {
	case map[string]string:
		out := make(map[string]string, len(m))
		for k, val := range m {
			k, val = strings.TrimSpace(k), strings.TrimSpace(val)
			if k != "" && val != "" {
				out[k] = val
			}
		}
		return out
	case map[string]any:
		out := make(map[string]string, len(m))
		for k, val := range m {
			key := strings.TrimSpace(k)
			value := strings.TrimSpace(stringOf(val))
			if key != "" && value != "" {
				out[key] = value
			}
		}
		return out
	default:
		return nil
	}
}

func (n normalizationConfig) empty() bool {
	return len(n.aliases) == 0 && len(n.docScopedTypes) == 0
}

func (n normalizationConfig) canonical(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	if canonical, ok := n.aliases[name]; ok {
		return canonical
	}
	return name
}

// canonicalEntityName applies the alias table and, for document-scoped types,
// prefixes the name with a short document id so that names such as "附件1"
// cannot be merged across documents at dataset level.
func (n normalizationConfig) canonicalEntityName(name, typ, docID string) string {
	name = n.canonical(name)
	if name == "" {
		return ""
	}
	if !n.docScopedTypes[strings.TrimSpace(typ)] {
		return name
	}
	prefix := strings.TrimSpace(docID)
	if prefix == "" {
		return name
	}
	if len(prefix) > 8 {
		prefix = prefix[:8]
	}
	return name + "@" + prefix
}

func appendAliases(existing any, alias string) []string {
	out := make([]string, 0, 2)
	switch v := existing.(type) {
	case []string:
		out = append(out, v...)
	case []any:
		for _, item := range v {
			if s := strings.TrimSpace(stringOf(item)); s != "" {
				out = append(out, s)
			}
		}
	case string:
		if s := strings.TrimSpace(v); s != "" {
			out = append(out, s)
		}
	}
	for _, s := range out {
		if s == alias {
			return out
		}
	}
	return append(out, alias)
}

func clonePayload(payload map[string]any) map[string]any {
	out := make(map[string]any, len(payload)+1)
	for k, v := range payload {
		out[k] = v
	}
	return out
}

// applyNodes canonicalizes entity names and folds duplicate names within the
// batch, accumulating their mention counts.
func (n normalizationConfig) applyNodes(nodes []map[string]any, docID string) []map[string]any {
	if n.empty() {
		return nodes
	}
	seen := make(map[string]map[string]any, len(nodes))
	out := make([]map[string]any, 0, len(nodes))
	for _, payload := range nodes {
		cp := clonePayload(payload)
		original := entityName(cp)
		name := n.canonicalEntityName(original, stringOf(cp["type"]), docID)
		if name == "" {
			continue
		}
		if name != original {
			cp["aliases"] = appendAliases(cp["aliases"], original)
			// Record the pre-normalization name so the dataset merger can
			// retire the old dataset-level row (its identity no longer
			// matches any bucket after canonicalization).
			cp["normalized_from"] = original
		}
		cp["name"] = name
		count := mentionCountOf(cp)
		if existing, ok := seen[name]; ok {
			existing["mention_count"] = mentionCountOf(existing) + count
			continue
		}
		cp["mention_count"] = count
		seen[name] = cp
		out = append(out, cp)
	}
	return out
}

// docScopedNameMap returns the raw-name → canonical-name mapping for
// document-scoped entity types. Relation endpoints must use the same mapping
// or they become orphans after the entity names are prefixed.
func (n normalizationConfig) docScopedNameMap(nodes []map[string]any, docID string) map[string]string {
	out := map[string]string{}
	if len(n.docScopedTypes) == 0 {
		return out
	}
	for _, payload := range nodes {
		name := entityName(payload)
		typ := stringOf(payload["type"])
		if name == "" || !n.docScopedTypes[strings.TrimSpace(typ)] {
			continue
		}
		out[n.canonical(name)] = n.canonicalEntityName(name, typ, docID)
	}
	return out
}

// applyEdges canonicalizes relation endpoints so that aliases resolve to the
// same dataset-level bucket and orphan filtering sees the canonical names.
// scoped carries the document-scoped entity renames (e.g. "附件1" →
// "附件1@docid") so relations pointing at those entities survive the merge.
func (n normalizationConfig) applyEdges(edges []map[string]any, srcField, tgtField string, scoped map[string]string) []map[string]any {
	if len(n.aliases) == 0 && len(scoped) == 0 {
		return edges
	}
	if srcField == "" {
		srcField = "source"
	}
	if tgtField == "" {
		tgtField = "target"
	}
	out := make([]map[string]any, 0, len(edges))
	for _, payload := range edges {
		cp := clonePayload(payload)
		rawFrom := relationEndpoint(cp, srcField, sourceEndpointAliases...)
		rawTo := relationEndpoint(cp, tgtField, targetEndpointAliases...)
		from := n.canonical(rawFrom)
		to := n.canonical(rawTo)
		if prefixed, ok := scoped[from]; ok {
			from = prefixed
		}
		if prefixed, ok := scoped[to]; ok {
			to = prefixed
		}
		if from != "" {
			cp[srcField] = from
		}
		if to != "" {
			cp[tgtField] = to
		}
		if from != rawFrom {
			cp["normalized_from_entity"] = rawFrom
		}
		if to != rawTo {
			cp["normalized_to_entity"] = rawTo
		}
		out = append(out, cp)
	}
	return out
}
