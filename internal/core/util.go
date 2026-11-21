package core

import (
	"html"
	"net/url"
	"path"
	"regexp"
	"strings"
)

var (
	reMultiSlash = regexp.MustCompile(`/+`)
	reHexRun     = regexp.MustCompile(`[0-9a-f]{4,}`)
	reDigitRun   = regexp.MustCompile(`\d+`)
	reSpaces     = regexp.MustCompile(`\s+`)
	reTags       = regexp.MustCompile(`(?s)<[^>]*>`)
	reTitle      = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
)

// NormalizePath cleans a discovered path: unescapes JS/HTML escapes, drops
// query and fragment, enforces a leading slash and collapses duplicate slashes.
func NormalizePath(p string) string {
	p = strings.TrimSpace(p)
	p = strings.ReplaceAll(p, "\\/", "/")     // JSON/JS escaped slash
	p = strings.ReplaceAll(p, "\\u002F", "/") // JS unicode slash
	p = strings.ReplaceAll(p, "\\u002f", "/")
	p = strings.ReplaceAll(p, "\\x2F", "/")
	p = strings.ReplaceAll(p, "\\", "/") // Windows separators
	p = html.UnescapeString(p)
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	p = strings.TrimSpace(p)
	if p == "" {
		return "/"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	hadSlash := strings.HasSuffix(p, "/")
	p = reMultiSlash.ReplaceAllString(p, "/")
	clean := path.Clean(p)
	if clean == "." || clean == "" {
		clean = "/"
	}
	if hadSlash && !strings.HasSuffix(clean, "/") {
		clean += "/"
	}
	return clean
}

// CanonicalURL normalizes scheme/host/path and strips query and fragment so
// the same resource is requested and reported exactly once.
func CanonicalURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return raw
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	u.Path = NormalizePath(u.Path)
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	u.ForceQuery = false
	return u.String()
}

// HasExtension reports whether the last path segment looks like a file name.
func HasExtension(p string) bool {
	base := path.Base(strings.TrimSuffix(p, "/"))
	if base == "." || base == ".." || base == "/" {
		return false
	}
	return strings.Contains(base, ".")
}

var assetExts = map[string]bool{
	"png": true, "jpg": true, "jpeg": true, "gif": true, "svg": true,
	"ico": true, "webp": true, "bmp": true, "tif": true, "tiff": true,
	"mp4": true, "mp3": true, "wav": true, "avi": true, "mov": true,
	"woff": true, "woff2": true, "ttf": true, "eot": true, "otf": true,
	"pdf": true, "css": true,
}

// IsAssetPath reports whether a path is a static binary asset not worth probing.
func IsAssetPath(p string) bool {
	if !HasExtension(p) {
		return false
	}
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(p), "."))
	return assetExts[ext]
}

// IsDirLike decides whether a finding should be used as a recursion root.
func IsDirLike(f *Finding) bool {
	if f == nil {
		return false
	}
	if strings.HasSuffix(f.Path, "/") && (f.Status == 200 || f.Status == 401 || f.Status == 403) {
		return true
	}
	switch f.Status {
	case 301, 302, 303, 307, 308:
		if strings.HasSuffix(f.Redirect, "/") {
			return true
		}
		if u, err := url.Parse(f.Redirect); err == nil && strings.HasSuffix(u.Path, "/") {
			return true
		}
	}
	if f.Status == 200 && strings.Contains(strings.ToLower(f.Title), "index of") {
		return true
	}
	for _, t := range f.Tags {
		if t == "dirlisting" {
			return true
		}
	}
	return false
}

// DirURL converts a finding URL into a directory prefix ending in "/".
func DirURL(f *Finding) (string, bool) {
	u, err := url.Parse(f.URL)
	if err != nil || u.Host == "" {
		return "", false
	}
	p := u.Path
	if !strings.HasSuffix(p, "/") {
		p += "/"
	}
	u.Path = NormalizePath(p)
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), true
}

// JoinURLPath appends an element to the path of a base URL.
func JoinURLPath(baseURL, elem string) (string, error) {
	u, err := url.Parse(baseURL)
	if err != nil {
		return "", err
	}
	basePath := u.Path
	if !strings.HasSuffix(basePath, "/") {
		basePath += "/"
	}
	el := strings.TrimPrefix(strings.TrimSpace(elem), "/")
	u.Path = NormalizePath(basePath + el)
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), nil
}

// SameHost reports whether two hosts are equal, ignoring case.
func SameHost(a, b string) bool {
	return strings.EqualFold(a, b)
}

// NormalizeBody produces a stable representation of a response body for
// soft-404 comparison: tags removed, dynamic tokens masked, whitespace folded.
func NormalizeBody(body []byte) string {
	s := strings.ToLower(string(body))
	s = reTags.ReplaceAllString(s, " ")
	s = reHexRun.ReplaceAllString(s, "#")
	s = reDigitRun.ReplaceAllString(s, "#")
	s = reSpaces.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

// WordCount counts visible words in a response body.
func WordCount(body []byte) int {
	s := reTags.ReplaceAllString(string(body), " ")
	return len(strings.Fields(s))
}

// StripHTMLTitle extracts the document title, if any.
func StripHTMLTitle(body []byte) string {
	m := reTitle.FindSubmatch(body)
	if len(m) < 2 {
		return ""
	}
	t := html.UnescapeString(string(m[1]))
	t = reSpaces.ReplaceAllString(t, " ")
	return strings.TrimSpace(t)
}

// MaybeHTMLPath reports whether a link is worth crawling as an HTML page.
func MaybeHTMLPath(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	if !HasExtension(u.Path) {
		return true
	}
	switch strings.ToLower(strings.TrimPrefix(path.Ext(u.Path), ".")) {
	case "html", "htm", "xhtml", "shtml", "php", "asp", "aspx", "jsp", "do", "action", "cgi":
		return true
	}
	return false
}
