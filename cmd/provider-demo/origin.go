package main

import (
	"net"
	"net/http"
	"strings"
)

func isLocalHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}

	host = strings.Trim(strings.ToLower(host), "[]")

	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func allowLocalOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return isLocalHost(r.Host)
	}

	return strings.HasPrefix(origin, "http://127.0.0.1") ||
		strings.HasPrefix(origin, "http://localhost") ||
		strings.HasPrefix(origin, "http://[::1]")
}
