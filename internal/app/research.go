package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"romy/internal/memory"
	"romy/internal/webacquire"
)

const (
	researchSourceLimit    = 4
	researchPagesPerSource = 4
)

// TopicResearchSource is a public source selected from live WebBridge search.
type TopicResearchSource struct {
	Title string `json:"title"`
	URL   string `json:"url"`
	Host  string `json:"host"`
}

// TopicResearchJob identifies one bounded, independently observable source crawl.
type TopicResearchJob struct {
	ID       string `json:"id"`
	Host     string `json:"host"`
	Status   string `json:"status"`
	MaxPages int    `json:"max_pages"`
}

// TopicResearchResult reports work that was actually started, not work that is
// merely proposed by a language model.
type TopicResearchResult struct {
	Topic              string                `json:"topic"`
	Collection         string                `json:"collection"`
	Sources            []TopicResearchSource `json:"sources"`
	Jobs               []TopicResearchJob    `json:"jobs"`
	PageBudget         int                   `json:"page_budget"`
	ManifestDocumentID string                `json:"manifest_document_id,omitempty"`
	Warnings           []string              `json:"warnings,omitempty"`
}

// ResearchTopicFromPrompt recognizes an explicit user command. It deliberately
// does not classify ordinary questions that merely contain the word research.
func ResearchTopicFromPrompt(prompt string) (string, bool) {
	raw := strings.TrimSpace(prompt)
	if raw == "" {
		return "", false
	}
	lower := strings.ToLower(raw)
	prefixes := []string{
		"hey romy, please research ",
		"hey romy please research ",
		"hey romy, research ",
		"hey romy research ",
		"romy, please research ",
		"romy please research ",
		"romy, research ",
		"romy research ",
		"i would like you to go research ",
		"i'd like you to go research ",
		"i would like you to research ",
		"i'd like you to research ",
		"could you please research ",
		"could you research ",
		"can you please research ",
		"can you research ",
		"would you research ",
		"please go research ",
		"please research ",
		"go research ",
		"research ",
	}
	remainder := ""
	for _, prefix := range prefixes {
		if strings.HasPrefix(lower, prefix) {
			remainder = strings.TrimSpace(raw[len(prefix):])
			break
		}
	}
	if remainder == "" {
		return "", false
	}

	// Quoted topics are unambiguous and let users append instructions without
	// accidentally making those instructions part of the topic name.
	switch {
	case strings.HasPrefix(remainder, "“"):
		openLen := len("“")
		if end := strings.Index(remainder[openLen:], "”"); end >= 0 {
			remainder = remainder[openLen : openLen+end]
		}
	case strings.HasPrefix(remainder, "‘"):
		openLen := len("‘")
		if end := strings.Index(remainder[openLen:], "’"); end >= 0 {
			remainder = remainder[openLen : openLen+end]
		}
	case len(remainder) >= 2 && (remainder[0] == '"' || remainder[0] == '\''):
		quote := remainder[0]
		if end := strings.IndexByte(remainder[1:], quote); end >= 0 {
			remainder = remainder[1 : end+1]
		}
	}

	lowerRemainder := strings.ToLower(remainder)
	// Markers are not ordered by priority: choose the earliest boundary in the
	// prompt so a later instruction can never become part of the topic.
	markers := []string{
		" and safely crawl", " and crawl", " and store", " and learn",
		" and save", " and retain", " retain useful", " and compare findings",
		" compare findings", " and compare", " then retain", " then save",
		" for later retrieval", " for later use", " for later",
		": official documentation", " official documentation for",
		" official documentation", " source-backed knowledge",
		" into the knowledge base", " in the knowledge base",
	}
	boundary := len(remainder)
	for _, marker := range markers {
		if i := strings.Index(lowerRemainder, marker); i >= 0 && i < boundary {
			boundary = i
		}
	}
	remainder = remainder[:boundary]
	topic := strings.Trim(strings.TrimSpace(remainder), " \t\r\n.,:;!?")
	if topic == "" || !utf8.ValidString(topic) || utf8.RuneCountInString(topic) > 120 {
		return "", false
	}
	return topic, true
}

// StartTopicResearch performs a real WebBridge search, selects a small set of
// public source hosts, and starts robots-aware same-host crawls into one topic KB.
// Each source is capped at four pages; at most four hosts are selected (16 pages
// total). Crawls deduplicate unchanged pages and retain source URLs and audit logs.
func (s *Service) StartTopicResearch(ctx context.Context, topic string) (TopicResearchResult, error) {
	topic = strings.TrimSpace(topic)
	if topic == "" || !utf8.ValidString(topic) || utf8.RuneCountInString(topic) > 120 {
		return TopicResearchResult{}, errors.New("research topic must contain 1–120 valid characters")
	}
	if s == nil || s.Jobs == nil {
		return TopicResearchResult{}, errors.New("Romy Core job manager is not initialized")
	}
	eng := s.memoryEngine()
	if eng == nil || eng.Know() == nil {
		return TopicResearchResult{}, errors.New("Romy Knowledge Base is not initialized")
	}

	searchCtx, cancel := context.WithTimeout(ctx, 22*time.Second)
	defer cancel()
	search, err := s.QueryWebBridge(searchCtx, webacquire.WebBridgeRequest{
		Query:         topic,
		Mode:          "search",
		MaxResults:    8,
		RequireTunnel: true,
	})
	if err != nil {
		return TopicResearchResult{}, fmt.Errorf("live research search did not run: %w", err)
	}
	if len(search.Hits) == 0 {
		detail := ""
		if len(search.Warnings) > 0 {
			detail = ": " + strings.Join(search.Warnings, "; ")
		}
		return TopicResearchResult{}, errors.New("WebBridge returned no usable sources; nothing was added to the Knowledge Base" + detail)
	}

	type candidate struct {
		source TopicResearchSource
	}
	candidates := make([]candidate, 0, researchSourceLimit)
	seenHosts := make(map[string]bool)
	for _, hit := range search.Hits {
		if hit.Kind != "search" && hit.Kind != "wikipedia" {
			continue
		}
		u, ok := safeResearchSeedURL(hit.URL)
		if !ok {
			continue
		}
		host := strings.ToLower(u.Hostname())
		key := strings.TrimPrefix(host, "www.")
		if seenHosts[key] {
			continue
		}
		seenHosts[key] = true
		title := strings.TrimSpace(hit.Title)
		if title == "" {
			title = host
		}
		candidates = append(candidates, candidate{
			source: TopicResearchSource{Title: title, URL: u.String(), Host: host},
		})
		if len(candidates) >= researchSourceLimit {
			break
		}
	}
	if len(candidates) == 0 {
		return TopicResearchResult{}, errors.New("WebBridge found results, but none were safe public HTTP(S) crawl targets; nothing was added to the Knowledge Base")
	}

	collection, err := eng.Know().UpsertCollection(memory.KnowledgeCollectionInput{
		Name:        "research-" + topic,
		DisplayName: "Research: " + topic,
		Description: "Source-backed web research collected by Romy. Individual pages retain their source URLs; crawl jobs and page budgets are visible in Romy.",
		Tags:        []string{"research", "web", "topic"},
	})
	if err != nil {
		return TopicResearchResult{}, fmt.Errorf("create research Knowledge Base: %w", err)
	}
	if strings.TrimSpace(collection.Name) == "" {
		return TopicResearchResult{}, errors.New("Knowledge Base did not return a collection identifier")
	}

	result := TopicResearchResult{
		Topic:      topic,
		Collection: collection.Name,
		Sources:    make([]TopicResearchSource, 0, len(candidates)),
		Jobs:       make([]TopicResearchJob, 0, len(candidates)),
		Warnings:   append([]string(nil), search.Warnings...),
	}
	for _, item := range candidates {
		if ctx.Err() != nil {
			result.Warnings = append(result.Warnings, "Research request was cancelled while source jobs were being queued.")
			break
		}
		job, jobErr := s.StartWebCrawl(webacquire.CrawlRequest{
			SeedURL:      item.source.URL,
			Collection:   collection.Name,
			Scope:        webacquire.ScopeSameHost,
			MaxPages:     researchPagesPerSource,
			MaxDepth:     2,
			MinDelayMS:   2200,
			MaxDelayMS:   4500,
			CredentialID: "wg-pool:auto",
			Tags:         []string{"research", "web", "topic-" + collection.Name},
		})
		if jobErr != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("%s was not queued: %v", item.source.Host, jobErr))
			continue
		}
		result.Sources = append(result.Sources, item.source)
		result.Jobs = append(result.Jobs, TopicResearchJob{
			ID:       job.ID,
			Host:     item.source.Host,
			Status:   job.Status,
			MaxPages: researchPagesPerSource,
		})
		result.PageBudget += researchPagesPerSource
	}
	if len(result.Jobs) == 0 {
		return result, errors.New("no source crawls could be queued; no claim of research completion is made")
	}

	// This is a source manifest, not an AI-written summary. It records precisely
	// what was discovered and queued; accepted pages are ingested separately.
	var manifest strings.Builder
	fmt.Fprintf(&manifest, "# Research source index: %s\n\n", topic)
	manifest.WriteString("## Collection\n\n")
	fmt.Fprintf(&manifest, "- Knowledge Base: %s\n- State: source crawls queued; research is not yet complete\n- Page budget: up to %d pages across %d public source hosts\n- Scope: same host as each selected seed URL\n- Safeguards: robots.txt, honest user agent, rate-limit and anti-bot respect, no authentication/paywall/CAPTCHA bypass\n- Deduplication: unchanged page content is not stored again\n\n", collection.Name, result.PageBudget, len(result.Jobs))
	manifest.WriteString("## Selected sources\n\n")
	for _, source := range result.Sources {
		fmt.Fprintf(&manifest, "- [%s](%s) — %s\n", source.Title, source.URL, source.Host)
	}
	manifest.WriteString("\n## Crawl jobs\n\n")
	for _, job := range result.Jobs {
		fmt.Fprintf(&manifest, "- %s — %s (%s; up to %d pages)\n", job.ID, job.Host, job.Status, job.MaxPages)
	}
	doc, _, ingestErr := eng.Know().Ingest(memory.KnowledgeIngestInput{
		Collection: collection.Name,
		Title:      "Research source index: " + topic,
		Content:    manifest.String(),
		SourceType: "web_research_manifest",
		SourceRef:  "romy-research:" + collection.Name,
		Tags:       []string{"research", "web", "source-index"},
		ChangeNote: "Created from live WebBridge discovery; page crawls are tracked separately",
		Provenance: "romy-web-research",
	})
	if ingestErr != nil {
		result.Warnings = append(result.Warnings, "Crawls were queued, but the source index could not be saved: "+ingestErr.Error())
	} else {
		result.ManifestDocumentID = doc.ID
	}
	return result, nil
}

func safeResearchSeedURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil || u.User != nil || u.Host == "" {
		return nil, false
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "" || !strings.Contains(host, ".") || net.ParseIP(host) != nil {
		return nil, false
	}
	for _, suffix := range []string{".localhost", ".local", ".lan", ".internal", ".home", ".test", ".invalid"} {
		if host == strings.TrimPrefix(suffix, ".") || strings.HasSuffix(host, suffix) {
			return nil, false
		}
	}
	if port := u.Port(); port != "" && port != "80" && port != "443" {
		return nil, false
	}
	u.Fragment = ""
	return u, true
}

// Acknowledgement reports work that was actually queued without claiming that
// source pages have already been crawled or learned.
func (r TopicResearchResult) Acknowledgement() string {
	var b strings.Builder
	fmt.Fprintf(&b, "I found %d eligible public source hosts for **%s** and started their crawls. The material is being collected into the **%s** Knowledge Base.\n\n", len(r.Sources), r.Topic, r.Collection)
	fmt.Fprintf(&b, "The run is capped at **%d pages** total (four per source), stays on each source host, observes robots.txt and crawl delays, skips access restrictions and anti-bot gates, and avoids storing unchanged pages again. The crawls are still running; I will not call the research complete until their jobs report completion.", r.PageBudget)
	if len(r.Sources) > 0 {
		b.WriteString("\n\n**Selected sources and crawl jobs**\n")
		for i, source := range r.Sources {
			jobText := "crawl job not queued"
			if i < len(r.Jobs) {
				job := r.Jobs[i]
				jobText = fmt.Sprintf("job %s · %s · up to %d pages", job.ID, job.Status, job.MaxPages)
			}
			fmt.Fprintf(&b, "- [%s](%s) — %s · %s\n", source.Title, source.URL, source.Host, jobText)
		}
	}
	if r.ManifestDocumentID != "" {
		fmt.Fprintf(&b, "\nSource index saved in the Knowledge Base as document %s.", r.ManifestDocumentID)
	}
	if len(r.Warnings) > 0 {
		b.WriteString("\n\nWarnings:\n")
		for _, warning := range r.Warnings {
			b.WriteString("- ")
			b.WriteString(warning)
			b.WriteByte('\n')
		}
	}
	return b.String()
}
