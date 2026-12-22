package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// Public PRs have a reduced catalog. Check the references inside the
// published schema even when the full option lists cannot be regenerated.
func TestConfigSchema(t *testing.T) {
	raw, err := os.ReadFile("config.schema.json")
	must(t, err)
	var root map[string]any
	must(t, json.Unmarshal(raw, &root))
	definitions := root["definitions"].(map[string]any)
	var walk func(any)
	walk = func(node any) {
		switch x := node.(type) {
		case map[string]any:
			if ref, ok := x["$ref"].(string); ok {
				name, local := strings.CutPrefix(ref, "#/definitions/")
				if !local || definitions[name] == nil {
					t.Errorf("unresolved schema reference %q", ref)
				}
			}
			for _, v := range x {
				walk(v)
			}
		case []any:
			for _, v := range x {
				walk(v)
			}
		}
	}
	walk(root)
	props := root["properties"].(map[string]any)
	for _, key := range []string{"search", "filters", "preferences", "notify_on_first_scan", "initial_scan"} {
		if props[key] == nil {
			t.Errorf("missing YAML key %s", key)
		}
	}
	for _, key := range []string{"plans", "raw", "rulestext", "zone", "timer"} {
		if props[key] != nil {
			t.Errorf("unexpected runtime field %s", key)
		}
	}
}
