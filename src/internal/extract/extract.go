package extract

import (
	"html"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

var (
	reAttr         = regexp.MustCompile(`(?is)\b(?:href|src|action|poster|data-url|data-href|data-src)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	reCSSURL       = regexp.MustCompile(`(?is)url\(\s*['"]?([^'")]+)['"]?\s*\)`)
	reMetaRefresh  = regexp.MustCompile(`(?is)<meta[^>]+http-equiv\s*=\s*["']?refresh["']?[^>]+content\s*=\s*["'][^"']*?url=([^"';]+)`)
	reScriptSrc    = regexp.MustCompile(`(?is)<script[^>]+src\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	reInlineScript = regexp.MustCompile(`(?is)<script(?:\s[^>]*)?>(.*?)</script>`)
	reLoc          = regexp.MustCompile(`(?is)<loc>\s*(.*?)\s*</loc>`)
	reCDATA        = regexp.MustCompile(`(?is)<!\[CDATA\[(.*?)\]\]>`)

	reJSQuotedAbs = regexp.MustCompile("[\"'\x60](/[A-Za-z0-9_\\-./%~:@+&;=]{2,300})[\"'\x60]")
	reJSFetch     = regexp.MustCompile(`(?is)(?:fetch|axios\s*\.\s*(?:get|post|put|delete|patch|head|options)|\$\.(?:ajax|get|post)|XMLHttpRequest|\.open)\s*\(\s*["'\x60]([^"'\x60\s]{2,400})["'\x60]`)
	reJSURLProp   = regexp.MustCompile(`(?is)\b(?:url|uri|endpoint|path|href|src|api|action)\s*[:=]\s*["'\x60]([^"'\x60\s]{2,400})["'\x60]`)
	reJSBase      = regexp.MustCompile(`(?is)\b(?:base_?url|api_?url|apiurl|basepath|context_?path|apiroot|server_?url|api_?prefix)\s*[:=]\s*["'\x60]([^"'\x60\s]{1,400})["'\x60]`)
	reJSRelPath   = regexp.MustCompile(`["'\x60]((?:[A-Za-z0-9_\-]+/){1,8}[A-Za-z0-9_\-]+(?:\.[A-Za-z0-9]{1,6})?)["'\x60]`)
	reJSFile      = regexp.MustCompile(`["'\x60]([^"'\x60\s]{1,400}?\.js(?:\?[^"'\x60\s]*)?)["'\x60]`)
	reJSQuotedURL = regexp.MustCompile(`["'\x60](https?://[^"'\x60\s]{4,400})["'\x60]`)
	reSourceMap   = regexp.MustCompile(`(?m)//[#@]\s*sourceMappingURL=(\S+)`)
)

// Title extracts an HTML document title.
func Title(body []byte) string {
	m := regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`).FindSubmatch(body)
	if len(m) < 2 {
		return ""
	}
	return strings.TrimSpace(html.UnescapeString(string(m[1])))
}

// LooksHTML reports whether a response should be parsed as HTML.
func LooksHTML(contentType string, body []byte) bool {
	ct := strings.ToLower(contentType)
	if strings.Contains(ct, "html") {
		return true
	}
	n := len(body)
	if n > 512 {
		n = 512
	}
	s := strings.ToLower(strings.TrimSpace(string(body[:n])))
	return strings.HasPrefix(s, "<!doctype html") || strings.HasPrefix(s, "<html") || strings.HasPrefix(s, "<head")
}

// Links extracts href/src/action/poster attributes, CSS url() references and
// meta-refresh targets, resolved against base.
func Links(base *url.URL, body []byte) []string {
	set := map[string]struct{}{}
	add := func(raw string) {
		if u, ok := resolveRef(base, raw); ok {
			set[u] = struct{}{}
		}
	}
	for _, m := range reAttr.FindAllSubmatch(body, -1) {
		add(firstGroup(m))
	}
	for _, m := range reCSSURL.FindAllSubmatch(body, -1) {
		add(firstGroup(m))
	}
	for _, m := range reMetaRefresh.FindAllSubmatch(body, -1) {
		add(firstGroup(m))
	}
	out := make([]string, 0, len(set))
	for u := range set {
		out = append(out, u)
	}
	sort.Strings(out)
	return out
}

// Scripts extracts <script src> references, resolved against base.
func Scripts(base *url.URL, body []byte) []string {
	set := map[string]struct{}{}
	for _, m := range reScriptSrc.FindAllSubmatch(body, -1) {
		if u, ok := resolveRef(base, firstGroup(m)); ok {
			set[u] = struct{}{}
		}
	}
	out := make([]string, 0, len(set))
	for u := range set {
		out = append(out, u)
	}
	sort.Strings(out)
	return out
}

// InlineScripts returns the bodies of inline <script> blocks.
func InlineScripts(body []byte) []string {
	var out []string
	for _, m := range reInlineScript.FindAllSubmatch(body, -1) {
		if len(m) > 1 && len(strings.TrimSpace(string(m[1]))) > 0 {
			out = append(out, string(m[1]))
		}
	}
	return out
}

// SitemapLocs extracts <loc> entries from a sitemap or sitemap index.
func SitemapLocs(body []byte) []string {
	seen := map[string]struct{}{}
	var out []string
	for _, m := range reLoc.FindAllSubmatch(body, -1) {
		v := strings.TrimSpace(string(m[1]))
		if cd := reCDATA.FindStringSubmatch(v); len(cd) > 1 {
			v = strings.TrimSpace(cd[1])
		}
		v = html.UnescapeString(v)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

// ParseRobots extracts Allow/Disallow paths and Sitemap declarations.
func ParseRobots(body []byte) (paths []string, sitemaps []string) {
	for _, raw := range strings.Split(string(body), "\n") {
		line := strings.TrimSpace(raw)
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		lower := strings.ToLower(line)
		switch {
		case strings.HasPrefix(lower, "disallow:"), strings.HasPrefix(lower, "allow:"):
			parts := strings.SplitN(line, ":", 2)
			if len(parts) != 2 {
				continue
			}
			v := strings.TrimSpace(parts[1])
			v = strings.ReplaceAll(v, "*", "")
			v = strings.TrimSuffix(v, "$")
			if v == "" || v == "/" || strings.HasPrefix(v, "?") {
				continue
			}
			if !strings.HasPrefix(v, "/") {
				v = "/" + v
			}
			paths = append(paths, v)
		case strings.HasPrefix(lower, "sitemap:"):
			parts := strings.SplitN(line, ":", 2)
			if len(parts) == 2 && strings.TrimSpace(parts[1]) != "" {
				sitemaps = append(sitemaps, strings.TrimSpace(parts[1]))
			}
		}
	}
	return paths, sitemaps
}

// JSPaths extracts candidate URL paths from JavaScript source. Both
// base-relative and origin-relative interpretations of relative references are
// returned so ambiguous SPAs still yield usable candidates.
func JSPaths(base *url.URL, js []byte) []string {
	text := string(js)
	text = strings.ReplaceAll(text, "\\/", "/")
	text = strings.ReplaceAll(text, "\\u002F", "/")
	text = strings.ReplaceAll(text, "\\u002f", "/")

	set := map[string]struct{}{}
	add := func(raw string) {
		for _, u := range expandRef(base, raw) {
			set[u] = struct{}{}
		}
	}
	patterns := []*regexp.Regexp{
		reJSQuotedAbs, reJSQuotedURL, reJSFetch, reJSURLProp, reJSBase, reJSRelPath,
	}
	for _, re := range patterns {
		for _, m := range re.FindAllStringSubmatch(text, -1) {
			if len(m) > 1 {
				add(m[1])
			}
		}
	}
	out := make([]string, 0, len(set))
	for u := range set {
		out = append(out, u)
	}
	sort.Strings(out)
	return out
}

// JSFiles extracts referenced JavaScript files, including webpack chunks.
func JSFiles(base *url.URL, js []byte) []string {
	text := string(js)
	set := map[string]struct{}{}
	for _, m := range reJSFile.FindAllStringSubmatch(text, -1) {
		if len(m) < 2 {
			continue
		}
		for _, u := range expandRef(base, m[1]) {
			if strings.HasSuffix(strings.ToLower(u), ".js") {
				set[u] = struct{}{}
			}
		}
	}
	out := make([]string, 0, len(set))
	for u := range set {
		out = append(out, u)
	}
	sort.Strings(out)
	return out
}

// SourceMapURL returns the sourceMappingURL reference, if present.
func SourceMapURL(js []byte) string {
	m := reSourceMap.FindSubmatch(js)
	if len(m) < 2 {
		return ""
	}
	return strings.TrimSpace(string(m[1]))
}

func firstGroup(m [][]byte) string {
	for i := 1; i < len(m); i++ {
		if len(m[i]) > 0 {
			return string(m[i])
		}
	}
	return ""
}

func resolveRef(base *url.URL, raw string) (string, bool) {
	raw = strings.TrimSpace(html.UnescapeString(raw))
	if raw == "" {
		return "", false
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(raw, "#") || strings.HasPrefix(lower, "javascript:") ||
		strings.HasPrefix(lower, "data:") || strings.HasPrefix(lower, "mailto:") ||
		strings.HasPrefix(lower, "tel:") || strings.HasPrefix(lower, "blob:") {
		return "", false
	}
	u, err := base.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", false
	}
	u.Fragment = ""
	return u.String(), true
}

func expandRef(base *url.URL, raw string) []string {
	raw = strings.TrimSpace(html.UnescapeString(raw))
	if raw == "" || strings.ContainsAny(raw, "${}\\"+"*<>| ") {
		return nil
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(raw, "#") || strings.HasPrefix(lower, "javascript:") ||
		strings.HasPrefix(lower, "data:") || strings.HasPrefix(lower, "mailto:") ||
		strings.HasPrefix(lower, "tel:") || strings.HasPrefix(lower, "blob:") {
		return nil
	}
	if i := strings.IndexAny(raw, "?#"); i >= 0 {
		raw = raw[:i]
	}
	if raw == "" {
		return nil
	}
	var out []string
	push := func(u *url.URL) {
		if u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return
		}
		u.Fragment = ""
		u.RawQuery = ""
		if u.Path == "" || u.Path == "/" {
			return
		}
		out = append(out, u.String())
	}

	switch {
	case strings.HasPrefix(raw, "http://"), strings.HasPrefix(raw, "https://"):
		u, err := url.Parse(raw)
		if err == nil {
			push(u)
		}
	case strings.HasPrefix(raw, "//"):
		u, err := url.Parse(base.Scheme + ":" + raw)
		if err == nil {
			push(u)
		}
	case strings.HasPrefix(raw, "/"):
		u, err := url.Parse(base.Scheme + "://" + base.Host + raw)
		if err == nil {
			push(u)
		}
	default:
		if u, err := base.Parse(raw); err == nil {
			push(u)
		}
		if u, err := url.Parse(base.Scheme + "://" + base.Host + "/" + raw); err == nil {
			push(u)
		}
	}
	seen := map[string]struct{}{}
	uniq := out[:0]
	for _, u := range out {
		if _, ok := seen[u]; ok {
			continue
		}
		seen[u] = struct{}{}
		uniq = append(uniq, u)
	}
	return uniq
}
