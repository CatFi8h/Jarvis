package api

// A small JSON Schema checker for the subset api/openapi.yaml uses ($ref,
// type incl. ["x","null"], properties, required, items, enum,
// additionalProperties). The spec is JSON-compatible YAML, so the standard
// library loads it. Every response in the API tests goes through
// validateResponse.

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
)

var (
	specOnce sync.Once
	spec     map[string]any
	specErr  error
)

func loadSpec(t *testing.T) map[string]any {
	t.Helper()
	specOnce.Do(func() {
		raw, err := os.ReadFile("../../api/openapi.yaml")
		if err != nil {
			specErr = err
			return
		}
		specErr = json.Unmarshal(raw, &spec)
	})
	if specErr != nil {
		t.Fatalf("load openapi.yaml: %v", specErr)
	}
	return spec
}

func obj(v any) map[string]any { m, _ := v.(map[string]any); return m }

// operation finds the spec operation for method + concrete path (under /api/v1).
func operation(t *testing.T, method, path string) (map[string]any, string) {
	t.Helper()
	paths := obj(loadSpec(t)["paths"])
	keys := make([]string, 0, len(paths))
	for k := range paths {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	rel := strings.TrimPrefix(strings.SplitN(path, "?", 2)[0], "/api/v1")
	for _, tmpl := range keys {
		if matchTemplate(tmpl, rel) {
			if op := obj(obj(paths[tmpl])[strings.ToLower(method)]); op != nil {
				return op, tmpl
			}
		}
	}
	return nil, ""
}

func matchTemplate(tmpl, path string) bool {
	a, b := strings.Split(tmpl, "/"), strings.Split(path, "/")
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if strings.HasPrefix(a[i], "{") {
			if b[i] == "" {
				return false
			}
			continue
		}
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func resolve(s map[string]any) map[string]any {
	for {
		ref, ok := s["$ref"].(string)
		if !ok {
			return s
		}
		cur := any(spec)
		for _, part := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
			cur = obj(cur)[part]
		}
		s = obj(cur)
	}
}

// validateResponse checks body against the spec for method/path/status.
func validateResponse(t *testing.T, method, path string, status int, body []byte) {
	t.Helper()
	op, tmpl := operation(t, method, path)
	if op == nil {
		t.Fatalf("%s %s: not in openapi.yaml", method, path)
	}
	resp := obj(obj(op["responses"])[strconv.Itoa(status)])
	if resp == nil {
		t.Fatalf("%s %s: status %d not documented (body %s)", method, tmpl, status, body)
	}
	resp = resolve(resp)
	schema := resolve(obj(obj(obj(resp["content"])["application/json"])["schema"]))
	if schema == nil {
		if len(strings.TrimSpace(string(body))) != 0 {
			t.Fatalf("%s %s %d: documented without body, got %s", method, tmpl, status, body)
		}
		return
	}
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("%s %s %d: not JSON: %s", method, tmpl, status, body)
	}
	if errs := check(schema, v, "$"); len(errs) > 0 {
		t.Fatalf("%s %s %d: response violates the schema:\n  %s\nbody: %s", method, tmpl, status, strings.Join(errs, "\n  "), body)
	}
}

func typeOf(v any) string {
	switch x := v.(type) {
	case nil:
		return "null"
	case bool:
		return "boolean"
	case string:
		return "string"
	case float64:
		if x == float64(int64(x)) {
			return "integer"
		}
		return "number"
	case []any:
		return "array"
	case map[string]any:
		return "object"
	}
	return "unknown"
}

func check(s map[string]any, v any, at string) []string {
	s = resolve(s)
	var errs []string
	if t, ok := s["type"]; ok {
		var allowed []string
		switch x := t.(type) {
		case string:
			allowed = []string{x}
		case []any:
			for _, e := range x {
				allowed = append(allowed, e.(string))
			}
		}
		got, okType := typeOf(v), false
		for _, a := range allowed {
			if a == got || (a == "number" && got == "integer") {
				okType = true
			}
		}
		if !okType {
			return []string{fmt.Sprintf("%s: type %s, want %v", at, got, allowed)}
		}
	}
	if enum, ok := s["enum"].([]any); ok && v != nil {
		found := false
		for _, e := range enum {
			if e == v {
				found = true
			}
		}
		if !found {
			errs = append(errs, fmt.Sprintf("%s: %v not in enum %v", at, v, enum))
		}
	}
	switch x := v.(type) {
	case map[string]any:
		props := obj(s["properties"])
		for _, r := range asList(s["required"]) {
			if _, ok := x[r]; !ok {
				errs = append(errs, fmt.Sprintf("%s: missing required %q", at, r))
			}
		}
		for k, val := range x {
			if ps := obj(props[k]); ps != nil {
				errs = append(errs, check(ps, val, at+"."+k)...)
				continue
			}
			switch ap := s["additionalProperties"].(type) {
			case bool:
				if !ap {
					errs = append(errs, fmt.Sprintf("%s: unexpected property %q", at, k))
				}
			case map[string]any:
				errs = append(errs, check(ap, val, at+"."+k)...)
			default:
				if props != nil { // closed by default here: catches undocumented fields
					errs = append(errs, fmt.Sprintf("%s: undocumented property %q", at, k))
				}
			}
		}
	case []any:
		if items := obj(s["items"]); items != nil {
			for i, e := range x {
				errs = append(errs, check(items, e, fmt.Sprintf("%s[%d]", at, i))...)
			}
		}
	}
	return errs
}

func asList(v any) []string {
	l, _ := v.([]any)
	out := make([]string, 0, len(l))
	for _, e := range l {
		out = append(out, e.(string))
	}
	return out
}

func TestSchemaCheckerRejects(t *testing.T) {
	loadSpec(t)
	watch := map[string]any{"$ref": "#/components/schemas/Watch"}
	good := map[string]any{"id": 1.0, "provider": "gr", "status": "active", "muted": false, "available": true,
		"last_result": "x", "label": "#1", "created_at": "2027-01-01T00:00:00Z", "params": map[string]any{}, "last_alert_at": nil}
	if errs := check(watch, good, "$"); len(errs) != 0 {
		t.Fatalf("valid watch rejected: %v", errs)
	}
	bad := map[string]any{}
	for k, v := range good {
		bad[k] = v
	}
	bad["status"] = "zombie"
	bad["muted"] = "no"
	bad["secret"] = 1
	delete(bad, "label")
	errs := check(watch, bad, "$")
	if len(errs) < 4 {
		t.Fatalf("expected enum, type, extra-field and required errors, got %v", errs)
	}
}
