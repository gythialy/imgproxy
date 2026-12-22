package main

import (
	"io"
	"log/slog"
	"testing"
	"time"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestPurgeRemovesExpired(t *testing.T) {
	c, err := newDiskCache(t.TempDir(), time.Hour, time.Minute, 0, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Put("https://a.example/1.png", "h", cacheMeta{Status: 200}, []byte("1234")); err != nil {
		t.Fatal(err)
	}
	// 手动把 meta 的 TTL 改成 0，模拟过期
	metaPath, _ := c.paths(c.key("https://a.example/1.png", "h"))
	raw := []byte(`{"url":"https://a.example/1.png","status":200,"stored_at":"2020-01-01T00:00:00Z","ttl_seconds":1}`)
	if err := writeAtomic(metaPath, raw); err != nil {
		t.Fatal(err)
	}
	c.Purge()
	if _, _, ok := c.Get("https://a.example/1.png", "h"); ok {
		t.Fatal("expired entry should be purged")
	}
}

func TestPurgeEnforcesMaxSizeOldestFirst(t *testing.T) {
	c, err := newDiskCache(t.TempDir(), time.Hour, time.Minute, 10, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	urls := []string{"https://a.example/1.png", "https://a.example/2.png", "https://a.example/3.png"}
	for _, u := range urls {
		if err := c.Put(u, "h", cacheMeta{Status: 200}, []byte("12345")); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond)
	}
	c.Purge()
	remaining := 0
	for _, u := range urls {
		if _, _, ok := c.Get(u, "h"); ok {
			remaining++
		}
	}
	if remaining != 2 {
		t.Fatalf("expected 2 entries within 10 bytes, got %d", remaining)
	}
	if _, _, ok := c.Get(urls[0], "h"); ok {
		t.Fatal("oldest entry should be evicted first")
	}
}

func TestPurgeKeepsEverythingWhenUnderLimit(t *testing.T) {
	c, _ := newDiskCache(t.TempDir(), time.Hour, time.Minute, 1<<20, testLogger())
	if err := c.Put("https://a.example/1.png", "h", cacheMeta{Status: 200}, []byte("1234")); err != nil {
		t.Fatal(err)
	}
	c.Purge()
	if _, _, ok := c.Get("https://a.example/1.png", "h"); !ok {
		t.Fatal("entry under limit should be kept")
	}
}
