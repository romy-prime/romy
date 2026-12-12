package webacquire

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"romy/internal/credentials"
)

// WebBridgeRequest describes a live internet lookup executed over Romy's
// split-tunnel WireGuard pool (or configured proxy profile).
type WebBridgeRequest struct {
	Query         string `json:"query"`
	Mode          string `json:"mode,omitempty"`           // auto, search, weather, clock, fetch
	Location      string `json:"location,omitempty"`       // optional explicit location for weather/clock
	URL           string `json:"url,omitempty"`            // optional explicit URL for fetch mode
	MaxResults    int    `json:"max_results,omitempty"`    // default 4
	ReadTopResult bool   `json:"read_top_result,omitempty"`// fetch clean excerpt of #1 search result
	RequireTunnel bool   `json:"require_tunnel,omitempty"` // fail-closed if no WireGuard/proxy profile
}

// WebBridgeHit is one grounded live result returned by WebBridge.
type WebBridgeHit struct {
	Kind      string    `json:"kind"` // clock, weather, search, page, wikipedia
	Title     string    `json:"title"`
	URL       string    `json:"url,omitempty"`
	Snippet   string    `json:"snippet"`
	Source    string    `json:"source"`
	FetchedAt time.Time `json:"fetched_at"`
}

// WebBridgeResult aggregates live WebBridge findings plus transport provenance.
type WebBridgeResult struct {
	Query      string         `json:"query"`
	Mode       string         `json:"mode"`
	Transport  string         `json:"transport"`
	DurationMS int64          `json:"duration_ms"`
	Hits       []WebBridgeHit `json:"hits"`
	Warnings   []string       `json:"warnings,omitempty"`
}

// WebBridgeStatus reports whether Romy's WebBridge has active split-tunnel
// WireGuard routes ready for fail-closed live lookups.
type WebBridgeStatus struct {
	Ready           bool     `json:"ready"`
	Transport       string   `json:"transport"`
	ActiveWGCount   int      `json:"active_wg_count"`
	ActiveWGIfaces  []string `json:"active_wg_ifaces,omitempty"`
	FailClosed      bool     `json:"fail_closed"`
	Capabilities    []string `json:"capabilities"`
	Note            string   `json:"note"`
}

var (
	bridgeURLRe      = regexp.MustCompile(`https?://[^\s<>"'\)\]]+`)
	ddgAnchorRe      = regexp.MustCompile(`(?is)<a[^>]+class="[^"]*result__a[^"]*"[^>]+href="([^"]+)"[^>]*>(.*?)</a>`)
	ddgSnippetRe     = regexp.MustCompile(`(?is)<(?:a|div)[^>]+class="[^"]*result__snippet[^"]*"[^>]*>(.*?)</(?:a|div)>`)
	ddgLiteLinkRe    = regexp.MustCompile(`(?is)<a[^>]+class=['"]result-link['"][^>]+href=['"]([^'"]+)['"][^>]*>(.*?)</a>`)
	ddgLiteSnipRe    = regexp.MustCompile(`(?is)<td[^>]+class=['"]result-snippet['"][^>]*>(.*?)</td>`)
	stripTagRe       = regexp.MustCompile(`(?s)<[^>]*>`)
	locationInQueryRe = regexp.MustCompile(`(?i)\b(?:in|for|at|around|near)\s+([a-z][a-z\s\-\.'’]{1,42})`)
)

// RunWebBridge executes live world-clock, weather, URL fetch, and/or web search
// queries strictly over the supplied proxy/WireGuard profile (never leaking off
// the WireGuard pool when RequireTunnel is set).
func RunWebBridge(ctx context.Context, req WebBridgeRequest, proxyProfile *credentials.ResolvedProfile) (WebBridgeResult, error) {
	start := time.Now()
	query := strings.TrimSpace(req.Query)
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "auto"
	}
	if req.MaxResults <= 0 || req.MaxResults > 8 {
		req.MaxResults = 4
	}

	res := WebBridgeResult{
		Query: query,
		Mode:  mode,
		Hits:  []WebBridgeHit{},
	}

	wantsClock := mode == "clock" || (mode == "auto" && QueryWantsTime(query))
	wantsWeather := mode == "weather" || (mode == "auto" && QueryWantsWeather(query))
	explicitURL := strings.TrimSpace(req.URL)
	if explicitURL == "" && (mode == "fetch" || mode == "auto") {
		explicitURL = ExtractFirstURL(query)
	}
	wantsFetch := explicitURL != ""
	wantsSearch := mode == "search" || (mode == "auto" && !wantsClock && !wantsWeather && !wantsFetch && QueryWantsWebSearch(query))

	// Local-only world clock can succeed even without outbound network if the
	// location is in our curated IANA timezone table.
	locQuery := strings.TrimSpace(req.Location)
	if locQuery == "" {
		locQuery = ExtractLocationFromQuery(query)
	}

	needsNetwork := wantsWeather || wantsFetch || wantsSearch || (wantsClock && locQuery != "" && lookupCuratedTimezone(locQuery) == "")
	var client *http.Client
	transportLabel := "local-clock"
	if needsNetwork {
		if req.RequireTunnel && proxyProfile == nil {
			res.Transport = "blocked (no active tunnel)"
			res.DurationMS = time.Since(start).Milliseconds()
			return res, errors.New("WebBridge fail-closed: no active WireGuard tunnel or proxy route available")
		}
		var err error
		client, transportLabel, err = BuildHTTPClient(proxyProfile, 14*time.Second)
		if err != nil {
			res.Transport = "unavailable"
			res.DurationMS = time.Since(start).Milliseconds()
			return res, fmt.Errorf("WebBridge transport unavailable: %w", err)
		}
	}
	res.Transport = transportLabel

	nowUTC := time.Now().UTC()

	// 1. Live Weather (Open-Meteo Geocoding + Forecast over WireGuard pool).
	// Also returns exact IANA timezone for ANY city/region on earth!
	var geoPlace *openMeteoGeoPlace
	if wantsWeather && client != nil {
		target := locQuery
		if target == "" {
			target = query
		}
		hit, place, err := lookupOpenMeteoWeather(ctx, client, target, nowUTC)
		if err != nil {
			res.Warnings = append(res.Warnings, "weather lookup: "+err.Error())
		} else {
			geoPlace = place
			res.Hits = append(res.Hits, hit)
		}
	}

	// 2. Live World Clock (zero-latency IANA tzdata, enriched with geocoded tz if needed).
	if wantsClock {
		tzName := ""
		placeLabel := locQuery
		if geoPlace != nil && geoPlace.Timezone != "" {
			tzName = geoPlace.Timezone
			placeLabel = formatGeoLabel(*geoPlace)
		} else if locQuery != "" {
			tzName = lookupCuratedTimezone(locQuery)
			if tzName == "" && client != nil {
				if place, err := geocodeOpenMeteo(ctx, client, locQuery); err == nil && place != nil && place.Timezone != "" {
					tzName = place.Timezone
					placeLabel = formatGeoLabel(*place)
				}
			}
		}
		res.Hits = append(res.Hits, buildWorldClockHit(placeLabel, tzName, nowUTC))
	}

	// 3. Explicit URL Fetch over WireGuard pool (honoring bot-gate detection).
	if wantsFetch && client != nil {
		hit, err := fetchURLBridgeHit(ctx, client, explicitURL, nowUTC)
		if err != nil {
			res.Warnings = append(res.Warnings, "fetch "+explicitURL+": "+err.Error())
		} else {
			res.Hits = append(res.Hits, hit)
		}
	}

	// 4. Live Web Search over WireGuard pool (DuckDuckGo HTML/Lite + Wikipedia fallback).
	if wantsSearch && client != nil && query != "" {
		searchQ := enrichTemporalSearchQuery(query, nowUTC.Local())
		searchHits, warn := searchWebOverClient(ctx, client, searchQ, req.MaxResults, req.ReadTopResult, nowUTC)
		if warn != "" {
			res.Warnings = append(res.Warnings, warn)
		}
		res.Hits = append(res.Hits, searchHits...)
	}

	res.DurationMS = time.Since(start).Milliseconds()
	return res, nil
}

// QueryNeedsWebBridge returns true when a natural-language chat prompt clearly
// calls for live clock, weather, URL fetch, or current internet lookup.
func QueryNeedsWebBridge(prompt string) bool {
	return QueryWantsTime(prompt) || QueryWantsWeather(prompt) || ExtractFirstURL(prompt) != "" || QueryWantsWebSearch(prompt)
}

func QueryWantsTime(prompt string) bool {
	low := strings.ToLower(strings.TrimSpace(prompt))
	if low == "" {
		return false
	}
	for _, p := range []string{
		"what time", "what's the time", "whats the time", "current time",
		"time in ", "time is it", "local time", "time zone", "timezone",
		"what day is it", "what is today's date", "what's the date", "today's date",
	} {
		if strings.Contains(low, p) {
			return true
		}
	}
	return false
}

func QueryWantsWeather(prompt string) bool {
	low := strings.ToLower(strings.TrimSpace(prompt))
	if low == "" {
		return false
	}
	for _, p := range []string{
		"weather", "forecast", "temperature in", "temp in", "raining in",
		"snowing in", "how hot is it", "how cold is it", "humidity in",
	} {
		if strings.Contains(low, p) {
			return true
		}
	}
	return false
}

func QueryWantsWebSearch(prompt string) bool {
	low := strings.ToLower(strings.TrimSpace(prompt))
	if low == "" {
		return false
	}
	for _, p := range []string{
		"search the web", "search online", "look up online", "web search",
		"google ", "check online", "find online", "on the internet",
		"latest news", "current news", "news about", "news in ", "breaking news",
		"latest release", "latest version of", "newest version of",
		"right now", "currently ", "today's ", "this week's ", "tonight", "tomorrow",
		"on tv", "tv schedule", "tv listings", "what channel", "games on", "playing today",
		"playing tomorrow", "schedule for", "when is the next", "what time does",
		"stock price", "share price", "exchange rate", "bitcoin price", "btc price",
		"who won ", "score of ", "scores", "standings", "who is the current ",
		"current president", "current prime minister", "release date of",
		"nfl ", "nba ", "nhl ", "mlb ", "premier league", "champions league",
	} {
		if strings.Contains(low, p) {
			return true
		}
	}
	return false
}

func enrichTemporalSearchQuery(query string, localNow time.Time) string {
	low := strings.ToLower(query)
	switch {
	case strings.Contains(low, "tomorrow"):
		tmrw := localNow.AddDate(0, 0, 1)
		return query + " " + tmrw.Format("January 2 2006")
	case strings.Contains(low, "today") || strings.Contains(low, "tonight"):
		return query + " " + localNow.Format("January 2 2006")
	default:
		return query
	}
}

func ExtractFirstURL(text string) string {
	m := bridgeURLRe.FindString(text)
	return strings.TrimRight(m, ".,;:!?")
}

func ExtractLocationFromQuery(prompt string) string {
	cleaned := strings.TrimSpace(prompt)
	if cleaned == "" {
		return ""
	}
	// Strip trailing temporal/question filler after "in <location>".
	matches := locationInQueryRe.FindAllStringSubmatch(cleaned, -1)
	stopTails := []string{
		" right now", " right", " now", " today", " tonight", " tomorrow",
		" currently", " at the moment", " please", " and ", " or ", "?", ".", ",",
	}
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		cand := strings.TrimSpace(m[1])
		low := strings.ToLower(cand)
		cut := len(cand)
		for _, tail := range stopTails {
			if idx := strings.Index(low, tail); idx >= 0 && idx < cut {
				cut = idx
			}
		}
		cand = strings.TrimSpace(strings.Trim(cand[:cut], ".,?!'\""))
		lowCand := strings.ToLower(cand)
		if cand == "" || lowCand == "the" || lowCand == "my" || lowCand == "this" || lowCand == "a" || lowCand == "an" || lowCand == "general" || lowCand == "english" || lowCand == "gentoo" || lowCand == "python" || lowCand == "linux" {
			continue
		}
		if len(cand) >= 2 {
			return cand
		}
	}
	return ""
}

// --- World Clock ---

var curatedTimezones = map[string]string{
	"ireland": "Europe/Dublin", "dublin": "Europe/Dublin", "cork": "Europe/Dublin", "galway": "Europe/Dublin",
	"uk": "Europe/London", "united kingdom": "Europe/London", "england": "Europe/London", "london": "Europe/London",
	"scotland": "Europe/London", "edinburgh": "Europe/London", "wales": "Europe/London", "belfast": "Europe/London",
	"france": "Europe/Paris", "paris": "Europe/Paris",
	"germany": "Europe/Berlin", "berlin": "Europe/Berlin", "munich": "Europe/Berlin",
	"netherlands": "Europe/Amsterdam", "amsterdam": "Europe/Amsterdam",
	"spain": "Europe/Madrid", "madrid": "Europe/Madrid", "barcelona": "Europe/Madrid",
	"italy": "Europe/Rome", "rome": "Europe/Rome", "milan": "Europe/Rome",
	"portugal": "Europe/Lisbon", "lisbon": "Europe/Lisbon",
	"switzerland": "Europe/Zurich", "zurich": "Europe/Zurich",
	"sweden": "Europe/Stockholm", "stockholm": "Europe/Stockholm",
	"norway": "Europe/Oslo", "oslo": "Europe/Oslo",
	"finland": "Europe/Helsinki", "helsinki": "Europe/Helsinki",
	"poland": "Europe/Warsaw", "warsaw": "Europe/Warsaw",
	"greece": "Europe/Athens", "athens": "Europe/Athens",
	"turkey": "Europe/Istanbul", "istanbul": "Europe/Istanbul",
	"new york": "America/New_York", "nyc": "America/New_York", "boston": "America/New_York",
	"atlanta": "America/New_York", "miami": "America/New_York", "washington": "America/New_York",
	"asheville": "America/New_York", "north carolina": "America/New_York",
	"toronto": "America/Toronto", "montreal": "America/Toronto", "ottawa": "America/Toronto",
	"chicago": "America/Chicago", "dallas": "America/Chicago", "austin": "America/Chicago", "houston": "America/Chicago",
	"denver": "America/Denver", "salt lake": "America/Denver", "salt lake city": "America/Denver", "phoenix": "America/Phoenix",
	"los angeles": "America/Los_Angeles", "san francisco": "America/Los_Angeles", "seattle": "America/Los_Angeles",
	"california": "America/Los_Angeles", "vancouver": "America/Vancouver",
	"alaska": "America/Anchorage", "hawaii": "Pacific/Honolulu", "honolulu": "Pacific/Honolulu",
	"mexico city": "America/Mexico_City", "sao paulo": "America/Sao_Paulo", "brazil": "America/Sao_Paulo",
	"buenos aires": "America/Argentina/Buenos_Aires", "argentina": "America/Argentina/Buenos_Aires",
	"japan": "Asia/Tokyo", "tokyo": "Asia/Tokyo", "osaka": "Asia/Tokyo",
	"south korea": "Asia/Seoul", "korea": "Asia/Seoul", "seoul": "Asia/Seoul",
	"china": "Asia/Shanghai", "beijing": "Asia/Shanghai", "shanghai": "Asia/Shanghai", "shenzhen": "Asia/Shanghai",
	"hong kong": "Asia/Hong_Kong", "taiwan": "Asia/Taipei", "taipei": "Asia/Taipei",
	"singapore": "Asia/Singapore", "india": "Asia/Kolkata", "mumbai": "Asia/Kolkata", "delhi": "Asia/Kolkata",
	"dubai": "Asia/Dubai", "uae": "Asia/Dubai", "israel": "Asia/Jerusalem",
	"australia": "Australia/Sydney", "sydney": "Australia/Sydney", "melbourne": "Australia/Melbourne", "perth": "Australia/Perth",
	"new zealand": "Pacific/Auckland", "auckland": "Pacific/Auckland",
	"south africa": "Africa/Johannesburg", "cairo": "Africa/Cairo", "egypt": "Africa/Cairo",
	"utc": "UTC", "gmt": "UTC",
}

func lookupCuratedTimezone(place string) string {
	low := strings.ToLower(strings.TrimSpace(place))
	if tz, ok := curatedTimezones[low]; ok {
		return tz
	}
	// Strip leading "the " (e.g. "the UK", "the Netherlands").
	if trimmed := strings.TrimPrefix(low, "the "); trimmed != low {
		if tz, ok := curatedTimezones[trimmed]; ok {
			return tz
		}
	}
	return ""
}

func buildWorldClockHit(placeLabel, tzName string, nowUTC time.Time) WebBridgeHit {
	hostLocal := nowUTC.Local()
	var b strings.Builder
	title := "Live World Clock"
	if tzName != "" {
		if loc, err := time.LoadLocation(tzName); err == nil {
			target := nowUTC.In(loc)
			zone, offsetSec := target.Zone()
			sign := "+"
			if offsetSec < 0 {
				sign = "-"
				offsetSec = -offsetSec
			}
			offH := offsetSec / 3600
			offM := (offsetSec % 3600) / 60
			if placeLabel == "" {
				placeLabel = tzName
			}
			title = fmt.Sprintf("Live Local Time in %s (%s)", placeLabel, tzName)
			fmt.Fprintf(&b, "Current local time in %s (%s): %s (%s, UTC%s%02d:%02d) on %s. ",
				placeLabel, tzName,
				target.Format("3:04 PM"),
				target.Format("15:04"),
				sign, offH, offM,
				target.Format("Monday, January 2, 2006"),
			)
			fmt.Fprintf(&b, "Timezone abbreviation: %s. ", zone)
		}
	}
	fmt.Fprintf(&b, "UTC time: %s (%s). Host local time: %s (%s).",
		nowUTC.Format("15:04 UTC"),
		nowUTC.Format("2006-01-02"),
		hostLocal.Format("3:04 PM MST"),
		hostLocal.Format("Monday, January 2, 2006"),
	)
	return WebBridgeHit{
		Kind:      "clock",
		Title:     title,
		Snippet:   b.String(),
		Source:    "system-tzdata",
		FetchedAt: nowUTC,
	}
}

// --- Live Weather via Open-Meteo (free, open, no key, over WireGuard pool) ---

type openMeteoGeoPlace struct {
	Name      string  `json:"name"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Country   string  `json:"country"`
	Admin1    string  `json:"admin1"`
	Timezone  string  `json:"timezone"`
}

func formatGeoLabel(p openMeteoGeoPlace) string {
	parts := []string{p.Name}
	if p.Admin1 != "" && !strings.EqualFold(p.Admin1, p.Name) {
		parts = append(parts, p.Admin1)
	}
	if p.Country != "" && !strings.EqualFold(p.Country, p.Name) {
		parts = append(parts, p.Country)
	}
	return strings.Join(parts, ", ")
}

func geocodeOpenMeteo(ctx context.Context, client *http.Client, place string) (*openMeteoGeoPlace, error) {
	q := strings.TrimSpace(place)
	// Country names like "Ireland" resolve cleanly to capital/primary city when needed.
	countryDefaults := map[string]string{
		"ireland": "Dublin, Ireland", "uk": "London", "united kingdom": "London",
		"france": "Paris", "germany": "Berlin", "japan": "Tokyo", "spain": "Madrid",
		"italy": "Rome", "netherlands": "Amsterdam", "australia": "Sydney",
	}
	if mapped, ok := countryDefaults[strings.ToLower(q)]; ok {
		q = mapped
	}
	// Strip ", Country" for Open-Meteo name search (Open-Meteo prefers city name).
	searchName := q
	filterCountry := ""
	if parts := strings.SplitN(q, ",", 2); len(parts) == 2 {
		searchName = strings.TrimSpace(parts[0])
		filterCountry = strings.ToLower(strings.TrimSpace(parts[1]))
	}

	u := "https://geocoding-api.open-meteo.com/v1/search?count=5&language=en&format=json&name=" + url.QueryEscape(searchName)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", DefaultUserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("geocoding HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Results []openMeteoGeoPlace `json:"results"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256*1024)).Decode(&payload); err != nil {
		return nil, err
	}
	if len(payload.Results) == 0 {
		return nil, fmt.Errorf("location %q not found", place)
	}
	if filterCountry != "" {
		for i := range payload.Results {
			if strings.Contains(strings.ToLower(payload.Results[i].Country), filterCountry) {
				return &payload.Results[i], nil
			}
		}
	}
	return &payload.Results[0], nil
}

func lookupOpenMeteoWeather(ctx context.Context, client *http.Client, location string, nowUTC time.Time) (WebBridgeHit, *openMeteoGeoPlace, error) {
	place, err := geocodeOpenMeteo(ctx, client, location)
	if err != nil {
		return WebBridgeHit{}, nil, err
	}
	u := fmt.Sprintf(
		"https://api.open-meteo.com/v1/forecast?latitude=%.4f&longitude=%.4f&current=temperature_2m,relative_humidity_2m,apparent_temperature,precipitation,weather_code,wind_speed_10m&daily=weather_code,temperature_2m_max,temperature_2m_min,precipitation_probability_max&timezone=auto&forecast_days=3",
		place.Latitude, place.Longitude,
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return WebBridgeHit{}, place, err
	}
	req.Header.Set("User-Agent", DefaultUserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return WebBridgeHit{}, place, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return WebBridgeHit{}, place, fmt.Errorf("open-meteo HTTP %d", resp.StatusCode)
	}
	var fc struct {
		Timezone string `json:"timezone"`
		Current  struct {
			Time                string  `json:"time"`
			Temperature2m       float64 `json:"temperature_2m"`
			RelativeHumidity2m  int     `json:"relative_humidity_2m"`
			ApparentTemperature float64 `json:"apparent_temperature"`
			Precipitation       float64 `json:"precipitation"`
			WeatherCode         int     `json:"weather_code"`
			WindSpeed10m        float64 `json:"wind_speed_10m"`
		} `json:"current"`
		Daily struct {
			Time                        []string  `json:"time"`
			WeatherCode                 []int     `json:"weather_code"`
			Temperature2mMax            []float64 `json:"temperature_2m_max"`
			Temperature2mMin            []float64 `json:"temperature_2m_min"`
			PrecipitationProbabilityMax []int     `json:"precipitation_probability_max"`
		} `json:"daily"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256*1024)).Decode(&fc); err != nil {
		return WebBridgeHit{}, place, err
	}
	if fc.Timezone != "" && place.Timezone == "" {
		place.Timezone = fc.Timezone
	}
	cToF := func(c float64) float64 { return c*9.0/5.0 + 32.0 }
	label := formatGeoLabel(*place)
	cond := wmoWeatherDescription(fc.Current.WeatherCode)
	var b strings.Builder
	fmt.Fprintf(&b, "Current weather in %s (observed %s %s): %s, %.1f°C (%.1f°F), feels like %.1f°C (%.1f°F), humidity %d%%, wind %.1f km/h (%.1f mph), precipitation %.1f mm.",
		label, fc.Current.Time, fc.Timezone, cond,
		fc.Current.Temperature2m, cToF(fc.Current.Temperature2m),
		fc.Current.ApparentTemperature, cToF(fc.Current.ApparentTemperature),
		fc.Current.RelativeHumidity2m,
		fc.Current.WindSpeed10m, fc.Current.WindSpeed10m*0.621371,
		fc.Current.Precipitation,
	)
	if len(fc.Daily.Time) > 0 {
		b.WriteString(" Forecast: ")
		for i := 0; i < len(fc.Daily.Time) && i < 3; i++ {
			if i > 0 {
				b.WriteString("; ")
			}
			hi, lo, pprob, wc := 0.0, 0.0, 0, 0
			if i < len(fc.Daily.Temperature2mMax) {
				hi = fc.Daily.Temperature2mMax[i]
			}
			if i < len(fc.Daily.Temperature2mMin) {
				lo = fc.Daily.Temperature2mMin[i]
			}
			if i < len(fc.Daily.PrecipitationProbabilityMax) {
				pprob = fc.Daily.PrecipitationProbabilityMax[i]
			}
			if i < len(fc.Daily.WeatherCode) {
				wc = fc.Daily.WeatherCode[i]
			}
			fmt.Fprintf(&b, "%s: %s, %.0f–%.0f°C (%.0f–%.0f°F), %d%% precip",
				fc.Daily.Time[i], wmoWeatherDescription(wc), lo, hi, cToF(lo), cToF(hi), pprob)
		}
		b.WriteByte('.')
	}
	return WebBridgeHit{
		Kind:      "weather",
		Title:     fmt.Sprintf("Live Weather — %s", label),
		URL:       "https://open-meteo.com/",
		Snippet:   b.String(),
		Source:    "open-meteo",
		FetchedAt: nowUTC,
	}, place, nil
}

func wmoWeatherDescription(code int) string {
	switch code {
	case 0:
		return "Clear sky"
	case 1:
		return "Mainly clear"
	case 2:
		return "Partly cloudy"
	case 3:
		return "Overcast"
	case 45, 48:
		return "Foggy"
	case 51, 53, 55:
		return "Drizzle"
	case 56, 57:
		return "Freezing drizzle"
	case 61:
		return "Light rain"
	case 63:
		return "Moderate rain"
	case 65:
		return "Heavy rain"
	case 66, 67:
		return "Freezing rain"
	case 71, 73, 75:
		return "Snowfall"
	case 77:
		return "Snow grains"
	case 80, 81, 82:
		return "Rain showers"
	case 85, 86:
		return "Snow showers"
	case 95:
		return "Thunderstorm"
	case 96, 99:
		return "Thunderstorm with hail"
	default:
		return fmt.Sprintf("Conditions code %d", code)
	}
}

// --- Polite URL Fetch & Web Search over WireGuard Pool ---

func fetchURLBridgeHit(ctx context.Context, client *http.Client, rawURL string, nowUTC time.Time) (WebBridgeHit, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return WebBridgeHit{}, errors.New("invalid http/https URL")
	}
	code, ctype, body, finalURL, err := fetchPage(ctx, client, rawURL)
	if err != nil {
		return WebBridgeHit{}, err
	}
	if code < 200 || code >= 300 {
		return WebBridgeHit{}, fmt.Errorf("HTTP %d", code)
	}
	if looksLikeChallengePage(body) {
		return WebBridgeHit{}, errors.New("site presented a bot/CAPTCHA verification gate (skipped politely)")
	}
	title := u.Host
	text := ""
	if strings.Contains(strings.ToLower(ctype), "html") {
		fu, _ := url.Parse(finalURL)
		if fu == nil {
			fu = u
		}
		t, bodyText, _ := parseHTMLPage(fu, body)
		if strings.TrimSpace(t) != "" {
			title = strings.TrimSpace(t)
		}
		text = bodyText
	} else {
		text = strings.TrimSpace(string(body))
	}
	if len([]rune(text)) > 2200 {
		text = string([]rune(text)[:2200]) + "…"
	}
	if strings.TrimSpace(text) == "" {
		return WebBridgeHit{}, errors.New("no readable text extracted from page")
	}
	return WebBridgeHit{
		Kind:      "page",
		Title:     title,
		URL:       finalURL,
		Snippet:   text,
		Source:    u.Host,
		FetchedAt: nowUTC,
	}, nil
}

func searchWebOverClient(ctx context.Context, client *http.Client, query string, maxResults int, readTop bool, nowUTC time.Time) ([]WebBridgeHit, string) {
	hits, ddgErr := searchDuckDuckGo(ctx, client, query, maxResults, nowUTC)
	warn := ""
	if ddgErr != nil {
		warn = "DuckDuckGo search: " + ddgErr.Error()
	}
	// Supplement or fallback cleanly with Wikipedia REST search if DDG returned
	// fewer results or an exit node hit a rate-limit/challenge page.
	if len(hits) < 2 {
		wikiHits, wErr := searchWikipedia(ctx, client, query, maxResults-len(hits), nowUTC)
		if wErr == nil && len(wikiHits) > 0 {
			hits = append(hits, wikiHits...)
		} else if len(hits) == 0 && wErr != nil {
			if warn != "" {
				warn += "; "
			}
			warn += "Wikipedia search: " + wErr.Error()
		}
	}
	// Optionally read the top search result page cleanly for deeper detail.
	if readTop && len(hits) > 0 && hits[0].URL != "" && hits[0].Kind == "search" {
		readCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
		pageHit, err := fetchURLBridgeHit(readCtx, client, hits[0].URL, nowUTC)
		cancel()
		if err == nil && len(pageHit.Snippet) > len(hits[0].Snippet) {
			hits[0].Snippet = pageHit.Snippet
		}
	}
	if len(hits) > maxResults {
		hits = hits[:maxResults]
	}
	return hits, warn
}

func searchDuckDuckGo(ctx context.Context, client *http.Client, query string, maxResults int, nowUTC time.Time) ([]WebBridgeHit, error) {
	endpoints := []string{
		"https://html.duckduckgo.com/html/?q=" + url.QueryEscape(query),
		"https://lite.duckduckgo.com/lite/?q=" + url.QueryEscape(query),
	}
	var lastErr error
	for _, ep := range endpoints {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, ep, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64; rv:132.0) Gecko/20100101 Firefox/132.0")
		req.Header.Set("Accept", "text/html,application/xhtml+xml")
		req.Header.Set("Accept-Language", "en-US,en;q=0.9")
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, rErr := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
		_ = resp.Body.Close()
		if rErr != nil {
			lastErr = rErr
			continue
		}
		if resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusTooManyRequests || looksLikeChallengePage(body) {
			lastErr = fmt.Errorf("challenge/rate-limit (HTTP %d)", resp.StatusCode)
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			continue
		}
		hits := parseDDGHTML(string(body), maxResults, nowUTC)
		if len(hits) > 0 {
			return hits, nil
		}
		lastErr = errors.New("no parseable results returned")
	}
	return nil, lastErr
}

func parseDDGHTML(raw string, maxResults int, nowUTC time.Time) []WebBridgeHit {
	links := ddgAnchorRe.FindAllStringSubmatch(raw, maxResults*2)
	snips := ddgSnippetRe.FindAllStringSubmatch(raw, maxResults*2)
	if len(links) == 0 {
		links = ddgLiteLinkRe.FindAllStringSubmatch(raw, maxResults*2)
		snips = ddgLiteSnipRe.FindAllStringSubmatch(raw, maxResults*2)
	}
	hits := make([]WebBridgeHit, 0, maxResults)
	seen := map[string]bool{}
	for i, m := range links {
		if len(hits) >= maxResults {
			break
		}
		if len(m) < 3 {
			continue
		}
		target := unwrapDDGRedirect(html.UnescapeString(strings.TrimSpace(m[1])))
		if target == "" || !strings.HasPrefix(target, "http") || seen[target] {
			continue
		}
		seen[target] = true
		title := cleanHTMLSnippet(m[2])
		snip := ""
		if i < len(snips) && len(snips[i]) >= 2 {
			snip = cleanHTMLSnippet(snips[i][1])
		}
		if title == "" && snip == "" {
			continue
		}
		host := "web"
		if u, err := url.Parse(target); err == nil && u.Host != "" {
			host = u.Host
		}
		hits = append(hits, WebBridgeHit{
			Kind:      "search",
			Title:     title,
			URL:       target,
			Snippet:   snip,
			Source:    host,
			FetchedAt: nowUTC,
		})
	}
	return hits
}

func unwrapDDGRedirect(raw string) string {
	if strings.HasPrefix(raw, "//") {
		raw = "https:" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	if uddg := u.Query().Get("uddg"); uddg != "" {
		return uddg
	}
	return raw
}

func cleanHTMLSnippet(s string) string {
	s = stripTagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	return strings.Join(strings.Fields(s), " ")
}

func searchWikipedia(ctx context.Context, client *http.Client, query string, maxResults int, nowUTC time.Time) ([]WebBridgeHit, error) {
	if maxResults <= 0 {
		return nil, nil
	}
	u := fmt.Sprintf("https://en.wikipedia.org/w/api.php?action=query&list=search&srsearch=%s&srlimit=%d&utf8=1&format=json",
		url.QueryEscape(query), maxResults)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", DefaultUserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Query struct {
			Search []struct {
				Title   string `json:"title"`
				Snippet string `json:"snippet"`
				PageID  int    `json:"pageid"`
			} `json:"search"`
		} `json:"query"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256*1024)).Decode(&payload); err != nil {
		return nil, err
	}
	hits := make([]WebBridgeHit, 0, len(payload.Query.Search))
	for _, item := range payload.Query.Search {
		pageURL := "https://en.wikipedia.org/wiki/" + url.PathEscape(strings.ReplaceAll(item.Title, " ", "_"))
		hits = append(hits, WebBridgeHit{
			Kind:      "wikipedia",
			Title:     item.Title + " — Wikipedia",
			URL:       pageURL,
			Snippet:   cleanHTMLSnippet(item.Snippet),
			Source:    "en.wikipedia.org",
			FetchedAt: nowUTC,
		})
	}
	return hits, nil
}
