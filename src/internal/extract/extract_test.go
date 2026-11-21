package extract

import (
	"net/url"
	"strings"
	"testing"
)

func TestParseRobots(t *testing.T) {
	paths, sitemaps := ParseRobots([]byte("User-agent: *\nDisallow: /secret-admin\nAllow: /public/*\nDisallow: /\nSitemap: https://example.com/sitemap.xml\n"))
	if len(paths) != 2 || paths[0] != "/secret-admin" || paths[1] != "/public/" {
		t.Fatalf("unexpected paths: %#v", paths)
	}
	if len(sitemaps) != 1 || sitemaps[0] != "https://example.com/sitemap.xml" {
		t.Fatalf("unexpected sitemaps: %#v", sitemaps)
	}
}

func TestSitemapLocs(t *testing.T) {
	body := []byte(`<?xml version="1.0"?><urlset><url><loc>https://example.com/a</loc></url><url><loc><![CDATA[https://example.com/b]]></loc></url></urlset>`)
	locs := SitemapLocs(body)
	if len(locs) != 2 || locs[0] != "https://example.com/a" || locs[1] != "https://example.com/b" {
		t.Fatalf("unexpected locs: %#v", locs)
	}
}

func TestLinksAndScripts(t *testing.T) {
	base, _ := url.Parse("https://example.com/dir/page.html")
	body := []byte(`<html><a href="/a">a</a><a href="b.html">b</a><script src="/static/app.js"></script><style>x{background:url('/img/x.png')}</style></html>`)
	links := Links(base, body)
	for _, want := range []string{"https://example.com/a", "https://example.com/dir/b.html", "https://example.com/img/x.png"} {
		if !contains(links, want) {
			t.Fatalf("missing link %s in %#v", want, links)
		}
	}
	scripts := Scripts(base, body)
	if len(scripts) != 1 || scripts[0] != "https://example.com/static/app.js" {
		t.Fatalf("unexpected scripts: %#v", scripts)
	}
}

func TestJSPaths(t *testing.T) {
	base, _ := url.Parse("https://example.com/static/app.js")
	js := []byte(`fetch("/api/v1/users");var u='/admin/panel';axios.get("api/v2/orders");var e="\/escaped\/path";var x="/hidden-panel";`)
	paths := JSPaths(base, js)
	for _, want := range []string{
		"https://example.com/api/v1/users",
		"https://example.com/admin/panel",
		"https://example.com/escaped/path",
		"https://example.com/hidden-panel",
	} {
		if !contains(paths, want) {
			t.Fatalf("missing %s in %#v", want, paths)
		}
	}
	// A relative reference is expanded both against the script and the origin.
	if !contains(paths, "https://example.com/static/api/v2/orders") || !contains(paths, "https://example.com/api/v2/orders") {
		t.Fatalf("relative ref not expanded both ways: %#v", paths)
	}
}

func TestJSFiles(t *testing.T) {
	base, _ := url.Parse("https://example.com/static/app.js")
	js := []byte(`import("static/js/chunk-7.js");var a="app.js";var b="https://example.com/other.js";`)
	files := JSFiles(base, js)
	for _, want := range []string{"https://example.com/other.js"} {
		if !contains(files, want) {
			t.Fatalf("missing %s in %#v", want, files)
		}
	}
	found := false
	for _, f := range files {
		if strings.HasSuffix(f, "/static/js/chunk-7.js") {
			found = true
		}
	}
	if !found {
		t.Fatalf("chunk not found in %#v", files)
	}
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}
