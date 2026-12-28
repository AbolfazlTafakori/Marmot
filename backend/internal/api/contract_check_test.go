package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Every fixture serves through contractCheck, so each API reply any test
// receives is compared with openapi.yaml: the status must be listed for the
// operation, and the body must have the documented shape, with no field the
// schema does not name and no null in place of a list or object.

var sharedContract = sync.OnceValues(func() (contract, error) {
	raw, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		return nil, err
	}
	root, ok := parseYAML(string(raw)).(map[string]any)
	if !ok {
		return nil, fmt.Errorf("openapi.yaml was not understood")
	}
	return root, nil
})

type replyRecorder struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (r *replyRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *replyRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	r.body.Write(b)
	return r.ResponseWriter.Write(b)
}

func (r *replyRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func contractCheck(t *testing.T, next http.Handler) http.Handler {
	t.Helper()
	doc, err := sharedContract()
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	found := map[string]bool{}
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		for _, problem := range slices.Sorted(maps.Keys(found)) {
			t.Error("contract:", problem)
		}
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path := r.Method, r.URL.Path
		_, rest, ok := strings.Cut(path, "/api/v1/")
		if !ok || method == http.MethodHead || r.Header.Get("Upgrade") != "" {
			next.ServeHTTP(w, r)
			return
		}
		rec := &replyRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		problems := doc.checkReply(method, "/"+rest, rec.status, rec.Header().Get("Content-Type"), rec.body.Bytes())
		mu.Lock()
		defer mu.Unlock()
		for _, p := range problems {
			found[p] = true
		}
	})
}

// template is the documented path that a request path belongs to; a literal
// segment wins over a parameter.
func (c contract) template(method, path string) (string, any) {
	paths, _ := c["paths"].(map[string]any)
	want := strings.Split(path, "/")
	best, bestLiteral := "", -1
	var operation any
	for name, item := range paths {
		parts := strings.Split(name, "/")
		if len(parts) != len(want) || at(item, strings.ToLower(method)) == nil {
			continue
		}
		literal := 0
		for i, part := range parts {
			switch {
			case part == want[i]:
				literal++
			case !strings.HasPrefix(part, "{"):
				literal = -len(parts) - 1
			}
		}
		if literal >= 0 && literal > bestLiteral {
			best, bestLiteral, operation = name, literal, at(item, strings.ToLower(method))
		}
	}
	return best, operation
}

// resolve follows $ref.
func (c contract) resolve(node any) any {
	for {
		ref, ok := at(node, "$ref").(string)
		if !ok {
			return node
		}
		node = at(map[string]any(c), strings.Split(strings.TrimPrefix(ref, "#/"), "/")...)
	}
}

func (c contract) checkReply(method, path string, status int, contentType string, body []byte) []string {
	name, op := c.template(method, path)
	if op == nil {
		return nil // the fallback for unknown endpoints
	}
	where := fmt.Sprintf("%s %s %d", method, name, status)
	response := at(op, "responses", strconv.Itoa(status))
	if response == nil {
		response = at(op, "responses", "default")
	}
	if response == nil {
		return []string{where + ": status not documented"}
	}
	schema := at(c.resolve(response), "content", "application/json", "schema")
	if len(body) == 0 || schema == nil && (status < 300 || !strings.HasPrefix(contentType, "application/json")) {
		if len(body) != 0 && json.Valid(body) {
			return []string{where + ": body not documented"}
		}
		return nil
	}
	if schema == nil {
		// Failures without a schema of their own carry the common ones.
		schema = map[string]any{"oneOf": []any{
			map[string]any{"$ref": "#/components/schemas/Error"},
			map[string]any{"$ref": "#/components/schemas/ValidationResult"},
		}}
		if status == http.StatusConflict {
			schema.(map[string]any)["oneOf"] = append(schema.(map[string]any)["oneOf"].([]any), map[string]any{"$ref": "#/components/schemas/SharedReport"})
		}
	}
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		return []string{where + ": not JSON"}
	}
	var out []string
	for _, p := range c.check(schema, value, "body") {
		out = append(out, where+": "+p)
	}
	return out
}

// object gathers what a schema and the ones it is composed of declare.
func (c contract) object(schema any, props map[string]any, required *[]string) (open bool) {
	s, _ := c.resolve(schema).(map[string]any)
	if parts, ok := s["allOf"].([]any); ok {
		for _, part := range parts {
			open = c.object(part, props, required) || open
		}
		return open
	}
	declared, _ := s["properties"].(map[string]any)
	maps.Copy(props, declared)
	for _, name := range asList(s["required"]) {
		*required = append(*required, fmt.Sprint(name))
	}
	return s["additionalProperties"] == true || declared == nil && s["additionalProperties"] == nil
}

func asList(v any) []any {
	list, _ := v.([]any)
	return list
}

func (c contract) check(schema, value any, path string) []string {
	s, _ := c.resolve(schema).(map[string]any)
	if options, ok := s["oneOf"].([]any); ok {
		var first []string
		for _, option := range options {
			problems := c.check(option, value, path)
			if len(problems) == 0 {
				return nil
			}
			if first == nil {
				first = problems
			}
		}
		return first
	}
	if value == nil {
		if s["nullable"] == true || s["type"] == nil && s["allOf"] == nil {
			return nil
		}
		return []string{path + " is null"}
	}
	kind, _ := s["type"].(string)
	if s["allOf"] != nil {
		kind = "object"
	}
	wrong := []string{fmt.Sprintf("%s is not of type %s", path, kind)}
	var out []string
	switch kind {
	case "object":
		m, ok := value.(map[string]any)
		if !ok {
			return wrong
		}
		props, required := map[string]any{}, []string{}
		open := c.object(s, props, &required)
		for _, name := range required {
			if _, ok := m[name]; !ok && at(c.resolve(props[name]), "writeOnly") != true {
				out = append(out, path+"."+name+" is missing")
			}
		}
		for name, item := range m {
			switch extra := s["additionalProperties"].(type) {
			case map[string]any:
				if props[name] == nil {
					out = append(out, c.check(extra, item, path+".*")...)
					continue
				}
			}
			switch {
			case props[name] != nil:
				out = append(out, c.check(props[name], item, path+"."+name)...)
			case !open:
				out = append(out, path+"."+name+" is not documented")
			}
		}
	case "array":
		list, ok := value.([]any)
		if !ok {
			return wrong
		}
		for _, item := range list {
			out = append(out, c.check(s["items"], item, path+"[]")...)
		}
	case "string":
		if _, ok := value.(string); !ok {
			return wrong
		}
	case "boolean":
		if _, ok := value.(bool); !ok {
			return wrong
		}
	case "number", "integer":
		n, ok := value.(float64)
		if !ok || kind == "integer" && n != math.Trunc(n) {
			return wrong
		}
	}
	if enum := asList(s["enum"]); enum != nil && !slices.Contains(enum, value) {
		out = append(out, fmt.Sprintf("%s = %v is not one of %v", path, value, enum))
	}
	return out
}
