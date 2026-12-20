package apierr

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"connectrpc.com/connect/v2"
)

func TestDocumentedStatusesMatchTheCodesWeSend(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "docs", "http-statuses.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Statuses []struct {
			Code string `json:"code"`
		} `json:"statuses"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	documented := map[string]bool{}
	for _, s := range doc.Statuses {
		if s.Code != "" {
			documented[s.Code] = true
		}
	}
	sent := map[string]bool{connect.CodeInternal.String(): true}
	for _, k := range kinds {
		sent[k.code.String()] = true
	}
	for code := range fallbacks {
		sent[code.String()] = true
	}
	if missing, extra := diff(sent, documented), diff(documented, sent); len(missing) > 0 || len(extra) > 0 {
		t.Fatalf("docs/http-statuses.json is out of date: add %v, remove %v", missing, extra)
	}
}

func diff(a, b map[string]bool) []string {
	var out []string
	for k := range a {
		if !b[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}
