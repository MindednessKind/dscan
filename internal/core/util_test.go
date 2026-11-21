package core

import "testing"

func TestNormalizePath(t *testing.T) {
	cases := map[string]string{
		`\/api\/v1?x=1`: "/api/v1",
		"a//b/":         "/a/b/",
		`/admin/`:       "/admin/",
		"":              "/",
		"/a/./b/../c":   "/a/c",
		"//etc//passwd": "/etc/passwd",
	}
	for in, want := range cases {
		if got := NormalizePath(in); got != want {
			t.Errorf("NormalizePath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCanonicalURL(t *testing.T) {
	got := CanonicalURL("HTTPS://Example.COM/a//b/?q=1#frag")
	if got != "https://example.com/a/b/" {
		t.Fatalf("unexpected canonical: %q", got)
	}
}

func TestNormalizeBodyMasksVariants(t *testing.T) {
	got := NormalizeBody([]byte("<html><body>Error 404: request 8812 at 10:33</body></html>"))
	if got != "error #: request # at #:#" {
		t.Fatalf("unexpected normalized body: %q", got)
	}
}

func TestIsDirLike(t *testing.T) {
	if !IsDirLike(&Finding{Path: "/admin", Status: 301, Redirect: "/admin/"}) {
		t.Fatal("301 to trailing slash should be a directory")
	}
	if !IsDirLike(&Finding{Path: "/admin/", Status: 200}) {
		t.Fatal("200 trailing slash should be a directory")
	}
	if IsDirLike(&Finding{Path: "/index.php", Status: 200}) {
		t.Fatal("a plain file is not a directory")
	}
}

func TestDirURL(t *testing.T) {
	u, ok := DirURL(&Finding{URL: "https://example.com/app/admin"})
	if !ok || u != "https://example.com/app/admin/" {
		t.Fatalf("unexpected dir url: %q %v", u, ok)
	}
}

func TestInferTags(t *testing.T) {
	root := inferTags(&Finding{Path: "/", Status: 200}, []byte("<html><title>Home</title></html>"))
	for _, tag := range root {
		if tag == "dotfile" {
			t.Fatal("root path must not be tagged dotfile")
		}
	}
	env := inferTags(&Finding{Path: "/.env", Status: 200}, nil)
	if !hasTag(env, "dotfile") || !hasTag(env, "env") {
		t.Fatalf("unexpected .env tags: %#v", env)
	}
}

func hasTag(tags []string, want string) bool {
	for _, tag := range tags {
		if tag == want {
			return true
		}
	}
	return false
}
