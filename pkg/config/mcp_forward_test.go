package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestForwardsCallerTokenInCleartext(t *testing.T) {
	tests := []struct {
		name string
		srv  Server
		want bool
	}{
		{
			"http remote",
			Server{ForwardCallerToken: true, URL: "http://tools.example.com/mcp"},
			true,
		},
		{
			"HTTP uppercase remote",
			Server{ForwardCallerToken: true, URL: "HTTP://tools.example.com/mcp"},
			true,
		},
		{
			"http localhost",
			Server{ForwardCallerToken: true, URL: "http://localhost:8080/mcp"},
			false,
		},
		{"http loopback ip", Server{ForwardCallerToken: true, URL: "http://127.0.0.1/mcp"}, false},
		{
			"http ipv6 loopback",
			Server{ForwardCallerToken: true, URL: "http://[::1]:8080/mcp"},
			false,
		},
		{
			"https remote",
			Server{ForwardCallerToken: true, URL: "https://tools.example.com/mcp"},
			false,
		},
		{"flag off", Server{URL: "http://tools.example.com/mcp"}, false},
		{"invalid url", Server{ForwardCallerToken: true, URL: "http://[bad"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, tt.srv.ForwardsCallerTokenInCleartext())
		})
	}
}
