package main

import (
	"context"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var credentialMarker = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:sk-|github_pat_|gh[pousr]_|AIza|ya29\.|xox[baprs]-)[a-z0-9_.-]{6,}`)
var basePath = regexp.MustCompile(`^(/[A-Za-z0-9._~-]+)*/?$`)

func checkedPublicBase(ctx context.Context, raw, problem string) string {
	u, err := url.Parse(raw)
	require(err == nil && len(raw) <= 512 && u.Scheme == "https" && u.User == nil && u.Hostname() != "" && (u.Port() == "" || u.Port() == "443") && !strings.ContainsAny(raw, "%?#\\") && basePath.MatchString(u.Path) && !strings.Contains("/"+u.Path+"/", "/../") && !strings.Contains("/"+u.Path+"/", "/./"), 400, problem)
	require(!strings.HasSuffix(u.Host, ":"), 400, problem)
	u.Host = strings.ToLower(strings.TrimSuffix(u.Host, ":443"))
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	_, err = publicAddresses(ctx, u.Hostname())
	require(err == nil, 400, problem)
	return strings.TrimSuffix(u.String(), "/")
}
