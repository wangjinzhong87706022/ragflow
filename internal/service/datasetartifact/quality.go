package datasetartifact

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine/types"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
)

const graphFindingLimit = 8

// GraphQualityFinding is one concrete, reviewable issue in the graph.
type GraphQualityFinding struct {
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	Entity   string `json:"entity,omitempty"`
	Relation string `json:"relation,omitempty"`
	Detail   string `json:"detail"`
}

// GraphQualityCheck aggregates one issue kind: Count is the full occurrence
// count and Findings keeps at most the first graphFindingLimit examples.
type GraphQualityCheck struct {
	Kind     string                `json:"kind"`
	Label    string                `json:"label"`
	Severity string                `json:"severity"`
	Count    int                   `json:"count"`
	Findings []GraphQualityFinding `json:"findings"`
}

// GraphQualityRatios carries the headline ratios (0..1).
type GraphQualityRatios struct {
	EntityNameGrounded   float64 `json:"entity_name_grounded"`
	EntityAliasGrounded  float64 `json:"entity_alias_grounded"`
	RelationGrounded     float64 `json:"relation_grounded"`
	RelationDescGrounded float64 `json:"relation_desc_grounded"`
	Verified             float64 `json:"verified"`
	IsolatedEntities     float64 `json:"isolated_entities"`
	NumbersGrounded      float64 `json:"numbers_grounded"`
}

// GraphQualityRelationEvidence grades each relation's evidence from strongest
// (L0) to record-only (L4b), mirroring the four-tier audit ladder:
//
//	L0  description matches the cited chunk verbatim
//	L1  description matches after whitespace/case normalization
//	L2  both endpoints occur independently in the same sentence, verbatim
//	L3  both endpoints occur independently in the same cited chunk, verbatim
//	L4a both endpoints occur independently in the same chunk after normalization
//	L4b only the graph record supports the edge (no cited-text co-occurrence)
//	None the relation lacks cited chunk text or has an empty endpoint
type GraphQualityRelationEvidence struct {
	L0DescriptionExact      int `json:"l0_description_exact"`
	L1DescriptionNormalized int `json:"l1_description_normalized"`
	L2EndpointsSameSentence int `json:"l2_endpoints_same_sentence"`
	L3EndpointsSameChunk    int `json:"l3_endpoints_same_chunk"`
	L4aEndpointsNormalized  int `json:"l4a_endpoints_normalized"`
	L4bRecordOnly           int `json:"l4b_record_only"`
	None                    int `json:"none"`
}

// GraphQualityReport is a read-only evaluation of a doc-level or dataset-level
// structure graph. It never mutates the graph.
type GraphQualityReport struct {
	Scope           string `json:"scope"`
	DatasetID       string `json:"dataset_id"`
	DocumentID      string `json:"document_id,omitempty"`
	TotalEntities   int    `json:"total_entities"`
	TotalRelations  int    `json:"total_relations"`
	ChunksTotal     int    `json:"chunks_total"`
	ChunksWithGraph int    `json:"chunks_with_graph"`

	EntityNameGrounded      int `json:"entity_name_grounded"`
	EntityAliasGrounded     int `json:"entity_alias_grounded"`
	EntityNamesMissing      int `json:"entity_names_missing"`
	EntityDescGrounded      int `json:"entity_desc_grounded"`
	RelationDescTotal       int `json:"relation_desc_total"`
	RelationDescEmpty       int `json:"relation_desc_empty"`
	RelationDescGrounded    int `json:"relation_desc_grounded"`
	RelationDescNotGrounded int `json:"relation_desc_not_grounded"`
	RelationGrounded        int `json:"relation_grounded"`
	RelationsUngrounded     int `json:"relations_ungrounded"`
	// Parallel alias-aware observation counters. These are mutually exclusive:
	// canonical grounded (same as RelationGrounded), alias-only grounded, and
	// not grounded under either reading. They do not relax the strict grade.
	RelationGroundedCanonical int `json:"relation_grounded_canonical"`
	RelationGroundedAlias     int `json:"relation_grounded_alias"`
	RelationUngrounded        int `json:"relation_ungrounded"`
	RelationSameChunk         int `json:"relation_endpoints_same_chunk"`
	RelationSameSentence      int `json:"relation_endpoints_same_sentence"`
	NumbersTotal              int `json:"numbers_total"`
	NumbersGrounded           int `json:"numbers_grounded"`
	NumbersAbsent             int `json:"numbers_absent_from_source"`
	SelfLoops                 int `json:"self_loops"`
	DanglingEndpoints         int `json:"dangling_endpoints"`
	DuplicateNames            int `json:"duplicate_names"`
	DirectionConflicts        int `json:"direction_conflicts"`
	UnknownTypes              int `json:"unknown_types"`
	UnknownPredicates         int `json:"unknown_predicates"`
	OtherTypes                int `json:"other_types"`
	IsolatedEntities          int `json:"isolated_entities"`
	LevelAliasConflicts       int `json:"level_alias_conflicts"`
	AliasesNotGrounded        int `json:"aliases_not_grounded"`
	VerifiedRows              int `json:"verified_rows"`
	GroundedRows              int `json:"grounded_rows"`
	MissingConfidence         int `json:"missing_confidence"`
	ScopeMismatchedRows       int `json:"scope_mismatched_rows"`

	RelationEvidence GraphQualityRelationEvidence `json:"relation_evidence"`

	ErrorCount   int `json:"error_count"`
	WarningCount int `json:"warning_count"`

	Findings      []GraphQualityFinding `json:"findings"`
	FailedChecks  []GraphQualityCheck   `json:"failed_checks"`
	WarningChecks []GraphQualityCheck   `json:"warning_checks"`

	Ratios     GraphQualityRatios `json:"ratios"`
	Grade      string             `json:"grade"`
	GradeLabel string             `json:"grade_label"`
	Conclusion string             `json:"conclusion"`
}

var graphNumberPattern = regexp.MustCompile(`\d+(?:\.\d+)?`)
var graphSentencePattern = regexp.MustCompile(`[。；;!！?？\n\r]+|\.\s+`)
var graphMaskedPhonePattern = regexp.MustCompile(`[+0-9][0-9+\-()]*\*{2,}[0-9*+\-()]*[0-9]`)

// EvaluateGraphQuality evaluates the graph rows for a dataset or a single
// document against the source chunks they cite.
func (s *DatasetArtifactService) EvaluateGraphQuality(ctx context.Context, tenantID, datasetID, documentID string) (*GraphQualityReport, error) {
	scope := "dataset"
	filter := map[string]interface{}{
		"scope_kwd": []string{scope},
		"type_kwd":  []string{"entity", "relation"},
	}
	if documentID != "" {
		scope = "doc"
		filter["scope_kwd"] = []string{scope}
		filter["doc_id"] = []string{documentID}
	}
	rowMap, _, err := graphRowSearch(ctx, tenantID, datasetID, graphAllFields, filter, nil, 0, 5000, nil)
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]interface{}, 0, len(rowMap))
	for _, row := range rowMap {
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		return graphStr(rows[i]["id"]) < graphStr(rows[j]["id"])
	})

	chunkTexts := map[string]string{}
	for _, row := range rows {
		payload := graphLoadPayload(row)
		for _, chunkID := range graphSourceChunkIDs(payload, row) {
			chunkTexts[chunkID] = ""
		}
	}
	// Load the cited source chunks in one paged pass.
	docEngine := s.compiledSearchEngine()
	if docEngine == nil {
		return nil, fmt.Errorf("document engine is not initialized")
	}
	if len(chunkTexts) > 0 {
		ids := make([]string, 0, len(chunkTexts))
		for id := range chunkTexts {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		const chunkPage = 500
		for offset := 0; offset < len(ids); offset += chunkPage {
			end := offset + chunkPage
			if end > len(ids) {
				end = len(ids)
			}
			res, err := docEngine.Search(ctx, &types.SearchRequest{
				IndexNames:   []string{fmt.Sprintf("ragflow_%s", tenantID)},
				KbIDs:        []string{datasetID},
				SelectFields: []string{"id", "content_with_weight"},
				Filter:       map[string]interface{}{"id": ids[offset:end], "kb_id": []string{datasetID}},
				Limit:        end - offset,
			})
			if err != nil {
				return nil, err
			}
			if res == nil {
				continue
			}
			for _, chunk := range res.Chunks {
				chunkTexts[common.FirstEngineString(chunk["id"])] = common.FirstEngineString(chunk["content_with_weight"])
			}
		}
	}

	allowedTypes, allowedPredicates := graphAllowedVocabulary(ctx, tenantID, rowMap)
	report := &GraphQualityReport{
		Scope: scope, DatasetID: datasetID, DocumentID: documentID,
		Findings:      []GraphQualityFinding{},
		FailedChecks:  []GraphQualityCheck{},
		WarningChecks: []GraphQualityCheck{},
	}
	evaluateGraphQualityRows(report, rows, chunkTexts, allowedTypes, allowedPredicates)
	return report, nil
}

type graphQualityCollector struct {
	counts     map[string]int
	findings   map[string][]GraphQualityFinding
	labels     map[string]string
	severities map[string]string
	order      []string
}

func newGraphQualityCollector() *graphQualityCollector {
	return &graphQualityCollector{
		counts:     map[string]int{},
		findings:   map[string][]GraphQualityFinding{},
		labels:     map[string]string{},
		severities: map[string]string{},
	}
}

func (c *graphQualityCollector) add(kind, severity, label, entity, relation, detail string) {
	if _, ok := c.counts[kind]; !ok {
		c.order = append(c.order, kind)
		c.labels[kind] = label
		c.severities[kind] = severity
	}
	c.counts[kind]++
	if len(c.findings[kind]) < graphFindingLimit {
		c.findings[kind] = append(c.findings[kind], GraphQualityFinding{
			Kind: kind, Severity: severity, Entity: entity, Relation: relation, Detail: detail,
		})
	}
}

func (c *graphQualityCollector) apply(report *GraphQualityReport) {
	for _, kind := range c.order {
		check := GraphQualityCheck{
			Kind: kind, Label: c.labels[kind], Severity: c.severities[kind],
			Count: c.counts[kind], Findings: c.findings[kind],
		}
		if len(check.Findings) == 0 {
			check.Findings = []GraphQualityFinding{}
		}
		if check.Severity == "error" {
			report.FailedChecks = append(report.FailedChecks, check)
			report.ErrorCount += check.Count
		} else {
			report.WarningChecks = append(report.WarningChecks, check)
			report.WarningCount += check.Count
		}
		report.Findings = append(report.Findings, check.Findings...)
	}
}

type graphQualityEntity struct {
	name    string
	nameKey string
	typ     string
	aliases []string
	row     map[string]interface{}
	payload map[string]interface{}
}

func evaluateGraphQualityRows(report *GraphQualityReport, rows []map[string]interface{}, chunkTexts map[string]string, allowedTypes, allowedPredicates map[string]bool) {
	collector := newGraphQualityCollector()
	defer func() {
		collector.apply(report)
		report.Ratios = graphQualityRatios(report)
		report.Grade, report.GradeLabel = graphQualityGrade(report)
		report.Conclusion = report.GradeLabel
	}()

	// A doc-level report must not be polluted by dataset-level rows (or rows
	// from another document), and vice versa. Filter first and disclose how
	// many rows were out of scope instead of silently mixing them.
	if report.Scope != "" {
		scoped := make([]map[string]interface{}, 0, len(rows))
		for _, row := range rows {
			if graphRowMatchesQualityScope(row, report.Scope, report.DocumentID) {
				scoped = append(scoped, row)
				continue
			}
			report.ScopeMismatchedRows++
		}
		rows = scoped
	}

	allTexts := make([]string, 0, len(chunkTexts))
	for _, text := range chunkTexts {
		allTexts = append(allTexts, text)
	}
	combinedNorm := graphNorm(strings.Join(allTexts, "\n"))

	entities := make([]graphQualityEntity, 0)
	relations := make([]map[string]interface{}, 0)
	rowPayloads := map[string]map[string]interface{}{}
	for _, row := range rows {
		payload := graphLoadPayload(row)
		rowPayloads[graphStr(row["id"])] = payload
		switch common.FirstEngineString(row["type_kwd"]) {
		case "entity":
			entities = append(entities, graphQualityEntityFromRow(row, payload))
		case "relation":
			relations = append(relations, row)
		}
	}

	// All canonical entity names feed the boundary-aware matcher so a shorter
	// name that only appears inside a longer entity name is not evidence.
	entityNames := map[string]bool{}
	entityTypes := map[string]string{}
	seenNames := make([]string, 0, len(entities))
	rawNames := make([]string, 0, len(entities))
	for _, ent := range entities {
		if name := strings.TrimSpace(ent.name); name != "" {
			rawNames = append(rawNames, name)
		}
		if ent.nameKey == "" {
			continue
		}
		entityNames[ent.nameKey] = true
		if _, exists := entityTypes[ent.nameKey]; !exists {
			entityTypes[ent.nameKey] = ent.typ
		}
		seenNames = append(seenNames, ent.nameKey)
	}
	endpointAliases := map[string][]string{}
	allMatchNames := append([]string{}, seenNames...)
	for _, ent := range entities {
		if ent.nameKey == "" {
			continue
		}
		for _, alias := range ent.aliases {
			aliasKey := graphNorm(alias)
			if aliasKey == "" {
				continue
			}
			endpointAliases[ent.nameKey] = append(endpointAliases[ent.nameKey], aliasKey)
			allMatchNames = append(allMatchNames, aliasKey)
		}
	}
	longerNames := graphLongerNameIndex(allMatchNames)
	rawLongerNames := graphLongerNameIndex(rawNames)

	// Confidence is counted on every graph row, independent of entity/relation.
	for _, row := range rows {
		payload := rowPayloads[graphStr(row["id"])]
		confidence := graphRowConfidence(row, payload)
		switch confidence {
		case "verified":
			report.VerifiedRows++
		case "grounded":
			report.GroundedRows++
			kind := common.FirstEngineString(row["type_kwd"])
			name := graphStr(payload["name"])
			if name == "" {
				name = common.FirstEngineString(row["name_kwd"])
			}
			collector.add("grounded", "warning", "未完成复核（grounded）", name, "", "这条"+kind+"记录只有 grounded 级证据，多跳检索不会使用；文档图仍保留，可重新复核")
		default:
			report.MissingConfidence++
		}
	}

	// Entity checks.
	seenEntities := map[string]bool{}
	for _, ent := range entities {
		report.TotalEntities++
		dupKey := ent.nameKey + "\x00" + ent.typ
		if seenEntities[dupKey] {
			report.DuplicateNames++
			collector.add("duplicate_entity", "warning", "重复实体", ent.name, "", "同名同类型实体出现多次")
		}
		seenEntities[dupKey] = true

		cited := graphRowCitedChunks(ent.payload, ent.row, chunkTexts)
		nameGroundKey := graphGroundingNorm(ent.name)
		if ent.nameKey == "" || !graphTextsContainGrounding(cited, nameGroundKey) {
			// The canonical name may be a normalized form of a phrase that does
			// appear in the source. A grounded alias/normalized_from form counts
			// separately as alias-grounded rather than as a missing name.
			aliasGrounded := false
			for _, alias := range ent.aliases {
				aliasKey := graphGroundingNorm(alias)
				if aliasKey == "" || aliasKey == nameGroundKey {
					continue
				}
				if graphTextsContainGrounding(cited, aliasKey) {
					aliasGrounded = true
					break
				}
			}
			if aliasGrounded {
				report.EntityAliasGrounded++
			} else {
				report.EntityNamesMissing++
				collector.add("entity_name_not_grounded", "error", "名称不在引用块", ent.name, "", "实体规范名没有出现在它引用的原文块里")
			}
		} else {
			report.EntityNameGrounded++
		}
		for _, alias := range ent.aliases {
			aliasKey := graphGroundingNorm(alias)
			if aliasKey == "" || aliasKey == nameGroundKey {
				continue
			}
			if !graphTextsContainGrounding(cited, aliasKey) {
				report.AliasesNotGrounded++
				collector.add("alias_not_grounded", "warning", "别名未在原文出现", ent.name, "", fmt.Sprintf("别名 %q 没有出现在引用块里", alias))
			}
		}

		switch {
		case ent.typ == "other":
			report.OtherTypes++
			collector.add("other_type", "warning", "类型为 other", ent.name, "", "实体类型是 other，接近本体但未能确认具体类型")
		case allowedTypes != nil && !allowedTypes[ent.typ]:
			report.UnknownTypes++
			collector.add("unknown_type", "error", "类型不在本体", ent.name, "", fmt.Sprintf("类型 %q 不在模板本体中", ent.typ))
		}

		desc := strings.TrimSpace(graphStr(ent.payload["description"]))
		if desc != "" {
			if graphCoverage(desc, combinedNorm) >= 0.5 {
				report.EntityDescGrounded++
			}
			graphCheckDescriptionNumbers(report, collector, cited, desc, ent.name, "")
		}
	}

	// Relation checks.
	connected := map[string]bool{}
	for _, row := range relations {
		report.TotalRelations++
		payload := rowPayloads[graphStr(row["id"])]
		from, to, predicate := graphRelationParts(row, payload)
		fromKey, toKey := graphNorm(from), graphNorm(to)
		rel := from + " --" + predicate + "--> " + to

		if fromKey != "" && fromKey == toKey {
			report.SelfLoops++
			collector.add("self_loop", "error", "关系自环", "", rel, "关系两端是同一个实体")
		}
		if fromKey == "" || toKey == "" || !entityNames[fromKey] || !entityNames[toKey] {
			report.DanglingEndpoints++
			missing := make([]string, 0, 2)
			if fromKey == "" || !entityNames[fromKey] {
				missing = append(missing, "from="+from)
			}
			if toKey == "" || !entityNames[toKey] {
				missing = append(missing, "to="+to)
			}
			collector.add("dangling_endpoint", "error", "关系端点不存在", "", rel, "端点没有对应实体行："+strings.Join(missing, "，"))
		}
		if fromKey != "" {
			connected[fromKey] = true
		}
		if toKey != "" {
			connected[toKey] = true
		}

		cited := graphRowCitedChunks(payload, row, chunkTexts)
		sameChunk := graphRelationInChunk(cited, fromKey, toKey, longerNames)
		sameSentence := graphRelationInSentence(cited, fromKey, toKey, longerNames)
		if sameChunk {
			report.RelationSameChunk++
			report.RelationGrounded++
			report.RelationGroundedCanonical++
		} else {
			report.RelationsUngrounded++
			collector.add("relation_not_grounded", "error", "关系缺少原文证据", "", rel, "引用块中没有同时出现关系两端（较短名称仅出现在更长实体名内不算证据）")
			fromNames := append([]string{fromKey}, endpointAliases[fromKey]...)
			toNames := append([]string{toKey}, endpointAliases[toKey]...)
			if graphRelationInChunkAny(cited, fromNames, toNames, longerNames) {
				report.RelationGroundedAlias++
			} else {
				report.RelationUngrounded++
			}
		}
		if sameSentence {
			report.RelationSameSentence++
		}

		desc := strings.TrimSpace(graphStr(payload["description"]))
		report.RelationDescTotal++
		if desc == "" {
			report.RelationDescEmpty++
		} else if graphDescriptionGrounded(desc, cited) {
			report.RelationDescGrounded++
		} else {
			report.RelationDescNotGrounded++
		}
		if desc != "" {
			graphCheckDescriptionNumbers(report, collector, cited, desc, "", rel)
		}

		graphClassifyRelationEvidence(report, cited, desc, from, to, fromKey, toKey, longerNames, rawLongerNames)

		if allowedPredicates != nil && !allowedPredicates[predicate] {
			report.UnknownPredicates++
			collector.add("unknown_predicate", "error", "关系类型不在本体", "", rel, fmt.Sprintf("关系类型 %q 不在模板本体中", predicate))
		}
		if predicate == "responds_to" && entityTypes[toKey] == "response" {
			report.DirectionConflicts++
			collector.add("direction", "error", "关系方向冲突", "", rel, "responds_to 的终点是 response；方向可能写反")
		}
	}

	// Isolated entities: no relation references the entity name.
	for _, ent := range entities {
		if ent.nameKey == "" || connected[ent.nameKey] {
			continue
		}
		report.IsolatedEntities++
		collector.add("isolated_entity", "warning", "孤立实体", ent.name, "", "实体没有任何关系边")
	}

	graphCheckLevelAliasConflicts(report, collector, entities)
}

func graphQualityEntityFromRow(row, payload map[string]interface{}) graphQualityEntity {
	ent := graphQualityEntity{row: row, payload: payload}
	if payload == nil {
		payload = map[string]interface{}{}
		ent.payload = payload
	}
	ent.name = strings.TrimSpace(graphStr(payload["name"]))
	if ent.name == "" {
		ent.name = strings.TrimSpace(common.FirstEngineString(row["name_kwd"]))
	}
	ent.nameKey = graphNorm(ent.name)
	ent.typ = strings.TrimSpace(graphStr(payload["type"]))
	if ent.typ == "" {
		ent.typ = strings.TrimSpace(common.FirstEngineString(row["entity_type_kwd"]))
	}
	if ent.typ == "" {
		ent.typ = "other"
	}
	ent.aliases = graphPayloadAliases(payload)
	return ent
}

func graphPayloadAliases(payload map[string]interface{}) []string {
	if payload == nil {
		return nil
	}
	out := make([]string, 0)
	add := func(v interface{}) {
		switch a := v.(type) {
		case string:
			if s := strings.TrimSpace(a); s != "" {
				out = append(out, s)
			}
		case []interface{}:
			for _, item := range a {
				if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
					out = append(out, strings.TrimSpace(s))
				}
			}
		case []string:
			for _, s := range a {
				if strings.TrimSpace(s) != "" {
					out = append(out, strings.TrimSpace(s))
				}
			}
		}
	}
	add(payload["aliases"])
	add(payload["normalized_from"])
	return common.Deduplicate(out)
}

func graphRowConfidence(row, payload map[string]interface{}) string {
	confidence := strings.ToLower(strings.TrimSpace(common.FirstEngineString(row["graph_confidence_kwd"])))
	if confidence == "" && payload != nil {
		confidence = strings.ToLower(strings.TrimSpace(graphStr(payload["confidence"])))
	}
	return confidence
}

func graphRelationParts(row, payload map[string]interface{}) (string, string, string) {
	from, to := "", ""
	if payload != nil {
		for _, k := range []string{"from", "source", "src"} {
			if v, ok := payload[k].(string); ok && strings.TrimSpace(v) != "" {
				from = strings.TrimSpace(v)
				break
			}
		}
		for _, k := range []string{"to", "target", "tgt"} {
			if v, ok := payload[k].(string); ok && strings.TrimSpace(v) != "" {
				to = strings.TrimSpace(v)
				break
			}
		}
		predicate := ""
		if v, ok := payload["type"].(string); ok && strings.TrimSpace(v) != "" {
			predicate = strings.TrimSpace(v)
		}
		if from == "" {
			from = strings.TrimSpace(common.FirstEngineString(row["from_entity_kwd"]))
		}
		if to == "" {
			to = strings.TrimSpace(common.FirstEngineString(row["to_entity_kwd"]))
		}
		if predicate == "" {
			predicate = "related"
		}
		return from, to, predicate
	}
	return strings.TrimSpace(common.FirstEngineString(row["from_entity_kwd"])),
		strings.TrimSpace(common.FirstEngineString(row["to_entity_kwd"])),
		"related"
}

func graphRowCitedChunkIDs(payload, row map[string]interface{}) []string {
	return graphSourceChunkIDs(payload, row)
}

func graphRowCitedChunks(payload, row map[string]interface{}, chunkTexts map[string]string) []string {
	ids := graphRowCitedChunkIDs(payload, row)
	texts := make([]string, 0, len(ids))
	for _, id := range ids {
		if text, ok := chunkTexts[id]; ok && text != "" {
			texts = append(texts, text)
		}
	}
	return texts
}

func graphTextsContain(texts []string, needleNorm string) bool {
	if needleNorm == "" {
		return false
	}
	for _, text := range texts {
		if strings.Contains(graphNorm(text), needleNorm) {
			return true
		}
	}
	return false
}

// graphGroundingNorm strips whitespace and punctuation and case-folds, matching
// the compiler's entity grounding normalization so punctuation inserted or
// dropped by extraction does not turn a grounded entity name into a missing one.
func graphGroundingNorm(text string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(text) {
		if unicode.IsSpace(r) || unicode.IsPunct(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func graphTextsContainGrounding(texts []string, needleNorm string) bool {
	if needleNorm == "" {
		return false
	}
	for _, text := range texts {
		if strings.Contains(graphGroundingNorm(text), needleNorm) {
			return true
		}
	}
	return false
}

func graphRowMatchesQualityScope(row map[string]interface{}, scope, documentID string) bool {
	actualScope := strings.ToLower(strings.TrimSpace(common.FirstEngineString(row["scope_kwd"])))
	if actualScope != strings.ToLower(strings.TrimSpace(scope)) {
		return false
	}
	if documentID != "" && strings.TrimSpace(common.FirstEngineString(row["doc_id"])) != documentID {
		return false
	}
	return true
}

// graphDescriptionGrounded reports whether a description is grounded in the
// row's cited chunks: its bigram coverage must reach 0.5 AND every number it
// mentions must appear in the cited text.
func graphDescriptionGrounded(desc string, cited []string) bool {
	desc = strings.TrimSpace(desc)
	if desc == "" || len(cited) == 0 {
		return false
	}
	citedNorm := graphNorm(strings.Join(cited, "\n"))
	if graphCoverage(desc, citedNorm) < 0.5 {
		return false
	}
	sourceNumbers := map[string]bool{}
	for _, text := range cited {
		for _, raw := range graphNumberPattern.FindAllString(graphStripMaskedPhoneFragments(text), -1) {
			sourceNumbers[graphNormalizeNumber(raw)] = true
		}
	}
	for _, raw := range graphNumberPattern.FindAllString(graphStripMaskedPhoneFragments(desc), -1) {
		if !sourceNumbers[graphNormalizeNumber(raw)] {
			return false
		}
	}
	return true
}

func graphClassifyRelationEvidence(report *GraphQualityReport, cited []string, desc, from, to, fromKey, toKey string, longerNames, rawLongerNames map[string][]string) {
	from = strings.TrimSpace(from)
	to = strings.TrimSpace(to)
	if len(cited) == 0 || from == "" || to == "" {
		report.RelationEvidence.None++
		return
	}
	if desc != "" {
		for _, text := range cited {
			if strings.Contains(text, desc) {
				report.RelationEvidence.L0DescriptionExact++
				return
			}
		}
		if graphTextsContain(cited, graphNorm(desc)) {
			report.RelationEvidence.L1DescriptionNormalized++
			return
		}
	}
	if graphRelationInSentenceRaw(cited, from, to, rawLongerNames) {
		report.RelationEvidence.L2EndpointsSameSentence++
		return
	}
	if graphRelationInChunkRaw(cited, from, to, rawLongerNames) {
		report.RelationEvidence.L3EndpointsSameChunk++
		return
	}
	if graphRelationInChunk(cited, fromKey, toKey, longerNames) {
		report.RelationEvidence.L4aEndpointsNormalized++
		return
	}
	report.RelationEvidence.L4bRecordOnly++
}

func graphTextContainsIndependentRawName(text, name string, longerNames map[string][]string) bool {
	if name == "" {
		return false
	}
	longs := longerNames[name]
	offset := 0
	for {
		idx := strings.Index(text[offset:], name)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(name)
		if !graphOccurrenceCoveredByLonger(text, start, end, longs) {
			return true
		}
		offset = start + 1
	}
}

func graphRelationInChunkRaw(texts []string, from, to string, longerNames map[string][]string) bool {
	if from == "" || to == "" {
		return false
	}
	for _, text := range texts {
		if graphTextContainsIndependentRawName(text, from, longerNames) &&
			graphTextContainsIndependentRawName(text, to, longerNames) {
			return true
		}
	}
	return false
}

func graphRelationInSentenceRaw(texts []string, from, to string, longerNames map[string][]string) bool {
	if from == "" || to == "" {
		return false
	}
	for _, text := range texts {
		for _, sentence := range graphSentencePattern.Split(text, -1) {
			if sentence == "" {
				continue
			}
			if graphTextContainsIndependentRawName(sentence, from, longerNames) &&
				graphTextContainsIndependentRawName(sentence, to, longerNames) {
				return true
			}
		}
	}
	return false
}

func graphCheckDescriptionNumbers(report *GraphQualityReport, collector *graphQualityCollector, cited []string, desc, entity, relation string) {
	sourceNumbers := map[string]bool{}
	for _, text := range cited {
		for _, raw := range graphNumberPattern.FindAllString(graphStripMaskedPhoneFragments(text), -1) {
			sourceNumbers[graphNormalizeNumber(raw)] = true
		}
	}
	for _, raw := range graphNumberPattern.FindAllString(graphStripMaskedPhoneFragments(desc), -1) {
		report.NumbersTotal++
		norm := graphNormalizeNumber(raw)
		if sourceNumbers[norm] {
			report.NumbersGrounded++
			continue
		}
		report.NumbersAbsent++
		collector.add("number_absent", "warning", "数字对不上原文", entity, relation, fmt.Sprintf("描述里的数字 %s 在引用块里找不到", raw))
	}
}

// graphStripMaskedPhoneFragments removes masked phone fragments such as
// 138****5678 and 0919-***4567 before numeric grounding, so masked digits are
// not reported as numbers absent from the source.
func graphStripMaskedPhoneFragments(text string) string {
	return graphMaskedPhonePattern.ReplaceAllString(text, " ")
}

func graphNormalizeNumber(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parts := strings.SplitN(raw, ".", 2)
	intPart := strings.TrimLeft(parts[0], "0")
	if intPart == "" {
		intPart = "0"
	}
	if len(parts) == 1 {
		return intPart
	}
	frac := strings.TrimRight(parts[1], "0")
	if frac == "" {
		return intPart
	}
	return intPart + "." + frac
}

func graphNorm(text string) string {
	return strings.Join(strings.Fields(strings.ToLower(text)), "")
}

func graphBigrams(text string) map[string]bool {
	norm := graphNorm(text)
	out := map[string]bool{}
	for i := 0; i+2 <= len(norm); i++ {
		out[norm[i:i+2]] = true
	}
	return out
}

func graphCoverage(text, sourceNorm string) float64 {
	grams := graphBigrams(text)
	if len(grams) == 0 {
		return 0
	}
	hit := 0
	for gram := range grams {
		if strings.Contains(sourceNorm, gram) {
			hit++
		}
	}
	return float64(hit) / float64(len(grams))
}

// graphLongerNameIndex maps each normalized entity name to the longer entity
// names that contain it. Matching an occurrence of the short name inside one of
// these longer names does not count as independent evidence.
func graphLongerNameIndex(names []string) map[string][]string {
	unique := common.Deduplicate(names)
	out := map[string][]string{}
	for _, short := range unique {
		if short == "" {
			continue
		}
		for _, long := range unique {
			if len(long) <= len(short) || !strings.Contains(long, short) {
				continue
			}
			out[short] = append(out[short], long)
		}
	}
	return out
}

func graphTextContainsIndependentName(textNorm, nameNorm string, longerNames map[string][]string) bool {
	if nameNorm == "" {
		return false
	}
	longs := longerNames[nameNorm]
	offset := 0
	for {
		idx := strings.Index(textNorm[offset:], nameNorm)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(nameNorm)
		if !graphOccurrenceCoveredByLonger(textNorm, start, end, longs) {
			return true
		}
		offset = start + 1
	}
}

func graphOccurrenceCoveredByLonger(textNorm string, start, end int, longerNames []string) bool {
	for _, long := range longerNames {
		if len(long) <= end-start {
			continue
		}
		offset := 0
		for {
			idx := strings.Index(textNorm[offset:], long)
			if idx < 0 {
				break
			}
			longStart := offset + idx
			if longStart <= start && longStart+len(long) >= end {
				return true
			}
			offset = longStart + 1
		}
	}
	return false
}

func graphRelationInChunkAny(texts []string, fromNames, toNames []string, longerNames map[string][]string) bool {
	if len(fromNames) == 0 || len(toNames) == 0 {
		return false
	}
	for _, text := range texts {
		norm := graphNorm(text)
		if graphAnyNameIndependent(norm, fromNames, longerNames) &&
			graphAnyNameIndependent(norm, toNames, longerNames) {
			return true
		}
	}
	return false
}

func graphAnyNameIndependent(textNorm string, names []string, longerNames map[string][]string) bool {
	for _, name := range names {
		if name != "" && graphTextContainsIndependentName(textNorm, name, longerNames) {
			return true
		}
	}
	return false
}

func graphRelationInChunk(texts []string, fromNorm, toNorm string, longerNames map[string][]string) bool {
	if fromNorm == "" || toNorm == "" {
		return false
	}
	for _, text := range texts {
		norm := graphNorm(text)
		if graphTextContainsIndependentName(norm, fromNorm, longerNames) &&
			graphTextContainsIndependentName(norm, toNorm, longerNames) {
			return true
		}
	}
	return false
}

func graphRelationInSentence(texts []string, fromNorm, toNorm string, longerNames map[string][]string) bool {
	if fromNorm == "" || toNorm == "" {
		return false
	}
	for _, text := range texts {
		for _, sentence := range graphSentencePattern.Split(text, -1) {
			norm := graphNorm(sentence)
			if norm == "" {
				continue
			}
			if graphTextContainsIndependentName(norm, fromNorm, longerNames) &&
				graphTextContainsIndependentName(norm, toNorm, longerNames) {
				return true
			}
		}
	}
	return false
}

func graphCheckLevelAliasConflicts(report *GraphQualityReport, collector *graphQualityCollector, entities []graphQualityEntity) {
	type levelOwner struct {
		id      string
		name    string
		typ     string
		display string
	}
	owners := map[string]map[string]levelOwner{}
	for _, ent := range entities {
		if ent.typ != "response_level" && ent.typ != "response_stage" {
			continue
		}
		if ent.nameKey == "" {
			continue
		}
		id := ent.typ + "\x00" + ent.nameKey
		owner := levelOwner{id: id, name: ent.name, typ: ent.typ, display: ent.name + "(" + ent.typ + ")"}
		tokens := []string{ent.nameKey}
		for _, alias := range ent.aliases {
			if key := graphNorm(alias); key != "" {
				tokens = append(tokens, key)
			}
		}
		for _, token := range common.Deduplicate(tokens) {
			if owners[token] == nil {
				owners[token] = map[string]levelOwner{}
			}
			owners[token][id] = owner
		}
	}
	pairTokens := map[string][]string{}
	pairOwners := map[string][2]levelOwner{}
	for token, set := range owners {
		if len(set) < 2 {
			continue
		}
		ids := make([]string, 0, len(set))
		for id := range set {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for i := 0; i < len(ids); i++ {
			for j := i + 1; j < len(ids); j++ {
				key := ids[i] + "\x00" + ids[j]
				pairTokens[key] = append(pairTokens[key], token)
				if _, ok := pairOwners[key]; !ok {
					pairOwners[key] = [2]levelOwner{set[ids[i]], set[ids[j]]}
				}
			}
		}
	}
	keys := make([]string, 0, len(pairTokens))
	for key := range pairTokens {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		pair := pairOwners[key]
		report.LevelAliasConflicts++
		collector.add("level_alias_conflict", "error", "级别共用别名",
			pair[0].name, "", fmt.Sprintf("级别 %s 与 %s 共用别名/名称：%s", pair[0].display, pair[1].display, strings.Join(common.Deduplicate(pairTokens[key]), "、")))
	}
}

func graphAllowedVocabulary(ctx context.Context, tenantID string, rows map[string]map[string]interface{}) (map[string]bool, map[string]bool) {
	types := map[string]bool{}
	predicates := map[string]bool{}
	seen := map[string]bool{}
	for _, row := range rows {
		ids := graphTemplateIDs(row)
		for _, id := range ids {
			if seen[id] {
				continue
			}
			seen[id] = true
			if dao.DB == nil {
				continue
			}
			info, err := kccommon.ResolveTemplate(ctx, dao.DB, tenantID, id)
			if err != nil {
				continue
			}
			cfg := info.Config
			if entity := graphConfigSection(cfg, "entity", "EntitySpecification", "entity_specification", "entitySpecification", "entities"); entity != nil {
				if fields, ok := entity["fields"].([]any); ok {
					for _, field := range fields {
						if m, ok := field.(map[string]any); ok {
							if name := strings.TrimSpace(graphStr(m["type"])); name != "" {
								types[name] = true
							}
						}
					}
				}
			}
			if relation := graphConfigSection(cfg, "relation", "RelationSpecification", "relation_specification", "relationSpecification", "relations"); relation != nil {
				if fields, ok := relation["fields"].([]any); ok {
					for _, field := range fields {
						if m, ok := field.(map[string]any); ok {
							if name := strings.TrimSpace(graphStr(m["type"])); name != "" {
								predicates[name] = true
							}
						}
					}
				}
			}
		}
	}
	if len(types) == 0 && len(predicates) == 0 {
		return nil, nil
	}
	if len(types) == 0 {
		types = nil
	}
	if len(predicates) == 0 {
		predicates = nil
	}
	return types, predicates
}

func graphConfigSection(cfg map[string]any, keys ...string) map[string]any {
	if cfg == nil {
		return nil
	}
	for _, key := range keys {
		if section, ok := cfg[key].(map[string]any); ok {
			return section
		}
	}
	return nil
}

func graphTemplateIDs(row map[string]interface{}) []string {
	var out []string
	switch values := row["compilation_template_ids"].(type) {
	case []string:
		out = append(out, values...)
	case []interface{}:
		for _, value := range values {
			if s, ok := value.(string); ok && s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

func graphQualityRatios(r *GraphQualityReport) GraphQualityRatios {
	rows := r.TotalEntities + r.TotalRelations
	numbersGrounded := 1.0
	if r.NumbersTotal > 0 {
		numbersGrounded = float64(r.NumbersGrounded) / float64(r.NumbersTotal)
	}
	return GraphQualityRatios{
		EntityNameGrounded:   graphRatio(r.EntityNameGrounded, r.TotalEntities),
		EntityAliasGrounded:  graphRatio(r.EntityAliasGrounded, r.TotalEntities),
		RelationGrounded:     graphRatio(r.RelationGrounded, r.TotalRelations),
		RelationDescGrounded: graphRatio(r.RelationDescGrounded, r.TotalRelations),
		Verified:             graphRatio(r.VerifiedRows, rows),
		IsolatedEntities:     graphRatio(r.IsolatedEntities, r.TotalEntities),
		NumbersGrounded:      graphRoundRatio(numbersGrounded),
	}
}

func graphRatio(n, d int) float64 {
	if d <= 0 {
		return 0
	}
	return graphRoundRatio(float64(n) / float64(d))
}

func graphRoundRatio(v float64) float64 {
	return math.Round(v*10000) / 10000
}

func graphQualityGrade(r *GraphQualityReport) (string, string) {
	if r.TotalEntities+r.TotalRelations == 0 {
		return "empty", "没有图谱"
	}
	if r.ErrorCount > 0 {
		return "fail", "未通过"
	}
	if r.WarningCount > 0 {
		return "review", "需查看"
	}
	return "pass", "通过"
}
