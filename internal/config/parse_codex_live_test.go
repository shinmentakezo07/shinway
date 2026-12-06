package config

import "testing"

func TestParseConfigBytesValidatesLiveMediaRelay(t *testing.T) {
	raw := []byte(`codex:
  live-media-relay:
    enabled: true
    udp-port-min: 40000
`)
	if _, errParse := ParseConfigBytes(raw); errParse == nil {
		t.Fatal("ParseConfigBytes() error = nil, want live media relay validation error")
	}
}
