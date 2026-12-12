package app

import (
	"context"
	"fmt"
	"strings"

	"romy/internal/memory"
	"romy/internal/webacquire"
)

// WebBridgeStatus reports live availability of Romy's split-tunnel WireGuard
// pool for Chat live web search, weather, URL fetch, and world clock lookups.
func (s *Service) WebBridgeStatus(ctx context.Context) webacquire.WebBridgeStatus {
	st := webacquire.DetectHostWireGuard(ctx)
	var active []string
	for _, item := range st.Interfaces {
		if item.Up && !item.IsDefaultRoute && len(item.Addresses) > 0 {
			active = append(active, item.Name)
		}
	}
	res := webacquire.WebBridgeStatus{
		Ready:          len(active) > 0,
		ActiveWGCount:  len(active),
		ActiveWGIfaces: active,
		FailClosed:     true,
		Capabilities:   []string{"clock", "weather", "search", "fetch"},
	}
	if len(active) > 0 {
		res.Transport = fmt.Sprintf("wg-pool:auto (%d routes: %s)", len(active), strings.Join(active, ", "))
		res.Note = fmt.Sprintf("Live WebBridge active across %d split-tunnel WireGuard route(s); host default route untouched.", len(active))
	} else {
		res.Transport = "offline (no active split-tunnel WG routes)"
		res.Note = "No active split-tunnel WireGuard routes detected. Local world clock remains available; outbound web search fails closed until a WireGuard route is active."
	}
	return res
}

// QueryWebBridge executes a live WebBridge lookup strictly over Romy's
// split-tunnel WireGuard pool (wg-pool:auto) with fail-closed leak protection.
func (s *Service) QueryWebBridge(ctx context.Context, req webacquire.WebBridgeRequest) (webacquire.WebBridgeResult, error) {
	prof, err := s.resolveWebRoute(webacquire.CrawlRequest{CredentialID: "wg-pool:auto"})
	if err != nil {
		// Allow pure curated local world-clock queries even if no tunnel is up,
		// while still failing closed for any outbound network lookup.
		if req.RequireTunnel {
			return webacquire.RunWebBridge(ctx, req, nil)
		}
		return webacquire.WebBridgeResult{}, err
	}
	return webacquire.RunWebBridge(ctx, req, prof)
}

func formatWebBridgeContextBlock(res webacquire.WebBridgeResult) (string, []memory.RecallHit) {
	if len(res.Hits) == 0 {
		return "", nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<romy_web_context>\nLive real-time data retrieved by Romy WebBridge (transport: %s, %dms).\n", res.Transport, res.DurationMS)
	b.WriteString("Use these live facts directly to answer the user's question accurately and cite source URLs when helpful. Do NOT say you lack real-time access when the live data is provided below.\n")

	recallHits := make([]memory.RecallHit, 0, len(res.Hits))
	for _, h := range res.Hits {
		cite := h.URL
		if cite == "" {
			cite = h.Source
		}
		fmt.Fprintf(&b, "- [%s] %s: %s (source: %s)\n", h.Kind, h.Title, h.Snippet, cite)
		recallHits = append(recallHits, memory.RecallHit{
			ID:           "web:" + h.Kind + ":" + h.Source,
			SourceLayer:  "web-bridge",
			Kind:         h.Kind,
			Modality:     memory.ModalityText,
			Title:        h.Title,
			Excerpt:      h.Snippet,
			Citation:     fmt.Sprintf("web:%s (%s)", cite, res.Transport),
			Score:        2.5,
			Confirmation: memory.ConfirmConfirmed,
		})
	}
	b.WriteString("</romy_web_context>")
	return b.String(), recallHits
}
