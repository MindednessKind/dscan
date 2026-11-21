package scan

import (
	"context"
	"path"
	"strings"

	"dscan/internal/core"
	"dscan/internal/wordlist"
)

func (s *Scanner) derive(_ context.Context) {
	for _, p := range wordlist.Sensitive() {
		s.addCandidate(s.abs("/"+p), "derived")
	}

	findings := s.prober.Accepted()
	suffixes := []string{".bak", ".old", ".orig", ".save", ".swp", ".tmp", ".zip", ".tar.gz", ".sql", ".1", "~"}
	count := 0
	for _, f := range findings {
		if count >= 3000 {
			break
		}
		p := f.Path
		if p == "" || strings.HasSuffix(p, "/") || core.IsAssetPath(p) || !core.HasExtension(p) {
			continue
		}
		for _, suf := range suffixes {
			s.addCandidate(p+suf, "derived")
			count++
		}
		dir := path.Dir(p)
		base := path.Base(p)
		s.addCandidate(dir+"/."+base+".swp", "derived")
		count++
	}
	s.logf("derived %d backup/swap candidates", count)
}
