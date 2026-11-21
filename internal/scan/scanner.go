package scan

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"dscan/internal/core"
	"dscan/internal/extract"
	"dscan/internal/wordlist"
)

type candidate struct {
	url     string
	sources map[string]bool
}

type candItem struct {
	url     string
	sources []string
}

// Scanner orchestrates every discovery stage for one target.
type Scanner struct {
	cfg    *core.Config
	root   *url.URL
	base   string
	prober *core.Prober
	soft   *core.Soft404
	words  []string
	start  time.Time

	errMu sync.Mutex
	errs  []string

	candMu    sync.Mutex
	cands     map[string]*candidate
	candOrder []string

	jsMu      sync.Mutex
	jsURLs    map[string]string
	jsOrder   []string
	jsVisited map[string]bool
	jsSources []core.JSSource

	epMu      sync.Mutex
	endpoints map[string]*core.Endpoint

	passiveMu   sync.Mutex
	passive     core.Passive
	robotsSeen  map[string]bool
	sitemapSeen map[string]bool
	waybackSeen map[string]bool
	sitemapDocs map[string]bool

	swagMu   sync.Mutex
	swagURLs map[string]string

	bruteMu   sync.Mutex
	bruteSeen map[string]bool

	crawlMu   sync.Mutex
	crawlSeen map[string]bool

	limitWarned atomic.Bool
}

// New builds a scanner for cfg.Target.
func New(cfg *core.Config) (*Scanner, error) {
	raw := strings.TrimSpace(cfg.Target)
	if raw == "" {
		return nil, fmt.Errorf("empty target")
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("invalid target %q", cfg.Target)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("unsupported target scheme %q", u.Scheme)
	}
	base := core.NormalizePath(u.Path)
	if base == "/" {
		base = ""
	} else {
		base = strings.TrimSuffix(base, "/")
	}
	root := &url.URL{Scheme: strings.ToLower(u.Scheme), Host: u.Host}

	words := []string{}
	if !cfg.NoBuiltin {
		words = append(words, wordlist.Builtin()...)
	}
	if len(cfg.Wordlists) > 0 {
		ext, err := wordlist.Load(cfg.Wordlists)
		if err != nil {
			return nil, err
		}
		words = append(words, ext...)
	}
	words = dedupeWords(words)

	client, err := core.NewClient(cfg)
	if err != nil {
		return nil, err
	}
	prober := core.NewProber(client, cfg)
	soft := core.NewSoft404(cfg.Soft404Tolerance)
	prober.SetSoft(soft)

	s := &Scanner{
		cfg:         cfg,
		root:        root,
		base:        base,
		prober:      prober,
		soft:        soft,
		words:       words,
		cands:       make(map[string]*candidate),
		jsURLs:      make(map[string]string),
		jsVisited:   make(map[string]bool),
		endpoints:   make(map[string]*core.Endpoint),
		robotsSeen:  make(map[string]bool),
		sitemapSeen: make(map[string]bool),
		waybackSeen: make(map[string]bool),
		sitemapDocs: make(map[string]bool),
		swagURLs:    make(map[string]string),
		bruteSeen:   make(map[string]bool),
		crawlSeen:   make(map[string]bool),
	}
	return s, nil
}

// Run executes the configured stages and returns a normalized target result.
func (s *Scanner) Run(ctx context.Context) core.TargetResult {
	s.start = time.Now()
	stopProgress := s.startProgress()
	defer stopProgress()

	s.logf("target %s (base path %q, %d wordlist entries)", s.root.String(), s.base, len(s.words))

	if s.cfg.AutoCalibrate {
		t := s.beginStage("calibrate")
		s.calibrate(ctx)
		s.endStage("calibrate", t)
	}

	t := s.beginStage("root")
	_, _, rootErr := s.prober.Fetch(ctx, s.abs("/"), 0, "root")
	s.endStage("root", t)
	if rootErr != nil {
		s.recordErr("root unreachable: " + rootErr.Error())
		return s.result()
	}

	// Cheap, high-value discovery runs before the heavy wordlist brute so a
	// request cap hit during brute cannot starve JS/Swagger coverage.
	stages := []struct {
		name string
		fn   func(context.Context)
	}{
		{"passive", s.passiveStage},
		{"crawl", s.crawl},
		{"js", s.analyzeJS},
		{"swagger", s.swaggerStage},
		{"brute", s.brute},
		{"derived", s.derive},
		{"verify", s.verifyCandidates},
	}
	for _, st := range stages {
		if !s.cfg.Stage(st.name) {
			continue
		}
		if ctx.Err() != nil {
			s.recordErr("interrupted: " + ctx.Err().Error())
			break
		}
		begin := s.beginStage(st.name)
		st.fn(ctx)
		s.endStage(st.name, begin)
	}
	return s.result()
}

// ---- URL handling ----

// abs resolves p beneath the target's base path.
func (s *Scanner) abs(p string) string {
	if p == "" {
		p = "/"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := *s.root
	u.Path = core.NormalizePath(s.base + p)
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

// resolve turns a discovered reference into a same-host absolute URL. Leading
// slashes are site-root absolute, matching URL and robots.txt semantics.
func (s *Scanner) resolve(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	if strings.HasPrefix(raw, "//") {
		raw = s.root.Scheme + ":" + raw
	}
	if hasPlaceholder(raw) {
		return "", false
	}
	if u, err := url.Parse(raw); err == nil && u.Scheme != "" {
		if u.Scheme != "http" && u.Scheme != "https" {
			return "", false
		}
		if !core.SameHost(u.Host, s.root.Host) {
			return "", false
		}
		u.Path = core.NormalizePath(u.Path)
		u.RawPath = ""
		u.RawQuery = ""
		u.Fragment = ""
		if u.Path == "/" {
			return "", false
		}
		return u.String(), true
	}
	p := core.NormalizePath(raw)
	if p == "/" {
		return "", false
	}
	u := *s.root
	u.Path = p
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	return u.String(), true
}

func (s *Scanner) addCandidate(raw, source string) {
	u, ok := s.resolve(raw)
	if !ok {
		return
	}
	if core.IsAssetPath(u) {
		return
	}
	key := core.CanonicalURL(u)
	if key == core.CanonicalURL(s.abs("/")) {
		return
	}

	s.candMu.Lock()
	c := s.cands[key]
	if c == nil {
		c = &candidate{url: key, sources: make(map[string]bool)}
		s.cands[key] = c
		s.candOrder = append(s.candOrder, key)
	}
	if source != "" {
		c.sources[source] = true
	}
	s.candMu.Unlock()

	if isJSURL(key) {
		s.addJS(key, source)
	}
	if isSwaggerLike(key) {
		s.noteSwagger(key, source)
	}
}

func (s *Scanner) addJS(raw, source string) {
	u, ok := s.resolve(raw)
	if !ok {
		return
	}
	if !strings.HasSuffix(strings.ToLower(u), ".js") {
		return
	}
	s.jsMu.Lock()
	if _, exists := s.jsURLs[u]; !exists {
		s.jsURLs[u] = source
		s.jsOrder = append(s.jsOrder, u)
	}
	s.jsMu.Unlock()
}

func (s *Scanner) noteSwagger(raw, source string) {
	u, ok := s.resolve(raw)
	if !ok {
		return
	}
	s.swagMu.Lock()
	if _, exists := s.swagURLs[u]; !exists {
		s.swagURLs[u] = source
	}
	s.swagMu.Unlock()
}

func (s *Scanner) addEndpoint(ep extract.SwaggerEndpoint, docURL, verifiedURL string, basePath string) {
	key := ep.Method + " " + ep.Path
	s.epMu.Lock()
	if _, exists := s.endpoints[key]; !exists {
		tags := append([]string(nil), ep.Tags...)
		params := append([]string(nil), ep.Params...)
		s.endpoints[key] = &core.Endpoint{
			Path:        ep.Path,
			Method:      ep.Method,
			Summary:     ep.Summary,
			OperationID: ep.OperationID,
			Tags:        tags,
			Params:      params,
			DocURL:      docURL,
			VerifiedURL: verifiedURL,
			BasePath:    basePath,
		}
	}
	s.epMu.Unlock()
	s.addCandidate(verifiedURL, "swagger")
}

func (s *Scanner) endpointList() []core.Endpoint {
	s.epMu.Lock()
	out := make([]core.Endpoint, 0, len(s.endpoints))
	for _, e := range s.endpoints {
		out = append(out, *e)
	}
	s.epMu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path == out[j].Path {
			return out[i].Method < out[j].Method
		}
		return out[i].Path < out[j].Path
	})
	return out
}

func (s *Scanner) verifyCandidates(ctx context.Context) {
	items := s.candSnapshot()
	s.logf("verifying %d discovered candidates", len(items))
	runBatch(ctx, s, items, func(ctx context.Context, c candItem) {
		if _, err := s.prober.Probe(ctx, c.url, 0, c.sources...); err != nil {
			s.recordErr("verify " + c.url + ": " + err.Error())
		}
	})
}

func (s *Scanner) candSnapshot() []candItem {
	s.candMu.Lock()
	defer s.candMu.Unlock()
	out := make([]candItem, 0, len(s.candOrder))
	for _, key := range s.candOrder {
		c := s.cands[key]
		if c == nil {
			continue
		}
		srcs := make([]string, 0, len(c.sources))
		for src := range c.sources {
			srcs = append(srcs, src)
		}
		sort.Strings(srcs)
		out = append(out, candItem{url: c.url, sources: srcs})
	}
	return out
}

// ---- concurrency & limits ----

func (s *Scanner) limitReached() bool {
	if s.cfg.MaxRequests <= 0 {
		return false
	}
	if s.prober.Requests() >= int64(s.cfg.MaxRequests) {
		if s.limitWarned.CompareAndSwap(false, true) {
			fmt.Fprintf(os.Stderr, "[dscan] request limit %d reached, stopping discovery\n", s.cfg.MaxRequests)
		}
		return true
	}
	return false
}

func runBatch[T any](ctx context.Context, s *Scanner, items []T, fn func(context.Context, T)) {
	if len(items) == 0 {
		return
	}
	workers := s.cfg.Threads
	if workers < 1 {
		workers = 1
	}
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
loop:
	for _, item := range items {
		if ctx.Err() != nil || s.limitReached() {
			break
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			break loop
		}
		wg.Add(1)
		go func(it T) {
			defer wg.Done()
			defer func() { <-sem }()
			if ctx.Err() != nil {
				return
			}
			fn(ctx, it)
		}(item)
	}
	wg.Wait()
}

// ---- bookkeeping ----

func (s *Scanner) recordErr(msg string) {
	s.errMu.Lock()
	if len(s.errs) < 200 {
		s.errs = append(s.errs, msg)
	}
	s.errMu.Unlock()
	s.logf("error: %s", msg)
}

func (s *Scanner) claimBrute(u string) bool {
	s.bruteMu.Lock()
	defer s.bruteMu.Unlock()
	if s.bruteSeen[u] {
		return false
	}
	s.bruteSeen[u] = true
	return true
}

func (s *Scanner) claimCrawl(u string) bool {
	s.crawlMu.Lock()
	defer s.crawlMu.Unlock()
	if s.crawlSeen[u] {
		return false
	}
	s.crawlSeen[u] = true
	return true
}

func (s *Scanner) claimJS(u string) bool {
	s.jsMu.Lock()
	defer s.jsMu.Unlock()
	if s.jsVisited[u] {
		return false
	}
	s.jsVisited[u] = true
	return true
}

func (s *Scanner) recordJSSource(js core.JSSource) {
	s.jsMu.Lock()
	s.jsSources = append(s.jsSources, js)
	s.jsMu.Unlock()
}

func (s *Scanner) addPassive(category, value string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return
	}
	s.passiveMu.Lock()
	defer s.passiveMu.Unlock()
	switch category {
	case "robots":
		if s.robotsSeen[value] {
			return
		}
		s.robotsSeen[value] = true
		s.passive.Robots = append(s.passive.Robots, value)
	case "sitemap":
		if s.sitemapSeen[value] {
			return
		}
		s.sitemapSeen[value] = true
		s.passive.Sitemap = append(s.passive.Sitemap, value)
	case "wayback":
		if s.waybackSeen[value] {
			return
		}
		s.waybackSeen[value] = true
		s.passive.Wayback = append(s.passive.Wayback, value)
	}
}

func (s *Scanner) passiveSnapshot() core.Passive {
	s.passiveMu.Lock()
	defer s.passiveMu.Unlock()
	return core.Passive{
		Robots:  append([]string(nil), s.passive.Robots...),
		Sitemap: append([]string(nil), s.passive.Sitemap...),
		Wayback: append([]string(nil), s.passive.Wayback...),
	}
}

func (s *Scanner) jsSnapshot() []core.JSSource {
	s.jsMu.Lock()
	out := append([]core.JSSource(nil), s.jsSources...)
	s.jsMu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].URL < out[j].URL })
	return out
}

func (s *Scanner) jsQueue() []string {
	s.jsMu.Lock()
	defer s.jsMu.Unlock()
	return append([]string(nil), s.jsOrder...)
}

func (s *Scanner) swaggerQueue() []string {
	s.swagMu.Lock()
	defer s.swagMu.Unlock()
	out := make([]string, 0, len(s.swagURLs))
	for u := range s.swagURLs {
		out = append(out, u)
	}
	sort.Strings(out)
	return out
}

// ---- result assembly ----

func (s *Scanner) result() core.TargetResult {
	end := time.Now()
	findings := s.prober.Accepted()
	endpoints := s.endpointList()
	for i := range endpoints {
		if f := s.prober.Lookup(endpoints[i].VerifiedURL); f != nil {
			endpoints[i].Status = f.Status
			continue
		}
		alt := s.abs(endpoints[i].Path)
		if f := s.prober.Lookup(alt); f != nil {
			endpoints[i].Status = f.Status
			endpoints[i].VerifiedURL = alt
		}
	}
	js := s.jsSnapshot()

	summary := core.Summary{
		Requests:        int(s.prober.Requests()),
		Errors:          int(s.prober.Errors()),
		Findings:        len(findings),
		Endpoints:       len(endpoints),
		JSSources:       len(js),
		Soft404Filtered: int(s.prober.SoftHits()),
		WAFHits:         int(s.prober.WAFHits()),
		BySource:        make(map[string]int),
		ByStatus:        make(map[string]int),
	}
	for _, f := range findings {
		for _, src := range f.Source {
			summary.BySource[src]++
		}
	}
	for code, n := range s.prober.StatusCounts() {
		summary.ByStatus[strconv.Itoa(code)] = n
	}

	s.errMu.Lock()
	errs := append([]string(nil), s.errs...)
	s.errMu.Unlock()

	return core.TargetResult{
		Target:     s.root.String(),
		StartedAt:  s.start.Format(time.RFC3339),
		FinishedAt: end.Format(time.RFC3339),
		DurationMS: end.Sub(s.start).Milliseconds(),
		Summary:    summary,
		Findings:   findings,
		Endpoints:  endpoints,
		JSSources:  js,
		Passive:    s.passiveSnapshot(),
		Errors:     errs,
	}
}

// ---- logging & progress ----

func (s *Scanner) logf(format string, args ...any) {
	if s.cfg.Quiet || !s.cfg.Verbose {
		return
	}
	fmt.Fprintf(os.Stderr, "[dscan] "+format+"\n", args...)
}

func (s *Scanner) beginStage(name string) time.Time {
	if !s.cfg.Quiet && s.cfg.Verbose {
		fmt.Fprintf(os.Stderr, "[dscan] stage %-8s ...\n", name)
	}
	return time.Now()
}

func (s *Scanner) endStage(name string, begin time.Time) {
	if !s.cfg.Quiet && s.cfg.Verbose {
		fmt.Fprintf(os.Stderr, "[dscan] stage %-8s done in %s\n", name, time.Since(begin).Round(time.Millisecond))
	}
}

func (s *Scanner) startProgress() func() {
	if s.cfg.Quiet {
		return func() {}
	}
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				fmt.Fprintf(os.Stderr, "[dscan] %d requests, %d findings, %d candidates\n",
					s.prober.Requests(), s.prober.AcceptedCount(), len(s.candSnapshot()))
			}
		}
	}()
	return func() { close(done) }
}

func dedupeWords(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, w := range in {
		w = strings.TrimSpace(w)
		if w == "" {
			continue
		}
		w = strings.TrimPrefix(w, "/")
		if w == "" {
			continue
		}
		if _, ok := seen[w]; ok {
			continue
		}
		seen[w] = struct{}{}
		out = append(out, w)
	}
	return out
}

func hasPlaceholder(s string) bool {
	return strings.ContainsAny(s, "{}<>|*") || strings.Contains(s, "${") || strings.Contains(s, "'") || strings.Contains(s, `"`)
}

func isJSURL(u string) bool {
	return strings.HasSuffix(strings.ToLower(u), ".js")
}

func isSwaggerLike(u string) bool {
	low := strings.ToLower(u)
	return strings.Contains(low, "swagger") || strings.Contains(low, "api-docs") ||
		strings.Contains(low, "openapi") || strings.Contains(low, "/swagger-resources")
}
