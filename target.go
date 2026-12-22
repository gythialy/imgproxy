package main

import (
	"encoding/base64"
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

// targetFromPath accepts /<scheme>/<host>/<path> (with the separator possibly
// collapsed to a single slash) and /<base64url of the full URL>, the latter
// being the shape Miniflux produces through MEDIA_PROXY_CUSTOM_URL.
func targetFromPath(rest string) (string, error) {
	rest = strings.TrimPrefix(rest, "/")

	var scheme string
	switch {
	case strings.HasPrefix(rest, "https:"), strings.HasPrefix(rest, "https/"):
		scheme = "https"
	case strings.HasPrefix(rest, "http:"), strings.HasPrefix(rest, "http/"):
		scheme = "http"
	default:
		return targetFromBase64(rest)
	}

	// ServeMux collapses "//" so the separator after the scheme may be single.
	rest = strings.TrimPrefix(rest[len(scheme):], ":")
	rest, _ = strings.CutPrefix(rest, "//")
	rest = strings.TrimPrefix(rest, "/")

	u, err := url.Parse(scheme + "://" + rest)
	if err != nil {
		return "", err
	}
	if u.Host == "" {
		return "", errors.New("missing host")
	}
	u.Fragment = ""
	return u.String(), nil
}

func targetFromBase64(encoded string) (string, error) {
	encoded, _ = strings.CutSuffix(encoded, "/")
	for _, enc := range []*base64.Encoding{base64.URLEncoding, base64.RawURLEncoding, base64.StdEncoding, base64.RawStdEncoding} {
		decoded, err := enc.DecodeString(encoded)
		if err != nil {
			continue
		}
		u, err := parseTarget(string(decoded))
		if err != nil {
			return "", err
		}
		return u.String(), nil
	}
	return "", fmt.Errorf("expected /<scheme>/<host>/<path> or /<base64url>, got %q", encoded)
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
