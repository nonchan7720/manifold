package mcpsrv

import (
	"context"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/services/authz"
	"github.com/stretchr/testify/require"
)

// newSharedSessionBackend は、一覧の結果に TTL を付けるバックエンドへ接続済みの、stdio の
// MCPBackendClient を返す。stdio はセッションを全呼び出し元で共有し、SDK はセッションごとに
// 一覧の結果をキャッシュして同じポインタを返す。
func newSharedSessionBackend(t *testing.T) *MCPBackendClient {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "backend", Version: "0.0.1"}, &mcp.ServerOptions{
		SetCacheable: func(_ context.Context, _ mcp.Request, c *mcp.Cacheable) { c.TTLMs = 60_000 },
	})
	for _, name := range []string{"alice_only", "bob_only"} {
		srv.AddTool(
			&mcp.Tool{Name: name, InputSchema: map[string]any{"type": "object"}},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{}, nil
			},
		)
	}
	srv.AddResource(
		&mcp.Resource{URI: "memo:today", Name: "today"},
		func(_ context.Context, req *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{
				{URI: req.Params.URI, Text: "memo"},
			}}, nil
		},
	)
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	_, err := srv.Connect(t.Context(), serverTransport, nil)
	require.NoError(t, err)
	session, err := mcp.NewClient(&mcp.Implementation{Name: "manifold", Version: "0.0.1"}, nil).
		Connect(t.Context(), clientTransport, nil)
	require.NoError(t, err)
	bc := &MCPBackendClient{
		name:      "backend",
		cfg:       &config.Server{Transport: config.MCPTransportStdio},
		session:   session,
		connected: true,
	}
	t.Cleanup(bc.Close)
	return bc
}

// perUserDecider は、"<ユーザー名>_only" という名前のツールだけを許可する。
type perUserDecider struct{ fakeDecider }

func (*perUserDecider) AllowedTools(
	_ context.Context, p authz.Principal, tools []authz.ToolRef,
) ([]authz.ToolRef, error) {
	var allowed []authz.ToolRef
	for _, tool := range tools {
		if tool.Name == p.UserID+"_only" {
			allowed = append(allowed, tool)
		}
	}
	return allowed, nil
}

// 一覧の結果をセッションで共有するバックエンドでも、ある利用者への絞り込みが別の利用者の
// 一覧に影響しない。並行に呼んでも競合しない（-race で検出する）。
func TestAuthzMiddleware_ToolsList_SharedBackendSession_DoesNotMixUsers(t *testing.T) {
	bc := newSharedSessionBackend(t)
	handler := newBackendPassthroughMiddleware(bc)(nil)
	handler = NewAuthzMiddleware(
		"svc", "svc", &perUserDecider{}, testAuthzHeaders(), nil,
	)(handler)
	list := func(user string) (*mcp.ListToolsResult, error) {
		res, err := handler(t.Context(), authzMethodToolsList,
			&mcp.ServerRequest[*mcp.ListToolsParams]{
				Params: &mcp.ListToolsParams{},
				Extra: &mcp.RequestExtra{Header: map[string][]string{
					"X-User-Id": {user}, "X-User-Groups": {"team"},
				}},
			})
		if err != nil {
			return nil, err
		}
		return res.(*mcp.ListToolsResult), nil //nolint:forcetypeassert
	}

	// 先に順番に呼び、SDK のキャッシュに結果を載せておく。
	for _, user := range []string{"alice", "bob", "alice"} {
		res, err := list(user)
		require.NoError(t, err)
		require.Len(t, res.Tools, 1, user)
		require.Equal(t, user+"_only", res.Tools[0].Name)
	}

	var wg sync.WaitGroup
	for range 10 {
		for _, user := range []string{"alice", "bob"} {
			wg.Go(func() {
				res, err := list(user)
				if err != nil || len(res.Tools) != 1 || res.Tools[0].Name != user+"_only" {
					t.Errorf("user %s: unexpected result %+v, err %v", user, res, err)
				}
			})
		}
	}
	wg.Wait()
}

// バックエンドのクライアントが返す結果は、書き換えても次の呼び出しに影響しない。
func TestMCPBackendClient_SharedSession_ReturnsIndependentResults(t *testing.T) {
	bc := newSharedSessionBackend(t)
	for range 2 {
		tools, err := bc.ListTools(t.Context(), nil)
		require.NoError(t, err)
		require.Len(t, tools.Tools, 2)
		tools.Tools = nil

		resources, err := bc.ListResources(t.Context(), nil)
		require.NoError(t, err)
		require.Len(t, resources.Resources, 1)
		resources.Resources = nil

		read, err := bc.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "memo:today"})
		require.NoError(t, err)
		require.Len(t, read.Contents, 1)
		read.Contents = nil
	}
}
