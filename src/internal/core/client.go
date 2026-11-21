package core

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

var userAgents = []string{
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:133.0) Gecko/20100101 Firefox/133.0",
	"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/129.0.0.0 Safari/537.36",
	"Mozilla/5.0 (iPhone; CPU iPhone OS 17_6 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.6 Mobile/15E148 Safari/604.1",
}

const defaultUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

// Response is a fully-read HTTP response.
type Response struct {
	StatusCode int
	Header     http.Header
	Body       []byte
	URL        string
	RequestURL string
	Truncated  bool
	Elapsed    time.Duration
}

// Client is a hardened HTTP client shared by all discovery stages.
type Client struct {
	hc       *http.Client
	limiter  *Limiter
	cfg      *Config
	headers  http.Header
	requests atomic.Int64
	errors   atomic.Int64
	wafHits  atomic.Int64
}

// NewClient builds the HTTP client. HTTP(S) proxies are supported; SOCKS5 is
// intentionally rejected so the static binary needs no extra dialer package.
func NewClient(cfg *Config) (*Client, error) {
	transport := &http.Transport{
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSClientConfig:       &tls.Config{InsecureSkipVerify: cfg.Insecure},
		MaxIdleConns:          256,
		MaxIdleConnsPerHost:   64,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ForceAttemptHTTP2:     true,
		DisableCompression:    false,
	}
	if cfg.Proxy != "" {
		pu, err := url.Parse(cfg.Proxy)
		if err != nil {
			return nil, fmt.Errorf("invalid proxy %q: %w", cfg.Proxy, err)
		}
		switch strings.ToLower(pu.Scheme) {
		case "http", "https":
			transport.Proxy = http.ProxyURL(pu)
		case "socks5", "socks5h":
			return nil, fmt.Errorf("socks5 proxy needs an external dialer; use an http proxy gateway instead")
		default:
			return nil, fmt.Errorf("unsupported proxy scheme %q", pu.Scheme)
		}
	}

	h := make(http.Header)
	h.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,application/json,text/plain;q=0.8,*/*;q=0.7")
	h.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	if cfg.Cookie != "" {
		h.Set("Cookie", cfg.Cookie)
	}
	for _, raw := range cfg.Headers {
		k, v, ok := strings.Cut(raw, ":")
		if !ok {
			continue
		}
		h.Set(strings.TrimSpace(k), strings.TrimSpace(v))
	}

	hc := &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if cfg.FollowRedirects && len(via) < 5 {
				return nil
			}
			return http.ErrUseLastResponse
		},
	}
	return &Client{
		hc:      hc,
		limiter: NewLimiter(cfg.Rate),
		cfg:     cfg,
		headers: h,
	}, nil
}

// Limiter exposes the shared rate limiter.
func (c *Client) Limiter() *Limiter { return c.limiter }

// Requests returns the number of completed HTTP requests.
func (c *Client) Requests() int64 { return c.requests.Load() }

// Errors returns the number of failed requests.
func (c *Client) Errors() int64 { return c.errors.Load() }

// WAFHits returns the number of 429/503 responses.
func (c *Client) WAFHits() int64 { return c.wafHits.Load() }

// CloseIdleConnections releases keep-alive sockets.
func (c *Client) CloseIdleConnections() { c.hc.CloseIdleConnections() }

// Do performs one GET with retries and rate limiting, reading at most
// cfg.MaxBody bytes of body.
func (c *Client) Do(ctx context.Context, method, rawURL string) (*Response, error) {
	attempts := c.cfg.Retries + 1
	if attempts < 1 {
		attempts = 1
	}
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if err := c.limiter.Wait(ctx); err != nil {
			return nil, err
		}
		reqCtx, cancel := context.WithTimeout(ctx, time.Duration(c.cfg.Timeout)*time.Second)
		req, err := http.NewRequestWithContext(reqCtx, method, rawURL, nil)
		if err != nil {
			cancel()
			return nil, err
		}
		for k, vals := range c.headers {
			for _, v := range vals {
				req.Header.Add(k, v)
			}
		}
		req.Header.Set("User-Agent", c.userAgent())

		start := time.Now()
		resp, err := c.hc.Do(req)
		if err != nil {
			cancel()
			lastErr = err
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if attempt < attempts-1 {
				_ = sleepCtx(ctx, time.Duration(200*(attempt+1))*time.Millisecond)
				continue
			}
			c.errors.Add(1)
			return nil, err
		}

		limit := c.cfg.MaxBody
		if limit <= 0 {
			limit = 2 << 20
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		_ = resp.Body.Close()
		cancel()

		truncated := int64(len(body)) > limit
		if truncated {
			body = body[:limit]
		}
		c.requests.Add(1)
		out := &Response{
			StatusCode: resp.StatusCode,
			Header:     resp.Header,
			Body:       body,
			URL:        resp.Request.URL.String(),
			RequestURL: rawURL,
			Truncated:  truncated,
			Elapsed:    time.Since(start),
		}
		if readErr != nil && len(body) == 0 {
			lastErr = readErr
			if attempt < attempts-1 {
				continue
			}
			c.errors.Add(1)
			return out, readErr
		}

		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
			c.wafHits.Add(1)
			pause := retryAfter(resp.Header, attempt)
			c.limiter.Pause(pause)
			lastErr = fmt.Errorf("http %d (waf/rate-limit)", resp.StatusCode)
			if attempt < attempts-1 {
				continue
			}
		}
		return out, nil
	}
	c.errors.Add(1)
	return nil, lastErr
}

func (c *Client) userAgent() string {
	if c.cfg.UserAgent != "" {
		return c.cfg.UserAgent
	}
	if c.cfg.RandomAgent {
		return userAgents[rand.Intn(len(userAgents))]
	}
	return defaultUA
}

func retryAfter(h http.Header, attempt int) time.Duration {
	if v := h.Get("Retry-After"); v != "" {
		if secs, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && secs > 0 {
			if secs > 30 {
				secs = 30
			}
			return time.Duration(secs) * time.Second
		}
	}
	return time.Duration(3+attempt*2) * time.Second
}
