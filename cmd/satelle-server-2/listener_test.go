package main

import "testing"

func TestRequireTLSOffLoopback(t *testing.T) {
	for address, allowed := range map[string]bool{
		"127.0.0.1:27652": true, "[::1]:27652": true,
		":27652": false, "0.0.0.0:27652": false, "[::]:27652": false,
		"192.0.2.1:27652": false, "factory.example:27652": false,
	} {
		if got := plainHTTPAllowedListen(address); got != allowed {
			t.Errorf("plaintext on %q: got %t want %t", address, got, allowed)
		}
	}
}
