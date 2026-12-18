package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"romy/internal/app"
)

func TestCredentialsAndWebAcquireHTTPAPI(t *testing.T) {
	dir := t.TempDir()
	svc, err := app.NewService(filepath.Join(dir, "config.json"), filepath.Join(dir, "jobs.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close(context.Background())

	handler := New(svc, nil)

	doJSON := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			if err := json.NewEncoder(&buf).Encode(body); err != nil {
				t.Fatal(err)
			}
		}
		req := httptest.NewRequest(method, path, &buf)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. Store a Custom SOCKS5 proxy profile in the encrypted vault.
	const rawSecret = "super-secret-hideme-pass-98765"
	putRes := doJSON(http.MethodPost, "/api/v1/credentials", map[string]any{
		"name":     "Custom SOCKS5",
		"provider": "custom",
		"kind":     "socks5_proxy",
		"endpoint": "proxy.example.invalid:1080",
		"username": "h3x_user",
		"secret":   rawSecret,
	})
	if putRes.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/credentials failed: %d %s", putRes.Code, putRes.Body.String())
	}
	if strings.Contains(putRes.Body.String(), rawSecret) {
		t.Fatalf("POST /api/v1/credentials leaked plaintext secret!")
	}
	var createdCred struct {
		OK         bool `json:"ok"`
		Credential struct {
			ID        string `json:"id"`
			HasSecret bool   `json:"has_secret"`
		} `json:"credential"`
	}
	if err := json.Unmarshal(putRes.Body.Bytes(), &createdCred); err != nil || createdCred.Credential.ID == "" || !createdCred.Credential.HasSecret {
		t.Fatalf("unexpected credential response: %s", putRes.Body.String())
	}

	// 2. List credentials and confirm strict redaction.
	listRes := doJSON(http.MethodGet, "/api/v1/credentials", nil)
	if listRes.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/credentials failed: %d %s", listRes.Code, listRes.Body.String())
	}
	if strings.Contains(listRes.Body.String(), rawSecret) {
		t.Fatalf("GET /api/v1/credentials leaked plaintext secret!")
	}
	if !strings.Contains(listRes.Body.String(), `"has_secret":true`) {
		t.Fatalf("expected has_secret:true in %s", listRes.Body.String())
	}

	// 3. Delete credential.
	delRes := doJSON(http.MethodDelete, "/api/v1/credentials/"+createdCred.Credential.ID, nil)
	if delRes.Code != http.StatusOK {
		t.Fatalf("DELETE /api/v1/credentials failed: %d %s", delRes.Code, delRes.Body.String())
	}

	// 4. Local mock handbook site with robots.txt.
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("User-agent: *\nDisallow: /wiki/Private\n"))
		case "/wiki/Handbook:AMD64":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html><head><title>Gentoo AMD64 Handbook</title></head><body>
				<main>
					<h1>Gentoo AMD64 Handbook</h1>
					<p>Installation and Portage configuration for AMD64 systems.</p>
					<a href="/wiki/Handbook:AMD64/Portage">Portage Guide</a>
					<a href="/wiki/Private">Private Page</a>
				</main>
			</body></html>`))
		case "/wiki/Handbook:AMD64/Portage":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(`<html><head><title>Working with Portage</title></head><body>
				<main>
					<h1>Working with Portage</h1>
					<p>Use emerge --ask --verbose to install packages cleanly with USE flags.</p>
				</main>
			</body></html>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer site.Close()

	// 5. Preview scope before crawling.
	prevRes := doJSON(http.MethodPost, "/api/v1/knowledge/web/preview", map[string]any{
		"seed_url":   site.URL + "/wiki/Handbook:AMD64",
		"collection": "gentoo-handbook",
		"scope":      "path_prefix",
	})
	if prevRes.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/knowledge/web/preview failed: %d %s", prevRes.Code, prevRes.Body.String())
	}
	if !strings.Contains(prevRes.Body.String(), `"robots_allowed":true`) || !strings.Contains(prevRes.Body.String(), "Gentoo AMD64 Handbook") {
		t.Fatalf("unexpected preview body: %s", prevRes.Body.String())
	}

	// 6. Launch polite background web crawl.
	crawlRes := doJSON(http.MethodPost, "/api/v1/knowledge/web/crawl", map[string]any{
		"seed_url":     site.URL + "/wiki/Handbook:AMD64",
		"collection":   "gentoo-handbook",
		"scope":        "path_prefix",
		"max_pages":    5,
		"min_delay_ms": 1000,
		"max_delay_ms": 1100,
	})
	if crawlRes.Code != http.StatusAccepted {
		t.Fatalf("POST /api/v1/knowledge/web/crawl failed: %d %s", crawlRes.Code, crawlRes.Body.String())
	}
	var started struct {
		Job struct {
			ID string `json:"id"`
		} `json:"job"`
	}
	if err := json.Unmarshal(crawlRes.Body.Bytes(), &started); err != nil || started.Job.ID == "" {
		t.Fatalf("unexpected crawl start body: %s", crawlRes.Body.String())
	}

	// Poll with enough headroom for slower shared CI runners; each fetch may
	// spend its configured politeness delay before the job can finish.
	deadline := time.Now().Add(25 * time.Second)
	var finalStatus string
	for time.Now().Before(deadline) {
		jobRes := doJSON(http.MethodGet, "/api/v1/knowledge/web/jobs/"+started.Job.ID, nil)
		if jobRes.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/knowledge/web/jobs/%s failed: %d %s", started.Job.ID, jobRes.Code, jobRes.Body.String())
		}
		var view struct {
			View struct {
				Job struct {
					Status string `json:"status"`
				} `json:"job"`
				Progress struct {
					Ingested int `json:"ingested"`
					Log      []any `json:"log"`
				} `json:"progress"`
			} `json:"view"`
		}
		_ = json.Unmarshal(jobRes.Body.Bytes(), &view)
		finalStatus = view.View.Job.Status
		if finalStatus == "succeeded" || finalStatus == "failed" || finalStatus == "cancelled" {
			if finalStatus != "succeeded" || view.View.Progress.Ingested != 2 || len(view.View.Progress.Log) < 2 {
				t.Fatalf("unexpected completed web crawl view: %s", jobRes.Body.String())
			}
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if finalStatus != "succeeded" {
		t.Fatalf("expected web crawl job to succeed, finalStatus=%q", finalStatus)
	}

	// Verify GET /api/v1/knowledge/web/jobs lists the crawl job!
	listJobsRes := doJSON(http.MethodGet, "/api/v1/knowledge/web/jobs", nil)
	if listJobsRes.Code != http.StatusOK || !strings.Contains(listJobsRes.Body.String(), started.Job.ID) {
		t.Fatalf("GET /api/v1/knowledge/web/jobs did not include crawl job %s: %d %s", started.Job.ID, listJobsRes.Code, listJobsRes.Body.String())
	}

	// 7. Confirm absorbed pages are searchable in romy-know under collection gentoo-handbook!
	searchRes := doJSON(http.MethodGet, "/api/v1/knowledge/search?collection=gentoo-handbook&q=emerge+Portage+USE+flags", nil)
	if searchRes.Code != http.StatusOK || !strings.Contains(searchRes.Body.String(), "Working with Portage") {
		t.Fatalf("expected absorbed Gentoo Portage page in search results, got: %d %s", searchRes.Code, searchRes.Body.String())
	}

	// 8. Check host WireGuard status endpoint and saving a Imported WireGuard interface profile.
	wgStatusRes := doJSON(http.MethodGet, "/api/v1/network/wireguard", nil)
	if wgStatusRes.Code != http.StatusOK || !strings.Contains(wgStatusRes.Body.String(), `"wireguard"`) {
		t.Fatalf("GET /api/v1/network/wireguard failed: %d %s", wgStatusRes.Code, wgStatusRes.Body.String())
	}
	wgPutRes := doJSON(http.MethodPost, "/api/v1/credentials", map[string]any{
		"name":       "Imported WireGuard",
		"provider":   "WireGuard",
		"kind":       "wireguard_iface",
		"endpoint":   "romy-wg0",
		"tunnel_dns": "10.130.0.1",
	})
	if wgPutRes.Code != http.StatusCreated || !strings.Contains(wgPutRes.Body.String(), `"tunnel_dns":"10.130.0.1"`) {
		t.Fatalf("POST wireguard_iface credential failed: %d %s", wgPutRes.Code, wgPutRes.Body.String())
	}

	convRes := doJSON(http.MethodPost, "/api/v1/network/wireguard/split-tunnel-convert", map[string]any{
		"interface_name": "romy-wg0",
		"raw_config": "[Interface]\nPrivateKey = SAMPLEKEY=\nAddress = 10.130.0.5/32\nDNS = 10.130.0.1\n\n[Peer]\nPublicKey = PUBKEY=\nAllowedIPs = 0.0.0.0/0\nEndpoint = nl.example.invalid:51820\n",
	})
	if convRes.Code != http.StatusOK || !strings.Contains(convRes.Body.String(), "Table = 51820") || !strings.Contains(convRes.Body.String(), `"primary_dns":"10.130.0.1"`) {
		t.Fatalf("POST split-tunnel-convert failed: %d %s", convRes.Code, convRes.Body.String())
	}

	// 9. Multi-file split-tunnel batch staging & teardown.
	batchRes := doJSON(http.MethodPost, "/api/v1/network/wireguard/split-tunnel-batch", map[string]any{
		"replace_existing": true,
		"files": []map[string]any{
			{
				"filename":   "nl-amsterdam.conf",
				"raw_config": "[Interface]\nPrivateKey = KEY1=\nAddress = 10.130.0.5/32\nDNS = 10.130.0.1\n\n[Peer]\nPublicKey = PUB1=\nAllowedIPs = 0.0.0.0/0\nEndpoint = nl.example.invalid:51820\n",
			},
			{
				"filename":   "de-frankfurt.conf",
				"raw_config": "[Interface]\nPrivateKey = KEY2=\nAddress = 10.130.1.5/32\nDNS = 10.130.1.1\n\n[Peer]\nPublicKey = PUB2=\nAllowedIPs = 0.0.0.0/0\nEndpoint = de.example.invalid:51820\n",
			},
		},
	})
	if batchRes.Code != http.StatusCreated || !strings.Contains(batchRes.Body.String(), `"romy-wg0"`) || !strings.Contains(batchRes.Body.String(), `"romy-wg1"`) {
		t.Fatalf("POST split-tunnel-batch failed: %d %s", batchRes.Code, batchRes.Body.String())
	}
	if strings.Contains(batchRes.Body.String(), "KEY1=") || strings.Contains(batchRes.Body.String(), "KEY2=") {
		t.Fatalf("split-tunnel-batch leaked private keys in API response!")
	}

	connRes := doJSON(http.MethodPost, "/api/v1/network/wireguard/connect", map[string]any{"all": true})
	if connRes.Code != http.StatusOK || !strings.Contains(connRes.Body.String(), `"ok":true`) {
		t.Fatalf("POST connect failed: %d %s", connRes.Code, connRes.Body.String())
	}

	tdRes := doJSON(http.MethodPost, "/api/v1/network/wireguard/teardown", map[string]any{"all": true})
	if tdRes.Code != http.StatusOK {
		t.Fatalf("POST teardown failed: %d %s", tdRes.Code, tdRes.Body.String())
	}
}
