package core

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"mime"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
)

type proberEntry struct {
	finding *Finding
	body    []byte
	hasBody bool
	neg     bool
}

// Prober is the single HTTP entry point for discovery stages. It dedupes
// requests, applies match/filter rules and soft-404 calibration, and caches
// findings plus small response bodies for analysis.
type Prober struct {
	client *Client
	cfg    *Config
	soft   *Soft404

	mu       sync.Mutex
	cache    map[string]*proberEntry
	byStatus map[int]int
	softHits int64
}

// NewProber builds a prober around client.
func NewProber(client *Client, cfg *Config) *Prober {
	return &Prober{
		client:   client,
		cfg:      cfg,
		cache:    make(map[string]*proberEntry),
		byStatus: make(map[int]int),
	}
}

// SetSoft installs the soft-404 comparator.
func (p *Prober) SetSoft(s *Soft404) { p.soft = s }

// Client returns the shared client.
func (p *Prober) Client() *Client { return p.client }

// Requests returns the number of HTTP requests performed.
func (p *Prober) Requests() int64 { return p.client.Requests() }

// Errors returns the number of failed HTTP requests.
func (p *Prober) Errors() int64 { return p.client.Errors() }

// WAFHits returns the number of 429/503 answers.
func (p *Prober) WAFHits() int64 { return p.client.WAFHits() }

// SoftHits returns the number of suppressed soft-404 responses.
func (p *Prober) SoftHits() int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.softHits
}

// StatusCounts returns a copy of the observed status histogram.
func (p *Prober) StatusCounts() map[int]int {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make(map[int]int, len(p.byStatus))
	for k, v := range p.byStatus {
		out[k] = v
	}
	return out
}

// Fetch requests rawURL, caches the finding and body, and returns them.
// Filtered responses (404, soft-404, ...) return (nil, nil, nil) but are still
// cached so the URL is never requested twice.
func (p *Prober) Fetch(ctx context.Context, rawURL string, depth int, sources ...string) (*Finding, []byte, error) {
	key := CanonicalURL(rawURL)

	p.mu.Lock()
	cached := p.cache[key]
	p.mu.Unlock()

	if cached != nil {
		if cached.neg {
			return nil, nil, nil
		}
		if cached.hasBody {
			p.mergeSources(cached.finding, sources...)
			return copyFinding(cached.finding), cached.body, nil
		}
	}

	resp, err := p.client.Do(ctx, "GET", rawURL)
	if err != nil {
		return nil, nil, err
	}
	f := p.buildFinding(resp, depth, sources)
	accepted, soft := p.accept(f, resp.Body)
	hasBody := accepted && !resp.Truncated && len(resp.Body) <= 1<<20

	entry := &proberEntry{finding: f, neg: !accepted, hasBody: hasBody}
	if hasBody {
		entry.body = resp.Body
	}

	p.mu.Lock()
	p.cache[key] = entry
	p.byStatus[f.Status]++
	if soft {
		p.softHits++
	}
	mergeFindingSources(f, sources)
	p.mu.Unlock()

	if !accepted {
		return nil, nil, nil
	}
	return copyFinding(f), resp.Body, nil
}

// Probe returns a finding for rawURL from cache or network. It returns nil for
// filtered/negative results.
func (p *Prober) Probe(ctx context.Context, rawURL string, depth int, sources ...string) (*Finding, error) {
	key := CanonicalURL(rawURL)

	p.mu.Lock()
	cached := p.cache[key]
	p.mu.Unlock()

	if cached != nil {
		if cached.neg {
			return nil, nil
		}
		p.mergeSources(cached.finding, sources...)
		return copyFinding(cached.finding), nil
	}
	if _, _, err := p.Fetch(ctx, rawURL, depth, sources...); err != nil {
		return nil, err
	}
	p.mu.Lock()
	cached = p.cache[key]
	if cached != nil && !cached.neg {
		mergeFindingSources(cached.finding, sources)
	}
	p.mu.Unlock()
	if cached == nil || cached.neg {
		return nil, nil
	}
	return copyFinding(cached.finding), nil
}

// Lookup returns a cached finding without performing a request.
func (p *Prober) Lookup(rawURL string) *Finding {
	p.mu.Lock()
	defer p.mu.Unlock()
	e := p.cache[CanonicalURL(rawURL)]
	if e == nil || e.neg {
		return nil
	}
	return copyFinding(e.finding)
}

// AcceptedCount returns the number of accepted findings.
func (p *Prober) AcceptedCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, e := range p.cache {
		if e != nil && !e.neg && e.finding != nil {
			n++
		}
	}
	return n
}

// Accepted returns every accepted finding, sorted by URL.
func (p *Prober) Accepted() []*Finding {
	p.mu.Lock()
	out := make([]*Finding, 0, len(p.cache))
	for _, e := range p.cache {
		if e != nil && !e.neg && e.finding != nil {
			out = append(out, copyFinding(e.finding))
		}
	}
	p.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].URL < out[j].URL })
	return out
}

func (p *Prober) accept(f *Finding, body []byte) (bool, bool) {
	if p.cfg.FilterCode(f.Status) {
		return false, false
	}
	if !p.cfg.MatchCode(f.Status) {
		return false, false
	}
	if p.soft != nil && p.soft.IsSoft(f, body) {
		return false, true
	}
	return true, false
}

func (p *Prober) buildFinding(resp *Response, depth int, sources []string) *Finding {
	u, err := url.Parse(resp.RequestURL)
	if err != nil || u == nil {
		u = &url.URL{}
	}
	f := &Finding{
		URL:       CanonicalURL(resp.RequestURL),
		Host:      u.Host,
		Path:      NormalizePath(u.Path),
		Method:    "GET",
		Status:    resp.StatusCode,
		Redirect:  resp.Header.Get("Location"),
		Depth:     depth,
		Verified:  true,
		Truncated: resp.Truncated,
		Source:    normalizeSources(sources),
	}
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		if mt, _, err := mime.ParseMediaType(ct); err == nil {
			f.ContentType = mt
		} else {
			f.ContentType = ct
		}
	}
	f.Server = resp.Header.Get("Server")
	f.PoweredBy = resp.Header.Get("X-Powered-By")

	body := resp.Body
	f.Length = len(body)
	if cl := resp.Header.Get("Content-Length"); cl != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(cl)); err == nil && n >= 0 {
			f.Length = n
		}
	}
	if len(body) > 0 {
		f.Words = WordCount(body)
		f.Lines = bytes.Count(body, []byte("\n")) + 1
		f.Title = StripHTMLTitle(body)
	}
	sum := sha1.Sum(body)
	f.Hash = hex.EncodeToString(sum[:])
	f.Tags = inferTags(f, body)
	return f
}

func (p *Prober) mergeSources(f *Finding, sources ...string) {
	if f == nil || len(sources) == 0 {
		return
	}
	p.mu.Lock()
	mergeFindingSources(f, sources)
	p.mu.Unlock()
}

func mergeFindingSources(f *Finding, sources []string) {
	set := make(map[string]struct{}, len(f.Source)+len(sources))
	for _, s := range f.Source {
		if s != "" {
			set[s] = struct{}{}
		}
	}
	for _, s := range sources {
		s = strings.TrimSpace(s)
		if s != "" {
			set[s] = struct{}{}
		}
	}
	out := make([]string, 0, len(set))
	for s := range set {
		out = append(out, s)
	}
	sort.Strings(out)
	f.Source = out
}

func normalizeSources(sources []string) []string {
	set := make(map[string]struct{}, len(sources))
	for _, s := range sources {
		s = strings.TrimSpace(s)
		if s != "" {
			set[s] = struct{}{}
		}
	}
	out := make([]string, 0, len(set))
	for s := range set {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func copyFinding(f *Finding) *Finding {
	if f == nil {
		return nil
	}
	c := *f
	c.Source = append([]string(nil), f.Source...)
	c.Tags = append([]string(nil), f.Tags...)
	return &c
}

func inferTags(f *Finding, body []byte) []string {
	lp := strings.ToLower(f.Path)
	lt := strings.ToLower(f.Title)
	lb := strings.ToLower(string(body))
	if len(lb) > 8192 {
		lb = lb[:8192]
	}
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(strings.TrimSuffix(lp, "/")), "."))
	base := strings.ToLower(path.Base(strings.TrimSuffix(lp, "/")))
	if base == "." || base == "/" {
		base = ""
	}

	set := map[string]struct{}{}
	add := func(t string) { set[t] = struct{}{} }
	contains := func(subs ...string) bool {
		for _, s := range subs {
			if strings.Contains(lp, s) {
				return true
			}
		}
		return false
	}

	if strings.Contains(lt, "index of") || strings.Contains(lb, "directory listing for") ||
		(strings.Contains(lb, "parent directory") && strings.Contains(lb, "index of")) {
		add("dirlisting")
	}
	if contains("swagger", "openapi", "api-docs") || strings.Contains(lb, `"swagger"`) || strings.Contains(lb, `"openapi"`) {
		add("swagger")
	}
	if strings.Contains(lp, ".git") {
		add("git")
	}
	if base == ".env" || strings.Contains(lp, "/.env") {
		add("env")
	}
	if strings.Contains(lp, "actuator") {
		add("actuator")
	}
	switch ext {
	case "bak", "old", "orig", "save", "swp", "tmp", "sql", "tar", "tgz", "gz", "zip", "rar", "7z":
		add("backup")
	}
	if strings.HasSuffix(lp, "~") {
		add("backup")
	}
	if contains("login", "signin", "sign-in", "sso", "auth") || strings.Contains(lt, "登录") {
		add("login")
	}
	if contains("admin", "manage", "console", "dashboard", "backoffice") {
		add("admin")
	}
	if contains("upload") {
		add("upload")
	}
	if strings.Contains(lp, "/api") || strings.HasPrefix(lp, "/api") {
		add("api")
	}
	if ext == "js" {
		add("js")
	}
	if strings.Contains(lp, "graphql") {
		add("graphql")
	}
	if strings.Contains(lp, "phpmyadmin") || strings.Contains(lb, "phpmyadmin") {
		add("phpmyadmin")
	}
	if strings.Contains(lp, "phpinfo") || strings.Contains(lb, "php version") {
		add("phpinfo")
	}
	if strings.Contains(lp, "jenkins") || strings.Contains(lb, "jenkins") {
		add("jenkins")
	}
	if strings.Contains(lp, "grafana") {
		add("grafana")
	}
	if strings.Contains(lp, "kibana") {
		add("kibana")
	}
	if strings.Contains(lp, "druid") {
		add("druid")
	}
	if strings.Contains(lp, "nacos") {
		add("nacos")
	}
	if strings.Contains(lp, "tomcat") || strings.Contains(lb, "apache tomcat") {
		add("tomcat")
	}
	if strings.Contains(lb, "whitelabel error page") || strings.Contains(lb, "spring boot") {
		add("spring")
	}
	switch ext {
	case "json", "xml", "yaml", "yml", "ini", "conf", "config", "properties", "env":
		add("config")
	}
	if strings.Contains(lp, "config") || strings.Contains(lp, "setting") {
		add("config")
	}
	if f.Status >= 500 {
		add("error")
	}
	if strings.HasPrefix(base, ".") {
		add("dotfile")
	}
	if strings.HasPrefix(base, "index.") {
		add("index")
	}

	out := make([]string, 0, len(set))
	for t := range set {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}
