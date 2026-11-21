package extract

import (
	"encoding/json"
	"errors"
	"net/url"
	"path"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// ErrNotSwagger is returned for documents without a paths object.
var ErrNotSwagger = errors.New("not a swagger/openapi document")

// SwaggerEndpoint is one operation extracted from a document.
type SwaggerEndpoint struct {
	Path        string
	Method      string
	Summary     string
	OperationID string
	Tags        []string
	Params      []string
}

// SwaggerDoc is a parsed Swagger 2.0 / OpenAPI 3.x document.
type SwaggerDoc struct {
	Title     string
	Version   string
	BasePath  string
	DocURL    string
	Endpoints []SwaggerEndpoint
}

var swaggerMethods = []string{"get", "post", "put", "patch", "delete", "head", "options", "trace"}

// ParseSwagger parses JSON or YAML Swagger/OpenAPI content.
func ParseSwagger(body []byte, docURL string) (*SwaggerDoc, error) {
	body = trimBOM(body)
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		if err := yaml.Unmarshal(body, &m); err != nil {
			return nil, ErrNotSwagger
		}
	}
	if m == nil {
		return nil, ErrNotSwagger
	}
	pathsVal, ok := m["paths"].(map[string]any)
	if !ok || len(pathsVal) == 0 {
		return nil, ErrNotSwagger
	}

	doc := &SwaggerDoc{DocURL: docURL}
	if info, ok := m["info"].(map[string]any); ok {
		doc.Title = asString(info["title"])
		doc.Version = asString(info["version"])
	}
	doc.BasePath = swaggerBasePath(m)

	pathKeys := make([]string, 0, len(pathsVal))
	for k := range pathsVal {
		pathKeys = append(pathKeys, k)
	}
	sort.Strings(pathKeys)
	for _, p := range pathKeys {
		item, ok := pathsVal[p].(map[string]any)
		if !ok {
			continue
		}
		for _, method := range swaggerMethods {
			op, ok := item[method].(map[string]any)
			if !ok {
				continue
			}
			ep := SwaggerEndpoint{
				Path:        joinAPIPath(doc.BasePath, p),
				Method:      strings.ToUpper(method),
				Summary:     asString(op["summary"]),
				OperationID: asString(op["operationId"]),
				Tags:        asStringSlice(op["tags"]),
				Params:      swaggerParams(op),
			}
			doc.Endpoints = append(doc.Endpoints, ep)
		}
	}
	sort.Slice(doc.Endpoints, func(i, j int) bool {
		if doc.Endpoints[i].Path == doc.Endpoints[j].Path {
			return doc.Endpoints[i].Method < doc.Endpoints[j].Method
		}
		return doc.Endpoints[i].Path < doc.Endpoints[j].Path
	})
	return doc, nil
}

// SwaggerFollowURLs extracts document URLs from swagger-resources /
// swagger-config payloads.
func SwaggerFollowURLs(body []byte) []string {
	var v any
	if err := json.Unmarshal(trimBOM(body), &v); err != nil {
		return nil
	}
	seen := map[string]struct{}{}
	var out []string
	var walk func(any)
	walk = func(x any) {
		switch t := x.(type) {
		case map[string]any:
			for k, val := range t {
				switch k {
				case "url", "configUrl", "location":
					if s, ok := val.(string); ok && s != "" {
						if _, dup := seen[s]; !dup {
							seen[s] = struct{}{}
							out = append(out, s)
						}
					}
				default:
					walk(val)
				}
			}
		case []any:
			for _, it := range t {
				walk(it)
			}
		}
	}
	walk(v)
	return out
}

// LooksLikeSwagger is a cheap pre-check before full parsing.
func LooksLikeSwagger(body []byte) bool {
	s := strings.ToLower(string(body))
	if len(s) > 65536 {
		s = s[:65536]
	}
	return (strings.Contains(s, `"swagger"`) || strings.Contains(s, `"openapi"`)) && strings.Contains(s, `"paths"`)
}

func swaggerBasePath(m map[string]any) string {
	if bp := asString(m["basePath"]); bp != "" {
		return normalizeBase(bp)
	}
	if servers, ok := m["servers"].([]any); ok {
		for _, s := range servers {
			sm, ok := s.(map[string]any)
			if !ok {
				continue
			}
			raw := asString(sm["url"])
			if raw == "" {
				continue
			}
			if u, err := url.Parse(raw); err == nil && u.Path != "" {
				return normalizeBase(u.Path)
			}
			return normalizeBase(raw)
		}
	}
	return ""
}

func normalizeBase(p string) string {
	p = strings.TrimSpace(p)
	if p == "" || p == "/" {
		return ""
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	p = path.Clean(p)
	if p == "." || p == "/" {
		return ""
	}
	return p
}

func joinAPIPath(basePath, p string) string {
	bp := normalizeBase(basePath)
	if p == "" || p == "/" {
		if bp == "" {
			return "/"
		}
		return bp
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	joined := bp + p
	clean := path.Clean(joined)
	if clean == "." {
		clean = "/"
	}
	return clean
}

func swaggerParams(op map[string]any) []string {
	seen := map[string]struct{}{}
	var out []string
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" {
			return
		}
		if _, ok := seen[name]; ok {
			return
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	if arr, ok := op["parameters"].([]any); ok {
		for _, it := range arr {
			if m, ok := it.(map[string]any); ok {
				add(asString(m["name"]))
			}
		}
	}
	if rb, ok := op["requestBody"].(map[string]any); ok {
		if content, ok := rb["content"].(map[string]any); ok {
			for _, ct := range content {
				if cm, ok := ct.(map[string]any); ok {
					if schema, ok := cm["schema"].(map[string]any); ok {
						if props, ok := schema["properties"].(map[string]any); ok {
							for k := range props {
								add(k)
							}
						}
					}
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

func asString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case json.Number:
		return t.String()
	default:
		return ""
	}
}

func asStringSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []string
	for _, it := range arr {
		if s, ok := it.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

func trimBOM(b []byte) []byte {
	return []byte(strings.TrimPrefix(string(b), "\ufeff"))
}
