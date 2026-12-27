package api

import (
	"bytes"
	"math"
	"net/http"
	"strings"

	"github.com/BurntSushi/toml"

	"marmot/internal/config"
	"marmot/internal/store"
)

type localEdit struct {
	ConfirmProxy  bool           `json:"confirmProxy"`
	ConfirmPublic bool           `json:"confirmPublic"`
	Operation     string         `json:"operation"`
	Identity      string         `json:"identity"`
	Transport     string         `json:"transport"`
	Port          uint16         `json:"port"`
	PortRange     string         `json:"portRange"`
	ECHName       string         `json:"echName"`
	Values        map[string]any `json:"values"`
}
type fileEdit struct {
	patch   func([]byte, *config.Config) ([]byte, error)
	check   func(*config.Config, *config.Config) error
	preview bool
}

func badSetting(message string) error { return &apiError{422, "invalid_setting", message} }
func staleSetting() error {
	return &apiError{409, "version_conflict", "reload settings and review your draft"}
}
func readTree(data []byte) (map[string]any, error) {
	var doc map[string]any
	_, err := toml.Decode(string(data), &doc)
	return doc, err
}
func encodeTree(doc map[string]any) ([]byte, error) {
	var buf bytes.Buffer
	err := toml.NewEncoder(&buf).Encode(doc)
	return buf.Bytes(), err
}
func asTable(v any) map[string]any {
	if m, ok := v.(map[string]any); ok && m != nil {
		return m
	}
	return map[string]any{}
}
func tomlValue(v any) any {
	switch x := v.(type) {
	case float64:
		if math.Trunc(x) == x && x >= -9007199254740991 && x <= 9007199254740991 {
			return int64(x)
		}
	case []any:
		for k, r := range x {
			x[k] = tomlValue(r)
		}
	case map[string]any:
		for k, r := range x {
			x[k] = tomlValue(r)
		}
	}
	return v
}
func (s *Server) localSection(w http.ResponseWriter, r *http.Request, a *authCtx) {
	group := r.PathValue("section")
	if group == "security" && a.admin.Role != store.RoleOwner {
		writeError(w, 403, "owner_required", "api requires owner access")
		return
	}
	if group != "listeners" && groupKeys[group] == "" {
		writeError(w, 404, "not_found", "unknown settings group")
		return
	}
	if r.Method == "GET" {
		data, version, err := s.readConfigFile()
		if err != nil {
			s.internal(w, err)
			return
		}
		cur, err := config.Parse(data)
		if err != nil {
			writeError(w, 409, "invalid_config", "check current configuration")
			return
		}
		res := map[string]any{"version": version, "comments": bytes.Contains(data, []byte("#"))}
		if group == "listeners" {
			res["listeners"] = s.listenerRows(cur.Config, a.admin.Role == store.RoleViewer)
		} else {
			defaults := &config.Config{}
			defaults.ApplyDefaults()
			res["values"] = groupValues(group, cur.Config)
			res["defaults"] = groupValues(group, defaults)
			doc, err := readTree(data)
			if err != nil {
				s.internal(w, err)
				return
			}
			key := group
			if group == "security" {
				key = "api"
			}
			explicit := []string{}
			for _, name := range strings.Fields(groupKeys[group]) {
				parent, k := settingPlace(asTable(doc[key]), name)
				if _, exists := parent[k]; exists {
					explicit = append(explicit, name)
				}
			}
			res["explicit"] = explicit
		}
		if group == "security" && !s.securityInfo(w, r, a, res) {
			return
		}
		writeJSON(w, 200, res)
		return
	}
	expected := strings.Trim(strings.TrimSpace(r.Header.Get("If-Match")), "\"")
	if expected == "" {
		writeError(w, 428, "precondition_required", "reload settings first")
		return
	}
	var in localEdit
	if !decodeJSON(w, r, &in) {
		return
	}
	if group == "security" && in.Operation == "confirm" && r.Method == "PUT" {
		s.confirmAccess(w, r, a, expected)
		return
	}
	var moved bool
	res := map[string]any{}
	change := &fileEdit{preview: r.Method == "POST"}
	change.patch = func(data []byte, c *config.Config) ([]byte, error) {
		res["comments"] = bytes.Contains(data, []byte("#"))
		doc, err := readTree(data)
		if err != nil {
			return nil, badSetting("invalid document")
		}
		if group == "listeners" {
			err = editListener(doc, c, in, res)
		} else {
			err = patchGroup(doc, group, in)
		}
		if err != nil {
			return nil, err
		}
		return encodeTree(doc)
	}
	change.check = func(old, next *config.Config) error {
		if group == "security" {
			moved = strings.TrimSuffix(old.API.BasePath, "/") != strings.TrimSuffix(next.API.BasePath, "/")
			res["accessPath"] = accessHint(old.API, next.API)
			return checkAccess(r, a, old, next, res)
		}
		return validateGroup(group, in, next)
	}
	next, warnings, err := s.mutateConfigIfMatch(expected, nil, change)
	if err != nil {
		s.writeConfigError(w, err)
		return
	}
	res["version"] = expected
	if !change.preview {
		if moved {
			scopedCookie(w, r, next.Config.API.BasePath, 60)
		}
		s.audit(r, a, "config.section", group)
		res["version"] = next.Version
	}
	if len(warnings) > 0 {
		res["warnings"] = warnings
	}
	writeJSON(w, 200, res)
}

// A raw editor may see public ECH parameters, never the corresponding key.
func privateView(data []byte) []byte {
	if !bytes.Contains(data, []byte("ech_key")) {
		return data
	}
	doc, err := readTree(data)
	if err != nil {
		return nil
	}
	var strip func(any)
	strip = func(value any) {
		switch v := value.(type) {
		case map[string]any:
			delete(v, "ech_key")
			for _, item := range v {
				strip(item)
			}
		case []map[string]any:
			for _, item := range v {
				strip(item)
			}
		case []any:
			for _, item := range v {
				strip(item)
			}
		}
	}
	strip(doc)
	b, _ := encodeTree(doc)
	return b
}
func hydrateECH(data []byte, c *config.Config) []byte {
	if !bytes.Contains(data, []byte("ech")) {
		return data
	}
	doc, err := readTree(data)
	if err != nil {
		return data
	}
	changed := false
	rows, _ := doc["transport_listen"].([]map[string]any)
	for _, r := range rows {
		opts := asTable(r["options"])
		pub, ok := opts["ech"].(string)
		if !ok || pub == "" {
			continue
		}
		for _, old := range c.TransportListen {
			if old.Options["ech"] == pub && old.Options["ech_key"] != nil {
				opts["ech_key"] = old.Options["ech_key"]
				changed = true
				break
			}
		}
	}
	if !changed {
		return data
	}
	out, err := encodeTree(doc)
	if err != nil {
		return data
	}
	return out
}
