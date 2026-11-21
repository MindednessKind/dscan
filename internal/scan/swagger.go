package scan

import (
	"context"
	"net/url"
	"strings"
	"sync"

	"dscan/internal/core"
	"dscan/internal/extract"
	"dscan/internal/wordlist"
)

func (s *Scanner) swaggerStage(ctx context.Context) {
	queue := make([]string, 0, 64)
	for _, p := range wordlist.SwaggerPaths() {
		queue = append(queue, s.abs("/"+p))
	}
	queue = append(queue, s.swaggerQueue()...)

	seen := make(map[string]bool)
	followed := 0

	for len(queue) > 0 && ctx.Err() == nil {
		batch := queue
		queue = nil
		var mu sync.Mutex

		runBatch(ctx, s, batch, func(ctx context.Context, raw string) {
			u, ok := s.resolve(raw)
			if !ok {
				return
			}
			key := core.CanonicalURL(u)
			mu.Lock()
			if seen[key] {
				mu.Unlock()
				return
			}
			seen[key] = true
			mu.Unlock()

			f, body, err := s.prober.Fetch(ctx, u, 0, "swagger")
			if err != nil || f == nil || len(body) == 0 {
				return
			}

			doc, perr := extract.ParseSwagger(body, f.URL)
			if perr != nil {
				for _, fu := range extract.SwaggerFollowURLs(body) {
					resolved, ok := s.resolveRelative(f.URL, fu)
					if !ok {
						continue
					}
					mu.Lock()
					if followed < 50 {
						followed++
						queue = append(queue, resolved)
					}
					mu.Unlock()
				}
				return
			}
			if len(doc.Endpoints) == 0 {
				return
			}
			s.logf("swagger %s: %d endpoints (base %q)", f.URL, len(doc.Endpoints), doc.BasePath)
			for _, ep := range doc.Endpoints {
				verified := s.abs(ep.Path)
				if resolved, ok := s.resolve(ep.Path); ok {
					verified = resolved
				}
				s.addEndpoint(ep, doc.DocURL, verified, doc.BasePath)
				if alt := s.abs(ep.Path); alt != verified {
					s.addCandidate(alt, "swagger")
				}
			}
			if doc.BasePath != "" {
				s.addCandidate(s.abs(doc.BasePath), "swagger")
			}
		})
	}
}

func (s *Scanner) resolveRelative(baseURL, ref string) (string, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", false
	}
	b, err := url.Parse(baseURL)
	if err != nil {
		return "", false
	}
	u, err := b.Parse(ref)
	if err != nil {
		return "", false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", false
	}
	if !core.SameHost(u.Host, s.root.Host) {
		return "", false
	}
	return s.resolve(u.String())
}
