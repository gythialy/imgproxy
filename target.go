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

func targetFromPath(rest string) (string, error) {
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) < 2 {
		return "", fmt.Errorf("expected /<scheme>/<host>/<path>, got %q", rest)
	}
	scheme, host := parts[0], parts[1]
	if scheme != "http" && scheme != "https" {
		return "", errUnsupportedScheme
	}
	if host == "" {
		return "", errors.New("missing host")
	}
	target := scheme + "://" + host
	if len(parts) == 3 && parts[2] != "" {
		target += "/" + parts[2]
	}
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
