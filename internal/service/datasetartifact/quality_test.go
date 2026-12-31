package datasetartifact

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"

	"gorm.io/gorm"
)

func qualityRow(id, kind, payload string) map[string]interface{} {
	return map[string]interface{}{
		"id":                  id,
		"type_kwd":            kind,
		"content_with_weight": payload,
	}
}

func qualityPayload(t *testing.T, m map[string]interface{}) string {
	t.Helper()
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return string(raw)
}

func evaluateQuality(rows []map[string]interface{}, chunkTexts map[string]string, types, predicates map[string]bool) *GraphQualityReport {
	report := &GraphQualityReport{Findings: []GraphQualityFinding{}, FailedChecks: []GraphQualityCheck{}, WarningChecks: []GraphQualityCheck{}}
	evaluateGraphQualityRows(report, rows, chunkTexts, types, predicates)
	return report
}

func TestEvaluateGraphQualityPass(t *testing.T) {
	rows := []map[string]interface{}{
		qualityRow("e1", "entity", qualityPayload(t, map[string]interface{}{
			"name": "桃曲坡水库", "type": "reservoir", "confidence": "verified", "source_chunk_ids": []string{"c1"},
		})),
		qualityRow("e2", "entity", qualityPayload(t, map[string]interface{}{
			"name": "渭河", "type": "river", "confidence": "verified", "source_chunk_ids": []string{"c1"},
		})),
		qualityRow("r1", "relation", qualityPayload(t, map[string]interface{}{
			"from": "桃曲坡水库", "to": "渭河", "type": "located_in", "confidence": "verified", "source_chunk_ids": []string{"c1"},
		})),
	}
	report := evaluateQuality(rows, map[string]string{"c1": "桃曲坡水库位于渭河干流上。"},
		map[string]bool{"reservoir": true, "river": true}, map[string]bool{"located_in": true})
	if report.Grade != "pass" || report.GradeLabel != "通过" || report.Conclusion != "通过" {
		t.Fatalf("grade = %q/%q/%q, want pass/通过/通过", report.Grade, report.GradeLabel, report.Conclusion)
	}
	if report.ErrorCount != 0 || report.WarningCount != 0 {
		t.Fatalf("errors/warnings = %d/%d, want 0/0; failed=%v warning=%v", report.ErrorCount, report.WarningCount, report.FailedChecks, report.WarningChecks)
	}
	if report.TotalEntities != 2 || report.TotalRelations != 1 || report.MissingConfidence != 0 {
		t.Fatalf("totals = %d/%d missing_confidence=%d", report.TotalEntities, report.TotalRelations, report.MissingConfidence)
	}
	if report.Ratios.EntityNameGrounded != 1 || report.Ratios.RelationGrounded != 1 || report.Ratios.Verified != 1 || report.Ratios.IsolatedEntities != 0 || report.Ratios.NumbersGrounded != 1 {
		t.Fatalf("ratios = %+v", report.Ratios)
	}
	if report.RelationGroundedCanonical != 1 || report.RelationGroundedAlias != 0 || report.RelationUngrounded != 0 {
		t.Fatalf("alias-aware counters = canonical %d / alias %d / ungrounded %d, want 1/0/0",
			report.RelationGroundedCanonical, report.RelationGroundedAlias, report.RelationUngrounded)
	}
}

func TestEvaluateGraphQualityEmpty(t *testing.T) {
	report := evaluateQuality(nil, nil, nil, nil)
	if report.Grade != "empty" || report.GradeLabel != "没有图谱" {
		t.Fatalf("grade = %q/%q, want empty/没有图谱", report.Grade, report.GradeLabel)
	}
}

func TestEvaluateGraphQualityFindingCapAndGradeFail(t *testing.T) {
	rows := make([]map[string]interface{}, 0, 10)
	for i := 0; i < 10; i++ {
		rows = append(rows, qualityRow(fmt.Sprintf("e%02d", i), "entity", qualityPayload(t, map[string]interface{}{
			"name": fmt.Sprintf("不存在实体%d", i), "type": "reservoir", "confidence": "verified", "source_chunk_ids": []string{"c1"},
		})))
	}
	report := evaluateQuality(rows, map[string]string{"c1": "原文没有这些名称"}, map[string]bool{"reservoir": true}, nil)
	if report.Grade != "fail" || report.GradeLabel != "未通过" {
		t.Fatalf("grade = %q/%q, want fail/未通过", report.Grade, report.GradeLabel)
	}
	if report.EntityNamesMissing != 10 || report.EntityNameGrounded != 0 {
		t.Fatalf("missing/grounded = %d/%d, want 10/0", report.EntityNamesMissing, report.EntityNameGrounded)
	}
	var check *GraphQualityCheck
	for i := range report.FailedChecks {
		if report.FailedChecks[i].Kind == "entity_name_not_grounded" {
			check = &report.FailedChecks[i]
		}
	}
	if check == nil {
		t.Fatalf("missing entity_name_not_grounded check: %+v", report.FailedChecks)
	}
	if check.Count != 10 {
		t.Fatalf("check count = %d, want full count 10", check.Count)
	}
	if len(check.Findings) != graphFindingLimit {
		t.Fatalf("findings len = %d, want cap %d", len(check.Findings), graphFindingLimit)
	}
}

func TestEvaluateGraphQualityReviewWarnings(t *testing.T) {
	rows := []map[string]interface{}{
		qualityRow("e1", "entity", qualityPayload(t, map[string]interface{}{
			"name": "桃曲坡水库", "type": "other", "confidence": "grounded", "source_chunk_ids": []string{"c1"},
		})),
	}
	report := evaluateQuality(rows, map[string]string{"c1": "桃曲坡水库位于渭河干流上。"}, map[string]bool{"reservoir": true}, nil)
	if report.Grade != "review" || report.GradeLabel != "需查看" {
		t.Fatalf("grade = %q/%q, want review/需查看", report.Grade, report.GradeLabel)
	}
	if report.ErrorCount != 0 || report.WarningCount < 3 {
		t.Fatalf("errors/warnings = %d/%d, want 0 and >=3", report.ErrorCount, report.WarningCount)
	}
	found := map[string]bool{}
	for _, check := range report.WarningChecks {
		found[check.Kind] = true
	}
	for _, kind := range []string{"grounded", "isolated_entity", "other_type"} {
		if !found[kind] {
			t.Fatalf("missing warning check %q in %+v", kind, report.WarningChecks)
		}
	}
}

func TestEvaluateGraphQualityNumberNormalization(t *testing.T) {
	rows := []map[string]interface{}{
		qualityRow("e1", "entity", qualityPayload(t, map[string]interface{}{
			"name": "桃曲坡水库", "type": "reservoir", "confidence": "verified",
			"description": "总库容786.80万立方米，坝高99米。", "source_chunk_ids": []string{"c1"},
		})),
	}
	report := evaluateQuality(rows, map[string]string{"c1": "桃曲坡水库总库容786.8万立方米，坝高50米。"},
		map[string]bool{"reservoir": true}, nil)
	if report.NumbersTotal != 2 || report.NumbersGrounded != 1 || report.NumbersAbsent != 1 {
		t.Fatalf("numbers total/grounded/absent = %d/%d/%d, want 2/1/1", report.NumbersTotal, report.NumbersGrounded, report.NumbersAbsent)
	}
	if report.Grade != "review" {
		t.Fatalf("grade = %q, want review (number absence is only a warning)", report.Grade)
	}
}

func TestEvaluateGraphQualityShortNameInsideLongerEntityIsNotEvidence(t *testing.T) {
	rows := []map[string]interface{}{
		qualityRow("e1", "entity", qualityPayload(t, map[string]interface{}{
			"name": "渭河", "type": "river", "confidence": "verified", "source_chunk_ids": []string{"c1"},
		})),
		qualityRow("e2", "entity", qualityPayload(t, map[string]interface{}{
			"name": "渭河流域", "type": "region", "confidence": "verified", "source_chunk_ids": []string{"c1"},
		})),
		qualityRow("r1", "relation", qualityPayload(t, map[string]interface{}{
			"from": "渭河", "to": "渭河流域", "type": "part_of", "confidence": "verified", "source_chunk_ids": []string{"c1"},
		})),
	}
	report := evaluateQuality(rows, map[string]string{"c1": "渭河流域覆盖多个地市。"},
		map[string]bool{"river": true, "region": true}, map[string]bool{"part_of": true})
	if report.RelationGrounded != 0 || report.RelationsUngrounded != 1 {
		t.Fatalf("relation grounded/ungrounded = %d/%d, want 0/1", report.RelationGrounded, report.RelationsUngrounded)
	}
	if report.Grade != "fail" || report.ErrorCount == 0 {
		t.Fatalf("grade/errors = %q/%d, want fail with error", report.Grade, report.ErrorCount)
	}
}

func TestEvaluateGraphQualityLevelAliasConflict(t *testing.T) {
	rows := []map[string]interface{}{
		qualityRow("e1", "entity", qualityPayload(t, map[string]interface{}{
			"name": "一级", "type": "response_level", "aliases": []string{"Ⅰ级"}, "confidence": "verified", "source_chunk_ids": []string{"c1"},
		})),
		qualityRow("e2", "entity", qualityPayload(t, map[string]interface{}{
			"name": "二级", "type": "response_stage", "aliases": []string{"Ⅰ级"}, "confidence": "verified", "source_chunk_ids": []string{"c1"},
		})),
	}
	report := evaluateQuality(rows, map[string]string{"c1": "一级和二级响应。"},
		map[string]bool{"response_level": true, "response_stage": true}, nil)
	if report.LevelAliasConflicts != 1 {
		t.Fatalf("level alias conflicts = %d, want 1", report.LevelAliasConflicts)
	}
	if report.Grade != "fail" || report.ErrorCount == 0 {
		t.Fatalf("grade/errors = %q/%d, want fail", report.Grade, report.ErrorCount)
	}
}

func TestEvaluateGraphQualityDuplicateSameTypeButDifferentTypeAllowed(t *testing.T) {
	rows := []map[string]interface{}{
		qualityRow("e1", "entity", qualityPayload(t, map[string]interface{}{
			"name": "桃曲坡水库", "type": "reservoir", "confidence": "verified", "source_chunk_ids": []string{"c1"},
		})),
		qualityRow("e2", "entity", qualityPayload(t, map[string]interface{}{
			"name": "桃曲坡水库", "type": "reservoir", "confidence": "verified", "source_chunk_ids": []string{"c1"},
		})),
		qualityRow("e3", "entity", qualityPayload(t, map[string]interface{}{
			"name": "桃曲坡水库", "type": "facility", "confidence": "verified", "source_chunk_ids": []string{"c1"},
		})),
	}
	report := evaluateQuality(rows, map[string]string{"c1": "桃曲坡水库。"},
		map[string]bool{"reservoir": true, "facility": true}, nil)
	if report.DuplicateNames != 1 {
		t.Fatalf("duplicate names = %d, want 1 (same name different type is not a duplicate)", report.DuplicateNames)
	}
}

func TestEvaluateGraphQualityAliasGrounded(t *testing.T) {
	rows := []map[string]interface{}{
		qualityRow("e1", "entity", qualityPayload(t, map[string]interface{}{
			"name": "灌溉调度", "type": "dispatch", "confidence": "verified",
			"aliases": []string{"灌溉", "调度"}, "source_chunk_ids": []string{"c1"},
		})),
		qualityRow("e2", "entity", qualityPayload(t, map[string]interface{}{
			"name": "桃曲坡水库", "type": "reservoir", "confidence": "verified",
			"source_chunk_ids": []string{"c1"},
		})),
		qualityRow("e3", "entity", qualityPayload(t, map[string]interface{}{
			"name": "不存在实体", "type": "constraint", "confidence": "verified",
			"source_chunk_ids": []string{"c1"},
		})),
	}
	report := evaluateQuality(rows, map[string]string{"c1": "桃曲坡水库负责灌溉和调度。"},
		map[string]bool{"dispatch": true, "reservoir": true, "constraint": true}, nil)
	if report.EntityNameGrounded != 1 || report.EntityAliasGrounded != 1 || report.EntityNamesMissing != 1 {
		t.Fatalf("grounded/alias/missing = %d/%d/%d, want 1/1/1",
			report.EntityNameGrounded, report.EntityAliasGrounded, report.EntityNamesMissing)
	}
	if report.Ratios.EntityAliasGrounded != graphRoundRatio(1.0/3.0) {
		t.Fatalf("ratio entity_alias_grounded = %v, want %v", report.Ratios.EntityAliasGrounded, graphRoundRatio(1.0/3.0))
	}
	for _, check := range report.FailedChecks {
		if check.Kind != "entity_name_not_grounded" {
			continue
		}
		for _, finding := range check.Findings {
			if finding.Entity == "灌溉调度" {
				t.Fatalf("alias-grounded entity should not be reported missing: %+v", finding)
			}
		}
	}
}

func TestEvaluateGraphQualityRelationDescriptionGrounding(t *testing.T) {
	rows := []map[string]interface{}{
		qualityRow("e1", "entity", qualityPayload(t, map[string]interface{}{
			"name": "桃曲坡水库", "type": "reservoir", "confidence": "verified", "source_chunk_ids": []string{"c1"},
		})),
		qualityRow("e2", "entity", qualityPayload(t, map[string]interface{}{
			"name": "渭河", "type": "river", "confidence": "verified", "source_chunk_ids": []string{"c1"},
		})),
		qualityRow("r1", "relation", qualityPayload(t, map[string]interface{}{
			"from": "桃曲坡水库", "to": "渭河", "type": "located_in", "confidence": "verified",
			"description": "桃曲坡水库位于渭河干流上。", "source_chunk_ids": []string{"c1"},
		})),
		qualityRow("r2", "relation", qualityPayload(t, map[string]interface{}{
			"from": "桃曲坡水库", "to": "渭河", "type": "located_in", "confidence": "verified",
			"description": "桃曲坡水库总库容999万立方米。", "source_chunk_ids": []string{"c1"},
		})),
		qualityRow("r3", "relation", qualityPayload(t, map[string]interface{}{
			"from": "桃曲坡水库", "to": "渭河", "type": "located_in", "confidence": "verified",
			"source_chunk_ids": []string{"c1"},
		})),
	}
	report := evaluateQuality(rows, map[string]string{"c1": "桃曲坡水库位于渭河干流上，总库容786.8万立方米。"},
		map[string]bool{"reservoir": true, "river": true}, map[string]bool{"located_in": true})
	if report.RelationDescTotal != 3 || report.RelationDescGrounded != 1 || report.RelationDescNotGrounded != 1 || report.RelationDescEmpty != 1 {
		t.Fatalf("relation desc total/grounded/not_grounded/empty = %d/%d/%d/%d, want 3/1/1/1",
			report.RelationDescTotal, report.RelationDescGrounded, report.RelationDescNotGrounded, report.RelationDescEmpty)
	}
	if report.Ratios.RelationDescGrounded != graphRoundRatio(1.0/3.0) {
		t.Fatalf("ratio relation_desc_grounded = %v, want %v", report.Ratios.RelationDescGrounded, graphRoundRatio(1.0/3.0))
	}
	if report.NumbersAbsent != 1 {
		t.Fatalf("numbers absent = %d, want 1 (999 is unsupported)", report.NumbersAbsent)
	}
}

func TestEvaluateGraphQualityScopeIsolation(t *testing.T) {
	withScope := func(row map[string]interface{}, scope, docID string) map[string]interface{} {
		row["scope_kwd"] = scope
		if docID != "" {
			row["doc_id"] = docID
		}
		return row
	}
	entity := func(name, chunk string) map[string]interface{} {
		return qualityRow("e-"+name, "entity", qualityPayload(t, map[string]interface{}{
			"name": name, "type": "reservoir", "confidence": "verified", "source_chunk_ids": []string{chunk},
		}))
	}
	rows := []map[string]interface{}{
		withScope(entity("甲水库", "c1"), "doc", "d1"),
		withScope(entity("乙水库", "c2"), "doc", "d2"),
		withScope(entity("丙水库", "c3"), "dataset", ""),
	}
	chunkTexts := map[string]string{"c1": "甲水库", "c2": "乙水库", "c3": "丙水库"}

	docReport := &GraphQualityReport{Scope: "doc", DocumentID: "d1", Findings: []GraphQualityFinding{}, FailedChecks: []GraphQualityCheck{}, WarningChecks: []GraphQualityCheck{}}
	evaluateGraphQualityRows(docReport, rows, chunkTexts, map[string]bool{"reservoir": true}, nil)
	if docReport.TotalEntities != 1 || docReport.ScopeMismatchedRows != 2 {
		t.Fatalf("doc total/mismatched = %d/%d, want 1/2", docReport.TotalEntities, docReport.ScopeMismatchedRows)
	}

	datasetReport := &GraphQualityReport{Scope: "dataset", Findings: []GraphQualityFinding{}, FailedChecks: []GraphQualityCheck{}, WarningChecks: []GraphQualityCheck{}}
	evaluateGraphQualityRows(datasetReport, rows, chunkTexts, map[string]bool{"reservoir": true}, nil)
	if datasetReport.TotalEntities != 1 || datasetReport.ScopeMismatchedRows != 2 {
		t.Fatalf("dataset total/mismatched = %d/%d, want 1/2", datasetReport.TotalEntities, datasetReport.ScopeMismatchedRows)
	}
}

func TestEvaluateGraphQualityRelationEvidenceLevels(t *testing.T) {
	entity := func(id, name string) map[string]interface{} {
		return qualityRow(id, "entity", qualityPayload(t, map[string]interface{}{
			"name": name, "type": "reservoir", "confidence": "verified", "source_chunk_ids": []string{"c0"},
		}))
	}
	relation := func(id, from, to, desc string, chunks ...string) map[string]interface{} {
		payload := map[string]interface{}{
			"from": from, "to": to, "type": "located_in", "confidence": "verified",
			"source_chunk_ids": chunks,
		}
		if desc != "" {
			payload["description"] = desc
		}
		return qualityRow(id, "relation", qualityPayload(t, payload))
	}
	rows := []map[string]interface{}{
		entity("e1", "桃曲坡水库"),
		entity("e2", "渭河"),
		entity("e3", "渭 河"),
		entity("e4", "马栏站"),
		relation("r0", "桃曲坡水库", "渭河", "桃曲坡水库位于渭河干流上。", "c0"),
		relation("r1", "桃曲坡水库", "渭河", "桃曲坡水库 位于 渭河干流上。", "c0"),
		relation("r2", "桃曲坡水库", "渭河", "", "c1"),
		relation("r3", "桃曲坡水库", "渭河", "", "c2"),
		relation("r4", "桃曲坡水库", "渭 河", "", "c3"),
		relation("r5", "桃曲坡水库", "马栏站", "", "c4"),
		relation("r6", "桃曲坡水库", "渭河", "", "missing"),
	}
	chunks := map[string]string{
		"c0":      "桃曲坡水库位于渭河干流上。",
		"c1":      "桃曲坡水库位于渭河干流上。另一句。",
		"c2":      "桃曲坡水库在这里。渭河在那里。",
		"c3":      "桃曲坡水库位于渭河干流上。",
		"c4":      "这里只有桃曲坡水库。",
		"missing": "",
	}
	report := evaluateQuality(rows, chunks,
		map[string]bool{"reservoir": true}, map[string]bool{"located_in": true})
	got := report.RelationEvidence
	if got.L0DescriptionExact != 1 || got.L1DescriptionNormalized != 1 || got.L2EndpointsSameSentence != 1 ||
		got.L3EndpointsSameChunk != 1 || got.L4aEndpointsNormalized != 1 || got.L4bRecordOnly != 1 || got.None != 1 {
		t.Fatalf("relation evidence levels = %+v, want one at each level", got)
	}
	if total := got.L0DescriptionExact + got.L1DescriptionNormalized + got.L2EndpointsSameSentence +
		got.L3EndpointsSameChunk + got.L4aEndpointsNormalized + got.L4bRecordOnly + got.None; total != 7 {
		t.Fatalf("relation evidence total = %d, want 7", total)
	}
}

func TestGraphAllowedVocabularyPascalCaseTemplateKeys(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	cfg := map[string]any{
		"EntitySpecification":   map[string]any{"fields": []any{map[string]any{"type": "reservoir"}}},
		"RelationSpecification": map[string]any{"fields": []any{map[string]any{"type": "located_in"}}},
	}
	kccommon.SetTemplateResolver(func(context.Context, *gorm.DB, string, string) (kccommon.TemplateInfo, error) {
		return kccommon.TemplateInfo{ID: "t1", Kind: "knowledge_graph", Config: cfg}, nil
	})
	t.Cleanup(func() { kccommon.SetTemplateResolver(nil) })

	rows := map[string]map[string]interface{}{
		"r1": {"compilation_template_ids": []string{"t1"}},
	}
	types, predicates := graphAllowedVocabulary(context.Background(), "tenant-1", rows)
	if !types["reservoir"] {
		t.Fatalf("allowed types = %v, want reservoir from EntitySpecification", types)
	}
	if !predicates["located_in"] {
		t.Fatalf("allowed predicates = %v, want located_in from RelationSpecification", predicates)
	}
}

func TestEvaluateGraphQualityAliasAwareRelationCounters(t *testing.T) {
	rows := []map[string]interface{}{
		qualityRow("e1", "entity", qualityPayload(t, map[string]interface{}{
			"name": "灌溉调度", "type": "dispatch", "confidence": "verified",
			"aliases": []string{"灌溉"}, "source_chunk_ids": []string{"c1"},
		})),
		qualityRow("e2", "entity", qualityPayload(t, map[string]interface{}{
			"name": "桃曲坡水库", "type": "reservoir", "confidence": "verified",
			"source_chunk_ids": []string{"c1"},
		})),
		qualityRow("e3", "entity", qualityPayload(t, map[string]interface{}{
			"name": "渭河流域", "type": "region", "confidence": "verified",
			"source_chunk_ids": []string{"c1"},
		})),
		qualityRow("r1", "relation", qualityPayload(t, map[string]interface{}{
			"from": "灌溉调度", "to": "桃曲坡水库", "type": "applies_to", "confidence": "verified",
			"source_chunk_ids": []string{"c1"},
		})),
		qualityRow("r2", "relation", qualityPayload(t, map[string]interface{}{
			"from": "灌溉调度", "to": "桃曲坡水库", "type": "applies_to", "confidence": "verified",
			"source_chunk_ids": []string{"c2"},
		})),
	}
	report := evaluateQuality(rows, map[string]string{
		"c1": "桃曲坡水库负责灌溉。",
		"c2": "桃曲坡水库位于渭河流域。",
	}, map[string]bool{"dispatch": true, "reservoir": true, "region": true}, map[string]bool{"applies_to": true})
	if report.RelationGrounded != 0 || report.RelationsUngrounded != 2 {
		t.Fatalf("strict grounded/ungrounded = %d/%d, want 0/2", report.RelationGrounded, report.RelationsUngrounded)
	}
	if report.RelationGroundedCanonical != 0 || report.RelationGroundedAlias != 1 || report.RelationUngrounded != 1 {
		t.Fatalf("alias-aware counters = canonical %d / alias %d / ungrounded %d, want 0/1/1",
			report.RelationGroundedCanonical, report.RelationGroundedAlias, report.RelationUngrounded)
	}
	if report.Grade != "fail" {
		t.Fatalf("grade = %q, want fail: alias-aware counters must not relax the strict grade", report.Grade)
	}
}

func TestEvaluateGraphQualityMaskedPhonesExcludedFromNumbers(t *testing.T) {
	rows := []map[string]interface{}{
		qualityRow("e1", "entity", qualityPayload(t, map[string]interface{}{
			"name": "值班室", "type": "organization", "confidence": "verified",
			"description":      "值班电话：138****5678，传真0919-***4567，库容786.8万立方米。",
			"source_chunk_ids": []string{"c1"},
		})),
	}
	report := evaluateQuality(rows, map[string]string{
		"c1": "值班室值班电话13812345678，传真09195324567，库容786.8万立方米。",
	}, map[string]bool{"organization": true}, nil)
	if report.NumbersTotal != 1 || report.NumbersGrounded != 1 || report.NumbersAbsent != 0 {
		t.Fatalf("numbers total/grounded/absent = %d/%d/%d, want 1/1/0",
			report.NumbersTotal, report.NumbersGrounded, report.NumbersAbsent)
	}
	for _, check := range report.WarningChecks {
		if check.Kind == "number_absent" {
			t.Fatalf("masked phones must not produce number_absent: %+v", check.Findings)
		}
	}
}

func TestEvaluateGraphQualityMaskedPhoneDescriptionGrounding(t *testing.T) {
	rows := []map[string]interface{}{
		qualityRow("e1", "entity", qualityPayload(t, map[string]interface{}{
			"name": "桃曲坡水库", "type": "reservoir", "confidence": "verified", "source_chunk_ids": []string{"c1"},
		})),
		qualityRow("e2", "entity", qualityPayload(t, map[string]interface{}{
			"name": "值班室", "type": "organization", "confidence": "verified", "source_chunk_ids": []string{"c1"},
		})),
		qualityRow("r1", "relation", qualityPayload(t, map[string]interface{}{
			"from": "桃曲坡水库", "to": "值班室", "type": "has", "confidence": "verified",
			"description":      "桃曲坡水库值班室值班电话138****5678。",
			"source_chunk_ids": []string{"c1"},
		})),
	}
	report := evaluateQuality(rows, map[string]string{
		"c1": "桃曲坡水库值班室值班电话13812345678。",
	}, map[string]bool{"reservoir": true, "organization": true}, map[string]bool{"has": true})
	if report.RelationDescGrounded != 1 || report.RelationDescNotGrounded != 0 {
		t.Fatalf("relation desc grounded/not_grounded = %d/%d, want 1/0",
			report.RelationDescGrounded, report.RelationDescNotGrounded)
	}
	if report.NumbersAbsent != 0 {
		t.Fatalf("numbers absent = %d, want 0", report.NumbersAbsent)
	}
}

func TestEvaluateGraphQualityEntityNameGroundingIgnoresPunctuation(t *testing.T) {
	rows := []map[string]interface{}{
		qualityRow("e1", "entity", qualityPayload(t, map[string]interface{}{
			"name": "库水位达到790.5米且仍有上涨趋势", "type": "constraint",
			"confidence": "verified", "source_chunk_ids": []string{"c1"},
		})),
	}
	report := evaluateQuality(rows, map[string]string{
		"c1": "库水位达到790.5米，且仍有上涨趋势时应加强巡查。",
	}, map[string]bool{"constraint": true}, nil)
	if report.EntityNamesMissing != 0 || report.EntityNameGrounded != 1 {
		t.Fatalf("missing/grounded = %d/%d, want 0/1; failed=%v", report.EntityNamesMissing, report.EntityNameGrounded, report.FailedChecks)
	}
}
