package main

import (
	"os"
	"path/filepath"
	"testing"
)

func writeRules(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRulesFromHeaderEditorExport(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "rules.json", `{
  "sendHeader": [
    {"enable": true, "group": "referer", "condition": {"urlFilter": "cdn.example.com"},
     "headerItems": [{"name": "referer", "value": "https://origin.example.org/", "operation": "set"}]},
    {"enable": true, "condition": {"regex": ".*?cdn2\\.example\\.net.*", "excludeDomain": ["requestly.io"]},
     "headerItems": [{"name": "referer", "value": "https://origin.example.org/"}]},
    {"enable": false, "condition": {"urlFilter": "disabled.example"},
     "headerItems": [{"name": "referer", "value": "https://disabled.example/"}]}
  ]
}`)
	set, errs := loadRuleSet([]string{dir})
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if len(set.Rules) != 2 {
		t.Fatalf("expected 2 enabled rules, got %d", len(set.Rules))
	}
	cases := map[string]string{
		"https://cdn.example.com/a.jpg":    "https://origin.example.org/",
		"https://cdn2.example.net/x/y.png": "https://origin.example.org/",
		"https://disabled.example/a.png":   "",
		"https://unknown.example/a.png":    "",
	}
	for target, want := range cases {
		got, _ := set.HeaderFor(target)
		if got != want {
			t.Errorf("%s: got %q, want %q", target, got, want)
		}
	}
}

func TestRulesFromHeadersMapFormat(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "map.json", `{
  "sendHeader": [
    {"enable": true, "condition": {"urlFilter": "img.example.com"},
     "headers": {"Referer": "https://example.com/"}}
  ]
}`)
	set, errs := loadRuleSet([]string{dir})
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if got, _ := set.HeaderFor("https://img.example.com/a.jpg"); got != "https://example.com/" {
		t.Fatalf("got %q", got)
	}
}

func TestExcludeDomainWins(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "rules.json", `{
  "sendHeader": [
    {"enable": true, "condition": {"urlFilter": "cdn.example.com", "excludeDomain": ["cdn.example.com"]},
     "headers": {"referer": "https://example.com/"}}
  ]
}`)
	set, _ := loadRuleSet([]string{dir})
	if _, ok := set.Match("https://cdn.example.com/a.jpg"); ok {
		t.Fatal("excluded domain should not match")
	}
}

func TestSpecificityPrefersExactHostOverRegex(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "a.json", `{
  "sendHeader": [
    {"enable": true, "condition": {"regex": ".*"},
     "headers": {"referer": "https://generic.example/"}},
    {"enable": true, "condition": {"urlFilter": "img.example.com"},
     "headers": {"referer": "https://specific.example/"}}
  ]
}`)
	set, _ := loadRuleSet([]string{dir})
	if got, _ := set.HeaderFor("https://img.example.com/a.jpg"); got != "https://specific.example/" {
		t.Fatalf("got %q, want specific rule", got)
	}
	if got, _ := set.HeaderFor("https://other.example.com/a.jpg"); got != "https://generic.example/" {
		t.Fatalf("got %q, want generic rule", got)
	}
}

func TestInvalidJSONIsReportedNotFatal(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "bad.json", `{not json`)
	writeRules(t, dir, "good.json", `{"sendHeader": [{"enable": true, "condition": {"urlFilter": "a.example"}, "headers": {"referer": "https://a.example/"}}]}`)
	set, errs := loadRuleSet([]string{dir})
	if len(errs) == 0 {
		t.Fatal("expected an error for bad.json")
	}
	if len(set.Rules) != 1 {
		t.Fatalf("good rules should still load, got %d", len(set.Rules))
	}
}

func TestRuleSetHashChangesWithContent(t *testing.T) {
	dir := t.TempDir()
	writeRules(t, dir, "rules.json", `{"sendHeader": [{"enable": true, "condition": {"urlFilter": "a.example"}, "headers": {"referer": "https://a.example/"}}]}`)
	first, _ := loadRuleSet([]string{dir})
	writeRules(t, dir, "rules.json", `{"sendHeader": [{"enable": true, "condition": {"urlFilter": "a.example"}, "headers": {"referer": "https://changed.example/"}}]}`)
	second, _ := loadRuleSet([]string{dir})
	if first.Hash == second.Hash {
		t.Fatal("hash should change when rules change")
	}
}

func TestProxyPathTemplate(t *testing.T) {
	got, err := proxyPath("https://proxy.example/img/${scheme}/${host}${pathname}${search}", "https://img.example.com/a/b.jpg?token=1")
	if err != nil {
		t.Fatal(err)
	}
	want := "https://proxy.example/img/https/img.example.com/a/b.jpg?token=1"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestTargetFromPath(t *testing.T) {
	cases := map[string]string{
		"https/img.example.com/a/b.jpg": "https://img.example.com/a/b.jpg",
		"http/cdn.example.com/x.png":    "http://cdn.example.com/x.png",
		// RSSHub expands ${protocol}/${host}${pathname} into https:/host/path
		"https/img.example.com/2026/12/22/a.webp": "https://img.example.com/2026/12/22/a.webp",
		"https/cdn.example.com/x.gif?token=1":     "https://cdn.example.com/x.gif?token=1",
		// Miniflux MEDIA_PROXY_CUSTOM_URL appends base64url of the full URL
		"aHR0cHM6Ly9pbWcuZXhhbXBsZS5jb20vYS9iLmpwZw==": "https://img.example.com/a/b.jpg",
		"aHR0cHM6Ly9pbWcuZXhhbXBsZS5jb20vYS9iLmpwZw":   "https://img.example.com/a/b.jpg",
	}
	for in, want := range cases {
		got, err := targetFromPath(in)
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if got != want {
			t.Errorf("%s: got %q want %q", in, got, want)
		}
	}
	for _, bad := range []string{"ftp/host/a", "https", "https/"} {
		if _, err := targetFromPath(bad); err == nil {
			t.Errorf("%s should fail", bad)
		}
	}
}
