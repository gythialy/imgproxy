package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"time"
)

type cacheMeta struct {
	URL          string    `json:"url"`
	ContentType  string    `json:"content_type"`
	Status       int       `json:"status"`
	Etag         string    `json:"etag,omitempty"`
	LastModified string    `json:"last_modified,omitempty"`
	StoredAt     time.Time `json:"stored_at"`
	TTL          int64     `json:"ttl_seconds"`
}

type diskCache struct {
	dir         string
	ttl         time.Duration
	negativeTTL time.Duration
	maxSize     int64
	log         *slog.Logger
}

func newDiskCache(dir string, ttl, negativeTTL time.Duration, maxSize int64, log *slog.Logger) (*diskCache, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &diskCache{dir: dir, ttl: ttl, negativeTTL: negativeTTL, maxSize: maxSize, log: log}, nil
}

func (c *diskCache) key(url string, rulesHash string) string {
	sum := sha256.Sum256([]byte(url + "\x00" + rulesHash))
	return hex.EncodeToString(sum[:])
}

func (c *diskCache) paths(key string) (string, string) {
	sub := filepath.Join(c.dir, key[:2])
	return filepath.Join(sub, key+".meta"), filepath.Join(sub, key+".data")
}

func (c *diskCache) Get(url string, rulesHash string) (*cacheMeta, []byte, bool) {
	metaPath, dataPath := c.paths(c.key(url, rulesHash))
	raw, err := os.ReadFile(metaPath)
	if err != nil {
		return nil, nil, false
	}
	var meta cacheMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return nil, nil, false
	}
	if time.Since(meta.StoredAt) > time.Duration(meta.TTL)*time.Second {
		return nil, nil, false
	}
	data, err := os.ReadFile(dataPath)
	if err != nil {
		return nil, nil, false
	}
	return &meta, data, true
}

func (c *diskCache) Put(url, rulesHash string, meta cacheMeta, data []byte) error {
	metaPath, dataPath := c.paths(c.key(url, rulesHash))
	if err := os.MkdirAll(filepath.Dir(metaPath), 0o755); err != nil {
		return err
	}
	ttl := c.ttl
	if meta.Status >= 400 {
		ttl = c.negativeTTL
	}
	meta.URL = url
	meta.StoredAt = time.Now()
	meta.TTL = int64(ttl.Seconds())
	raw, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	if err := writeAtomic(metaPath, raw); err != nil {
		return err
	}
	if len(data) == 0 {
		return nil
	}
	return writeAtomic(dataPath, data)
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

type cacheEntry struct {
	metaPath string
	dataPath string
	size     int64
	storedAt time.Time
	expired  bool
}

func (c *diskCache) Purge() {
	entries, total := c.scan()
	var freed int64
	removed := 0

	alive := entries[:0:0]
	for _, e := range entries {
		if e.expired {
			c.remove(e)
			freed += e.size
			removed++
			continue
		}
		alive = append(alive, e)
	}

	aliveSize := int64(0)
	for _, e := range alive {
		aliveSize += e.size
	}
	for _, e := range alive {
		if c.maxSize <= 0 || aliveSize <= c.maxSize {
			break
		}
		c.remove(e)
		aliveSize -= e.size
		freed += e.size
		removed++
	}

	remaining := total - freed
	c.log.Info("cache purge done",
		"entries", len(entries)-removed,
		"size_bytes", remaining,
		"removed", removed,
		"freed_bytes", freed,
		"max_size_bytes", c.maxSize,
	)
}

func (c *diskCache) scan() ([]cacheEntry, int64) {
	var entries []cacheEntry
	var total int64
	_ = filepath.WalkDir(c.dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".meta" {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		var meta cacheMeta
		if json.Unmarshal(raw, &meta) != nil {
			return nil
		}
		dataPath := path[:len(path)-len(".meta")] + ".data"
		var size int64
		if info, err := os.Stat(dataPath); err == nil {
			size = info.Size()
		}
		entries = append(entries, cacheEntry{
			metaPath: path,
			dataPath: dataPath,
			size:     size,
			storedAt: meta.StoredAt,
			expired:  time.Since(meta.StoredAt) > time.Duration(meta.TTL)*time.Second,
		})
		total += size
		return nil
	})
	sort.Slice(entries, func(i, j int) bool { return entries[i].storedAt.Before(entries[j].storedAt) })
	return entries, total
}

func (c *diskCache) remove(e cacheEntry) {
	_ = os.Remove(e.metaPath)
	_ = os.Remove(e.dataPath)
}

var errNotFound = errors.New("not found")
