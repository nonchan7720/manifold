package config

import (
	"context"
	"testing"
	"time"

	"github.com/nonchan7720/manifold/pkg/internal/oasbreaking"
	"github.com/stretchr/testify/require"
)

func TestTokenExchange_ValidateWithContext_RequiresURL(t *testing.T) {
	te := &TokenExchange{}
	err := te.ValidateWithContext(t.Context())
	require.Error(t, err)
}

func TestTokenExchange_ValidateWithContext_RejectsSchemeLessPath(t *testing.T) {
	// "/token" のようなスキーム無しの値は is.RequestURI では許容されてしまっていたが、
	// is.RequestURL に変更したことで設定ロード時にエラーになるべき。
	te := &TokenExchange{URL: "/token"}
	err := te.ValidateWithContext(t.Context())
	require.Error(t, err)
}

func TestTokenExchange_ValidateWithContext_AcceptsAbsoluteURL(t *testing.T) {
	te := &TokenExchange{URL: "https://example.com/token"}
	err := te.ValidateWithContext(t.Context())
	require.NoError(t, err)
}

func TestOAuth2_UnknownClientMode(t *testing.T) {
	tests := []struct {
		name string
		in   OAuth2
		want string
	}{
		{
			name: "clients 未設定なら共用クライアントへフォールバック",
			in:   OAuth2{},
			want: OAuth2UnknownClientDefault,
		},
		{
			name: "clients 設定時は既定で拒否",
			in: OAuth2{
				Clients: []OAuth2Client{{DownstreamClientID: "a", ClientID: "up"}},
			},
			want: OAuth2UnknownClientReject,
		},
		{
			name: "明示指定が優先される",
			in: OAuth2{
				UnknownClient: OAuth2UnknownClientDefault,
				Clients:       []OAuth2Client{{DownstreamClientID: "a", ClientID: "up"}},
			},
			want: OAuth2UnknownClientDefault,
		},
		{
			name: "clients 無しでも明示的に拒否できる",
			in:   OAuth2{UnknownClient: OAuth2UnknownClientReject},
			want: OAuth2UnknownClientReject,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, tt.in.UnknownClientMode())
		})
	}
}

func baseValidOAuth2() OAuth2 {
	return OAuth2{
		ClientID:     "id",
		ClientSecret: "secret",
		AuthURL:      "https://example.com/auth",
		TokenURL:     "https://example.com/token",
	}
}

func TestOAuth2_ValidateWithContext_SharedClientOnly_Valid(t *testing.T) {
	c := baseValidOAuth2()
	require.NoError(t, c.ValidateWithContext(t.Context()))
}

func TestOAuth2_ValidateWithContext_SharedClientMissingClientID_Invalid(t *testing.T) {
	c := baseValidOAuth2()
	c.ClientID = ""
	require.Error(t, c.ValidateWithContext(t.Context()))
}

func TestOAuth2_ValidateWithContext_ClientsOnly_Valid(t *testing.T) {
	// whitelist だけで上流クライアントが解決できるので共用クライアントは任意
	c := OAuth2{
		AuthURL:  "https://example.com/auth",
		TokenURL: "https://example.com/token",
		Clients: []OAuth2Client{{
			DownstreamClientID: "https://client.example.com/meta.json",
			ClientID:           "up",
			ClientSecret:       "s",
		}},
	}
	require.NoError(t, c.ValidateWithContext(t.Context()))
}

func TestOAuth2_ValidateWithContext_ClientsWithDefaultMissingClientID_Invalid(t *testing.T) {
	c := OAuth2{
		AuthURL:       "https://example.com/auth",
		TokenURL:      "https://example.com/token",
		UnknownClient: OAuth2UnknownClientDefault,
		Clients: []OAuth2Client{{
			DownstreamClientID: "https://client.example.com/meta.json",
			ClientID:           "up",
		}},
	}
	require.Error(t, c.ValidateWithContext(t.Context()))
}

func TestOAuth2_ValidateWithContext_ClientsWithDefaultAndSharedClient_Valid(t *testing.T) {
	c := baseValidOAuth2()
	c.UnknownClient = OAuth2UnknownClientDefault
	c.Clients = []OAuth2Client{{
		DownstreamClientID: "https://client.example.com/meta.json",
		ClientID:           "up",
	}}
	require.NoError(t, c.ValidateWithContext(t.Context()))
}

func TestOAuth2_ValidateWithContext_UnknownClientValue_Invalid(t *testing.T) {
	c := baseValidOAuth2()
	c.UnknownClient = "allow"
	require.Error(t, c.ValidateWithContext(t.Context()))
}

func TestOAuth2_ValidateWithContext_ClientEntryWithoutClientID_Invalid(t *testing.T) {
	c := baseValidOAuth2()
	c.Clients = []OAuth2Client{{DownstreamClientID: "https://client.example.com/meta.json"}}
	require.Error(t, c.ValidateWithContext(t.Context()))
}

func TestOAuth2_ValidateWithContext_EmptyDownstreamClientID_Invalid(t *testing.T) {
	c := baseValidOAuth2()
	c.Clients = []OAuth2Client{{ClientID: "up"}}
	require.Error(t, c.ValidateWithContext(t.Context()))
}

func TestOAuth2_ValidateWithContext_DuplicateDownstreamClientID_Invalid(t *testing.T) {
	c := baseValidOAuth2()
	c.Clients = []OAuth2Client{
		{DownstreamClientID: "https://client.example.com/meta.json", ClientID: "up1"},
		{DownstreamClientID: "https://client.example.com/meta.json", ClientID: "up2"},
	}
	require.Error(t, c.ValidateWithContext(t.Context()))
}

func TestOAuth2_UpstreamClient(t *testing.T) {
	c := OAuth2{Clients: []OAuth2Client{
		{DownstreamClientID: "https://client-a.example.com/meta.json", ClientID: "up-a"},
		{DownstreamClientID: "x1Xe6XPajiLzj7cjYAe6ja9LbzzrwC9J", ClientID: "up-dcr"},
	}}

	got, ok := c.UpstreamClient("https://client-a.example.com/meta.json")
	require.True(t, ok)
	require.Equal(t, "up-a", got.ClientID)

	got, ok = c.UpstreamClient("x1Xe6XPajiLzj7cjYAe6ja9LbzzrwC9J")
	require.True(t, ok)
	require.Equal(t, "up-dcr", got.ClientID)

	// 完全一致のみ。大文字小文字が違うものは一致しない
	_, ok = c.UpstreamClient("x1xe6xpajilzj7cjyae6ja9lbzzrwc9j")
	require.False(t, ok)

	_, ok = c.UpstreamClient("unknown")
	require.False(t, ok)
}

func TestOAuth2_ValidateWithContext_AuthParams(t *testing.T) {
	tests := []struct {
		name    string
		params  map[string]string
		wantErr bool
	}{
		{name: "prompt", params: map[string]string{"prompt": "consent"}, wantErr: false},
		{name: "empty key", params: map[string]string{"": "v"}, wantErr: true},
		{name: "reserved client_id", params: map[string]string{"client_id": "x"}, wantErr: true},
		{name: "reserved state", params: map[string]string{"state": "x"}, wantErr: true},
		{
			name:    "reserved code_challenge",
			params:  map[string]string{"code_challenge": "x"},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := baseValidOAuth2()
			c.AuthParams = tt.params
			err := c.ValidateWithContext(t.Context())
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func baseValidServer() Server {
	return Server{
		Description: "test server",
		Transport:   MCPTransportHTTP,
		URL:         "http://example.com",
	}
}

func TestServer_ValidateWithContext_NoAuthConfigured_Valid(t *testing.T) {
	s := baseValidServer()
	err := s.ValidateWithContext(t.Context())
	require.NoError(t, err)
}

func TestServer_ValidateWithContext_OnlyAuthValue_Valid(t *testing.T) {
	s := baseValidServer()
	s.AuthValue = &AuthValue{Header: "X-Api-Key", Value: "secret"}
	err := s.ValidateWithContext(t.Context())
	require.NoError(t, err)
}

func TestServer_ValidateWithContext_OnlyOAuth2_Valid(t *testing.T) {
	s := baseValidServer()
	s.OAuth2 = &OAuth2{
		ClientID:     "id",
		ClientSecret: "secret",
		AuthURL:      "https://example.com/auth",
		TokenURL:     "https://example.com/token",
	}
	err := s.ValidateWithContext(t.Context())
	require.NoError(t, err)
}

func TestServer_ValidateWithContext_OnlyTokenExchange_Valid(t *testing.T) {
	s := baseValidServer()
	s.TokenExchange = &TokenExchange{URL: "https://example.com/token"}
	err := s.ValidateWithContext(t.Context())
	require.NoError(t, err)
}

func TestServer_ValidateWithContext_AuthValueAndOAuth2_Invalid(t *testing.T) {
	s := baseValidServer()
	s.AuthValue = &AuthValue{Header: "X-Api-Key", Value: "secret"}
	s.OAuth2 = &OAuth2{
		ClientID:     "id",
		ClientSecret: "secret",
		AuthURL:      "https://example.com/auth",
		TokenURL:     "https://example.com/token",
	}
	err := s.ValidateWithContext(t.Context())
	require.Error(t, err)
}

func TestServer_ValidateWithContext_AuthValueAndTokenExchange_Invalid(t *testing.T) {
	s := baseValidServer()
	s.AuthValue = &AuthValue{Header: "X-Api-Key", Value: "secret"}
	s.TokenExchange = &TokenExchange{URL: "https://example.com/token"}
	err := s.ValidateWithContext(t.Context())
	require.Error(t, err)
}

func TestServer_ValidateWithContext_OAuth2AndTokenExchange_Invalid(t *testing.T) {
	s := baseValidServer()
	s.OAuth2 = &OAuth2{
		ClientID:     "id",
		ClientSecret: "secret",
		AuthURL:      "https://example.com/auth",
		TokenURL:     "https://example.com/token",
	}
	s.TokenExchange = &TokenExchange{URL: "https://example.com/token"}
	err := s.ValidateWithContext(t.Context())
	require.Error(t, err)
}

func TestServer_ValidateWithContext_AllThree_Invalid(t *testing.T) {
	s := baseValidServer()
	s.AuthValue = &AuthValue{Header: "X-Api-Key", Value: "secret"}
	s.OAuth2 = &OAuth2{
		ClientID:     "id",
		ClientSecret: "secret",
		AuthURL:      "https://example.com/auth",
		TokenURL:     "https://example.com/token",
	}
	s.TokenExchange = &TokenExchange{URL: "https://example.com/token"}
	err := s.ValidateWithContext(t.Context())
	require.Error(t, err)
}

func baseValidReverseServer() Server {
	return Server{
		Description: "reverse server",
		Transport:   MCPTransportReverse,
		Origin:      "https://app1.example.com",
		Identity:    "oauth",
	}
}

// reverseValidationContext returns a context carrying an "oauth" identity
// profile, matching baseValidReverseServer's Identity reference.
func reverseValidationContext(t *testing.T) context.Context {
	t.Helper()
	return context.WithValue(t.Context(), identitiesContextKey{}, map[string]*IdentityProfile{
		"oauth": {
			Source:  IdentitySourceJWT,
			Issuer:  "https://idp.example.com",
			JWKSURL: "https://idp.example.com/.well-known/jwks.json",
		},
	})
}

func TestServer_ValidateWithContext_Reverse_Valid(t *testing.T) {
	s := baseValidReverseServer()
	err := s.ValidateWithContext(reverseValidationContext(t))
	require.NoError(t, err)
}

func TestServer_ValidateWithContext_Reverse_RequiresOrigin(t *testing.T) {
	s := baseValidReverseServer()
	s.Origin = ""
	err := s.ValidateWithContext(reverseValidationContext(t))
	require.Error(t, err)
}

func TestServer_ValidateWithContext_Reverse_RejectsOriginWithPath(t *testing.T) {
	s := baseValidReverseServer()
	s.Origin = "https://app1.example.com/tools"
	err := s.ValidateWithContext(reverseValidationContext(t))
	require.Error(t, err)
}

func TestServer_ValidateWithContext_Reverse_DefaultIsRemote_RequiresIdentity(t *testing.T) {
	// エッジ設定なしの ctx はデフォルト (pairing/remote) 相当として扱われるため、
	// identity 未指定はエラーになる。
	s := baseValidReverseServer()
	s.Identity = ""
	err := s.ValidateWithContext(t.Context())
	require.Error(t, err)
}

func TestServer_ValidateWithContext_Reverse_StaticPairing_NoIdentityRequired(t *testing.T) {
	s := baseValidReverseServer()
	s.Identity = ""
	ctx := context.WithValue(
		t.Context(),
		edgeContextKey{},
		EdgeConfig{Pairing: PairingConfig{Type: PairingTypeStatic}},
	)
	err := s.ValidateWithContext(ctx)
	require.NoError(t, err)
}

func TestServer_ValidateWithContext_Reverse_RemotePairing_RequiresIdentity(t *testing.T) {
	s := baseValidReverseServer()
	s.Identity = ""
	ctx := context.WithValue(
		t.Context(),
		edgeContextKey{},
		EdgeConfig{Pairing: PairingConfig{Type: PairingTypeRemote}},
	)
	err := s.ValidateWithContext(ctx)
	require.Error(t, err)
}

func TestServer_ValidateWithContext_Reverse_RemotePairing_UnknownIdentity_Invalid(t *testing.T) {
	s := baseValidReverseServer()
	ctx := context.WithValue(
		t.Context(),
		edgeContextKey{},
		EdgeConfig{Pairing: PairingConfig{Type: PairingTypeRemote}},
	)
	// identitiesContextKey が未設定（identities なし）の場合も、"oauth" は存在しない
	// プロファイルとして扱われエラーになる。
	err := s.ValidateWithContext(ctx)
	require.Error(t, err)
}

func TestServer_ValidateWithContext_Reverse_RemotePairing_KnownIdentity_Valid(t *testing.T) {
	s := baseValidReverseServer()
	ctx := context.WithValue(
		t.Context(),
		edgeContextKey{},
		EdgeConfig{Pairing: PairingConfig{Type: PairingTypeRemote}},
	)
	ctx = context.WithValue(ctx, identitiesContextKey{}, map[string]*IdentityProfile{
		"oauth": {
			Source:  IdentitySourceJWT,
			Issuer:  "https://idp.example.com",
			JWKSURL: "https://idp.example.com/.well-known/jwks.json",
		},
	})
	err := s.ValidateWithContext(ctx)
	require.NoError(t, err)
}

func TestServer_ValidateWithContext_Reverse_RejectsAuthValue(t *testing.T) {
	s := baseValidReverseServer()
	s.AuthValue = &AuthValue{Header: "X-Api-Key", Value: "secret"}
	err := s.ValidateWithContext(reverseValidationContext(t))
	require.Error(t, err)
}

func TestServer_ValidateWithContext_Reverse_RejectsOAuth2(t *testing.T) {
	s := baseValidReverseServer()
	s.OAuth2 = &OAuth2{
		ClientID:     "id",
		ClientSecret: "secret",
		AuthURL:      "https://example.com/auth",
		TokenURL:     "https://example.com/token",
	}
	err := s.ValidateWithContext(reverseValidationContext(t))
	require.Error(t, err)
}

func TestServer_ValidateWithContext_Reverse_RejectsTokenExchange(t *testing.T) {
	s := baseValidReverseServer()
	s.TokenExchange = &TokenExchange{URL: "https://example.com/token"}
	err := s.ValidateWithContext(reverseValidationContext(t))
	require.Error(t, err)
}

func TestServer_ValidateWithContext_Reverse_RejectsCommand(t *testing.T) {
	s := baseValidReverseServer()
	s.Command = "/bin/server"
	err := s.ValidateWithContext(reverseValidationContext(t))
	require.Error(t, err)
}

func TestServer_ValidateWithContext_Reverse_RejectsURL(t *testing.T) {
	s := baseValidReverseServer()
	s.URL = "http://example.com"
	err := s.ValidateWithContext(reverseValidationContext(t))
	require.Error(t, err)
}

func TestServer_ValidateWithContext_Reverse_RejectsSpec(t *testing.T) {
	s := baseValidReverseServer()
	s.Spec = "openapi.yaml"
	s.BaseURL = "https://api.example.com"
	err := s.ValidateWithContext(reverseValidationContext(t))
	require.Error(t, err)
}

func TestServer_CallTimeoutOrDefault_UsesDefaultWhenUnset(t *testing.T) {
	s := baseValidReverseServer()
	require.Equal(t, DefaultCallTimeout, s.CallTimeoutOrDefault())
}

func TestServer_CallTimeoutOrDefault_UsesConfiguredValue(t *testing.T) {
	s := baseValidReverseServer()
	s.CallTimeout = 30 * time.Second
	require.Equal(t, 30*time.Second, s.CallTimeoutOrDefault())
}

func TestServer_EffectiveSpecRefreshInterval(t *testing.T) {
	ptr := func(d time.Duration) *time.Duration { return &d }

	tests := []struct {
		name     string
		server   Server
		global   time.Duration
		expected time.Duration
	}{
		{
			name:     "未設定はグローバル既定を使う",
			server:   Server{Spec: "openapi.yaml"},
			global:   5 * time.Minute,
			expected: 5 * time.Minute,
		},
		{
			name:     "0 はサーバー単位で無効化する",
			server:   Server{Spec: "openapi.yaml", SpecRefreshInterval: ptr(0)},
			global:   5 * time.Minute,
			expected: 0,
		},
		{
			name:     "正値はグローバル既定より優先される",
			server:   Server{Spec: "openapi.yaml", SpecRefreshInterval: ptr(30 * time.Second)},
			global:   5 * time.Minute,
			expected: 30 * time.Second,
		},
		{
			name:     "グローバル既定も未設定なら無効",
			server:   Server{Spec: "openapi.yaml"},
			global:   0,
			expected: 0,
		},
		{
			name:     "MCP バックエンドモードは対象外",
			server:   Server{Transport: MCPTransportHTTP, URL: "http://example.com"},
			global:   5 * time.Minute,
			expected: 0,
		},
		{
			name: "reverse も対象外",
			server: Server{
				Transport:           MCPTransportReverse,
				Origin:              "https://app.example.com",
				SpecRefreshInterval: ptr(30 * time.Second),
			},
			global:   5 * time.Minute,
			expected: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, tt.server.EffectiveSpecRefreshInterval(tt.global))
		})
	}
}

func TestServer_ValidateWithContext_NegativeSpecRefreshInterval_Invalid(t *testing.T) {
	s := baseValidServer()
	d := -1 * time.Second
	s.SpecRefreshInterval = &d
	err := s.ValidateWithContext(t.Context())
	require.Error(t, err)
	require.Contains(t, err.Error(), "SpecRefreshInterval")
}

func TestServer_ValidateWithContext_ZeroSpecRefreshInterval_Valid(t *testing.T) {
	s := baseValidServer()
	d := time.Duration(0)
	s.SpecRefreshInterval = &d
	require.NoError(t, s.ValidateWithContext(t.Context()))
}

func TestServer_ValidateWithContext_SpecRefreshRejectOn(t *testing.T) {
	for _, tt := range []struct {
		level   string
		wantErr bool
	}{
		{level: "", wantErr: false},
		{level: "NONE", wantErr: false},
		{level: "WARN", wantErr: false},
		{level: "ERR", wantErr: false},
		{level: "fatal", wantErr: true},
	} {
		t.Run(tt.level, func(t *testing.T) {
			s := baseValidServer()
			s.SpecRefreshRejectOn = &tt.level
			err := s.ValidateWithContext(t.Context())
			if !tt.wantErr {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			require.Contains(t, err.Error(), "SpecRefreshRejectOn")
		})
	}
}

func TestServer_EffectiveSpecRefreshRejectOn(t *testing.T) {
	none, warn := "NONE", "WARN"
	require.Equal(t, oasbreaking.LevelNone, Server{}.EffectiveSpecRefreshRejectOn(""))
	require.Equal(t, oasbreaking.LevelErr, Server{}.EffectiveSpecRefreshRejectOn("ERR"))
	require.Equal(t, oasbreaking.LevelWarn,
		Server{SpecRefreshRejectOn: &warn}.EffectiveSpecRefreshRejectOn("ERR"))
	require.Equal(t, oasbreaking.LevelNone,
		Server{SpecRefreshRejectOn: &none}.EffectiveSpecRefreshRejectOn("ERR"))
}

func TestIsMCPBackend(t *testing.T) {
	tests := []struct {
		name     string
		server   Server
		expected bool
	}{
		{
			name:     "OpenAPI mode: spec set, no transport",
			server:   Server{Spec: "http://example.com/openapi.json"},
			expected: false,
		},
		{
			name:     "MCP backend: HTTP transport, no spec",
			server:   Server{Transport: MCPTransportHTTP, URL: "http://example.com"},
			expected: true,
		},
		{
			name:     "MCP backend: stdio transport, no spec",
			server:   Server{Transport: MCPTransportStdio, Command: "/bin/server"},
			expected: true,
		},
		{
			name:     "Both spec and transport: spec takes precedence (not MCP backend)",
			server:   Server{Spec: "http://example.com/openapi.json", Transport: MCPTransportHTTP},
			expected: false,
		},
		{
			name:     "Neither spec nor transport",
			server:   Server{},
			expected: false,
		},
		{
			name:     "Transport set but spec also set",
			server:   Server{Spec: "local/spec.json", Transport: MCPTransportStdio},
			expected: false,
		},
		{
			name: "Reverse transport is not an MCP backend (handled by the edge registry)",
			server: Server{
				Transport: MCPTransportReverse,
				Origin:    "https://app1.example.com",
			},
			expected: false,
		},
		{
			name:     "tools.file only, no spec: OpenAPI mode, not MCP backend",
			server:   Server{Tools: &ToolsConfig{File: "./generated/petstore.yaml"}},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.server.IsMCPBackend()
			require.Equal(t, tt.expected, got)
		})
	}
}

func TestIsOpenAPI(t *testing.T) {
	tests := []struct {
		name     string
		server   Server
		expected bool
	}{
		{
			name:     "spec set",
			server:   Server{Spec: "http://example.com/openapi.json"},
			expected: true,
		},
		{
			name:     "tools.file set, no spec",
			server:   Server{Tools: &ToolsConfig{File: "./generated/petstore.yaml"}},
			expected: true,
		},
		{
			name: "both spec and tools.file set",
			server: Server{
				Spec:  "http://example.com/openapi.json",
				Tools: &ToolsConfig{File: "./generated/petstore.yaml"},
			},
			expected: true,
		},
		{
			name:     "neither set",
			server:   Server{},
			expected: false,
		},
		{
			name:     "MCP backend (transport only)",
			server:   Server{Transport: MCPTransportHTTP, URL: "http://example.com"},
			expected: false,
		},
		{
			name:     "reverse (transport only)",
			server:   Server{Transport: MCPTransportReverse, Origin: "https://app1.example.com"},
			expected: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, tt.server.IsOpenAPI())
		})
	}
}

func TestIsReverseBackend(t *testing.T) {
	tests := []struct {
		name     string
		server   Server
		expected bool
	}{
		{
			name:     "reverse transport",
			server:   Server{Transport: MCPTransportReverse, Origin: "https://app1.example.com"},
			expected: true,
		},
		{
			name:     "http backend",
			server:   Server{Transport: MCPTransportHTTP, URL: "http://example.com"},
			expected: false,
		},
		{
			name:     "openapi mode",
			server:   Server{Spec: "http://example.com/openapi.json"},
			expected: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, tt.server.IsReverseBackend())
		})
	}
}

func baseValidOpenAPIServer() Server {
	return Server{
		Description: "test openapi server",
		Spec:        "http://example.com/openapi.json",
		BaseURL:     "http://example.com",
	}
}

func TestServer_GeneratedToolsFile_Unset(t *testing.T) {
	s := Server{}
	require.Equal(t, "", s.GeneratedToolsFile())
}

func TestServer_GeneratedToolsFile_Set(t *testing.T) {
	s := Server{Tools: &ToolsConfig{File: "./generated/petstore.yaml"}}
	require.Equal(t, "./generated/petstore.yaml", s.GeneratedToolsFile())
}

func TestServer_EffectiveSpecRefreshInterval_ToolsFileOverridesGlobal(t *testing.T) {
	s := Server{
		Spec:  "http://example.com/openapi.json",
		Tools: &ToolsConfig{File: "./generated/petstore.yaml"},
	}
	require.Equal(t, time.Duration(0), s.EffectiveSpecRefreshInterval(5*time.Minute))
}

func TestServer_ValidateWithContext_ToolsFile_Valid(t *testing.T) {
	s := baseValidOpenAPIServer()
	s.Tools = &ToolsConfig{File: "./generated/petstore.yaml"}
	err := s.ValidateWithContext(t.Context())
	require.NoError(t, err)
}

func TestServer_ValidateWithContext_ToolsFile_NoSpec_Valid(t *testing.T) {
	s := Server{
		Description: "petstore",
		BaseURL:     "https://petstore3.swagger.io/api/v3",
		Tools:       &ToolsConfig{File: "./generated/petstore.yaml"},
	}
	err := s.ValidateWithContext(t.Context())
	require.NoError(t, err)
}

func TestServer_ValidateWithContext_ToolsFile_NoSpec_RequiresBaseURL(t *testing.T) {
	s := Server{
		Description: "petstore",
		Tools:       &ToolsConfig{File: "./generated/petstore.yaml"},
	}
	err := s.ValidateWithContext(t.Context())
	require.Error(t, err)
	require.ErrorContains(t, err, "BaseURL")
}

func TestServer_ValidateWithContext_ToolsFile_RejectsMCPBackendTransport(t *testing.T) {
	s := Server{
		Description: "mcp backend",
		Transport:   MCPTransportHTTP,
		URL:         "http://example.com",
		Tools:       &ToolsConfig{File: "./generated/backend.yaml"},
	}
	err := s.ValidateWithContext(t.Context())
	require.Error(t, err)
	require.ErrorContains(t, err, "tools.file does not support transport")
}

func TestServer_ValidateWithContext_ToolsFile_RejectsReverseServer(t *testing.T) {
	s := Server{
		Description: "reverse server",
		Transport:   MCPTransportReverse,
		Origin:      "https://app1.example.com",
		Tools:       &ToolsConfig{File: "./generated/reverse.yaml"},
	}
	err := s.ValidateWithContext(reverseValidationContext(t))
	require.Error(t, err)
	require.ErrorContains(t, err, "tools.file")
}

func TestServer_ValidateWithContext_ToolsFile_RejectsHTTPURL(t *testing.T) {
	s := baseValidOpenAPIServer()
	s.Tools = &ToolsConfig{File: "https://example.com/generated/petstore.yaml"}
	err := s.ValidateWithContext(t.Context())
	require.Error(t, err)
	require.ErrorContains(t, err, "tools.file must be a local path")
}

func TestServer_ValidateWithContext_ToolsFile_RejectsHTTPSURL(t *testing.T) {
	s := baseValidOpenAPIServer()
	s.Tools = &ToolsConfig{File: "http://example.com/generated/petstore.yaml"}
	err := s.ValidateWithContext(t.Context())
	require.Error(t, err)
	require.ErrorContains(t, err, "tools.file must be a local path")
}

func TestServer_ValidateWithContext_ToolsFile_ExclusiveWithSpecRefreshInterval(t *testing.T) {
	s := baseValidOpenAPIServer()
	s.Tools = &ToolsConfig{File: "./generated/petstore.yaml"}
	interval := 5 * time.Minute
	s.SpecRefreshInterval = &interval
	err := s.ValidateWithContext(t.Context())
	require.Error(t, err)
	require.ErrorContains(t, err, "mutually exclusive")
}

func TestServer_ValidateWithContext_ToolsFile_ZeroSpecRefreshIntervalOK(t *testing.T) {
	s := baseValidOpenAPIServer()
	s.Tools = &ToolsConfig{File: "./generated/petstore.yaml"}
	zero := time.Duration(0)
	s.SpecRefreshInterval = &zero
	err := s.ValidateWithContext(t.Context())
	require.NoError(t, err)
}

func TestServer_ValidateWithContext_ToolsUnset_NoError(t *testing.T) {
	s := baseValidOpenAPIServer()
	err := s.ValidateWithContext(t.Context())
	require.NoError(t, err)
}

func TestServer_Validate_AppsAllowedForMCPBackends(t *testing.T) {
	for _, s := range []Server{
		{Description: "x", Transport: MCPTransportHTTP, URL: "https://x", Apps: true},
		{Description: "x", Transport: MCPTransportStdio, Command: "x", Apps: true},
	} {
		require.NoError(t, s.ValidateWithContext(t.Context()), s.Transport)
	}
}

func TestServer_Validate_AppsRejectedOutsideMCPBackends(t *testing.T) {
	s := Server{
		Description: "x",
		Spec:        "openapi.yaml",
		BaseURL:     "https://api.example.com",
		Apps:        true,
	}
	err := s.ValidateWithContext(t.Context())
	require.Error(t, err)
	require.Contains(t, err.Error(), "apps is only supported for the http and stdio transports")
}

func TestOAuth2_ValidateWithContext_URLClientIDAllowsEmptySecret(t *testing.T) {
	// CIMD の client_id（https URL）はパブリッククライアントなので secret は不要。
	c := baseValidOAuth2()
	c.ClientID = "https://cdn.example.com/manifold/github.json"
	c.ClientSecret = ""
	require.NoError(t, c.ValidateWithContext(t.Context()))
}

func TestOAuth2_ValidateWithContext_InvalidURLClientIDRequiresSecret(t *testing.T) {
	for _, id := range []string{
		"https://", "https://cdn.example.com", "https://cdn.example.com/",
		"https://cdn.example.com/a/../b.json", "https://cdn.example.com/a.json#x",
	} {
		c := baseValidOAuth2()
		c.ClientID = id
		c.ClientSecret = ""
		require.Error(t, c.ValidateWithContext(t.Context()), id)
	}
}

func TestOAuth2_ValidateWithContext_PlainClientIDRequiresSecret(t *testing.T) {
	c := baseValidOAuth2()
	c.ClientSecret = ""
	require.Error(t, c.ValidateWithContext(t.Context()))
}

func validCIMDServer(cimdClientID string) Server {
	return Server{
		Description:  "GitHub",
		Transport:    MCPTransportHTTP,
		URL:          "https://mcp.example.com/mcp",
		CIMDClientID: cimdClientID,
	}
}

func TestServer_Validate_CIMDClientID(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*Server)
		id      string
		wantErr bool
	}{
		{name: "unset", id: ""},
		{name: "https url", id: "https://cdn.example.com/manifold/github.json"},
		{name: "http rejected", id: "http://cdn.example.com/github.json", wantErr: true},
		{name: "no scheme rejected", id: "cdn.example.com/github.json", wantErr: true},
		{name: "no host rejected", id: "https:///github.json", wantErr: true},
		{name: "no path rejected", id: "https://cdn.example.com", wantErr: true},
		{name: "root path rejected", id: "https://cdn.example.com/", wantErr: true},
		{name: "userinfo rejected", id: "https://u:p@cdn.example.com/a.json", wantErr: true},
		{name: "fragment rejected", id: "https://cdn.example.com/a.json#x", wantErr: true},
		{name: "dot segment rejected", id: "https://cdn.example.com/a/./b.json", wantErr: true},
		{name: "dotdot segment rejected", id: "https://cdn.example.com/a/../b.json", wantErr: true},
		{
			name:    "stdio rejected",
			id:      "https://cdn.example.com/github.json",
			mutate:  func(s *Server) { s.Transport = MCPTransportStdio; s.URL = ""; s.Command = "x" },
			wantErr: true,
		},
		{
			name: "oauth2 rejected",
			id:   "https://cdn.example.com/github.json",
			mutate: func(s *Server) {
				s.OAuth2 = &OAuth2{
					ClientID: "a", ClientSecret: "b",
					AuthURL: "https://example.com/auth", TokenURL: "https://example.com/token",
				}
			},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := validCIMDServer(tt.id)
			if tt.mutate != nil {
				tt.mutate(&s)
			}
			err := s.ValidateWithContext(t.Context())
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestServer_Validate_ClientRegistration(t *testing.T) {
	const id = "https://cdn.example.com/manifold/github.json"
	tests := []struct {
		name   string
		cr     ClientRegistration
		cimdID string
		mutate func(*Server)
		errMsg string
	}{
		{name: "unset"},
		{name: "unset with cimdClientID", cimdID: id},
		{name: "cimd with cimdClientID", cr: ClientRegistrationCIMD, cimdID: id},
		{name: "dcr alone", cr: ClientRegistrationDCR},
		{name: "invalid value", cr: "other", errMsg: "must be a valid value"},
		{
			name:   "cimd without cimdClientID",
			cr:     ClientRegistrationCIMD,
			errMsg: "requires cimdClientID",
		},
		{
			name: "dcr with cimdClientID", cr: ClientRegistrationDCR, cimdID: id,
			errMsg: "cannot be combined with cimdClientID",
		},
		{
			name:   "stdio rejected",
			cr:     ClientRegistrationDCR,
			mutate: func(s *Server) { s.Transport = MCPTransportStdio; s.URL = ""; s.Command = "x" },
			errMsg: "only supported for the http transport",
		},
		{
			name: "openapi rejected", cr: ClientRegistrationDCR,
			mutate: func(s *Server) { s.Spec = "spec.yaml" },
			errMsg: "only supported for the http transport",
		},
		{
			name: "oauth2 rejected", cr: ClientRegistrationDCR,
			mutate: func(s *Server) {
				s.OAuth2 = &OAuth2{
					ClientID: "a", ClientSecret: "b",
					AuthURL: "https://example.com/auth", TokenURL: "https://example.com/token",
				}
			},
			errMsg: "cannot be combined with oauth2",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := validCIMDServer(tt.cimdID)
			s.ClientRegistration = tt.cr
			if tt.mutate != nil {
				tt.mutate(&s)
			}
			err := s.ValidateWithContext(t.Context())
			if tt.errMsg != "" {
				require.Error(t, err)
				require.Contains(t, err.Error(), tt.errMsg)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestServer_CallTimeoutOrDefault_OpenAPIDefaultsTo10s(t *testing.T) {
	s := Server{Spec: "openapi.yaml", BaseURL: "https://api.example.com"}
	require.Equal(t, DefaultOpenAPICallTimeout, s.CallTimeoutOrDefault())
	require.Equal(t, 10*time.Second, s.CallTimeoutOrDefault())

	s.CallTimeout = 180 * time.Second
	require.Equal(t, 180*time.Second, s.CallTimeoutOrDefault())
}

func TestServer_CallTimeoutOrDefault_OpenAPIWithToolsFile(t *testing.T) {
	s := Server{Tools: &ToolsConfig{File: "tools.json"}}
	require.True(t, s.IsOpenAPI())
	require.Equal(t, DefaultOpenAPICallTimeout, s.CallTimeoutOrDefault())
}

func TestServer_CallTimeoutOrDefault_MCPBackendKeeps60s(t *testing.T) {
	s := Server{Transport: MCPTransportHTTP, URL: "https://mcp.example.com"}
	require.False(t, s.IsOpenAPI())
	require.Equal(t, 60*time.Second, s.CallTimeoutOrDefault())
}

func TestServer_Validate_ForwardCallerToken(t *testing.T) {
	oauth2 := &OAuth2{
		ClientID: "a", ClientSecret: "b",
		AuthURL: "https://example.com/auth", TokenURL: "https://example.com/token",
	}
	tests := []struct {
		name   string
		mutate func(*Server)
		errMsg string
	}{
		{name: "default is off", mutate: func(s *Server) { s.ForwardCallerToken = false }},
		{name: "http transport"},
		{
			name:   "stdio rejected",
			mutate: func(s *Server) { s.Transport = MCPTransportStdio; s.URL = ""; s.Command = "x" },
			errMsg: "only supported for the http transport",
		},
		{
			name:   "openapi rejected",
			mutate: func(s *Server) { s.Spec = "spec.yaml" },
			errMsg: "only supported for the http transport",
		},
		{
			name:   "authValue rejected",
			mutate: func(s *Server) { s.AuthValue = &AuthValue{Header: "X-Key", Value: "v"} },
			errMsg: "cannot be combined with",
		},
		{
			name:   "oauth2 rejected",
			mutate: func(s *Server) { s.OAuth2 = oauth2 },
			errMsg: "cannot be combined with",
		},
		{
			name:   "tokenExchange rejected",
			mutate: func(s *Server) { s.TokenExchange = &TokenExchange{URL: "https://example.com/x"} },
			errMsg: "cannot be combined with",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := validCIMDServer("")
			s.ForwardCallerToken = true
			if tt.mutate != nil {
				tt.mutate(&s)
			}
			err := s.ValidateWithContext(t.Context())
			if tt.errMsg != "" {
				require.Error(t, err)
				require.Contains(t, err.Error(), tt.errMsg)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestServer_HasNonOAuth2BackendAuth_ForwardCallerToken(t *testing.T) {
	require.True(t, (&Server{ForwardCallerToken: true}).HasNonOAuth2BackendAuth())
	require.False(t, (&Server{}).HasNonOAuth2BackendAuth())
}

// headers の Authorization で上流を認証しているサーバーは、oauth2 の自動検出の対象に
// しない。設定ローダーはキーを小文字にするので、大文字小文字を問わず判定する。
func TestServer_HasNonOAuth2BackendAuth_StaticAuthorizationHeader(t *testing.T) {
	tests := []struct {
		name    string
		headers map[string]string
		want    bool
	}{
		{
			name:    "lower-cased by the config loader",
			headers: map[string]string{"authorization": "Bearer pat"},
			want:    true,
		},
		{name: "canonical", headers: map[string]string{"Authorization": "Bearer pat"}, want: true},
		{name: "raw token", headers: map[string]string{"authorization": "pat"}, want: true},
		{name: "unrelated header", headers: map[string]string{"x-tenant": "acme"}, want: false},
		{name: "unset variable", headers: map[string]string{"authorization": " "}, want: false},
		{
			name:    "scheme with an unset variable",
			headers: map[string]string{"authorization": "Bearer "},
			want:    false,
		},
		{name: "no headers", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := &Server{ExtraHeaders: tt.headers}
			require.Equal(t, tt.want, srv.HasNonOAuth2BackendAuth())
			require.Equal(t, tt.want, srv.HasStaticAuthorizationHeader())
		})
	}
}

func TestServer_AcceptsUnverifiedCaller(t *testing.T) {
	header := map[string]string{"x-api-key": "k"}
	tests := []struct {
		name string
		srv  Server
		want bool
	}{
		{"openapi forwards the caller token", Server{Spec: "s"}, false},
		{"openapi with authValue", Server{Spec: "s", AuthValue: &AuthValue{}}, true},
		{"openapi with headers", Server{Spec: "s", ExtraHeaders: header}, true},
		{
			"openapi with a service account",
			Server{Spec: "s", GoogleServiceAccount: &GoogleServiceAccount{}},
			true,
		},
		{"openapi with oauth2", Server{Spec: "s", OAuth2: &OAuth2{}, ExtraHeaders: header}, false},
		{"http without auth", Server{Transport: MCPTransportHTTP}, true},
		{"http with oauth2", Server{Transport: MCPTransportHTTP, OAuth2: &OAuth2{}}, false},
		{
			"http forwarding the caller token",
			Server{Transport: MCPTransportHTTP, ForwardCallerToken: true},
			false,
		},
		{
			"token exchange",
			Server{Transport: MCPTransportHTTP, TokenExchange: &TokenExchange{}},
			false,
		},
		{"stdio", Server{Transport: MCPTransportStdio}, true},
		{"stdio with oauth2", Server{Transport: MCPTransportStdio, OAuth2: &OAuth2{}}, true},
		{"a2a", Server{Transport: MCPTransportA2A}, true},
		{
			"attached agent without the caller token",
			Server{Spec: "s", Agents: Agents{"a": {AuthValue: &AuthValue{}}}},
			true,
		},
		{
			"attached agent with oauth2",
			Server{Spec: "s", Agents: Agents{"a": {OAuth2: &OAuth2{}}}},
			false,
		},
		{
			"verified token",
			Server{Transport: MCPTransportStdio, Auth: &ServerAuth{JWT: &DownstreamJWT{}}},
			false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, tt.srv.AcceptsUnverifiedCaller())
		})
	}
}

func TestGateway_AllowedOrigins(t *testing.T) {
	require.False(t, Gateway{}.AllowsOrigin("https://a.example.com"))
	g := Gateway{AllowedOrigins: []string{"https://A.example.com:443"}}
	require.NoError(t, g.ValidateWithContext(t.Context()))
	require.True(t, g.AllowsOrigin("https://a.example.com"))
	require.False(t, g.AllowsOrigin("https://b.example.com"))
	require.False(t, g.AllowsOrigin(""))
	require.False(t, g.AllowsOrigin("null"))

	require.NoError(t, Gateway{AllowedOrigins: []string{"*"}}.ValidateWithContext(t.Context()))

	// デスクトップやモバイルのアプリの画面は、独自のスキームの Origin を送る。
	g = Gateway{AllowedOrigins: []string{"tauri://localhost", "app://obsidian.md"}}
	require.NoError(t, g.ValidateWithContext(t.Context()))
	require.True(t, g.AllowsOrigin("tauri://localhost"))
	require.True(t, g.AllowsOrigin("app://obsidian.md"))
	require.False(t, g.AllowsOrigin("app://other"))
	require.False(t, g.AllowsOrigin("http://localhost"))
	for _, invalid := range []string{"", "null", "localhost", "tauri://", "tauri://localhost/x"} {
		require.Error(
			t,
			Gateway{AllowedOrigins: []string{invalid}}.ValidateWithContext(t.Context()),
			invalid,
		)
	}
	require.Error(
		t,
		Gateway{
			AllowedOrigins: []string{"https://a.example.com/x"},
		}.ValidateWithContext(
			t.Context(),
		),
	)
}

func TestGateway_PublicURL(t *testing.T) {
	for publicURL, ok := range map[string]bool{
		"":                                true,
		"https://gateway.example.com":     true,
		"http://localhost:8081/":          true,
		"gateway.example.com":             false,
		"https://gateway.example.com/mcp": false,
		"https://u:p@gateway.example.com": false,
		"HTTPS://Gateway.Example.com:443": true,
		"http://[::1]:8081":               true,
		"https://:443":                    false,
		"http://:8080":                    false,
		"http://[fe80::1%25eth0]:8080":    false,
		"https://例え.テスト":                  false,
	} {
		err := Gateway{PublicURL: publicURL}.ValidateWithContext(t.Context())
		require.Equal(t, ok, err == nil, "%q: %v", publicURL, err)
	}
	for _, publicURL := range []string{
		"https://admin:s3cret@gateway.example.com", // userinfo
		"ftp://admin:s3cret@gateway.example.com",   // scheme
		"https://admin:s3cret@gateway:bad",         // 解析できない
		"https://admin:s3cret%40gateway.example.com",
		"https://gateway.example.com/?token=s3cret",
	} {
		err := Gateway{PublicURL: publicURL}.ValidateWithContext(t.Context())
		require.Error(t, err)
		require.NotContains(t, err.Error(), "s3cret")
	}
}

// URL に誤って書かれた資格情報を、検証エラーに出さない。
func TestURLValidationErrors_DoNotContainCredentials(t *testing.T) {
	for name, err := range map[string]error{
		"unparsable url": validateHTTPURL("https://admin:s3cret@host:bad"),
		"google service account over http": Server{
			Transport: MCPTransportHTTP, URL: "http://admin:s3cret@api.example.com",
			GoogleServiceAccount: &GoogleServiceAccount{},
		}.validateGoogleServiceAccount(nil),
	} {
		t.Run(name, func(t *testing.T) {
			require.Error(t, err)
			require.NotContains(t, err.Error(), "s3cret")
		})
	}
}
