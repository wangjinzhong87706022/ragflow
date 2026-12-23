package structure

import (
	"errors"
	"strings"
	"testing"
)

func TestSummarizeBatchFailuresCountsFailedBatchesAndChunks(t *testing.T) {
	root := errors.New("llm timeout")
	summary := summarizeBatchFailures(
		[]error{root, nil, errors.New("bad json")},
		[][]string{{"c1", "c2"}, nil, {"c2", "c3"}},
		3,
		5,
	)
	if summary == nil {
		t.Fatal("expected a summary error")
	}
	got := summary.Error()
	for _, want := range []string{
		"2/3 extraction batch(es) failed",
		"3/5 chunk(s) not compiled",
		"c1, c2, c3",
		"llm timeout",
		"bad json",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("summary %q does not contain %q", got, want)
		}
	}
	if !errors.Is(summary, root) {
		t.Fatalf("summary does not wrap the original batch error: %v", summary)
	}
}

func TestSummarizeBatchFailuresIgnoresSuccessfulEmptyBatches(t *testing.T) {
	if got := summarizeBatchFailures([]error{nil, nil}, [][]string{nil, nil}, 2, 4); got != nil {
		t.Fatalf("successful batches must not be reported as failures: %v", got)
	}
}
