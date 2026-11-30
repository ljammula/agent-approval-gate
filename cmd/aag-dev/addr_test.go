package main

import "testing"

func TestLoopbackAddr(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1:8090":   true,
		"127.0.0.1:0":      true,
		"127.5.5.5:80":     true,
		"[::1]:8090":       true,
		"localhost:8090":   true,
		"0.0.0.0:8090":     false,
		":8090":            false,
		"[::]:8090":        false,
		"192.0.2.10:80":    false,
		"example.com:80":   false,
		"8090":             false,
		"":                 false,
		"127.0.0.1.evil:1": false,
	} {
		if got := isLoopbackAddr(addr); got != want {
			t.Errorf("isLoopbackAddr(%q) = %v, want %v", addr, got, want)
		}
	}
}
