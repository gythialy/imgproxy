package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type headerEntry struct {
	name  string
	value string
}

type rule struct {
	source     string
	seq        int
	exactHost  string
	suffixHost string
	urlFilter  string
	ignoreCase bool
	regexes    []*regexp.Regexp
	exclude    []string
	headers    []headerEntry
}

type RuleSet struct {
	Rules []rule
	Hash  string
	Files int
}

type headerItem struct {
	Name      string `json:"name"`
	Value     string `json:"value"`
	Operation string `json:"operation"`
}

type ruleCondition struct {
	ExcludeDomain []string `json:"excludeDomain"`
	URLFilter     string   `json:"urlFilter"`
	Regex         string   `json:"regex"`
	IgnoreCase    bool     `json:"ignoreCase"`
}

type headerRule struct {
	Enable     bool              `json:"enable"`
	Name       string            `json:"name"`
	RuleType   string            `json:"ruleType"`
	Group      string            `json:"group"`
	Headers    map[string]string `json:"headers"`
	HeaderItem []headerItem      `json:"headerItems"`
	Condition  ruleCondition     `json:"condition"`
}

type ruleFile struct {
	SendHeader []headerRule `json:"sendHeader"`
}

func loadRuleSet(dirs []string) (*RuleSet, []error) {
	var files []string
	var errs []error
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			errs = append(errs, fmt.Errorf("read rules dir %s: %w", dir, err))
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".json") {
				continue
			}
			files = append(files, filepath.Join(dir, entry.Name()))
		}
	}
	sort.Strings(files)

	set := &RuleSet{}
	var hasher strings.Builder
	seq := 0
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			errs = append(errs, fmt.Errorf("read %s: %w", path, err))
			continue
		}
		hasher.WriteString(path)
		hasher.Write(raw)
		var parsed ruleFile
		if err := json.Unmarshal(raw, &parsed); err != nil {
			errs = append(errs, fmt.Errorf("parse %s: %w", path, err))
			continue
		}
		set.Files++
		for _, hr := range parsed.SendHeader {
			if !hr.Enable {
				continue
			}
			headers := extractHeaders(hr)
			if len(headers) == 0 {
				continue
			}
			r, err := buildRule(filepath.Base(path), seq, hr, headers)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s (%s): %w", path, hr.Name, err))
				continue
			}
			seq++
			set.Rules = append(set.Rules, r)
		}
	}
	sortRules(set.Rules)
	set.Hash = shortHash(hasher.String())
	return set, errs
}

func extractHeaders(hr headerRule) []headerEntry {
	var out []headerEntry
	for name, value := range hr.Headers {
		out = append(out, headerEntry{name: name, value: value})
	}
	for _, item := range hr.HeaderItem {
		if item.Operation != "" && item.Operation != "set" {
			continue
		}
		out = append(out, headerEntry{name: item.Name, value: item.Value})
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].name) < strings.ToLower(out[j].name) })
	return out
}

func buildRule(source string, seq int, hr headerRule, headers []headerEntry) (rule, error) {
	r := rule{
		source:     source,
		seq:        seq,
		urlFilter:  hr.Condition.URLFilter,
		ignoreCase: hr.Condition.IgnoreCase,
		exclude:    hr.Condition.ExcludeDomain,
		headers:    headers,
	}
	for _, pattern := range []string{hr.Condition.URLFilter, hr.Condition.Regex} {
		if pattern == "" {
			continue
		}
		expr := pattern
		if r.ignoreCase {
			expr = "(?i)" + expr
		}
		re, err := regexp.Compile(expr)
		if err != nil {
			return rule{}, fmt.Errorf("bad pattern %q: %w", pattern, err)
		}
		r.regexes = append(r.regexes, re)
	}
	host := normalizeHost(r.urlFilter)
	if host != "" && !strings.ContainsAny(host, "*:/?") {
		r.exactHost = host
	}
	return r, nil
}

func normalizeHost(raw string) string {
	s := strings.TrimSpace(strings.ToLower(raw))
	s = strings.TrimPrefix(s, "https://")
	s = strings.TrimPrefix(s, "http://")
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSuffix(s, ".")
	return s
}

func (r *rule) matches(target string, host string) bool {
	for _, domain := range r.exclude {
		d := strings.ToLower(strings.TrimSpace(domain))
		if d != "" && (host == d || strings.HasSuffix(host, "."+d)) {
			return false
		}
	}
	if len(r.regexes) == 0 {
		return true
	}
	for _, re := range r.regexes {
		if re.MatchString(target) {
			return true
		}
	}
	return false
}

func (r *rule) specificity() int {
	switch {
	case r.exactHost != "":
		return 3000 + len(r.exactHost)
	case r.urlFilter != "":
		return 1000 + len(r.urlFilter)
	default:
		return 100
	}
}

func sortRules(rules []rule) {
	sort.SliceStable(rules, func(i, j int) bool {
		si, sj := rules[i].specificity(), rules[j].specificity()
		if si != sj {
			return si > sj
		}
		return rules[i].seq < rules[j].seq
	})
}

func (s *RuleSet) Match(target string) (rule, bool) {
	if s == nil {
		return rule{}, false
	}
	u, err := parseTarget(target)
	if err != nil {
		return rule{}, false
	}
	host := strings.ToLower(u.Hostname())
	for i := range s.Rules {
		if s.Rules[i].matches(target, host) {
			return s.Rules[i], true
		}
	}
	return rule{}, false
}

func (s *RuleSet) HeaderFor(target string) (string, bool) {
	r, ok := s.Match(target)
	if !ok {
		return "", false
	}
	for _, h := range r.headers {
		if strings.EqualFold(h.name, "referer") {
			return h.value, true
		}
	}
	return "", false
}
