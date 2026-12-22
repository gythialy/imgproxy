package main

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

var errUnsupportedScheme = errors.New("unsupported scheme")

func parseTarget(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errUnsupportedScheme
	}
	if u.Host == "" {
		return nil, errors.New("missing host")
	}
	u.Fragment = ""
	return u, nil
}

// targetFromPath accepts both /<scheme>/<host>/<path> and the collapsed
// /<scheme>/<host>/<path> form that URL templating produces when a scheme
// separator is lost: https:/host/path.
func targetFromPath(rest string) (string, error) {
	rest = strings.TrimPrefix(rest, "/")
	var scheme, remainder string
	switch {
	case strings.HasPrefix(rest, "https:"), strings.HasPrefix(rest, "https/"):
		scheme, remainder = "https", rest[len("https"):]
	case strings.HasPrefix(rest, "http:"), strings.HasPrefix(rest, "http/"):
		scheme, remainder = "http", rest[len("http"):]
	default:
		return "", fmt.Errorf("expected /<scheme>/<host>/<path>, got %q", rest)
	}
	remainder = strings.TrimPrefix(remainder, ":")
	// ServeMux collapses "//" so the host section may be preceded by one slash.
	remainder = strings.TrimPrefix(strings.TrimPrefix(remainder, "/"), "/")
	if remainder == "" {
		return "", errors.New("missing host")
	}
	target := scheme + "://" + remainder
	_, err := parseTarget(target)
	if err != nil {
		return "", err
	}
	return target, nil
}

func proxyPath(template, original string) (string, error) {
	u, err := parseTarget(original)
	if err != nil {
		return "", err
	}
	replacer := strings.NewReplacer(
		"${url}", u.String(),
		"${url_ue}", url.QueryEscape(u.String()),
		"${scheme}", u.Scheme,
		"${host}", u.Host,
		"${hostname}", u.Hostname(),
		"${port}", u.Port(),
		"${path}", u.Path,
		"${pathname}", u.EscapedPath(),
		"${search}", searchWithPrefix(u.RawQuery),
		"${query}", u.RawQuery,
	)
	return replacer.Replace(template), nil
}

func searchWithPrefix(rawQuery string) string {
	if rawQuery == "" {
		return ""
	}
	return "?" + rawQuery
}
