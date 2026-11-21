package scan

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"dscan/internal/core"
)

func (s *Scanner) calibrate(ctx context.Context) {
	rnd := fmt.Sprintf("__dscan_%x", time.Now().UnixNano())
	bare, err1 := s.prober.Client().Do(ctx, "GET", s.abs("/"+rnd))
	ext, err2 := s.prober.Client().Do(ctx, "GET", s.abs("/"+rnd+".html"))
	if err1 != nil || err2 != nil {
		s.logf("calibration skipped: %v / %v", err1, err2)
		return
	}
	if bare.StatusCode == 429 || ext.StatusCode == 429 {
		s.logf("calibration skipped: rate limited")
		return
	}
	s.soft.Set(bare, ext)
	if s.soft.Wildcard() {
		s.logf("wildcard 2xx detected (status %d); soft-404 filtering enabled", s.soft.BaselineStatus())
	} else {
		s.logf("calibration baseline status %d", s.soft.BaselineStatus())
	}
}

func (s *Scanner) brute(ctx context.Context) {
	if len(s.words) == 0 {
		s.logf("brute skipped: empty wordlist")
		return
	}
	dirs := []string{s.abs("/")}
	for depth := 1; depth <= s.cfg.Depth && ctx.Err() == nil; depth++ {
		tasks := make([]string, 0, len(dirs)*len(s.words))
		for _, d := range dirs {
			for _, w := range s.words {
				if hasPlaceholder(w) {
					continue
				}
				u, err := core.JoinURLPath(d, w)
				if err != nil {
					continue
				}
				u = core.CanonicalURL(u)
				if s.claimBrute(u) {
					tasks = append(tasks, u)
				}
				if core.HasExtension(w) {
					continue
				}
				for _, ext := range s.cfg.Extensions {
					ext = strings.TrimSpace(strings.TrimPrefix(ext, "."))
					if ext == "" {
						continue
					}
					eu, err := core.JoinURLPath(d, w+"."+ext)
					if err != nil {
						continue
					}
					eu = core.CanonicalURL(eu)
					if s.claimBrute(eu) {
						tasks = append(tasks, eu)
					}
				}
				if len(tasks) >= 200000 {
					break
				}
			}
			if len(tasks) >= 200000 {
				break
			}
		}
		if len(tasks) == 0 {
			break
		}
		s.logf("brute depth %d: %d requests over %d directories", depth, len(tasks), len(dirs))

		var mu sync.Mutex
		var nextDirs []string
		runBatch(ctx, s, tasks, func(ctx context.Context, u string) {
			f, err := s.prober.Probe(ctx, u, depth, "dir")
			if err != nil {
				s.recordErr("dir " + u + ": " + err.Error())
				return
			}
			if f == nil || depth >= s.cfg.Depth || !core.IsDirLike(f) {
				return
			}
			du, ok := core.DirURL(f)
			if !ok {
				return
			}
			mu.Lock()
			nextDirs = append(nextDirs, du)
			mu.Unlock()
		})
		dirs = s.uniqueDirs(nextDirs)
	}
}

func (s *Scanner) uniqueDirs(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, d := range in {
		d = core.CanonicalURL(d)
		if !strings.HasSuffix(d, "/") {
			d += "/"
		}
		if seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	return out
}
