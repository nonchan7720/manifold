package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestServer_RequiresCallerAuth(t *testing.T) {
	tests := []struct {
		name string
		srv  Server
		want bool
	}{
		{"http plain", Server{Transport: MCPTransportHTTP, URL: "http://b/mcp"}, false},
		{
			"http forwardCallerToken",
			Server{Transport: MCPTransportHTTP, ForwardCallerToken: true},
			true,
		},
		{"http oauth2", Server{Transport: MCPTransportHTTP, OAuth2: &OAuth2{ClientID: "id"}}, true},
		{
			"http tokenExchange",
			Server{Transport: MCPTransportHTTP, TokenExchange: &TokenExchange{}},
			true,
		},
		{
			"http authValue only",
			Server{Transport: MCPTransportHTTP, AuthValue: &AuthValue{}},
			false,
		},
		{"stdio", Server{Transport: MCPTransportStdio}, false},
		{"reverse", Server{Transport: MCPTransportReverse, ForwardCallerToken: true}, false},
		{"a2a", Server{Transport: MCPTransportA2A, OAuth2: &OAuth2{}}, false},
		{"openapi", Server{OAuth2: &OAuth2{}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, tt.srv.RequiresCallerAuth())
		})
	}
}
