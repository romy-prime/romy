package webacquire

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"romy/internal/credentials"
)

func TestWebBridgeIntentDetectionAndLocationExtraction(t *testing.T) {
	q := "Hey Romy, what's the time in Ireland right now and how's the weather there?"
	if !QueryWantsTime(q) {
		t.Fatalf("expected QueryWantsTime(%q) = true", q)
	}
	if !QueryWantsWeather(q) {
		t.Fatalf("expected QueryWantsWeather(%q) = true", q)
	}
	if loc := ExtractLocationFromQuery(q); !strings.EqualFold(loc, "Ireland") {
		t.Fatalf("ExtractLocationFromQuery(%q) = %q, want Ireland", q, loc)
	}
	if QueryNeedsWebBridge("Hey Romy, can you give me the pinout for the MSP3526 3.5 inch module?") {
		t.Fatal("hardware pinout query must not unnecessarily trigger WebBridge")
	}
	if !QueryNeedsWebBridge("search the web for latest Linux 6.12 kernel features") {
		t.Fatal("explicit web search query must trigger WebBridge")
	}
	if !QueryNeedsWebBridge("can you tell me if any football games are on tv tomorrow") {
		t.Fatal("TV/schedule tomorrow query must trigger WebBridge")
	}
	if u := ExtractFirstURL("Can you summarize https://wiki.gentoo.org/wiki/Handbook:AMD64 please?"); u != "https://wiki.gentoo.org/wiki/Handbook:AMD64" {
		t.Fatalf("ExtractFirstURL got %q", u)
	}
}

func TestWebBridgeLocalClockAndFailClosedTunnelGuard(t *testing.T) {
	res, err := RunWebBridge(context.Background(), WebBridgeRequest{
		Query:         "What time is it in Ireland?",
		Mode:          "clock",
		RequireTunnel: true,
	}, nil)
	if err != nil {
		t.Fatalf("curated local clock should succeed offline: %v", err)
	}
	if len(res.Hits) != 1 || !strings.Contains(res.Hits[0].Snippet, "Europe/Dublin") {
		t.Fatalf("expected Europe/Dublin clock hit, got %+v", res.Hits)
	}

	// Networked lookup with RequireTunnel=true and nil profile MUST fail closed!
	_, err = RunWebBridge(context.Background(), WebBridgeRequest{
		Query:         "weather in Ireland",
		Mode:          "weather",
		RequireTunnel: true,
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "fail-closed") {
		t.Fatalf("expected fail-closed tunnel error, got %v", err)
	}
}

func TestParseDDGHTMLAndRedirectUnwrap(t *testing.T) {
	sample := `
	<div class="result">
		<a class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fwww.met.ie%2Fforecasts&amp;rut=1">Met Éireann Weather</a>
		<a class="result__snippet">Official weather forecast for Ireland.</a>
	</div>`
	hits := parseDDGHTML(sample, 4, time.Now().UTC())
	if len(hits) != 1 {
		t.Fatalf("expected 1 DDG hit, got %d", len(hits))
	}
	if hits[0].URL != "https://www.met.ie/forecasts" || hits[0].Title != "Met Éireann Weather" {
		t.Fatalf("unexpected DDG hit: %+v", hits[0])
	}

	if u, ok := LooksLikeBrowseURL("wiki.gentoo.org/wiki/Handbook:AMD64"); !ok || u != "https://wiki.gentoo.org/wiki/Handbook:AMD64" {
		t.Fatalf("LooksLikeBrowseURL bare domain got (%q, %v)", u, ok)
	}
	if _, ok := LooksLikeBrowseURL("chinese ESP32 SPI display pinout"); ok {
		t.Fatal("LooksLikeBrowseURL should treat multi-word query as search, not URL")
	}
}

func TestLiveWebBridgeOverWGPool(t *testing.T) {
	if os.Getenv("ROMY_LIVE_WEBBRIDGE_TEST") != "1" {
		t.Skip("set ROMY_LIVE_WEBBRIDGE_TEST=1 to run live WireGuard pool WebBridge test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	st := DetectHostWireGuard(ctx)
	var ifaces []string
	for _, it := range st.Interfaces {
		if it.Up && !it.IsDefaultRoute && len(it.Addresses) > 0 {
			ifaces = append(ifaces, it.Name)
		}
	}
	if len(ifaces) == 0 {
		t.Fatal("no active split-tunnel WireGuard interfaces detected")
	}
	prof := &credentials.ResolvedProfile{
		ProfileSummary: credentials.ProfileSummary{
			ID:        "wg-pool:auto",
			Name:      "Split-Tunnel Pool",
			Provider:  "host-wireguard-pool",
			Kind:      credentials.KindWireGuardIface,
			Endpoint:  strings.Join(ifaces, ","),
			TunnelDNS: "10.252.0.1",
		},
	}

	res1, err := RunWebBridge(ctx, WebBridgeRequest{
		Query:         "Hey Romy, what's the time in Ireland right now and how's the weather there?",
		Mode:          "auto",
		RequireTunnel: true,
	}, prof)
	if err != nil {
		t.Fatalf("Ireland time+weather failed: %v", err)
	}
	t.Logf("Ireland time+weather (%dms via %s, warnings=%v):", res1.DurationMS, res1.Transport, res1.Warnings)
	for _, h := range res1.Hits {
		t.Logf("  [%s] %s => %s", h.Kind, h.Title, h.Snippet)
	}
	if len(res1.Hits) < 2 {
		t.Fatalf("expected both weather and clock hits, got %d", len(res1.Hits))
	}

	res2, err := RunWebBridge(ctx, WebBridgeRequest{
		Query:         "Gentoo Linux",
		Mode:          "search",
		MaxResults:    3,
		RequireTunnel: true,
	}, prof)
	if err != nil {
		t.Fatalf("live web search failed: %v", err)
	}
	t.Logf("Live search (%dms via %s, warnings=%v):", res2.DurationMS, res2.Transport, res2.Warnings)
	for _, h := range res2.Hits {
		t.Logf("  [%s] %s (%s) => %s", h.Kind, h.Title, h.URL, h.Snippet)
	}
	if len(res2.Hits) == 0 {
		t.Fatalf("expected >=1 live search hit")
	}
}
