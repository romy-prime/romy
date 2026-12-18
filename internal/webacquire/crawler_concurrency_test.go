package webacquire

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
)

func TestConcurrentCrawlsSerializeRequestsPerHost(t *testing.T) {
	var active atomic.Int32
	var maximum atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		current := active.Add(1)
		for {
			old := maximum.Load()
			if current <= old || maximum.CompareAndSwap(old, current) {
				break
			}
		}
		defer active.Add(-1)
		if r.URL.Path == "/robots.txt" {
			_, _ = io.WriteString(w, "User-agent: *\n")
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<html><head><title>Concurrent test</title></head><body><p>This is enough text to be ingested safely by the test crawler.</p></body></html>")
	}))
	defer server.Close()

	const crawls = 3
	var wg sync.WaitGroup
	errs := make(chan error, crawls)
	for i := 0; i < crawls; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := Crawl(context.Background(), CrawlRequest{
				SeedURL: server.URL + "/page",
				Scope: ScopeSinglePage,
				MaxPages: 1,
				MinDelayMS: HardMinDelayMS,
				MaxDelayMS: HardMinDelayMS + 500,
			}, nil, func(PagePayload) (bool, error) { return true, nil }, nil)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent crawl failed: %v", err)
		}
	}
	if got := maximum.Load(); got != 1 {
		t.Fatalf("expected at most one request to the host at a time across jobs, got max concurrency %d", got)
	}
}
