package webacquire

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"
	"time"

	"romy/internal/credentials"
)

// ResearchBrowseRequest opens a URL (or runs a web search) inside Romy's
// built-in Knowledge Base Research Browser strictly over the WireGuard pool.
type ResearchBrowseRequest struct {
	URLOrQuery     string `json:"url_or_query"`
	TargetLanguage string `json:"target_language,omitempty"` // e.g. "English" (derived from OS/browser locale)
	AutoTranslate  bool   `json:"auto_translate"`
	CredentialID   string `json:"credential_id,omitempty"` // default "wg-pool:auto"
}

// BrowserLink is a resolved clickable hyperlink extracted from a browsed page.
type BrowserLink struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

// ResearchBrowseResult returns the cleaned page (or search results), traffic-light
// absorbability indicator, clickable links, and optional live translation.
type ResearchBrowseResult struct {
	Mode               string         `json:"mode"` // "page" or "search"
	Query              string         `json:"query,omitempty"`
	URL                string         `json:"url,omitempty"`
	FinalURL           string         `json:"final_url,omitempty"`
	Title              string         `json:"title"`
	Transport          string         `json:"transport"`
	HTTPStatus         int            `json:"http_status,omitempty"`
	AbsorbStatus       string         `json:"absorb_status"` // "green", "yellow", "red"
	AbsorbReason       string         `json:"absorb_reason"`
	RobotsAllowed      bool           `json:"robots_allowed"`
	RobotsDelaySec     int            `json:"robots_delay_sec,omitempty"`
	BotGated           bool           `json:"bot_gated,omitempty"`
	OriginalMarkdown   string         `json:"original_markdown,omitempty"`
	TranslatedMarkdown string         `json:"translated_markdown,omitempty"`
	DetectedLanguage   string         `json:"detected_language,omitempty"`
	TargetLanguage     string         `json:"target_language,omitempty"`
	Translated         bool           `json:"translated,omitempty"`
	TranslatorModel    string         `json:"translator_model,omitempty"`
	Links              []BrowserLink  `json:"links,omitempty"`
	SearchHits         []WebBridgeHit `json:"search_hits,omitempty"`
	DurationMS         int64          `json:"duration_ms"`
}

var anchorWithTextRe = regexp.MustCompile(`(?is)<a[^>]+href=["']([^"'#][^"']*)["'][^>]*>(.*?)</a>`)

// LooksLikeBrowseURL determines whether input in the Research Browser bar is a
// URL/domain (e.g. "https://...", "docs.python.org/3/") vs a web search query.
func LooksLikeBrowseURL(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, " \t\r\n") {
		return "", false
	}
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		if u, err := url.Parse(s); err == nil && u.Host != "" {
			return u.String(), true
		}
		return "", false
	}
	// Bare domain like "wiki.gentoo.org/wiki/Handbook:AMD64" or "www.lcdwiki.com".
	if strings.Contains(s, ".") && !strings.HasPrefix(s, ".") {
		if u, err := url.Parse("https://" + s); err == nil && u.Host != "" && strings.Contains(u.Host, ".") {
			return u.String(), true
		}
	}
	return "", false
}

// BrowseResearchPage fetches a web page (or runs a web search) strictly through
// the provided split-tunnel WireGuard/proxy profile, evaluates robots.txt and
// bot-gate absorbability for the traffic-light dot, and extracts readable text + links.
func BrowseResearchPage(ctx context.Context, req ResearchBrowseRequest, proxyProfile *credentials.ResolvedProfile) (ResearchBrowseResult, error) {
	start := time.Now()
	input := strings.TrimSpace(req.URLOrQuery)
	if input == "" {
		return ResearchBrowseResult{}, errors.New("enter a URL or search query")
	}
	if proxyProfile == nil {
		return ResearchBrowseResult{}, errors.New("Research Browser fail-closed: no active WireGuard route or proxy profile")
	}

	client, transportLabel, err := BuildHTTPClient(proxyProfile, 18*time.Second)
	if err != nil {
		return ResearchBrowseResult{}, fmt.Errorf("Research Browser transport unavailable: %w", err)
	}

	targetURL, isURL := LooksLikeBrowseURL(input)
	if !isURL {
		// Search mode over WireGuard pool!
		hits, warn := searchWebOverClient(ctx, client, input, 8, false, time.Now().UTC())
		res := ResearchBrowseResult{
			Mode:          "search",
			Query:         input,
			Title:         "Search: " + input,
			Transport:     transportLabel,
			AbsorbStatus:  "yellow",
			AbsorbReason:  "Search results page — click any result to open & check absorbability.",
			RobotsAllowed: true,
			SearchHits:    hits,
			DurationMS:    time.Since(start).Milliseconds(),
		}
		if len(hits) == 0 && warn != "" {
			res.AbsorbStatus = "red"
			res.AbsorbReason = "Search returned no results (" + warn + ")"
		}
		return res, nil
	}

	parsedURL, err := url.Parse(targetURL)
	if err != nil || parsedURL.Host == "" {
		return ResearchBrowseResult{}, errors.New("invalid URL")
	}

	res := ResearchBrowseResult{
		Mode:      "page",
		URL:       targetURL,
		FinalURL:  targetURL,
		Title:     parsedURL.Host,
		Transport: transportLabel,
	}

	// 1. Check robots.txt politely to drive the Green / Yellow / Red absorbability dot!
	robCtx, robCancel := context.WithTimeout(ctx, 5*time.Second)
	rules := fetchRobots(robCtx, client, parsedURL)
	robCancel()
	reqPath := parsedURL.EscapedPath()
	if reqPath == "" {
		reqPath = "/"
	}
	res.RobotsAllowed = rules.IsAllowed(reqPath)
	res.RobotsDelaySec = rules.CrawlDelaySec

	// 2. Fetch page content over the split-tunnel WireGuard pool.
	code, ctype, body, finalURL, fErr := fetchPage(ctx, client, targetURL)
	res.HTTPStatus = code
	if finalURL != "" {
		res.FinalURL = finalURL
	}
	if fErr != nil {
		res.AbsorbStatus = "red"
		res.AbsorbReason = "Could not load page over WireGuard pool: " + fErr.Error()
		res.DurationMS = time.Since(start).Milliseconds()
		return res, nil
	}
	if code < 200 || code >= 300 {
		res.AbsorbStatus = "red"
		res.AbsorbReason = fmt.Sprintf("Site returned HTTP %d — not absorbable.", code)
		res.DurationMS = time.Since(start).Milliseconds()
		return res, nil
	}
	if looksLikeChallengePage(body) {
		res.BotGated = true
		res.AbsorbStatus = "red"
		res.AbsorbReason = "Not absorbable — site presented a CAPTCHA / anti-bot challenge gate (never bypassed)."
		res.DurationMS = time.Since(start).Milliseconds()
		return res, nil
	}

	baseU, _ := url.Parse(res.FinalURL)
	if baseU == nil {
		baseU = parsedURL
	}
	if strings.Contains(strings.ToLower(ctype), "html") {
		title, text, _ := parseHTMLPage(baseU, body)
		if strings.TrimSpace(title) != "" {
			res.Title = strings.TrimSpace(title)
		}
		res.OriginalMarkdown = trimRunes(text, 14000)
		res.Links = extractLabeledLinks(baseU, body, 36)
	} else {
		res.OriginalMarkdown = trimRunes(strings.TrimSpace(string(body)), 14000)
	}

	// 3. Assign traffic-light absorbability dot.
	switch {
	case !res.RobotsAllowed:
		res.AbsorbStatus = "red"
		res.AbsorbReason = "Not absorbable — disallowed by site's robots.txt (readable here, absorption blocked)."
	case strings.TrimSpace(res.OriginalMarkdown) == "":
		res.AbsorbStatus = "red"
		res.AbsorbReason = "Not absorbable — page appears JavaScript-only or contains no readable text."
	case res.RobotsDelaySec >= 5:
		res.AbsorbStatus = "yellow"
		res.AbsorbReason = fmt.Sprintf("Absorbable (slow robots.txt Crawl-delay: %ds) — click to send to Absorb from Web.", res.RobotsDelaySec)
	default:
		res.AbsorbStatus = "green"
		res.AbsorbReason = "Absorbable (robots.txt OK, clean text) — click to absorb into a Knowledge Base!"
	}

	res.DurationMS = time.Since(start).Milliseconds()
	return res, nil
}

func extractLabeledLinks(base *url.URL, raw []byte, maxLinks int) []BrowserLink {
	matches := anchorWithTextRe.FindAllStringSubmatch(string(raw), maxLinks*4)
	seen := map[string]bool{}
	out := make([]BrowserLink, 0, maxLinks)
	for _, m := range matches {
		if len(out) >= maxLinks {
			break
		}
		if len(m) < 3 {
			continue
		}
		href := html.UnescapeString(strings.TrimSpace(m[1]))
		if href == "" || strings.HasPrefix(href, "javascript:") || strings.HasPrefix(href, "mailto:") {
			continue
		}
		ref, err := url.Parse(href)
		if err != nil {
			continue
		}
		resolved := base.ResolveReference(ref)
		resolved.Fragment = ""
		if resolved.Scheme != "http" && resolved.Scheme != "https" {
			continue
		}
		uStr := resolved.String()
		if seen[uStr] {
			continue
		}
		label := cleanHTMLSnippet(m[2])
		if len(label) < 2 {
			continue
		}
		if len([]rune(label)) > 90 {
			label = string([]rune(label)[:89]) + "…"
		}
		seen[uStr] = true
		out = append(out, BrowserLink{Text: label, URL: uStr})
	}
	return out
}

func trimRunes(s string, max int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= max {
		return string(r)
	}
	return string(r[:max]) + "\n\n… (truncated for reader view; use Absorb from Web to ingest full document)"
}
