package api

import (
	"strings"
	"testing"
)

// TestOpenAPIDocument checks that the document parses, every $ref resolves and every
// registered endpoint is described.
func TestOpenAPIDocument(t *testing.T) {
	doc, err := openapiDoc()
	if err != nil {
		t.Fatal(err)
	}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			if ref, ok := x["$ref"].(string); ok {
				var cur any = doc
				for _, part := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
					m, _ := cur.(map[string]any)
					cur = m[part]
				}
				if cur == nil {
					t.Errorf("unresolved $ref %s", ref)
				}
			}
			for _, e := range x {
				walk(e)
			}
		case []any:
			for _, e := range x {
				walk(e)
			}
		}
	}
	walk(doc)

	srv := &Server{}
	srv.Handler()
	paths := doc["paths"].(map[string]any)
	for _, pattern := range srv.routes {
		method, path, _ := strings.Cut(pattern, " ")
		if path == "/setup" || path == "/setup/status" || strings.HasPrefix(path, "/auth/") && path != "/auth/me" {
			continue // UI-only endpoints
		}
		item, _ := paths[path].(map[string]any)
		if item[strings.ToLower(method)] == nil {
			t.Errorf("%s is not described in openapi.yaml", pattern)
		}
	}
}
