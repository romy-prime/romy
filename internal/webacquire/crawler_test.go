package webacquire

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"romy/internal/credentials"
)

func TestPoliteCrawlRespectsRobotsScopeAndVariablePacing(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/robots.txt", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "User-agent: *\nDisallow: /wiki/Handbook:AMD64/Secret\nCrawl-delay: 1\n")
	})
	mux.HandleFunc("/wiki/Handbook:AMD64", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<html><head><title>Gentoo AMD64 Handbook</title></head><body>
			<h1>Gentoo AMD64 Handbook</h1>
			<p>Official installation guide for AMD64 Gentoo Linux systems with Portage and systemd.</p>
			<a href="/wiki/Handbook:AMD64/Installation/Disks">Preparing the Disks</a>
			<a href="/wiki/Handbook:AMD64/Secret">Disallowed Secret Page</a>
			<a href="/wiki/Unrelated_Page">Out of Scope Page</a>
			<script>var ignored = true;</script>
		</body></html>`)
	})
	mux.HandleFunc("/wiki/Handbook:AMD64/Installation/Disks", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<html><head><title>Preparing the Disks</title></head><body>
			<h2>Partitioning</h2>
			<p>Create GPT partitions for EFI system partition, root ext4/btrfs, and dedicated SSD data partitions.</p>
		</body></html>`)
	})
	mux.HandleFunc("/wiki/Handbook:AMD64/Secret", func(w http.ResponseWriter, r *http.Request) {
		t.Error("crawler fetched a robots.txt-disallowed URL!")
		w.WriteHeader(http.StatusForbidden)
	})
	mux.HandleFunc("/wiki/Unrelated_Page", func(w http.ResponseWriter, r *http.Request) {
		t.Error("crawler fetched an out-of-scope URL!")
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	// 1. Preview first
	prev, err := Preview(context.Background(), CrawlRequest{
		SeedURL: srv.URL + "/wiki/Handbook:AMD64",
		Scope:   ScopePathPrefix,
	}, nil)
	if err != nil {
		t.Fatalf("Preview failed: %v", err)
	}
	if !prev.RobotsAllowed || prev.RobotsCrawlDelay != 1 || prev.InScopeLinks != 1 || prev.SeedTitle != "Gentoo AMD64 Handbook" {
		t.Fatalf("unexpected Preview result: %+v", prev)
	}

	// 2. Crawl cleanly within path_prefix scope
	var ingested []PagePayload
	prog, err := Crawl(context.Background(), CrawlRequest{
		SeedURL:    srv.URL + "/wiki/Handbook:AMD64",
		Scope:      ScopePathPrefix,
		MaxPages:   10,
		MaxDepth:   2,
		MinDelayMS: 1000,
		MaxDelayMS: 1050,
	}, nil, func(p PagePayload) (bool, error) {
		ingested = append(ingested, p)
		return true, nil
	}, nil)
	if err != nil {
		t.Fatalf("Crawl failed: %v", err)
	}
	if prog.Ingested != 2 || len(ingested) != 2 {
		t.Fatalf("expected 2 ingested handbook pages, got prog=%+v", prog)
	}
	if strings.Contains(ingested[0].Content, "var ignored") {
		t.Fatalf("script tag was not stripped from extracted text: %s", ingested[0].Content)
	}
}

func TestCrawlRefusesRedirectOutsideDeclaredHost(t *testing.T) {
	var destinationHits int
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		destinationHits++
		_, _ = io.WriteString(w, "<html><body>This page must not be requested by the crawl.</body></html>")
	}))
	defer destination.Close()

	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, destination.URL+"/redirected", http.StatusFound)
	}))
	defer source.Close()

	prog, err := Crawl(context.Background(), CrawlRequest{
		SeedURL:    source.URL + "/start",
		Scope:      ScopeSameHost,
		MaxPages:   2,
		MaxDepth:   1,
		MinDelayMS: 1000,
		MaxDelayMS: 1000,
	}, nil, func(PagePayload) (bool, error) {
		t.Fatal("redirected page must not be ingested")
		return false, nil
	}, nil)
	if err != nil {
		t.Fatalf("Crawl returned unexpected error: %v", err)
	}
	if destinationHits != 0 {
		t.Fatalf("crawler followed a redirect outside the seed host %d time(s)", destinationHits)
	}
	if prog.Fetched != 0 || prog.Skipped != 1 {
		t.Fatalf("expected redirected seed to be skipped, got %+v", prog)
	}
}

func TestSOCKS5UsernamePasswordTunnel(t *testing.T) {
	// Target HTTP server
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "hello-over-socks5")
	}))
	defer target.Close()

	// Minimal local RFC 1928 + RFC 1929 SOCKS5 test proxy requiring user/pass auth
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		buf := make([]byte, 256)
		// Greeting
		_, _ = io.ReadFull(conn, buf[:4])
		_, _ = conn.Write([]byte{0x05, 0x02})
		// Auth
		_, _ = io.ReadFull(conn, buf[:2])
		uLen := int(buf[1])
		uBytes := make([]byte, uLen)
		_, _ = io.ReadFull(conn, uBytes)
		_, _ = io.ReadFull(conn, buf[:1])
		pLen := int(buf[0])
		pBytes := make([]byte, pLen)
		_, _ = io.ReadFull(conn, pBytes)
		if string(uBytes) != "hidemeuser" || string(pBytes) != "hidemepass" {
			_, _ = conn.Write([]byte{0x01, 0x01})
			return
		}
		_, _ = conn.Write([]byte{0x01, 0x00})
		// CONNECT
		_, _ = io.ReadFull(conn, buf[:4])
		var host string
		if buf[3] == 0x01 {
			ip := make([]byte, 4)
			_, _ = io.ReadFull(conn, ip)
			host = net.IP(ip).String()
		} else if buf[3] == 0x03 {
			_, _ = io.ReadFull(conn, buf[:1])
			d := make([]byte, int(buf[0]))
			_, _ = io.ReadFull(conn, d)
			host = string(d)
		}
		_, _ = io.ReadFull(conn, buf[:2])
		port := int(buf[0])<<8 | int(buf[1])
		up, err := net.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
		if err != nil {
			return
		}
		defer up.Close()
		_, _ = conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})
		go io.Copy(up, conn)
		_, _ = io.Copy(conn, up)
	}()

	profile := &credentials.ResolvedProfile{
		ProfileSummary: credentials.ProfileSummary{
			ID:       "hideme-test",
			Provider: "hide.me",
			Kind:     credentials.KindSOCKS5Proxy,
			Endpoint: ln.Addr().String(),
			Username: "hidemeuser",
		},
		Secret: "hidemepass",
	}
	client, label, err := BuildHTTPClient(profile, 0)
	if err != nil {
		t.Fatalf("BuildHTTPClient failed: %v", err)
	}
	if !strings.Contains(label, "socks5-proxy:hide.me") {
		t.Fatalf("unexpected transport label: %s", label)
	}
	resp, err := client.Get(target.URL)
	if err != nil {
		t.Fatalf("GET via SOCKS5 failed: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if string(body) != "hello-over-socks5" {
		t.Fatalf("unexpected proxied response: %q", string(body))
	}
}
