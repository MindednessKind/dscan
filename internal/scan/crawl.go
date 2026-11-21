package scan

import (
	"context"
	"net/url"
	"sync"

	"dscan/internal/core"
	"dscan/internal/extract"
)

type crawlTask struct {
	url   string
	depth int
}

func (s *Scanner) crawl(ctx context.Context) {
	rootURL := s.abs("/")
	s.claimCrawl(core.CanonicalURL(rootURL))
	frontier := []crawlTask{{url: rootURL, depth: 0}}

	for len(frontier) > 0 && ctx.Err() == nil {
		var next []crawlTask
		var mu sync.Mutex

		runBatch(ctx, s, frontier, func(ctx context.Context, t crawlTask) {
			f, body, err := s.prober.Fetch(ctx, t.url, t.depth, "crawl")
			if err != nil || f == nil || len(body) == 0 {
				return
			}
			if !extract.LooksHTML(f.ContentType, body) {
				return
			}
			base, perr := url.Parse(f.URL)
			if perr != nil {
				return
			}

			links := extract.Links(base, body)
			for _, link := range links {
				s.addCandidate(link, "crawl")
				if t.depth >= s.cfg.CrawlDepth || !core.MaybeHTMLPath(link) {
					continue
				}
				key := core.CanonicalURL(link)
				if s.claimCrawl(key) {
					mu.Lock()
					next = append(next, crawlTask{url: key, depth: t.depth + 1})
					mu.Unlock()
				}
			}

			for _, jsURL := range extract.Scripts(base, body) {
				s.addCandidate(jsURL, "crawl")
				s.addJS(jsURL, "crawl")
			}

			var inlinePaths []string
			for _, inline := range extract.InlineScripts(body) {
				if len(inline) > 4<<20 {
					continue
				}
				paths := extract.JSPaths(base, []byte(inline))
				for _, p := range paths {
					s.addCandidate(p, "js")
				}
				inlinePaths = append(inlinePaths, paths...)
			}
			if len(inlinePaths) > 0 {
				s.recordJSSource(core.JSSource{
					URL:    f.URL,
					Status: f.Status,
					Length: f.Length,
					Paths:  inlinePaths,
					Inline: true,
				})
			}
		})
		frontier = next
	}
}

func (s *Scanner) analyzeJS(ctx context.Context) {
	queue := s.jsQueue()
	if len(queue) == 0 {
		s.logf("no JavaScript resources discovered")
		return
	}
	maxFiles := s.cfg.MaxJSFiles
	processed := 0

	for len(queue) > 0 && ctx.Err() == nil {
		limit := len(queue)
		if maxFiles > 0 && processed+limit > maxFiles {
			limit = maxFiles - processed
		}
		if limit <= 0 {
			break
		}
		batch := queue[:limit]
		queue = queue[limit:]

		var mu sync.Mutex
		var next []string
		runBatch(ctx, s, batch, func(ctx context.Context, raw string) {
			if !s.claimJS(core.CanonicalURL(raw)) {
				return
			}
			f, body, err := s.prober.Fetch(ctx, raw, 0, "js")
			if err != nil || f == nil || len(body) == 0 {
				return
			}
			base, perr := url.Parse(f.URL)
			if perr != nil {
				return
			}

			paths := extract.JSPaths(base, body)
			for _, p := range paths {
				s.addCandidate(p, "js")
			}
			chunks := extract.JSFiles(base, body)
			for _, c := range chunks {
				s.addCandidate(c, "js")
				s.addJS(c, "js")
				mu.Lock()
				next = append(next, c)
				mu.Unlock()
			}
			if sm := extract.SourceMapURL(body); sm != "" {
				if u, err := base.Parse(sm); err == nil {
					s.addCandidate(u.String(), "js")
				}
			}
			s.recordJSSource(core.JSSource{
				URL:    f.URL,
				Status: f.Status,
				Length: f.Length,
				Paths:  paths,
				Chunks: chunks,
			})
		})
		processed += len(batch)
		queue = append(queue, next...)
	}
	s.logf("analyzed %d JavaScript resources", processed)
}
