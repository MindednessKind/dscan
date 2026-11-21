package scan

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"dscan/internal/core"
)

func TestEndToEndDiscovery(t *testing.T) {
	var server *httptest.Server
	mux := http.NewServeMux()

	writeHTML := func(w http.ResponseWriter, body string) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(body))
	}
	writeJS := func(w http.ResponseWriter, body string) {
		w.Header().Set("Content-Type", "application/javascript")
		_, _ = w.Write([]byte(body))
	}
	writeJSON := func(w http.ResponseWriter, body string) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		writeHTML(w, `<html><head><title>Home</title></head><body>
<a href="/about.html">about</a>
<a href="/admin/">admin</a>
<script src="/app.js"></script>
<script>var p="/inline/api/status";</script>
</body></html>`)
	})
	mux.HandleFunc("/admin", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/admin/", http.StatusMovedPermanently)
	})
	mux.HandleFunc("/admin/", func(w http.ResponseWriter, r *http.Request) {
		writeHTML(w, `<html><head><title>Index of /admin</title></head><body><a href="login.php">login</a></body></html>`)
	})
	mux.HandleFunc("/admin/login.php", func(w http.ResponseWriter, r *http.Request) {
		writeHTML(w, `<html><head><title>Admin login</title></head><body>login</body></html>`)
	})
	mux.HandleFunc("/about.html", func(w http.ResponseWriter, r *http.Request) {
		writeHTML(w, `<html><head><title>About</title></head><body>about</body></html>`)
	})
	mux.HandleFunc("/app.js", func(w http.ResponseWriter, r *http.Request) {
		writeJS(w, `fetch("/api/v1/users");var h="/hidden-panel";var c="static/js/chunk-1.js";`)
	})
	mux.HandleFunc("/static/js/chunk-1.js", func(w http.ResponseWriter, r *http.Request) {
		writeJS(w, `var z="/from-chunk";`)
	})
	mux.HandleFunc("/api/v1/users", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"users":[{"id":1}]}`)
	})
	mux.HandleFunc("/hidden-panel", func(w http.ResponseWriter, r *http.Request) {
		writeHTML(w, `<html><head><title>Hidden</title></head><body>hidden</body></html>`)
	})
	mux.HandleFunc("/inline/api/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"status":"ok"}`)
	})
	mux.HandleFunc("/from-chunk", func(w http.ResponseWriter, r *http.Request) {
		writeHTML(w, `<html><head><title>Chunk page</title></head><body>chunk</body></html>`)
	})
	mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprintf(w, "User-agent: *\nDisallow: /secret-admin\nSitemap: %s/sitemap.xml\n", server.URL)
	})
	mux.HandleFunc("/sitemap.xml", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		fmt.Fprintf(w, `<?xml version="1.0"?><urlset><url><loc>%s/sitemap-page</loc></url></urlset>`, server.URL)
	})
	mux.HandleFunc("/sitemap-page", func(w http.ResponseWriter, r *http.Request) {
		writeHTML(w, `<html><head><title>Sitemap page</title></head><body>sitemap</body></html>`)
	})
	mux.HandleFunc("/secret-admin", func(w http.ResponseWriter, r *http.Request) {
		writeHTML(w, `<html><head><title>Secret admin</title></head><body>secret</body></html>`)
	})
	mux.HandleFunc("/swagger.json", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"openapi":"3.0.0","info":{"title":"Demo","version":"1"},"servers":[{"url":"/"}],"paths":{"/orders":{"get":{"summary":"List orders"}}}}`)
	})
	mux.HandleFunc("/orders", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, `{"orders":[]}`)
	})

	server = httptest.NewServer(mux)
	defer server.Close()

	dir := t.TempDir()
	wl := filepath.Join(dir, "wordlist.txt")
	if err := os.WriteFile(wl, []byte("admin\nlogin.php\nsecret-admin\nhidden\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := &core.Config{
		Target:           server.URL,
		Wordlists:        []string{wl},
		NoBuiltin:        true,
		Threads:          12,
		Rate:             0,
		Depth:            2,
		CrawlDepth:       2,
		Timeout:          5,
		Retries:          0,
		MaxJSFiles:       10,
		MaxBody:          1 << 20,
		MatchCodes:       map[int]bool{200: true, 204: true, 301: true, 302: true, 401: true, 403: true, 405: true},
		FilterCodes:      map[int]bool{404: true, 400: true},
		Stages:           map[string]bool{"passive": true, "brute": true, "crawl": true, "js": true, "swagger": true, "derived": true, "verify": true},
		Soft404Tolerance: 5,
		AutoCalibrate:    true,
		Quiet:            true,
	}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	res := s.Run(context.Background())

	for _, path := range []string{
		"/admin",
		"/admin/",
		"/admin/login.php",
		"/about.html",
		"/app.js",
		"/static/js/chunk-1.js",
		"/api/v1/users",
		"/hidden-panel",
		"/inline/api/status",
		"/from-chunk",
		"/secret-admin",
		"/sitemap-page",
		"/swagger.json",
		"/orders",
	} {
		if findPath(res.Findings, path) == nil {
			t.Errorf("missing finding %s; got %v", path, paths(res.Findings))
		}
	}

	if findEndpoint(res.Endpoints, "GET", "/orders") == nil {
		t.Errorf("missing swagger endpoint GET /orders; got %+v", res.Endpoints)
	} else if ep := findEndpoint(res.Endpoints, "GET", "/orders"); ep.Status != 200 {
		t.Errorf("endpoint /orders status = %d, want 200", ep.Status)
	}

	foundRobot := false
	for _, p := range res.Passive.Robots {
		if p == "/secret-admin" {
			foundRobot = true
		}
	}
	if !foundRobot {
		t.Errorf("robots path missing: %+v", res.Passive.Robots)
	}

	if res.Summary.Findings < 10 {
		t.Errorf("too few findings: %d", res.Summary.Findings)
	}
	if res.Summary.Requests == 0 {
		t.Error("no requests recorded")
	}
}

func TestSoft404Suppression(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html><head><title>Not found</title></head><body>Sorry, nothing here</body></html>"))
	}))
	defer server.Close()

	dir := t.TempDir()
	wl := filepath.Join(dir, "wl.txt")
	_ = os.WriteFile(wl, []byte("a\nb\nc\n"), 0o644)

	cfg := &core.Config{
		Target:        server.URL,
		Wordlists:     []string{wl},
		NoBuiltin:     true,
		Threads:       4,
		Depth:         1,
		CrawlDepth:    0,
		Timeout:       5,
		MaxBody:       1 << 20,
		MatchCodes:    map[int]bool{200: true},
		FilterCodes:   map[int]bool{404: true},
		Stages:        map[string]bool{"brute": true},
		AutoCalibrate: true,
		Quiet:         true,
	}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	res := s.Run(context.Background())
	if len(res.Findings) != 0 {
		t.Fatalf("wildcard 200 should be suppressed, got %d findings", len(res.Findings))
	}
	if res.Summary.Soft404Filtered == 0 {
		t.Fatal("expected soft-404 detections to be counted")
	}
}

func findPath(findings []*core.Finding, path string) *core.Finding {
	for _, f := range findings {
		if f.Path == path {
			return f
		}
	}
	return nil
}

func findEndpoint(eps []core.Endpoint, method, path string) *core.Endpoint {
	for i := range eps {
		if eps[i].Method == method && eps[i].Path == path {
			return &eps[i]
		}
	}
	return nil
}

func paths(findings []*core.Finding) []string {
	out := make([]string, 0, len(findings))
	for _, f := range findings {
		out = append(out, f.Path)
	}
	return out
}
