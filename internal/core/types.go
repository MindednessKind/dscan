package core

// Version is the tool version embedded in every report.
const Version = "1.0.0"

// Config holds one target's scan configuration.
type Config struct {
	Target           string
	Wordlists        []string
	Extensions       []string
	Threads          int
	Rate             int
	Depth            int
	CrawlDepth       int
	Timeout          int
	Retries          int
	MaxRequests      int
	MaxJSFiles       int
	MaxBody          int64
	MatchCodes       map[int]bool
	FilterCodes      map[int]bool
	Headers          []string
	Cookie           string
	Proxy            string
	Insecure         bool
	RandomAgent      bool
	UserAgent        string
	Stages           map[string]bool
	Wayback          bool
	Soft404Tolerance int
	AutoCalibrate    bool
	NoBuiltin        bool
	Verbose          bool
	Quiet            bool
	FollowRedirects  bool
}

// Stage reports whether a named discovery stage is enabled.
func (c *Config) Stage(name string) bool {
	if c.Stages == nil {
		return true
	}
	v, ok := c.Stages[name]
	return ok && v
}

// MatchCode reports whether a status code is kept as a finding.
func (c *Config) MatchCode(code int) bool { return c.MatchCodes[code] }

// FilterCode reports whether a status code is dropped as negative noise.
func (c *Config) FilterCode(code int) bool { return c.FilterCodes[code] }

// Finding is one normalized discovered URL.
type Finding struct {
	URL         string   `json:"url"`
	Host        string   `json:"host"`
	Path        string   `json:"path"`
	Method      string   `json:"method"`
	Status      int      `json:"status"`
	Length      int      `json:"length"`
	Words       int      `json:"words"`
	Lines       int      `json:"lines"`
	ContentType string   `json:"content_type,omitempty"`
	Server      string   `json:"server,omitempty"`
	PoweredBy   string   `json:"powered_by,omitempty"`
	Title       string   `json:"title,omitempty"`
	Redirect    string   `json:"redirect,omitempty"`
	Depth       int      `json:"depth"`
	Source      []string `json:"source"`
	Tags        []string `json:"tags,omitempty"`
	Hash        string   `json:"hash,omitempty"`
	Verified    bool     `json:"verified"`
	Truncated   bool     `json:"truncated,omitempty"`
}

// Endpoint is one API operation harvested from a Swagger/OpenAPI document.
type Endpoint struct {
	Path        string   `json:"path"`
	Method      string   `json:"method"`
	Summary     string   `json:"summary,omitempty"`
	OperationID string   `json:"operation_id,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Params      []string `json:"params,omitempty"`
	DocURL      string   `json:"doc_url"`
	Status      int      `json:"status,omitempty"`
	VerifiedURL string   `json:"verified_url,omitempty"`
	BasePath    string   `json:"base_path,omitempty"`
}

// JSSource records one analyzed JavaScript resource.
type JSSource struct {
	URL    string   `json:"url"`
	Status int      `json:"status"`
	Length int      `json:"length"`
	Paths  []string `json:"paths,omitempty"`
	Chunks []string `json:"chunks,omitempty"`
	Inline bool     `json:"inline,omitempty"`
}

// Passive holds results of the passive discovery stage.
type Passive struct {
	Robots  []string `json:"robots,omitempty"`
	Sitemap []string `json:"sitemap,omitempty"`
	Wayback []string `json:"wayback,omitempty"`
}

// Summary is the per-target aggregate.
type Summary struct {
	Requests        int            `json:"requests"`
	Errors          int            `json:"errors"`
	Findings        int            `json:"findings"`
	Endpoints       int            `json:"endpoints"`
	JSSources       int            `json:"js_sources"`
	Soft404Filtered int            `json:"soft404_filtered"`
	WAFHits         int            `json:"waf_hits"`
	BySource        map[string]int `json:"by_source"`
	ByStatus        map[string]int `json:"by_status"`
}

// TargetResult is the complete normalized result for one target.
type TargetResult struct {
	Target     string     `json:"target"`
	StartedAt  string     `json:"started_at"`
	FinishedAt string     `json:"finished_at"`
	DurationMS int64      `json:"duration_ms"`
	Summary    Summary    `json:"summary"`
	Findings   []*Finding `json:"findings"`
	Endpoints  []Endpoint `json:"endpoints"`
	JSSources  []JSSource `json:"js_sources"`
	Passive    Passive    `json:"passive"`
	Errors     []string   `json:"errors,omitempty"`
}

// Report is the top-level normalized JSON document.
type Report struct {
	Tool        string         `json:"tool"`
	Version     string         `json:"version"`
	GeneratedAt string         `json:"generated_at"`
	Config      map[string]any `json:"config"`
	Results     []TargetResult `json:"results"`
}
