package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// contract is openapi.yaml as a tree of maps with string keys.
type contract map[string]any

func loadContract(t *testing.T) contract {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "api", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	root, ok := parseYAML(string(raw)).(map[string]any)
	if !ok {
		t.Fatal("openapi.yaml was not understood")
	}
	return root
}

// at follows keys down the tree; nil when one is missing.
func at(v any, keys ...string) any {
	for _, k := range keys {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

// operation finds "METHOD /path" with the path relative to /api/v1, whatever
// the parameters are called.
func (c contract) operation(method, path string) any {
	want := pathParam.ReplaceAllString(path, "{}")
	paths, _ := c["paths"].(map[string]any)
	for name, item := range paths {
		if pathParam.ReplaceAllString(name, "{}") == want {
			return at(item, strings.ToLower(method))
		}
	}
	return nil
}

func TestContractDocumentsTooLargeBodies(t *testing.T) {
	doc := loadContract(t)
	for _, r := range bodyRoutes() {
		op := doc.operation(r.method, r.path)
		if op == nil {
			t.Error("not in the contract:", r.method, r.path)
			continue
		}
		if at(op, "responses", "413") == nil {
			t.Error("413 not documented:", r.method, r.path)
		}
	}
}

// With OPENAPI_DUMP set, the tree is written there to compare with another
// parser; the checks below always run.
func TestContractParser(t *testing.T) {
	doc := loadContract(t)
	if path := os.Getenv("OPENAPI_DUMP"); path != "" {
		raw, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	required, _ := at(map[string]any(doc), "components", "schemas", "TunnelView", "required").([]any)
	if len(required) != 18 || at(map[string]any(doc), "components", "schemas", "Me", "properties", "role", "$ref") != "#/components/schemas/Role" {
		t.Fatal("misread:", len(required))
	}
	if n := len(doc["paths"].(map[string]any)); n < 60 {
		t.Fatal("paths:", n)
	}
}
