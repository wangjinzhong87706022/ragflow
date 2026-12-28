package pipeline

import (
	"encoding/json"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// TestBuiltinParserTemplatesDeclareJSONFamily locks in the json file-family
// declaration on every built-in Parser component. Without it,
// apply-parser-config rejects .json documents with "could not resolve parser
// settings for file type json" even though the parser itself handles them.
func TestBuiltinParserTemplatesDeclareJSONFamily(t *testing.T) {
	entries, err := fs.ReadDir(builtinTemplateFS, "template")
	if err != nil {
		t.Fatalf("read embedded template dir: %v", err)
	}
	checked := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), builtinTemplatePrefix) || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		raw, err := fs.ReadFile(builtinTemplateFS, filepath.Join("template", entry.Name()))
		if err != nil {
			t.Fatalf("%s: read: %v", entry.Name(), err)
		}
		var wrapper struct {
			DSL struct {
				Components map[string]struct {
					Obj struct {
						Params map[string]any `json:"params"`
					} `json:"obj"`
				} `json:"components"`
			} `json:"dsl"`
		}
		if err := json.Unmarshal(raw, &wrapper); err != nil {
			t.Fatalf("%s: unmarshal: %v", entry.Name(), err)
		}
		for cpnID, comp := range wrapper.DSL.Components {
			if !strings.HasPrefix(cpnID, "Parser:") {
				continue
			}
			checked++
			if _, ok := comp.Obj.Params["json"]; !ok {
				t.Errorf("%s: Parser component %s does not declare the json family", entry.Name(), cpnID)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no built-in Parser components found")
	}
}
