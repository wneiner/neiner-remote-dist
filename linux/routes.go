package main

// Which entries of the server's list of routes can be used. Free of Windows calls, so it can be tested anywhere.

import (
	"regexp"
	"strings"
)

var routeURL = regexp.MustCompile(`(?i)^(stun|stuns|turn|turns):(\[[0-9a-f:.]+\]|[a-z0-9][a-z0-9._-]*)(:\d{1,5})?(\?transport=(udp|tcp))?$`)

// usableRoute is strict because one bad entry makes the library refuse the whole connection.
func usableRoute(url, user, secret string) bool {
	if !routeURL.MatchString(url) {
		return false
	}
	return !strings.HasPrefix(strings.ToLower(url), "turn") || (user != "" && secret != "")
}
