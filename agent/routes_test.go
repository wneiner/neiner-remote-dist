package main

import "testing"

func TestUsableRoute(t *testing.T) {
	for _, c := range []struct {
		url, user, secret string
		want              bool
	}{
		{"stun:stun.cloudflare.com:3478", "", "", true},
		{"turn:turn.cloudflare.com:3478?transport=udp", "u", "p", true},
		{"turns:turn.cloudflare.com:443?transport=tcp", "u", "p", true},
		{"turn:10.0.0.1:3478", "u", "p", true},
		{"stun:[2606:4700::1]:3478", "", "", true},
		{"stun:stun.example", "", "", true},
		{"turn::3478?transport=udp", "u", "p", false}, // seen: a machine without an address
		{"turn:turn.cloudflare.com:3478", "", "", false},
		{"turn:turn.cloudflare.com:3478", "u", "", false},
		{"https://example.com", "", "", false},
		{"stun:", "", "", false},
		{"", "", "", false},
		{"stun:a b", "", "", false},
		{"stun:host:port", "", "", false},
	} {
		if got := usableRoute(c.url, c.user, c.secret); got != c.want {
			t.Errorf("%q: %v, want %v", c.url, got, c.want)
		}
	}
}
