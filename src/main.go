package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"time"

	"dscan/internal/core"
	"dscan/internal/scan"
)

type csvList []string

func (s *csvList) String() string { return strings.Join(*s, ",") }
func (s *csvList) Set(v string) error {
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			*s = append(*s, part)
		}
	}
	return nil
}

type rawList []string

func (s *rawList) String() string { return strings.Join(*s, ",") }
func (s *rawList) Set(v string) error {
	if strings.TrimSpace(v) != "" {
		*s = append(*s, v)
	}
	return nil
}

var defaultStages = []string{"passive", "brute", "crawl", "js", "swagger", "derived", "verify"}

func main() {
	var (
		targets     csvList
		targetFile  string
		wordlists   csvList
		exts        csvList
		headers     rawList
		threads     int
		rate        int
		depth       int
		crawlDepth  int
		timeout     int
		retries     int
		maxRequests int
		maxJS       int
		maxTime     int
		targetTime  int
		maxBodyMB   int
		matchCodes  string
		filterCodes string
		cookie      string
		proxy       string
		insecure    bool
		randomAgent bool
		ua          string
		stagesCSV   string
		skipCSV     string
		wayback     bool
		softTol     int
		noBuiltin   bool
		noCalibrate bool
		verbose     bool
		quiet       bool
		output      string
		jsonl       bool
		compact     bool
		followRedir bool
		showVersion bool
	)

	flag.Var(&targets, "u", "目标 URL（可重复或逗号分隔）")
	flag.Var(&targets, "url", "同 -u")
	flag.StringVar(&targetFile, "l", "", "目标列表文件（每行一个，# 注释）")
	flag.StringVar(&targetFile, "list", "", "同 -l")
	flag.Var(&wordlists, "w", "外部字典文件（可重复或逗号分隔）")
	flag.Var(&wordlists, "wordlist", "同 -w")
	flag.Var(&exts, "e", "扩展名列表，如 php,js,json,bak")
	flag.Var(&exts, "extensions", "同 -e")
	flag.Var(&headers, "H", "自定义请求头，可重复，如 -H 'Authorization: Bearer x'")
	flag.Var(&headers, "header", "同 -H")
	flag.IntVar(&threads, "t", 40, "并发线程数")
	flag.IntVar(&threads, "threads", 40, "同 -t")
	flag.IntVar(&rate, "rate", 100, "全局每秒请求数上限，0 为不限速")
	flag.IntVar(&depth, "d", 2, "目录递归深度")
	flag.IntVar(&depth, "depth", 2, "同 -d")
	flag.IntVar(&crawlDepth, "crawl-depth", 2, "HTML 爬虫深度")
	flag.IntVar(&timeout, "timeout", 10, "单请求超时（秒）")
	flag.IntVar(&retries, "retries", 1, "失败/限流重试次数")
	flag.IntVar(&maxRequests, "max-requests", 0, "全流程最大请求数，0 为不限")
	flag.IntVar(&maxJS, "max-js", 100, "最多分析的 JS 文件数，0 为不限")
	flag.IntVar(&maxTime, "max-time", 0, "整批扫描总时限（秒），0 为不限")
	flag.IntVar(&targetTime, "target-timeout", 0, "单目标时限（秒），0 为不限")
	flag.IntVar(&maxBodyMB, "max-body", 2, "单响应最大读取大小（MB）")
	flag.StringVar(&matchCodes, "mc", "200,204,206,301,302,303,307,308,401,403,405,500", "保留的状态码")
	flag.StringVar(&matchCodes, "match-codes", matchCodes, "同 -mc")
	flag.StringVar(&filterCodes, "fc", "404,400,410,429", "过滤的状态码")
	flag.StringVar(&filterCodes, "filter-codes", filterCodes, "同 -fc")
	flag.StringVar(&cookie, "b", "", "Cookie 字符串")
	flag.StringVar(&cookie, "cookie", "", "同 -b")
	flag.StringVar(&proxy, "proxy", "", "HTTP(S) 代理，如 http://127.0.0.1:8080")
	flag.BoolVar(&insecure, "k", false, "跳过 TLS 证书校验")
	flag.BoolVar(&insecure, "insecure", false, "同 -k")
	flag.BoolVar(&randomAgent, "random-agent", false, "每个请求随机 User-Agent")
	flag.StringVar(&ua, "ua", "", "固定 User-Agent")
	flag.StringVar(&stagesCSV, "stages", strings.Join(defaultStages, ","), "启用的阶段：passive,brute,crawl,js,swagger,derived,verify")
	flag.StringVar(&skipCSV, "skip", "", "禁用的阶段（逗号分隔）")
	flag.BoolVar(&wayback, "wayback", false, "查询 web.archive.org 历史 URL（需外网）")
	flag.IntVar(&softTol, "soft404-tolerance", 10, "软 404 判定的响应长度容差（字节）")
	flag.BoolVar(&noBuiltin, "no-builtin", false, "不使用内置字典")
	flag.BoolVar(&noCalibrate, "no-auto-calibrate", false, "关闭软 404 自动校准")
	flag.BoolVar(&verbose, "v", false, "输出阶段日志")
	flag.BoolVar(&verbose, "verbose", false, "同 -v")
	flag.BoolVar(&quiet, "q", false, "静默模式（不输出进度）")
	flag.BoolVar(&quiet, "quiet", false, "同 -q")
	flag.StringVar(&output, "o", "", "输出文件（默认 stdout）")
	flag.StringVar(&output, "output", "", "同 -o")
	flag.BoolVar(&jsonl, "jsonl", false, "输出 NDJSON（每行一条记录）")
	flag.BoolVar(&compact, "compact", false, "紧凑 JSON（不缩进）")
	flag.BoolVar(&followRedir, "follow-redirects", false, "跟随重定向（默认不跟随）")
	flag.BoolVar(&showVersion, "version", false, "打印版本")

	flag.Usage = usage
	flag.Parse()

	if showVersion {
		fmt.Println("dscan " + core.Version)
		return
	}
	if quiet {
		verbose = false
	}

	targetList, err := collectTargets(targets, targetFile)
	if err != nil {
		fail(err)
	}
	if len(targetList) == 0 {
		flag.Usage()
		os.Exit(2)
	}
	if maxBodyMB <= 0 {
		maxBodyMB = 2
	}

	stageMap := parseStages(stagesCSV, skipCSV)
	baseCfg := &core.Config{
		Wordlists:        wordlists,
		Extensions:       exts,
		Threads:          threads,
		Rate:             rate,
		Depth:            depth,
		CrawlDepth:       crawlDepth,
		Timeout:          timeout,
		Retries:          retries,
		MaxRequests:      maxRequests,
		MaxJSFiles:       maxJS,
		MaxBody:          int64(maxBodyMB) << 20,
		MatchCodes:       parseCodes(matchCodes),
		FilterCodes:      parseCodes(filterCodes),
		Headers:          headers,
		Cookie:           cookie,
		Proxy:            proxy,
		Insecure:         insecure,
		RandomAgent:      randomAgent,
		UserAgent:        ua,
		Stages:           stageMap,
		Wayback:          wayback,
		Soft404Tolerance: softTol,
		NoBuiltin:        noBuiltin,
		Verbose:          verbose,
		Quiet:            quiet,
		FollowRedirects:  followRedir,
		AutoCalibrate:    !noCalibrate,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	runCtx := ctx
	if maxTime > 0 {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, time.Duration(maxTime)*time.Second)
		defer cancel()
	}

	results := make([]core.TargetResult, 0, len(targetList))
	for _, target := range targetList {
		if runCtx.Err() != nil {
			break
		}
		cfg := *baseCfg
		cfg.Target = target
		s, err := scan.New(&cfg)
		if err != nil {
			now := time.Now().Format(time.RFC3339)
			results = append(results, core.TargetResult{
				Target:     target,
				StartedAt:  now,
				FinishedAt: now,
				Errors:     []string{err.Error()},
			})
			fmt.Fprintf(os.Stderr, "[dscan] %s: %v\n", target, err)
			continue
		}
		tctx := runCtx
		var tcancel context.CancelFunc
		if targetTime > 0 {
			tctx, tcancel = context.WithTimeout(runCtx, time.Duration(targetTime)*time.Second)
		}
		res := s.Run(tctx)
		if tcancel != nil {
			tcancel()
		}
		results = append(results, res)
		if !quiet {
			fmt.Fprintf(os.Stderr, "[dscan] %s: %d findings, %d endpoints, %d requests, %dms\n",
				target, res.Summary.Findings, res.Summary.Endpoints, res.Summary.Requests, res.DurationMS)
		}
	}

	report := core.Report{
		Tool:        "dscan",
		Version:     core.Version,
		GeneratedAt: time.Now().Format(time.RFC3339),
		Config:      configSnapshot(baseCfg, targetList),
		Results:     results,
	}
	if err := writeReport(report, output, jsonl, compact); err != nil {
		fail(err)
	}
}

func collectTargets(cli []string, file string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	add := func(t string) {
		t = strings.TrimSpace(t)
		if t == "" || strings.HasPrefix(t, "#") || seen[t] {
			return
		}
		seen[t] = true
		out = append(out, t)
	}
	for _, t := range cli {
		add(t)
	}
	if file != "" {
		f, err := os.Open(file)
		if err != nil {
			return nil, fmt.Errorf("targets file %s: %w", file, err)
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			add(sc.Text())
		}
		err = sc.Err()
		_ = f.Close()
		if err != nil {
			return nil, fmt.Errorf("targets file %s: %w", file, err)
		}
	}
	return out, nil
}

func parseCodes(s string) map[int]bool {
	m := make(map[int]bool)
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if n, err := strconv.Atoi(part); err == nil && n > 0 {
			m[n] = true
		}
	}
	return m
}

func parseStages(include, skip string) map[string]bool {
	set := make(map[string]bool)
	add := func(list string) {
		for _, s := range strings.Split(list, ",") {
			s = strings.TrimSpace(strings.ToLower(s))
			if s != "" {
				set[s] = true
			}
		}
	}
	if strings.TrimSpace(include) == "" {
		for _, s := range defaultStages {
			set[s] = true
		}
	} else {
		add(include)
	}
	for _, s := range strings.Split(skip, ",") {
		delete(set, strings.TrimSpace(strings.ToLower(s)))
	}
	return set
}

func configSnapshot(cfg *core.Config, targets []string) map[string]any {
	return map[string]any{
		"targets":            targets,
		"builtin_wordlist":   !cfg.NoBuiltin,
		"external_wordlists": cfg.Wordlists,
		"extensions":         cfg.Extensions,
		"threads":            cfg.Threads,
		"rate":               cfg.Rate,
		"depth":              cfg.Depth,
		"crawl_depth":        cfg.CrawlDepth,
		"timeout":            cfg.Timeout,
		"retries":            cfg.Retries,
		"max_requests":       cfg.MaxRequests,
		"max_js_files":       cfg.MaxJSFiles,
		"max_body":           cfg.MaxBody,
		"match_codes":        sortedCodes(cfg.MatchCodes),
		"filter_codes":       sortedCodes(cfg.FilterCodes),
		"stages":             sortedKeys(cfg.Stages),
		"wayback":            cfg.Wayback,
		"soft404_tolerance":  cfg.Soft404Tolerance,
		"auto_calibrate":     cfg.AutoCalibrate,
		"follow_redirects":   cfg.FollowRedirects,
	}
}

func sortedCodes(m map[int]bool) []int {
	out := make([]int, 0, len(m))
	for k, v := range m {
		if v {
			out = append(out, k)
		}
	}
	sort.Ints(out)
	return out
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		if v {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

type findingLine struct {
	Type   string `json:"type"`
	Target string `json:"target"`
	*core.Finding
}

type endpointLine struct {
	Type   string `json:"type"`
	Target string `json:"target"`
	*core.Endpoint
}

type summaryLine struct {
	Type       string       `json:"type"`
	Target     string       `json:"target"`
	Summary    core.Summary `json:"summary"`
	DurationMS int64        `json:"duration_ms"`
	Errors     []string     `json:"errors,omitempty"`
}

func writeReport(report core.Report, path string, jsonl, compact bool) error {
	var w io.Writer = os.Stdout
	var f *os.File
	if path != "" {
		var err error
		f, err = os.Create(path)
		if err != nil {
			return fmt.Errorf("output %s: %w", path, err)
		}
		defer f.Close()
		w = f
	}
	bw := bufio.NewWriterSize(w, 64*1024)
	defer bw.Flush()

	if jsonl {
		enc := json.NewEncoder(bw)
		enc.SetEscapeHTML(false)
		meta := map[string]any{
			"type":         "meta",
			"tool":         report.Tool,
			"version":      report.Version,
			"generated_at": report.GeneratedAt,
			"config":       report.Config,
		}
		if err := enc.Encode(meta); err != nil {
			return err
		}
		for _, r := range report.Results {
			for _, fi := range r.Findings {
				if err := enc.Encode(findingLine{Type: "finding", Target: r.Target, Finding: fi}); err != nil {
					return err
				}
			}
			for _, ep := range r.Endpoints {
				if err := enc.Encode(endpointLine{Type: "endpoint", Target: r.Target, Endpoint: &ep}); err != nil {
					return err
				}
			}
			if err := enc.Encode(summaryLine{Type: "summary", Target: r.Target, Summary: r.Summary, DurationMS: r.DurationMS, Errors: r.Errors}); err != nil {
				return err
			}
		}
		return bw.Flush()
	}

	var data []byte
	var err error
	if compact {
		data, err = json.Marshal(report)
	} else {
		data, err = json.MarshalIndent(report, "", "  ")
	}
	if err != nil {
		return err
	}
	if _, err := bw.Write(data); err != nil {
		return err
	}
	if _, err := bw.WriteString("\n"); err != nil {
		return err
	}
	return bw.Flush()
}

func usage() {
	fmt.Fprintf(os.Stderr, `dscan %s - 目录 / JS / Swagger 一体化资产发现

用法:
  dscan -u https://TARGET [选项]
  dscan -l targets.txt -o result.json

示例:
  dscan -u https://example.com -e php,js,json -t 40 -rate 100 -o out.json
  dscan -u https://example.com --stages passive,brute --no-builtin -w D:/Tools/fuzzDicts/dir.txt
  dscan -u https://example.com --jsonl -q | jq -c 'select(.type=="finding")'
  dscan -u https://example.com --wayback -v

选项:
`, core.Version)
	flag.PrintDefaults()
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "dscan:", err)
	os.Exit(1)
}
