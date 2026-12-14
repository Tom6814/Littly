package main

import "testing"

func TestLoopbackListenAddr(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:18080", "localhost:18080", "[::1]:18080"} {
		if !isLoopbackListenAddr(addr) {
			t.Fatalf("%s should be loopback", addr)
		}
	}
	for _, addr := range []string{"0.0.0.0:18080", ":18080", "192.168.1.10:18080", "example.org:18080", "bad"} {
		if isLoopbackListenAddr(addr) {
			t.Fatalf("%s should not be treated as loopback", addr)
		}
	}
}
