package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type fetchResult struct {
	meta cacheMeta
	body []byte
	err  error
}

type flight struct {
	done chan struct{}
	res  fetchResult
}

type Server struct {
	cfg     *Config
	rules   *ruleStore
	cache   *diskCache
	log     *slog.Logger
	http    *http.Client
	flights sync.Map
	rand    *rand.Rand
	randMu  sync.Mutex
}

func newServer(cfg *Config, rules *ruleStore, cache *diskCache, log *slog.Logger) *Server {
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		ResponseHeaderTimeout: 8 * time.Second,
		MaxIdleConnsPerHost:   8,
	}
	client := &http.Client{Transport: transport, Timeout: cfg.Fetch.Timeout.Duration}
	if !cfg.Fetch.FollowRedirects {
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	} else {
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if len(via) >= cfg.Fetch.MaxRedirects {
				return fmt.Errorf("stopped after %d redirects", cfg.Fetch.MaxRedirects)
			}
			if _, err := parseTarget(req.URL.String()); err != nil {
				return err
			}
			return nil
		}
	}
	return &Server{
		cfg: cfg, rules: rules, cache: cache, log: log, http: client,
		rand: rand.New(rand.NewSource(time.Now().UnixNano())),
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		set := s.rules.Get()
		hash := ""
		rules := 0
		if set != nil {
			hash, rules = set.Hash, len(set.Rules)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"status":"ok","rules":%d,"rules_hash":%q}`, rules, hash)
	})
	mux.HandleFunc("GET "+s.cfg.RoutePrefix+"/{rest...}", s.withAccessLog(s.handleProxy))
	return mux
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += n
	return n, err
}

func (s *Server) sampled() bool {
	cfg := s.cfg.AccessLog
	if !cfg.Enabled {
		return false
	}
	if cfg.Sample >= 1 {
		return true
	}
	if cfg.Sample <= 0 {
		return false
	}
	s.randMu.Lock()
	defer s.randMu.Unlock()
	return s.rand.Float64() < cfg.Sample
}

func (s *Server) withAccessLog(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		next(rec, r)
		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		shouldLog := s.sampled() && (!s.cfg.AccessLog.OnlyErrors || status >= 400)
		if !shouldLog {
			return
		}
		set := s.rules.Get()
		hash := ""
		if set != nil {
			hash = set.Hash
		}
		s.log.Info("access",
			"method", r.Method,
			"host", r.Host,
			"path", truncate(r.URL.Path, 512),
			"status", status,
			"bytes", rec.bytes,
			"dur_ms", time.Since(start).Milliseconds(),
			"cache", rec.Header().Get("X-Imgproxy-Cache"),
			"rules", hash,
		)
	}
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}

func (s *Server) handleProxy(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, s.cfg.RoutePrefix+"/")
	target, err := targetFromPath(rest)
	if err != nil {
		http.Error(w, "bad target: "+err.Error(), http.StatusBadRequest)
		return
	}
	set := s.rules.Get()
	rulesHash := ""
	if set != nil {
		rulesHash = set.Hash
	}

	if meta, data, ok := s.cache.Get(target, rulesHash); ok {
		s.writeCached(w, meta, data, "HIT")
		return
	}

	flightKey := target + "\x00" + rulesHash
	f := &flight{done: make(chan struct{})}
	if actual, loaded := s.flights.LoadOrStore(flightKey, f); loaded {
		shared := actual.(*flight)
		<-shared.done
		s.writeResult(w, shared.res, "SHARED")
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), s.cfg.Fetch.Timeout.Duration)
	f.res = s.fetch(ctx, target, set)
	cancel()
	s.flights.Delete(flightKey)
	close(f.done)
	s.writeResult(w, f.res, "MISS")
}

func (s *Server) writeResult(w http.ResponseWriter, res fetchResult, cacheState string) {
	if res.err != nil {
		status := http.StatusBadGateway
		if errors.Is(res.err, errForbidden) {
			status = http.StatusForbidden
		}
		http.Error(w, res.err.Error(), status)
		return
	}
	s.writeCached(w, &res.meta, res.body, cacheState)
}

func (s *Server) fetch(ctx context.Context, target string, set *RuleSet) fetchResult {
	rulesHash := ""
	if set != nil {
		rulesHash = set.Hash
	}
	var matched rule
	ok := false
	if set != nil {
		matched, ok = set.Match(target)
	}
	if !ok && !s.cfg.Fetch.AllowUnmatched {
		s.log.Warn("no rule for target", "target", redact(target))
		return fetchResult{err: errForbidden}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return fetchResult{err: err}
	}
	req.Header.Set("User-Agent", s.cfg.Fetch.UserAgent)
	req.Header.Set("Accept", "image/avif,image/webp,image/png,image/jpeg,image/*;q=0.9,*/*;q=0.5")
	for _, h := range matched.headers {
		if strings.EqualFold(h.name, "host") || strings.EqualFold(h.name, "content-length") {
			continue
		}
		req.Header.Set(h.name, h.value)
	}
	if !ok && s.cfg.Fetch.DefaultReferer != "" {
		req.Header.Set("Referer", strings.ReplaceAll(s.cfg.Fetch.DefaultReferer, "${host}", req.URL.Host))
	}

	resp, err := s.http.Do(req)
	if err != nil {
		s.log.Warn("fetch failed", "target", redact(target), "err", err)
		return fetchResult{err: fmt.Errorf("upstream fetch failed")}
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, s.cfg.Fetch.MaxResponseBytes+1))
	if err != nil {
		return fetchResult{err: fmt.Errorf("upstream read failed")}
	}
	if int64(len(body)) > s.cfg.Fetch.MaxResponseBytes {
		return fetchResult{err: fmt.Errorf("upstream response too large")}
	}

	contentType := resp.Header.Get("Content-Type")
	if resp.StatusCode == http.StatusOK && !isImage(contentType, body) {
		s.log.Warn("non-image response", "target", redact(target), "content_type", contentType)
		return fetchResult{err: fmt.Errorf("upstream did not return an image")}
	}

	meta := cacheMeta{
		ContentType:  contentType,
		Status:       resp.StatusCode,
		Etag:         resp.Header.Get("ETag"),
		LastModified: resp.Header.Get("Last-Modified"),
	}
	if err := s.cache.Put(target, rulesHash, meta, body); err != nil {
		s.log.Warn("cache write failed", "err", err)
	}
	return fetchResult{meta: meta, body: body}
}

func (s *Server) writeCached(w http.ResponseWriter, meta *cacheMeta, data []byte, cacheState string) {
	if meta.ContentType != "" {
		w.Header().Set("Content-Type", meta.ContentType)
	}
	if meta.Etag != "" {
		w.Header().Set("ETag", meta.Etag)
	}
	maxAge := meta.TTL
	if maxAge <= 0 {
		maxAge = int64(s.cfg.Cache.TTL.Seconds())
	}
	w.Header().Set("Cache-Control", "public, max-age="+strconv.FormatInt(maxAge, 10))
	w.Header().Set("X-Imgproxy-Cache", cacheState)
	status := meta.Status
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func isImage(contentType string, body []byte) bool {
	if contentType != "" {
		if mediaType, _, err := mime.ParseMediaType(contentType); err == nil {
			if strings.HasPrefix(mediaType, "image/") {
				return true
			}
		}
	}
	return len(body) > 0 && strings.HasPrefix(http.DetectContentType(body), "image/")
}

func redact(target string) string {
	if i := strings.IndexAny(target, "?#"); i >= 0 {
		return target[:i] + "?<redacted>"
	}
	return target
}

var errForbidden = errors.New("target not allowed")
