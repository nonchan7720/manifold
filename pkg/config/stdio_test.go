package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func newStdioServer(session *StdioSession) *Server {
	return &Server{
		Description: "stdio",
		Transport:   MCPTransportStdio,
		Command:     "browser-mcp",
		Session:     session,
	}
}

func newAgentsIdentities() map[string]*IdentityProfile {
	return map[string]*IdentityProfile{
		"agents": {Source: IdentitySourceHeader, Header: "X-Agent-Id"},
	}
}

func TestLoadInternal_StdioSession(t *testing.T) {
	cfg, err := loadFromYAML(t, `
gateway:
  stdio:
    maxProcesses: 50
identities:
  agents:
    source: header
    header: X-Agent-Id
mcpServers:
  browser:
    description: browser
    transport: stdio
    command: browser-mcp
    session:
      scope: agent
      identity: agents
      maxProcesses: 20
      idleTimeout: 5m
`)
	require.NoError(t, err)
	require.Equal(t, 50, cfg.Gateway.Stdio.MaxProcesses)
	srv := cfg.MCPServer["browser"]
	require.True(t, srv.IsAgentScopedStdio())
	require.Equal(t, "agents", srv.Session.Identity)
	require.Equal(t, 20, srv.Session.MaxProcesses)
	require.Equal(t, 5*time.Minute, srv.Session.IdleTimeoutOrDefault())
}

func TestStdioSession_Defaults(t *testing.T) {
	var unset *StdioSession
	require.Equal(t, StdioSessionScopeShared, unset.ScopeOrDefault())
	require.Equal(t, DefaultStdioIdleTimeout, unset.IdleTimeoutOrDefault())
	require.True(t, unset.NotifyRestartOrDefault())
	require.False(t, (&StdioSession{NotifyRestart: new(false)}).NotifyRestartOrDefault())
	require.False(t, newStdioServer(nil).IsAgentScopedStdio(),
		"stdio without session must keep the shared single process")
	require.False(t, newStdioServer(&StdioSession{}).IsAgentScopedStdio())
}

func TestConfig_ValidateWithContext_StdioSession(t *testing.T) {
	tests := []struct {
		name    string
		session *StdioSession
		server  *Server
		gateway StdioGatewayConfig
		wantErr string
	}{
		{
			name:    "agent scope with identity",
			session: &StdioSession{Scope: StdioSessionScopeAgent, Identity: "agents"},
		},
		{
			name: "agent scope with limits",
			session: &StdioSession{
				Scope: StdioSessionScopeAgent, Identity: "agents",
				MaxProcesses: 3, IdleTimeout: time.Minute,
			},
			gateway: StdioGatewayConfig{MaxProcesses: 10},
		},
		{
			name:    "shared scope explicitly",
			session: &StdioSession{Scope: StdioSessionScopeShared},
		},
		{
			name:    "unknown scope",
			session: &StdioSession{Scope: "user"},
			wantErr: "Scope: must be a valid value",
		},
		{
			name:    "agent scope requires identity",
			session: &StdioSession{Scope: StdioSessionScopeAgent},
			wantErr: "Identity: is required with scope: agent",
		},
		{
			name:    "identity must be defined",
			session: &StdioSession{Scope: StdioSessionScopeAgent, Identity: "missing"},
			wantErr: `identity "missing" is not defined in identities`,
		},
		{
			name:    "identity needs agent scope",
			session: &StdioSession{Identity: "agents"},
			wantErr: "identity is only supported with scope: agent",
		},
		{
			name:    "maxProcesses needs agent scope",
			session: &StdioSession{MaxProcesses: 3},
			wantErr: "maxProcesses is only supported with scope: agent",
		},
		{
			name: "notifyRestart needs agent scope",
			session: &StdioSession{
				Scope: StdioSessionScopeShared, NotifyRestart: new(false),
			},
			wantErr: "notifyRestart is only supported with scope: agent",
		},
		{
			name:    "idleTimeout needs agent scope",
			session: &StdioSession{Scope: StdioSessionScopeShared, IdleTimeout: time.Minute},
			wantErr: "idleTimeout is only supported with scope: agent",
		},
		{
			name: "negative maxProcesses",
			session: &StdioSession{
				Scope: StdioSessionScopeAgent, Identity: "agents", MaxProcesses: -1,
			},
			wantErr: "MaxProcesses: must be no less than 0",
		},
		{
			name: "negative idleTimeout",
			session: &StdioSession{
				Scope: StdioSessionScopeAgent, Identity: "agents", IdleTimeout: -time.Second,
			},
			wantErr: "IdleTimeout: must be no less than 0",
		},
		{
			name: "session is stdio only",
			server: &Server{
				Description: "http", Transport: MCPTransportHTTP, URL: "https://example.com/mcp",
				Session: &StdioSession{Scope: StdioSessionScopeShared},
			},
			wantErr: "Session: is only supported for the stdio transport",
		},
		{
			name:    "negative gateway maxProcesses",
			gateway: StdioGatewayConfig{MaxProcesses: -1},
			wantErr: "Stdio: (MaxProcesses: must be no less than 0",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := tt.server
			if srv == nil {
				srv = newStdioServer(tt.session)
			}
			cfg := newValidConfigWithServers(Servers{"browser": srv})
			cfg.Identities = newAgentsIdentities()
			cfg.Gateway.Stdio = tt.gateway
			err := cfg.ValidateWithContext(t.Context())
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestConfig_ValidateWithContext_StdioAdvertiseURL(t *testing.T) {
	tests := []struct {
		name    string
		url     string
		redis   bool
		wantErr string
	}{
		{name: "pod IP with redis", url: "http://10.0.0.1:8081", redis: true},
		{name: "https with redis", url: "https://manifold-0.manifold:8081", redis: true},
		{name: "unset needs nothing", url: ""},
		{
			name: "requires redis", url: "http://10.0.0.1:8081",
			wantErr: "advertiseURL: requires redis",
		},
		{
			name: "scheme", url: "tcp://10.0.0.1:8081", redis: true,
			wantErr: "must be an http:// or https:// URL",
		},
		{
			name: "path", url: "http://10.0.0.1:8081/mcp", redis: true,
			wantErr: "must not have userinfo, a path, a query or a fragment",
		},
		{
			name: "no host", url: "http://", redis: true,
			wantErr: "must have a host",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := newValidConfigWithServers(Servers{})
			cfg.Gateway.Stdio.AdvertiseURL = tt.url
			if tt.redis {
				cfg.SQLite = nil
				cfg.Redis = &RedisConfig{Addrs: []string{"localhost:6379"}}
			}
			err := cfg.ValidateWithContext(t.Context())
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}
