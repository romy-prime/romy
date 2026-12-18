// Package webacquire implements polite, controlled, robots.txt-respecting,
// variable-paced web acquisition into Romy's Knowledge Bases (romy-know).
//
// Politeness & safety invariants:
//   - Honest, transparent User-Agent (never disguises automation).
//   - Strictly respects robots.txt Disallow rules and Crawl-delay directives.
//   - Strict per-host concurrency of 1 with randomized jittered delay between
//     [MinDelayMS, MaxDelayMS] so Romy never hammers remote servers.
//   - Never attempts to bypass authentication, paywalls, anti-bot gates, or CAPTCHAs.
//   - Explicit scope boundary (single_page, path_prefix, or same_host) and hard
//     page/depth/byte budgets with a full transparent acquisition audit log.
package webacquire

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"romy/internal/credentials"
)

const (
	DefaultUserAgent     = "RomyKnowledgeBot/1.0 (+local-personal-knowledge-base)"
	ScopeSinglePage      = "single_page"
	ScopePathPrefix      = "path_prefix"
	ScopeSameHost        = "same_host"
	HardMinDelayMS       = 1000
	HardMaxPages         = 200
	HardMaxDepth         = 4
	MaxPageBytes         = 2 * 1024 * 1024
)

// CrawlRequest configures a preview or polite web absorption run.
type CrawlRequest struct {
	SeedURL      string   `json:"seed_url"`
	Collection   string   `json:"collection"`
	Scope        string   `json:"scope,omitempty"`        // single_page, path_prefix (default), same_host
	MaxPages     int      `json:"max_pages,omitempty"`    // default 25, cap 200
	MaxDepth     int      `json:"max_depth,omitempty"`    // default 2, cap 4
	MinDelayMS   int      `json:"min_delay_ms,omitempty"` // default 1800ms, min 1000ms
	MaxDelayMS   int      `json:"max_delay_ms,omitempty"` // default 4500ms (variable jitter)
	CredentialID   string   `json:"credential_id,omitempty"`
	WireGuardIface string   `json:"wireguard_iface,omitempty"`
	Tags           []string `json:"tags,omitempty"`
}

// AcquisitionLogEntry records one transparent fetch/skip decision.
type AcquisitionLogEntry struct {
	URL        string    `json:"url"`
	Time       time.Time `json:"time"`
	StatusCode int       `json:"status_code,omitempty"`
	Bytes      int       `json:"bytes,omitempty"`
	Decision   string    `json:"decision"` // ingested, unchanged, skipped_robots, skipped_scope, skipped_blocked, skipped_error
	Reason     string    `json:"reason,omitempty"`
}

// PreviewResult shows scope, robots.txt status, and sample pages BEFORE crawling.
type PreviewResult struct {
	SeedURL          string   `json:"seed_url"`
	Host             string   `json:"host"`
	Scope            string   `json:"scope"`
	PathPrefix       string   `json:"path_prefix,omitempty"`
	Transport        string   `json:"transport"`
	RobotsAllowed    bool     `json:"robots_allowed"`
	RobotsCrawlDelay int      `json:"robots_crawl_delay_sec"`
	EffectiveMinMS   int      `json:"effective_min_delay_ms"`
	EffectiveMaxMS   int      `json:"effective_max_delay_ms"`
	SeedTitle        string   `json:"seed_title,omitempty"`
	InScopeLinks     int      `json:"in_scope_links"`
	SampleLinks      []string `json:"sample_links,omitempty"`
	Warning          string   `json:"warning,omitempty"`
}

// PagePayload is handed to romy-know's ingest callback for each absorbed page.
type PagePayload struct {
	URL     string
	Title   string
	Content string
}

// CrawlProgress reports live progress during a background web absorption job.
type CrawlProgress struct {
	Fetched   int                   `json:"fetched"`
	Ingested  int                   `json:"ingested"`
	Unchanged int                   `json:"unchanged"`
	Skipped   int                   `json:"skipped"`
	Queued    int                   `json:"queued"`
	MaxPages  int                   `json:"max_pages"`
	Transport string                `json:"transport"`
	LastURL   string                `json:"last_url,omitempty"`
	Log       []AcquisitionLogEntry `json:"log,omitempty"`
}

// Normalize applies safe politeness defaults and bounds to a CrawlRequest.
func Normalize(req CrawlRequest) (CrawlRequest, *url.URL, error) {
	raw := strings.TrimSpace(req.SeedURL)
	if raw == "" {
		return req, nil, errors.New("seed_url is required")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return req, nil, fmt.Errorf("seed_url must be a valid http:// or https:// URL, got %q", raw)
	}
	u.Fragment = ""
	req.SeedURL = u.String()

	switch strings.ToLower(strings.TrimSpace(req.Scope)) {
	case ScopeSinglePage, ScopePathPrefix, ScopeSameHost:
		req.Scope = strings.ToLower(strings.TrimSpace(req.Scope))
	default:
		req.Scope = ScopePathPrefix
	}
	if req.MaxPages <= 0 {
		req.MaxPages = 25
	}
	if req.MaxPages > HardMaxPages {
		req.MaxPages = HardMaxPages
	}
	if req.Scope == ScopeSinglePage {
		req.MaxPages = 1
		req.MaxDepth = 0
	} else {
		if req.MaxDepth <= 0 {
			req.MaxDepth = 2
		}
		if req.MaxDepth > HardMaxDepth {
			req.MaxDepth = HardMaxDepth
		}
	}
	if req.MinDelayMS < HardMinDelayMS {
		if req.MinDelayMS == 0 {
			req.MinDelayMS = 1800
		} else {
			req.MinDelayMS = HardMinDelayMS
		}
	}
	if req.MaxDelayMS < req.MinDelayMS {
		req.MaxDelayMS = req.MinDelayMS + 2500
	}
	return req, u, nil
}

// Preview inspects robots.txt and fetches ONLY the seed page to show the user
// exact scope, discovered links, and polite pacing before starting a crawl.
func Preview(ctx context.Context, rawReq CrawlRequest, proxyProfile *credentials.ResolvedProfile) (PreviewResult, error) {
	req, seedURL, err := Normalize(rawReq)
	if err != nil {
		return PreviewResult{}, err
	}
	client, transportLabel, err := BuildHTTPClient(proxyProfile, 20*time.Second)
	if err != nil {
		return PreviewResult{}, err
	}

	prefix := computeScopePrefix(seedURL)
	applyCrawlRedirectPolicy(client, seedURL, prefix, req.Scope)
	rules := fetchRobots(ctx, client, seedURL)
	minMS, maxMS := effectiveDelayRange(req.MinDelayMS, req.MaxDelayMS, rules.CrawlDelaySec)

	res := PreviewResult{
		SeedURL:          req.SeedURL,
		Host:             seedURL.Host,
		Scope:            req.Scope,
		PathPrefix:       prefix,
		Transport:        transportLabel,
		RobotsAllowed:    rules.IsAllowed(seedURL.RequestURI()),
		RobotsCrawlDelay: rules.CrawlDelaySec,
		EffectiveMinMS:   minMS,
		EffectiveMaxMS:   maxMS,
	}
	if !res.RobotsAllowed {
		res.Warning = "robots.txt disallows automated access to this path; Romy will respect robots.txt and skip it."
		return res, nil
	}

	status, ct, body, antiBotHint, err := fetchPolitePage(ctx, client, req.SeedURL, minMS, maxMS)
	if err != nil {
		return res, fmt.Errorf("fetch seed page: %w", err)
	}
	if antiBotHint != "" {
		res.Warning = fmt.Sprintf("Target presented an anti-bot gate (%s, HTTP %d); Romy respects anti-bot protections and will not bypass them. Save/export pages locally or import a folder instead.", antiBotHint, status)
		return res, nil
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusTooManyRequests {
		res.Warning = fmt.Sprintf("Target returned HTTP %d (access restricted or rate-limited); Romy will not attempt to bypass restrictions.", status)
		return res, nil
	}
	if status < 200 || status >= 300 {
		res.Warning = fmt.Sprintf("Target returned HTTP %d (upstream error or unavailable).", status)
		return res, nil
	}
	if looksLikeChallengePage(body) {
		res.Warning = "Target presented an anti-bot/CAPTCHA gate; Romy does not bypass anti-bot protections."
		return res, nil
	}
	if !strings.Contains(strings.ToLower(ct), "html") && !strings.Contains(strings.ToLower(ct), "text/") {
		res.Warning = fmt.Sprintf("Unsupported content-type %q (text/HTML pages supported).", ct)
		return res, nil
	}

	title, _, links := parseHTMLPage(seedURL, body)
	res.SeedTitle = title

	var inScope []string
	seen := map[string]bool{req.SeedURL: true}
	for _, lk := range links {
		if seen[lk] {
			continue
		}
		if !isInScope(seedURL, prefix, req.Scope, lk) {
			continue
		}
		u, uErr := url.Parse(lk)
		if uErr != nil || !rules.IsAllowed(u.RequestURI()) {
			continue
		}
		seen[lk] = true
		inScope = append(inScope, lk)
	}
	res.InScopeLinks = len(inScope)
	if len(inScope) > 15 {
		res.SampleLinks = inScope[:15]
	} else {
		res.SampleLinks = inScope
	}
	return res, nil
}

func applyCrawlRedirectPolicy(client *http.Client, seed *url.URL, prefix, scope string) {
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("redirect limit reached")
		}
		if !isInScope(seed, prefix, scope, req.URL.String()) {
			return fmt.Errorf("redirect outside declared %s crawl scope", scope)
		}
		return nil
	}
}

// Crawl runs a polite, single-threaded, variable-paced BFS crawl within the
// declared scope and calls ingestFn for each clean extracted page.
func Crawl(
	ctx context.Context,
	rawReq CrawlRequest,
	proxyProfile *credentials.ResolvedProfile,
	ingestFn func(PagePayload) (changed bool, err error),
	onProgress func(CrawlProgress),
) (CrawlProgress, error) {
	req, seedURL, err := Normalize(rawReq)
	if err != nil {
		return CrawlProgress{}, err
	}
	client, transportLabel, err := BuildHTTPClient(proxyProfile, 25*time.Second)
	if err != nil {
		return CrawlProgress{}, err
	}

	prefix := computeScopePrefix(seedURL)
	applyCrawlRedirectPolicy(client, seedURL, prefix, req.Scope)
	rules := fetchRobots(ctx, client, seedURL)
	minMS, maxMS := effectiveDelayRange(req.MinDelayMS, req.MaxDelayMS, rules.CrawlDelaySec)

	type queueItem struct {
		url   string
		depth int
	}
	queue := []queueItem{{url: req.SeedURL, depth: 0}}
	visited := map[string]bool{req.SeedURL: true}

	prog := CrawlProgress{
		MaxPages:  req.MaxPages,
		Transport: transportLabel,
		Log:       make([]AcquisitionLogEntry, 0, req.MaxPages),
	}
	addLog := func(e AcquisitionLogEntry) {
		e.Time = time.Now().UTC()
		prog.Log = append(prog.Log, e)
		if len(prog.Log) > 100 {
			prog.Log = prog.Log[len(prog.Log)-100:]
		}
	}

	for len(queue) > 0 && prog.Fetched < req.MaxPages {
		if ctx.Err() != nil {
			return prog, ctx.Err()
		}
		item := queue[0]
		queue = queue[1:]
		prog.Queued = len(queue)
		prog.LastURL = item.url

		parsedU, uErr := url.Parse(item.url)
		if uErr != nil {
			prog.Skipped++
			addLog(AcquisitionLogEntry{URL: item.url, Decision: "skipped_error", Reason: "malformed URL"})
			continue
		}
		if !rules.IsAllowed(parsedU.RequestURI()) {
			prog.Skipped++
			addLog(AcquisitionLogEntry{URL: item.url, Decision: "skipped_robots", Reason: "disallowed by robots.txt"})
			if onProgress != nil {
				onProgress(prog)
			}
			continue
		}

		status, ct, body, antiBotHint, fErr := fetchPolitePage(ctx, client, item.url, minMS, maxMS)
		if fErr != nil {
			if ctx.Err() != nil {
				return prog, ctx.Err()
			}
			prog.Skipped++
			addLog(AcquisitionLogEntry{URL: item.url, Decision: "skipped_error", Reason: fErr.Error()})
			if onProgress != nil {
				onProgress(prog)
			}
			continue
		}
		if antiBotHint != "" {
			prog.Skipped++
			addLog(AcquisitionLogEntry{URL: item.url, StatusCode: status, Bytes: len(body), Decision: "skipped_blocked", Reason: fmt.Sprintf("anti-bot protection (%s, HTTP %d) — respected, never bypassed", antiBotHint, status)})
			if onProgress != nil {
				onProgress(prog)
			}
			continue
		}

		if status == http.StatusTooManyRequests {
			prog.Skipped++
			addLog(AcquisitionLogEntry{URL: item.url, StatusCode: status, Decision: "skipped_blocked", Reason: "HTTP 429 rate limit received — stopping crawl politely"})
			if onProgress != nil {
				onProgress(prog)
			}
			return prog, nil
		}
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			prog.Skipped++
			addLog(AcquisitionLogEntry{URL: item.url, StatusCode: status, Decision: "skipped_blocked", Reason: fmt.Sprintf("HTTP %d access restricted (never bypassed)", status)})
			if onProgress != nil {
				onProgress(prog)
			}
			continue
		}
		if status < 200 || status >= 300 {
			prog.Skipped++
			addLog(AcquisitionLogEntry{URL: item.url, StatusCode: status, Decision: "skipped_error", Reason: fmt.Sprintf("HTTP %d", status)})
			if onProgress != nil {
				onProgress(prog)
			}
			continue
		}
		if looksLikeChallengePage(body) {
			prog.Skipped++
			addLog(AcquisitionLogEntry{URL: item.url, StatusCode: status, Decision: "skipped_blocked", Reason: "anti-bot / CAPTCHA gate detected (never bypassed)"})
			if onProgress != nil {
				onProgress(prog)
			}
			continue
		}
		if !strings.Contains(strings.ToLower(ct), "html") && !strings.Contains(strings.ToLower(ct), "text/") {
			prog.Skipped++
			addLog(AcquisitionLogEntry{URL: item.url, StatusCode: status, Decision: "skipped_scope", Reason: "non-text content-type " + ct})
			continue
		}

		prog.Fetched++
		var title, text string
		var links []string
		if strings.Contains(strings.ToLower(ct), "html") {
			title, text, links = parseHTMLPage(parsedU, body)
		} else {
			title = parsedU.Path
			text = strings.TrimSpace(string(body))
		}
		if title == "" {
			title = parsedU.Host + parsedU.Path
		}

		if len(strings.TrimSpace(text)) >= 40 {
			changed, iErr := ingestFn(PagePayload{
				URL:     item.url,
				Title:   title,
				Content: fmt.Sprintf("Source URL: %s\n\n%s", item.url, text),
			})
			if iErr != nil {
				prog.Skipped++
				addLog(AcquisitionLogEntry{URL: item.url, StatusCode: status, Bytes: len(body), Decision: "skipped_error", Reason: iErr.Error()})
			} else if changed {
				prog.Ingested++
				addLog(AcquisitionLogEntry{URL: item.url, StatusCode: status, Bytes: len(body), Decision: "ingested", Reason: title})
			} else {
				prog.Unchanged++
				addLog(AcquisitionLogEntry{URL: item.url, StatusCode: status, Bytes: len(body), Decision: "unchanged", Reason: "identical content hash"})
			}
		} else {
			prog.Skipped++
			addLog(AcquisitionLogEntry{URL: item.url, StatusCode: status, Bytes: len(body), Decision: "skipped_scope", Reason: "page had insufficient readable text"})
		}

		// Queue in-scope child links when depth budget permits.
		if req.Scope != ScopeSinglePage && item.depth < req.MaxDepth {
			for _, lk := range links {
				if visited[lk] {
					continue
				}
				if !isInScope(seedURL, prefix, req.Scope, lk) {
					continue
				}
				visited[lk] = true
				queue = append(queue, queueItem{url: lk, depth: item.depth + 1})
			}
		}
		prog.Queued = len(queue)
		if onProgress != nil {
			onProgress(prog)
		}
	}
	return prog, nil
}

// crawlHostGate coordinates every crawler/preview in this Core process for
// one remote host. This preserves strict single-request-per-host behavior even
// when several independent absorption jobs run concurrently.
type crawlHostGate struct {
	semaphore   chan struct{}
	nextAllowed time.Time
}

var crawlHostGates = struct {
	sync.Mutex
	byHost map[string]*crawlHostGate
}{byHost: make(map[string]*crawlHostGate)}

func acquireCrawlHost(ctx context.Context, host string, minMS, maxMS int) (func(), error) {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return nil, errors.New("crawl request host is empty")
	}
	crawlHostGates.Lock()
	gate := crawlHostGates.byHost[host]
	if gate == nil {
		gate = &crawlHostGate{semaphore: make(chan struct{}, 1)}
		crawlHostGates.byHost[host] = gate
	}
	crawlHostGates.Unlock()

	select {
	case gate.semaphore <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	if wait := time.Until(gate.nextAllowed); wait > 0 {
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			<-gate.semaphore
			return nil, ctx.Err()
		case <-timer.C:
		}
	}

	var once sync.Once
	release := func() {
		once.Do(func() {
			// Start the next host request only after this response completed and
			// another randomized polite interval has elapsed.
			gate.nextAllowed = time.Now().Add(randomDelay(minMS, maxMS))
			<-gate.semaphore
		})
	}
	return release, nil
}

func fetchPolitePage(ctx context.Context, client *http.Client, targetURL string, minMS, maxMS int) (int, string, []byte, string, error) {
	u, err := url.Parse(targetURL)
	if err != nil || u.Host == "" {
		return 0, "", nil, "", fmt.Errorf("invalid crawl URL %q", targetURL)
	}
	release, err := acquireCrawlHost(ctx, u.Host, minMS, maxMS)
	if err != nil {
		return 0, "", nil, "", err
	}
	defer release()
	return fetchPage(ctx, client, targetURL)
}

func fetchPage(ctx context.Context, client *http.Client, targetURL string) (int, string, []byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return 0, "", nil, "", err
	}
	req.Header.Set("User-Agent", DefaultUserAgent)
	req.Header.Set("Accept", "text/html, text/plain;q=0.9, text/markdown;q=0.8")
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", nil, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxPageBytes))
	if err != nil {
		return resp.StatusCode, resp.Header.Get("Content-Type"), nil, "", err
	}
	antiBotHint := ""
	trace := strings.ToLower(resp.Header.Get("X-Trace-Name") + " " + resp.Header.Get("Server"))
	if strings.Contains(trace, "anubis") {
		antiBotHint = "Anubis proof-of-work gate"
	}
	return resp.StatusCode, resp.Header.Get("Content-Type"), body, antiBotHint, nil
}

type robotsRules struct {
	Disallow      []string
	Allow         []string
	CrawlDelaySec int
}

func (r robotsRules) IsAllowed(reqPath string) bool {
	if reqPath == "" {
		reqPath = "/"
	}
	bestAllow := -1
	bestDisallow := -1
	for _, a := range r.Allow {
		if a != "" && strings.HasPrefix(reqPath, a) && len(a) > bestAllow {
			bestAllow = len(a)
		}
	}
	for _, d := range r.Disallow {
		if d != "" && strings.HasPrefix(reqPath, d) && len(d) > bestDisallow {
			bestDisallow = len(d)
		}
	}
	if bestDisallow < 0 {
		return true
	}
	return bestAllow >= bestDisallow
}

func fetchRobots(ctx context.Context, client *http.Client, seed *url.URL) robotsRules {
	rURL := &url.URL{Scheme: seed.Scheme, Host: seed.Host, Path: "/robots.txt"}
	rCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	status, _, body, _, err := fetchPolitePage(rCtx, client, rURL.String(), HardMinDelayMS, HardMinDelayMS+2500)
	if err != nil || status < 200 || status >= 300 {
		return robotsRules{}
	}
	return parseRobotsTxt(string(body))
}

func parseRobotsTxt(raw string) robotsRules {
	var rules robotsRules
	scanner := bufio.NewScanner(strings.NewReader(raw))
	active := false
	for scanner.Scan() {
		line := scanner.Text()
		if idx := strings.IndexByte(line, '#'); idx >= 0 {
			line = line[:idx]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(line[:colon]))
		val := strings.TrimSpace(line[colon+1:])
		switch key {
		case "user-agent":
			ua := strings.ToLower(val)
			active = (ua == "*" || strings.Contains(ua, "romyknowledgebot"))
		case "disallow":
			if active && val != "" {
				rules.Disallow = append(rules.Disallow, val)
			}
		case "allow":
			if active && val != "" {
				rules.Allow = append(rules.Allow, val)
			}
		case "crawl-delay":
			if active {
				if f, err := strconv.ParseFloat(val, 64); err == nil && f > 0 {
					sec := int(f + 0.999)
					if sec > rules.CrawlDelaySec {
						rules.CrawlDelaySec = sec
					}
				}
			}
		}
	}
	return rules
}

func effectiveDelayRange(minMS, maxMS, robotsDelaySec int) (int, int) {
	if minMS < HardMinDelayMS {
		minMS = HardMinDelayMS
	}
	if robotsDelaySec > 0 && robotsDelaySec*1000 > minMS {
		minMS = robotsDelaySec * 1000
	}
	if maxMS < minMS+500 {
		maxMS = minMS + 1500
	}
	return minMS, maxMS
}

func randomDelay(minMS, maxMS int) time.Duration {
	if maxMS <= minMS {
		return time.Duration(minMS) * time.Millisecond
	}
	span := uint64(maxMS - minMS + 1)
	var b [8]byte
	_, _ = rand.Read(b[:])
	offset := binary.LittleEndian.Uint64(b[:]) % span
	return time.Duration(minMS+int(offset)) * time.Millisecond
}

func computeScopePrefix(seed *url.URL) string {
	p := seed.Path
	if p == "" || p == "/" {
		return "/"
	}
	// Preserve wiki-style topic prefixes like "/wiki/Handbook:AMD64" or directory prefixes like "/docs/guide/".
	if strings.Contains(p, ":") {
		return p
	}
	if strings.HasSuffix(p, "/") {
		return p
	}
	if idx := strings.LastIndexByte(p, '/'); idx > 0 {
		return p[:idx+1]
	}
	return "/"
}

func isInScope(seed *url.URL, prefix, scope, candidate string) bool {
	u, err := url.Parse(candidate)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	if !strings.EqualFold(u.Host, seed.Host) {
		return false
	}
	// Skip non-content wiki/edit/login/file/binary links cleanly.
	lowPath := strings.ToLower(u.Path)
	for _, skip := range []string{"/special:", "/file:", "/talk:", "/user:", "/category:", "action=edit", "action=history"} {
		if strings.Contains(strings.ToLower(u.RequestURI()), skip) {
			return false
		}
	}
	for _, ext := range []string{".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg", ".pdf", ".zip", ".tar.gz", ".xz", ".iso", ".mp4", ".mp3", ".css", ".js"} {
		if strings.HasSuffix(lowPath, ext) {
			return false
		}
	}
	switch scope {
	case ScopeSinglePage:
		return u.Path == seed.Path
	case ScopePathPrefix:
		return strings.HasPrefix(u.Path, prefix)
	case ScopeSameHost:
		return true
	default:
		return strings.HasPrefix(u.Path, prefix)
	}
}

func looksLikeChallengePage(body []byte) bool {
	low := strings.ToLower(string(body))
	for _, marker := range []string{
		"cf-turnstile", "g-recaptcha", "h-captcha", "verify you are human",
		"just a moment...", "checking your browser before accessing",
		"making sure you're not a bot", "anubis_challenge", "proof-of-work",
	} {
		if strings.Contains(low, marker) {
			return true
		}
	}
	return false
}

var (
	reStripBlocks = regexp.MustCompile(`(?is)<(script|style|noscript|svg|nav|footer|aside|iframe)[^>]*>.*?</(script|style|noscript|svg|nav|footer|aside|iframe)>`)
	reTitle       = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	reHref        = regexp.MustCompile(`(?i)<a[^>]+href=["']([^"'#]+)["']`)
	reHeading     = regexp.MustCompile(`(?is)<h([1-4])[^>]*>(.*?)</h[1-4]>`)
	reBlockBreak  = regexp.MustCompile(`(?i)</?(p|div|li|tr|br|pre|blockquote|section|article|hr)[^>]*>`)
	reAllTags     = regexp.MustCompile(`(?s)<[^>]*>`)
)

func parseHTMLPage(base *url.URL, raw []byte) (title string, text string, links []string) {
	s := string(raw)
	if m := reTitle.FindStringSubmatch(s); len(m) == 2 {
		title = strings.Join(strings.Fields(html.UnescapeString(reAllTags.ReplaceAllString(m[1], " "))), " ")
	}

	// Extract links before stripping navigation so TOC links (e.g. Gentoo Handbook chapters) are discovered.
	seen := map[string]bool{}
	for _, m := range reHref.FindAllStringSubmatch(s, -1) {
		href := strings.TrimSpace(html.UnescapeString(m[1]))
		if href == "" || strings.HasPrefix(href, "javascript:") || strings.HasPrefix(href, "mailto:") {
			continue
		}
		ref, err := url.Parse(href)
		if err != nil {
			continue
		}
		resolved := base.ResolveReference(ref)
		resolved.Fragment = ""
		full := resolved.String()
		if !seen[full] {
			seen[full] = true
			links = append(links, full)
		}
	}

	// Clean readable text preserving headings & line boundaries for romy-know v2 chunking!
	cleaned := reStripBlocks.ReplaceAllString(s, "\n")
	cleaned = reHeading.ReplaceAllStringFunc(cleaned, func(match string) string {
		sub := reHeading.FindStringSubmatch(match)
		if len(sub) != 3 {
			return "\n"
		}
		level, _ := strconv.Atoi(sub[1])
		if level < 1 {
			level = 1
		}
		headingText := strings.Join(strings.Fields(html.UnescapeString(reAllTags.ReplaceAllString(sub[2], " "))), " ")
		if headingText == "" {
			return "\n"
		}
		return "\n\n" + strings.Repeat("#", level) + " " + headingText + "\n"
	})
	cleaned = reBlockBreak.ReplaceAllString(cleaned, "\n")
	cleaned = reAllTags.ReplaceAllString(cleaned, " ")
	cleaned = html.UnescapeString(cleaned)

	var lines []string
	for _, rawLine := range strings.Split(cleaned, "\n") {
		line := strings.Join(strings.Fields(rawLine), " ")
		if line == "" {
			if len(lines) > 0 && lines[len(lines)-1] != "" {
				lines = append(lines, "")
			}
			continue
		}
		lines = append(lines, line)
	}
	text = strings.TrimSpace(strings.Join(lines, "\n"))
	return title, text, links
}
