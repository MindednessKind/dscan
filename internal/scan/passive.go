package scan

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"dscan/internal/core"
	"dscan/internal/extract"
)

func (s *Scanner) passiveStage(ctx context.Context) {
	f, body, err := s.prober.Fetch(ctx, s.abs("/robots.txt"), 0, "robots")
	if err == nil && f != nil && len(body) > 0 {
		paths, sitemaps := extract.ParseRobots(body)
		for _, p := range paths {
			parsed, perr := url.Parse(p)
			if perr == nil {
				s.addPassive("robots", parsed.Path)
			} else {
				s.addPassive("robots", core.NormalizePath(p))
			}
			s.addCandidate(p, "robots")
		}
		for _, sm := range sitemaps {
			s.fetchSitemap(ctx, sm, 0)
		}
	}

	if len(s.passiveSnapshot().Sitemap) == 0 {
		s.fetchSitemap(ctx, s.abs("/sitemap.xml"), 0)
	}
	if s.cfg.Wayback {
		s.wayback(ctx)
	}
}

func (s *Scanner) fetchSitemap(ctx context.Context, raw string, depth int) {
	if depth > 3 || ctx.Err() != nil {
		return
	}
	u, ok := s.resolve(raw)
	if !ok {
		return
	}
	s.passiveMu.Lock()
	if s.sitemapDocs[u] {
		s.passiveMu.Unlock()
		return
	}
	s.sitemapDocs[u] = true
	s.passiveMu.Unlock()

	f, body, err := s.prober.Fetch(ctx, u, 0, "sitemap")
	if err != nil || f == nil || len(body) == 0 {
		return
	}
	locs := extract.SitemapLocs(body)
	s.logf("sitemap %s: %d entries", u, len(locs))
	isIndex := strings.Contains(strings.ToLower(string(body)), "<sitemapindex")
	for i, loc := range locs {
		if i >= 5000 {
			break
		}
		lu, ok := s.resolve(loc)
		if !ok {
			continue
		}
		if isIndex {
			s.fetchSitemap(ctx, lu, depth+1)
			continue
		}
		if pu, err := url.Parse(lu); err == nil {
			s.addPassive("sitemap", pu.Path)
		}
		s.addCandidate(lu, "sitemap")
	}
}

func (s *Scanner) wayback(ctx context.Context) {
	q := url.Values{}
	q.Set("url", s.root.Host+"/*")
	q.Set("output", "json")
	q.Set("fl", "original")
	q.Set("collapse", "urlkey")
	q.Set("limit", "2000")
	q.Set("filter", "statuscode:200")
	api := "https://web.archive.org/cdx/search/cdx?" + q.Encode()

	wctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, err := s.prober.Client().Do(wctx, "GET", api)
	if err != nil || resp.StatusCode != 200 {
		s.logf("wayback skipped: %v", err)
		return
	}
	var rows [][]string
	if err := json.Unmarshal(resp.Body, &rows); err != nil {
		s.logf("wayback skipped: %v", err)
		return
	}
	count := 0
	for _, row := range rows {
		if len(row) == 0 || row[0] == "original" {
			continue
		}
		pu, err := url.Parse(row[0])
		if err != nil || !core.SameHost(pu.Host, s.root.Host) {
			continue
		}
		s.addPassive("wayback", pu.Path)
		s.addCandidate(row[0], "wayback")
		count++
		if count >= 2000 {
			break
		}
	}
	s.logf("wayback: %d historical URLs", count)
}
