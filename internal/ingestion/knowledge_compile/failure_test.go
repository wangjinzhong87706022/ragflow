package knowledge_compile

import (
	"errors"
	"strings"
	"testing"
)

func TestFormatCompilationFailureIncludesReasonAndCounts(t *testing.T) {
	entries := []BacklogEntry{
		{DocID: "doc-b", Variants: []string{"structure"}},
		{DocID: "doc-a", Variants: []string{"structure"}},
		{DocID: "doc-b", Variants: []string{"mindmap"}},
	}
	got := formatCompilationFailure(entries, errors.New("merge failed: boom"))
	for _, want := range []string{
		"2 document(s), 3 queue entry/entries",
		"[variants: mindmap, structure]",
		"[docs: doc-a, doc-b]",
		"merge failed: boom",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("failure %q does not contain %q", got, want)
		}
	}
}

func TestFormatCompilationFailureTruncatesLongDocumentLists(t *testing.T) {
	entries := make([]BacklogEntry, 0, 25)
	for i := 0; i < 25; i++ {
		entries = append(entries, BacklogEntry{DocID: "doc-" + string(rune('a'+i))})
	}
	got := formatCompilationFailure(entries, errors.New("boom"))
	if !strings.Contains(got, "25 document(s), 25 queue entry/entries") {
		t.Fatalf("failure %q missing full document count", got)
	}
	if !strings.Contains(got, "... 5 more") {
		t.Fatalf("failure %q missing omitted document count", got)
	}
}
