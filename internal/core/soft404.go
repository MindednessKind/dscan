package core

import (
	"crypto/sha1"
	"encoding/hex"
	"sync"
)

type baseline struct {
	status int
	length int
	hash   string
	title  string
}

// Soft404 detects wildcard responses: targets that answer 200 (or custom 404)
// for every path. It compares candidates with a random-path calibration.
type Soft404 struct {
	mu       sync.Mutex
	enabled  bool
	tol      int
	bare     *baseline
	withExt  *baseline
	detected int64
}

// NewSoft404 builds the comparator. tol is the allowed body-length delta.
func NewSoft404(tol int) *Soft404 {
	if tol < 0 {
		tol = 0
	}
	return &Soft404{tol: tol}
}

// Set stores calibration responses for extension-less and extension paths.
func (s *Soft404) Set(bare, withExt *Response) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bare = newBaseline(bare)
	s.withExt = newBaseline(withExt)
	s.enabled = s.bare != nil
}

func newBaseline(r *Response) *baseline {
	if r == nil {
		return nil
	}
	return &baseline{
		status: r.StatusCode,
		length: len(r.Body),
		hash:   bodyHash(r.Body),
		title:  StripHTMLTitle(r.Body),
	}
}

func bodyHash(body []byte) string {
	h := sha1.Sum([]byte(NormalizeBody(body)))
	return hex.EncodeToString(h[:])
}

// Enabled reports whether calibration succeeded.
func (s *Soft404) Enabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.enabled
}

// BaselineStatus returns the calibration status code (0 if disabled).
func (s *Soft404) BaselineStatus() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bare == nil {
		return 0
	}
	return s.bare.status
}

// Wildcard reports whether calibration found a 2xx catch-all.
func (s *Soft404) Wildcard() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bare == nil {
		return false
	}
	return s.bare.status >= 200 && s.bare.status < 300
}

// Detected returns the number of findings suppressed as soft-404.
func (s *Soft404) Detected() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.detected
}

// IsSoft reports whether f looks identical to the calibration response.
func (s *Soft404) IsSoft(f *Finding, body []byte) bool {
	if f == nil {
		return false
	}
	s.mu.Lock()
	enabled := s.enabled
	tol := s.tol
	b := s.bare
	if HasExtension(f.Path) && s.withExt != nil {
		b = s.withExt
	}
	s.mu.Unlock()
	if !enabled || b == nil {
		return false
	}
	if f.Status != b.status {
		return false
	}
	length := f.Length
	if len(body) > 0 {
		length = len(body)
	}
	diff := length - b.length
	if diff < 0 {
		diff = -diff
	}
	soft := false
	switch {
	case diff <= tol:
		soft = true
	case bodyHash(body) == b.hash:
		soft = true
	case f.Title != "" && f.Title == b.title:
		soft = true
	}
	if soft {
		s.mu.Lock()
		s.detected++
		s.mu.Unlock()
	}
	return soft
}
