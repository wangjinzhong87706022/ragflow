package knowledge_compile

import (
	"context"
	"regexp"
	"strings"

	"ragflow/internal/dao"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
)

// NormalizationConfig is the deterministic, dataset-merge-time naming policy.
// It is read from the producing template's config["normalization"] block.
type PredicateRule struct {
	WhenType    string
	SubjectType string
	ObjectType  string
	Action      string // reverse_to_triggers | set_type
	ToType      string
}

type NormalizationConfig struct {
	Aliases             map[string]string
	StripBookMarks      bool
	KeepSeparate        map[string]map[string]bool
	TypePrecedence      map[string]string
	DropCompoundActions bool
	PredicateRules      []PredicateRule
}

func LoadNormalizationConfig(parserConfig map[string]any) NormalizationConfig {
	cfg := NormalizationConfig{}
	if parserConfig == nil {
		return cfg
	}
	raw, ok := parserConfig["normalization"].(map[string]any)
	if !ok {
		return cfg
	}
	cfg.Aliases = stringMap(raw["aliases"])
	cfg.StripBookMarks, _ = raw["strip_book_marks"].(bool)
	cfg.TypePrecedence = stringMap(raw["type_precedence"])
	cfg.DropCompoundActions, _ = raw["drop_compound_actions"].(bool)
	if rules, ok := raw["predicate_rules"].([]any); ok {
		for _, item := range rules {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			rule := PredicateRule{
				WhenType:    strings.TrimSpace(stringValue(m["when_type"])),
				SubjectType: strings.TrimSpace(stringValue(m["subject_type"])),
				ObjectType:  strings.TrimSpace(stringValue(m["object_type"])),
				Action:      strings.TrimSpace(stringValue(m["action"])),
				ToType:      strings.TrimSpace(stringValue(m["to_type"])),
			}
			if rule.WhenType != "" && rule.Action != "" {
				cfg.PredicateRules = append(cfg.PredicateRules, rule)
			}
		}
	}
	if pairs, ok := raw["keep_separate"].([]any); ok {
		cfg.KeepSeparate = map[string]map[string]bool{}
		for _, pair := range pairs {
			values, ok := pair.([]any)
			if !ok || len(values) != 2 {
				continue
			}
			a, aok := values[0].(string)
			b, bok := values[1].(string)
			if !aok || !bok || a == "" || b == "" {
				continue
			}
			if cfg.KeepSeparate[a] == nil {
				cfg.KeepSeparate[a] = map[string]bool{}
			}
			if cfg.KeepSeparate[b] == nil {
				cfg.KeepSeparate[b] = map[string]bool{}
			}
			cfg.KeepSeparate[a][b] = true
			cfg.KeepSeparate[b][a] = true
		}
	}
	return cfg
}

func stringValue(v any) string {
	s, _ := v.(string)
	return s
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
			value, _ := val.(string)
			value = strings.TrimSpace(value)
			if key != "" && value != "" {
				out[key] = value
			}
		}
		return out
	default:
		return nil
	}
}

// stripBookMarks removes citation decoration that the extractor emits
// inconsistently (《中华人民共和国水法》 vs 中华人民共和国水法).
func stripBookMarks(name string) string {
	value := strings.TrimSpace(name)
	for _, mark := range []string{"《", "》", "〈", "〉", "「", "」", "『", "』", "“", "”"} {
		value = strings.ReplaceAll(value, mark, "")
	}
	return strings.TrimSpace(value)
}

// separated reports whether a→b is explicitly protected from merging.
func (n NormalizationConfig) separated(a, b string) bool {
	if n.KeepSeparate == nil {
		return false
	}
	return n.KeepSeparate[a][b]
}

// CanonicalEntityName returns the canonical dataset-level name for an entity.
func (n NormalizationConfig) CanonicalEntityName(name string) string {
	original := strings.TrimSpace(name)
	if original == "" {
		return ""
	}
	key := original
	if n.StripBookMarks {
		key = stripBookMarks(key)
	}
	if target, ok := n.Aliases[key]; ok && !n.separated(key, target) {
		return target
	}
	return key
}

// CanonicalEndpoint returns the canonical dataset-level name for a relation
// endpoint. Endpoints are entity names, so the same rules apply.
func (n NormalizationConfig) CanonicalEndpoint(name string) string {
	return n.CanonicalEntityName(name)
}

var compoundActionPattern = regexp.MustCompile(`[和并及或]`)

// IsCompoundAction reports whether a response name packs several actions into
// one entity (e.g. 全开低放水洞并逐步开启溢洪道闸门泄洪). Such names violate
// the template's "one atomic action per entity" rule and are dropped at merge.
func (n NormalizationConfig) IsCompoundAction(name, typ string) bool {
	return n.DropCompoundActions && typ == "response" && compoundActionPattern.MatchString(name)
}

// NormalizeRelation applies deterministic predicate/direction repairs using
// the resolved endpoint types. It returns the repaired triple.
func (n NormalizationConfig) NormalizeRelation(from, to, predicate, subjectType, objectType string) (string, string, string) {
	for _, rule := range n.PredicateRules {
		if rule.WhenType != predicate {
			continue
		}
		if rule.ObjectType != "" && rule.ObjectType != objectType {
			continue
		}
		if rule.SubjectType != "" && rule.SubjectType != subjectType {
			continue
		}
		switch rule.Action {
		case "reverse_to_triggers":
			return to, from, "triggers"
		case "set_type":
			if rule.ToType != "" {
				return from, to, rule.ToType
			}
		}
	}
	return from, to, predicate
}

// CanonicalizeGraphName applies the producing template's naming policy to a
// name read back from doc-level graph rows. It lets read paths show the same
// canonical names as the dataset-level merge without re-extracting documents.
func CanonicalizeGraphName(ctx context.Context, tenant, templateID, name string) string {
	if strings.TrimSpace(name) == "" {
		return name
	}
	cfg := NormalizationConfig{}
	if templateID != "" && dao.DB != nil {
		if info, err := kccommon.ResolveTemplate(ctx, dao.DB, tenant, templateID); err == nil {
			cfg = LoadNormalizationConfig(info.Config)
		}
	}
	return cfg.CanonicalEntityName(name)
}

// PreferredType applies an explicit type override for a canonical entity name.
func (n NormalizationConfig) PreferredType(name, incoming string) string {
	if n.TypePrecedence == nil {
		return incoming
	}
	if typ, ok := n.TypePrecedence[name]; ok && typ != "" {
		return typ
	}
	return incoming
}
