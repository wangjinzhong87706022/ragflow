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
