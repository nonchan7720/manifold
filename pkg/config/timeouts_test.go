package config_test

import (
	"net/url"
	"testing"
	"time"

	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/stretchr/testify/require"
)

func TestTimeoutsConfig_WithDefaults(t *testing.T) {
	got := config.TimeoutsConfig{}.WithDefaults()
	require.Equal(t, config.DefaultReadHeaderTimeout, got.ReadHeader)
	require.Equal(t, config.DefaultIdleTimeout, got.Idle)
	require.Zero(t, got.Read, "read is unlimited by default (streaming)")
	require.Zero(t, got.Write, "write is unlimited by default (streaming)")

	got = config.TimeoutsConfig{
		ReadHeader: 3 * time.Second, Read: time.Minute, Write: 2 * time.Minute, Idle: -1,
	}.WithDefaults()
	require.Equal(t, 3*time.Second, got.ReadHeader)
	require.Equal(t, time.Minute, got.Read)
	require.Equal(t, 2*time.Minute, got.Write)
	require.Zero(t, got.Idle, "negative disables")
}

func TestGateway_Validate_NegativeMaxRequestBodySize(t *testing.T) {
	g := config.Gateway{MaxRequestBodySize: -1}
	require.Error(t, g.ValidateWithContext(t.Context()))
	g.MaxRequestBodySize = 1024
	require.NoError(t, g.ValidateWithContext(t.Context()))
}

func TestGateway_Validate_PublicURL(t *testing.T) {
	tests := []struct {
		name    string
		url     string
		wantErr bool
	}{
		{"empty", "", false},
		{"https", "https://mcp.example.com", false},
		{"http", "http://localhost:8080", false},
		{"trailing slash", "https://mcp.example.com/", false},
		{"with path", "https://mcp.example.com/gateway", true},
		{"with query", "https://mcp.example.com?a=b", true},
		{"with fragment", "https://mcp.example.com#frag", true},
		{"relative", "mcp.example.com", true},
		{"path only", "/mcp", true},
		{"ftp", "ftp://mcp.example.com", true},
		{"no host", "https://", true},
		{"empty hostname with port https", "https://:443", true},
		{"empty hostname with port http", "http://:8080", true},
		{"encoded slash path", "https://mcp.example.com/%2F", true},
		{"upper-case scheme", "HTTPS://Mcp.Example.com", false},
		{"with port", "https://mcp.example.com:8443", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := config.Gateway{PublicURL: tt.url}
			err := g.ValidateWithContext(t.Context())
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestGateway_PublicBaseURL(t *testing.T) {
	require.Equal(
		t,
		"https://mcp.example.com",
		config.Gateway{PublicURL: "https://mcp.example.com/"}.PublicBaseURL(),
	)
	require.Empty(t, config.Gateway{}.PublicBaseURL())
	// issuer と authorization_servers が完全一致するよう、スキームとホストを小文字にそろえる。
	require.Equal(
		t,
		"https://mcp.example.com:8443",
		config.Gateway{PublicURL: "HTTPS://Mcp.Example.COM:8443/"}.PublicBaseURL(),
	)
	// 返した値は再解析でき、URL.String() と同じ表記になる（issuer と authorization_servers の一致）。
	for _, raw := range []string{
		"http://[fe80::1%25eth0]:8080",
		"https://例え.テスト",
		"https://mcp.example.com",
	} {
		got := config.Gateway{PublicURL: raw}.PublicBaseURL()
		u, err := url.Parse(got)
		require.NoError(t, err, raw)
		require.Equal(t, got, u.String(), raw)
		require.Equal(t, got+"/mcp/x", u.JoinPath("/mcp", "x").String(), raw)
	}
}
