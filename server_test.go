package main

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func newTestServer(t *testing.T, rulesJSON string) (*Server, *httptest.Server) {
	t.Helper()
	dir := t.TempDir()
	if rulesJSON != "" {
		writeRules(t, dir, "rules.json", rulesJSON)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	store := newRuleStore([]string{dir}, log)
	store.Load()
	cfg := defaultConfig()
	cfg.Cache.Dir = filepath.Join(t.TempDir(), "cache")
	cache, err := newDiskCache(cfg.Cache.Dir, cfg.Cache.TTL.Duration, cfg.Cache.NegativeTTL.Duration, 0, log)
	if err != nil {
		t.Fatal(err)
	}
	srv := newServer(cfg, store, cache, log)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return srv, ts
}

func imageBytes() []byte {
	return []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0}
}

func TestProxySetsRefererAndCaches(t *testing.T) {
	var hits atomic.Int32
	var seenReferer atomic.Value
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		seenReferer.Store(r.Header.Get("Referer"))
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(imageBytes())
	}))
	defer origin.Close()

	host := strings.TrimPrefix(origin.URL, "http://")
	rules := `{"sendHeader": [{"enable": true, "condition": {"urlFilter": "` + host + `"}, "headers": {"referer": "https://origin-site.example/"}}]}`
	_, ts := newTestServer(t, rules)

	target := origin.URL + "/pic.png"
	proxyURL := ts.URL + "/img/" + strings.Replace(target, "://", "/", 1)

	resp, err := http.Get(proxyURL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	if got := seenReferer.Load(); got != "https://origin-site.example/" {
		t.Fatalf("origin saw referer %q", got)
	}
	if resp.Header.Get("X-Imgproxy-Cache") != "MISS" {
		t.Fatalf("first request should be MISS, got %q", resp.Header.Get("X-Imgproxy-Cache"))
	}

	resp2, err := http.Get(proxyURL)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp2.Body.Close()
	if resp2.Header.Get("X-Imgproxy-Cache") != "HIT" {
		t.Fatalf("second request should be HIT, got %q", resp2.Header.Get("X-Imgproxy-Cache"))
	}
	if hits.Load() != 1 {
		t.Fatalf("origin hit %d times, want 1", hits.Load())
	}
}

func TestProxyRejectsUnmatchedTarget(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(imageBytes())
	}))
	defer origin.Close()

	_, ts := newTestServer(t, `{"sendHeader": []}`)
	proxyURL := ts.URL + "/img/" + strings.Replace(origin.URL+"/a.png", "://", "/", 1)
	resp, err := http.Get(proxyURL)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("status %d, want 403", resp.StatusCode)
	}
}

func TestProxyRejectsNonImage(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>blocked</html>"))
	}))
	defer origin.Close()

	host := strings.TrimPrefix(origin.URL, "http://")
	_, ts := newTestServer(t, `{"sendHeader": [{"enable": true, "condition": {"urlFilter": "`+host+`"}, "headers": {"referer": "https://x.example/"}}]}`)
	proxyURL := ts.URL + "/img/" + strings.Replace(origin.URL+"/a.png", "://", "/", 1)
	resp, err := http.Get(proxyURL)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("status %d, want 502", resp.StatusCode)
	}
}

func TestRuleReloadChangesBehavior(t *testing.T) {
	var wantReferer atomic.Value
	wantReferer.Store("https://first.example/")
	var seen atomic.Value
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.Store(r.Header.Get("Referer"))
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(imageBytes())
	}))
	defer origin.Close()

	host := strings.TrimPrefix(origin.URL, "http://")
	dir := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	store := newRuleStore([]string{dir}, log)
	writeRules(t, dir, "rules.json", `{"sendHeader": [{"enable": true, "condition": {"urlFilter": "`+host+`"}, "headers": {"referer": "https://first.example/"}}]}`)
	store.Load()
	cfg := defaultConfig()
	cache, _ := newDiskCache(t.TempDir(), cfg.Cache.TTL.Duration, cfg.Cache.NegativeTTL.Duration, 0, log)
	srv := newServer(cfg, store, cache, log)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	proxyURL := ts.URL + "/img/" + strings.Replace(origin.URL+"/r.png", "://", "/", 1)

	get := func() string {
		resp, err := http.Get(proxyURL)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return seen.Load().(string)
	}
	if got := get(); got != "https://first.example/" {
		t.Fatalf("got %q", got)
	}
	writeRules(t, dir, "rules.json", `{"sendHeader": [{"enable": true, "condition": {"urlFilter": "`+host+`"}, "headers": {"referer": "https://second.example/"}}]}`)
	store.Load()
	if got := get(); got != "https://second.example/" {
		t.Fatalf("after reload got %q", got)
	}
}

func TestHealthz(t *testing.T) {
	_, ts := newTestServer(t, `{"sendHeader": []}`)
	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"status":"ok"`) {
		t.Fatalf("healthz: %d %s", resp.StatusCode, body)
	}
	_ = os.Remove
}

func TestConcurrentRequestsFetchOnce(t *testing.T) {
	var hits atomic.Int32
	release := make(chan struct{})
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		<-release
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(imageBytes())
	}))
	defer origin.Close()

	host := strings.TrimPrefix(origin.URL, "http://")
	_, ts := newTestServer(t, `{"sendHeader": [{"enable": true, "condition": {"urlFilter": "`+host+`"}, "headers": {"referer": "https://x.example/"}}]}`)
	proxyURL := ts.URL + "/img/" + strings.Replace(origin.URL+"/same.png", "://", "/", 1)

	const n = 8
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func() {
			defer wg.Done()
			resp, err := http.Get(proxyURL)
			if err != nil {
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
		}()
	}
	time.Sleep(150 * time.Millisecond)
	close(release)
	wg.Wait()
	if hits.Load() != 1 {
		t.Fatalf("origin hit %d times, want 1", hits.Load())
	}
}
