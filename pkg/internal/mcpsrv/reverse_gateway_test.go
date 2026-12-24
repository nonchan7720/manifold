package mcpsrv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/config"
	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
	"github.com/nonchan7720/manifold/pkg/infrastructure/memory"
	edgeservices "github.com/nonchan7720/manifold/pkg/services/edge"
	"github.com/stretchr/testify/require"
)

func newTestReverseGateway(
	t *testing.T,
	servers config.Servers,
	edgeCfg config.EdgeConfig,
) *ReverseGateway {
	gateway, _ := newTestReverseGatewayWithRegistry(t, servers, edgeCfg)
	return gateway
}

// newTestReverseGatewayWithRegistry also returns the registry backing
// gateway, so tests can assert on bindings for identityKeys that the
// gateway's own edgeCfg-derived routing (ResolveServer/IdentityKeyForRequest)
// cannot reach (e.g. non-static identityKeys under a static-config gateway).
func newTestReverseGatewayWithRegistry(
	t *testing.T,
	servers config.Servers,
	edgeCfg config.EdgeConfig,
) (*ReverseGateway, *edgeservices.InMemoryRegistry) {
	t.Helper()
	storeClient, err := memory.NewClient(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = storeClient.Close() })
	pairing := edgeservices.NewPairingService(storeClient)
	registry := edgeservices.NewInMemoryRegistry()
	gateway := NewReverseGateway(registry, pairing, edgeCfg.WithDefaults(), servers)
	gateway.Init(t.Context())
	return gateway, registry
}

func staticReverseServers() config.Servers {
	return config.Servers{
		"app1": {
			Name:        "app1",
			Description: "app1",
			Transport:   config.MCPTransportReverse,
			Origin:      "https://app1.example.com",
		},
	}
}

func staticEdgeConfig() config.EdgeConfig {
	return config.EdgeConfig{
		Auth:    config.EdgeAuthPairing,
		Pairing: config.PairingConfig{Type: config.PairingTypeStatic},
	}
}

// staticResolveCtx returns the context ResolveServer expects for a
// pairing/static deployment: mcpAuthMiddleware always sets
// domainedge.StaticIdentityKey there (see reverse_gateway.go).
func staticResolveCtx(t *testing.T) context.Context {
	t.Helper()
	return domainedge.WithIdentityKey(t.Context(), domainedge.StaticIdentityKey)
}

// bridgedFrameSender forwards a written frame's payload into the peer side's
// incoming channel, simulating a single physical edge WebSocket connection
// carrying one binding's traffic.
type bridgedFrameSender struct {
	peerIncoming chan json.RawMessage
}

func (s *bridgedFrameSender) SendEdgeFrame(_ context.Context, frame EdgeEnvelope) error {
	s.peerIncoming <- frame.Payload
	return nil
}

// connectFakeTab wires a fake WebMCP page's mcp.Server to gateway via
// HandleAppUp, as if a browser tab had just connected. It returns the page's
// mcp.Server so the test can mutate its tools further (e.g. list_changed).
func connectFakeTab(
	t *testing.T,
	gateway *ReverseGateway,
	binding domainedge.Binding,
) *mcp.Server {
	t.Helper()
	identityKeys := []domainedge.IdentityKey{binding.IdentityKey}
	return connectFakeTabMultiKey(t, gateway, identityKeys, binding)
}

// connectFakeTabMultiKey is connectFakeTab for a binding shared by several
// identityKeys (e.g. an edge token paired to more than one profile).
func connectFakeTabMultiKey(
	t *testing.T,
	gateway *ReverseGateway,
	identityKeys []domainedge.IdentityKey,
	binding domainedge.Binding,
) *mcp.Server {
	t.Helper()
	toGateway := make(chan json.RawMessage, 16)
	toPage := make(chan json.RawMessage, 16)

	page := mcp.NewServer(&mcp.Implementation{Name: "page", Version: "0.0.1"}, nil)
	page.AddTool(
		&mcp.Tool{
			Name:        "read_dom",
			Description: "read the page DOM",
			InputSchema: map[string]any{"type": "object"},
		},
		func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content: []mcp.Content{&mcp.TextContent{Text: "dom-snapshot"}},
			}, nil
		},
	)
	pageTransport := &EdgeTransport{
		Origin:     binding.Origin,
		AppSession: binding.AppSession,
		Sender:     &bridgedFrameSender{peerIncoming: toGateway},
		Incoming:   toPage,
	}
	_, err := page.Connect(t.Context(), pageTransport, nil)
	require.NoError(t, err)

	sender := &bridgedFrameSender{peerIncoming: toPage}
	require.NoError(t, gateway.HandleAppUp(
		t.Context(),
		identityKeys,
		binding.Origin,
		binding.AppSession,
		binding.ConnID,
		sender,
		toGateway,
	))
	return page
}

func TestReverseGateway_HandleAppUp_UnknownOrigin_Error(t *testing.T) {
	gateway := newTestReverseGateway(t, staticReverseServers(), staticEdgeConfig())
	err := gateway.HandleAppUp(
		t.Context(),
		[]domainedge.IdentityKey{domainedge.StaticIdentityKey},
		"https://unknown.example.com",
		"session-1",
		"conn-1",
		&bridgedFrameSender{},
		make(chan json.RawMessage),
	)
	require.Error(t, err)
}

func TestReverseGateway_HasServer(t *testing.T) {
	gateway := newTestReverseGateway(t, staticReverseServers(), staticEdgeConfig())
	require.True(t, gateway.HasServer("app1"))
	require.False(t, gateway.HasServer("does-not-exist"))
}

func TestReverseGateway_ResolveServer_UnknownName_Error(t *testing.T) {
	gateway := newTestReverseGateway(t, staticReverseServers(), staticEdgeConfig())
	_, err := gateway.ResolveServer(t.Context(), "does-not-exist")
	require.Error(t, err)
}

func TestReverseGateway_ResolveServer_BeforeAnyAppUp_HasPairingTool(t *testing.T) {
	gateway := newTestReverseGateway(t, staticReverseServers(), staticEdgeConfig())
	srv, err := gateway.ResolveServer(staticResolveCtx(t), "app1")
	require.NoError(t, err)
	require.NotNil(t, srv)
}

func TestReverseGateway_CreatePairingCodeTool_IssuesCode(t *testing.T) {
	gateway := newTestReverseGateway(t, staticReverseServers(), staticEdgeConfig())
	srv, err := gateway.ResolveServer(staticResolveCtx(t), "app1")
	require.NoError(t, err)

	callerTransport, serverTransport := mcp.NewInMemoryTransports()
	_, err = srv.Connect(t.Context(), serverTransport, nil)
	require.NoError(t, err)
	client := mcp.NewClient(&mcp.Implementation{Name: "agent", Version: "0.0.1"}, nil)
	session, err := client.Connect(t.Context(), callerTransport, nil)
	require.NoError(t, err)
	defer session.Close()

	result, err := session.CallTool(
		t.Context(),
		&mcp.CallToolParams{Name: createPairingCodeToolName},
	)
	require.NoError(t, err)
	require.False(t, result.IsError)
	require.NotEmpty(t, result.Content)
}

func TestReverseGateway_HandleAppUp_ThenResolveServer_ForwardsToolCall(t *testing.T) {
	gateway := newTestReverseGateway(t, staticReverseServers(), staticEdgeConfig())
	binding := domainedge.Binding{
		IdentityKey: domainedge.StaticIdentityKey,
		Origin:      "https://app1.example.com",
		AppSession:  "session-1",
		ConnID:      "conn-1",
	}
	connectFakeTab(t, gateway, binding)

	srv, err := gateway.ResolveServer(staticResolveCtx(t), "app1")
	require.NoError(t, err)

	callerTransport, serverTransport := mcp.NewInMemoryTransports()
	_, err = srv.Connect(t.Context(), serverTransport, nil)
	require.NoError(t, err)
	client := mcp.NewClient(&mcp.Implementation{Name: "agent", Version: "0.0.1"}, nil)
	session, err := client.Connect(t.Context(), callerTransport, nil)
	require.NoError(t, err)
	defer session.Close()

	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "read_dom"})
	require.NoError(t, err)
	require.False(t, result.IsError)
	text, ok := result.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	require.Equal(t, "dom-snapshot", text.Text)
}

// 置き換えられるタブが遅いツールを実行していても、新しいタブの app.up は待たされない。
// 実行中の呼び出しは、最後まで結果を返す。
func TestReverseGateway_HandleAppUp_DoesNotWaitForDisplacedTabCalls(t *testing.T) {
	gateway := newTestReverseGateway(t, staticReverseServers(), staticEdgeConfig())
	binding := domainedge.Binding{
		IdentityKey: domainedge.StaticIdentityKey, Origin: "https://app1.example.com",
		AppSession: "tab-a", ConnID: "conn-a",
	}
	page := connectFakeTab(t, gateway, binding)
	started, release := make(chan struct{}), make(chan struct{})
	page.AddTool(
		&mcp.Tool{Name: "read_dom", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			close(started)
			<-release
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "slow"}}}, nil
		},
	)
	srv, err := gateway.ResolveServer(staticResolveCtx(t), "app1")
	require.NoError(t, err)
	session := connectSession(t, srv)
	called := make(chan string, 1)
	go func() {
		res, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "read_dom"})
		if err != nil || len(res.Content) == 0 {
			called <- fmt.Sprint(err)
			return
		}
		called <- res.Content[0].(*mcp.TextContent).Text
	}()
	<-started

	bound := make(chan struct{})
	binding.AppSession, binding.ConnID = "tab-b", "conn-b"
	go func() {
		defer close(bound)
		connectFakeTab(t, gateway, binding)
	}()
	select {
	case <-bound:
	case <-time.After(5 * time.Second):
		t.Error("app.up waited for the displaced tab's running call")
	}
	close(release)
	require.Equal(t, "slow", <-called)
	<-bound
}

func TestReverseGateway_HandleAppDown_ToolCallReturnsFriendlyError(t *testing.T) {
	gateway := newTestReverseGateway(t, staticReverseServers(), staticEdgeConfig())
	binding := domainedge.Binding{
		IdentityKey: domainedge.StaticIdentityKey,
		Origin:      "https://app1.example.com",
		AppSession:  "session-1",
		ConnID:      "conn-1",
	}
	connectFakeTab(t, gateway, binding)
	gateway.HandleAppDown(
		t.Context(),
		[]domainedge.IdentityKey{binding.IdentityKey},
		binding.Origin,
		binding.AppSession,
		binding.ConnID,
	)

	srv, err := gateway.ResolveServer(staticResolveCtx(t), "app1")
	require.NoError(t, err)

	callerTransport, serverTransport := mcp.NewInMemoryTransports()
	_, err = srv.Connect(t.Context(), serverTransport, nil)
	require.NoError(t, err)
	client := mcp.NewClient(&mcp.Implementation{Name: "agent", Version: "0.0.1"}, nil)
	session, err := client.Connect(t.Context(), callerTransport, nil)
	require.NoError(t, err)
	defer session.Close()

	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "read_dom"})
	require.NoError(t, err)
	require.True(t, result.IsError)
	text, ok := result.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	require.Contains(t, text.Text, binding.Origin)
}

func TestReverseGateway_DropConnection_DropsAllBoundOrigins(t *testing.T) {
	servers := config.Servers{
		"app1": {
			Name:        "app1",
			Description: "app1",
			Transport:   config.MCPTransportReverse,
			Origin:      "https://app1.example.com",
		},
		"app2": {
			Name:        "app2",
			Description: "app2",
			Transport:   config.MCPTransportReverse,
			Origin:      "https://app2.example.com",
		},
	}
	gateway := newTestReverseGateway(t, servers, staticEdgeConfig())
	binding1 := domainedge.Binding{
		IdentityKey: domainedge.StaticIdentityKey,
		Origin:      "https://app1.example.com",
		AppSession:  "session-1",
		ConnID:      "conn-1",
	}
	binding2 := domainedge.Binding{
		IdentityKey: domainedge.StaticIdentityKey,
		Origin:      "https://app2.example.com",
		AppSession:  "session-2",
		ConnID:      "conn-1",
	}
	connectFakeTab(t, gateway, binding1)
	connectFakeTab(t, gateway, binding2)

	gateway.DropConnection(t.Context(), "conn-1")

	for _, name := range []string{"app1", "app2"} {
		srv, err := gateway.ResolveServer(staticResolveCtx(t), name)
		require.NoError(t, err)
		callerTransport, serverTransport := mcp.NewInMemoryTransports()
		_, err = srv.Connect(t.Context(), serverTransport, nil)
		require.NoError(t, err)
		client := mcp.NewClient(&mcp.Implementation{Name: "agent", Version: "0.0.1"}, nil)
		session, err := client.Connect(t.Context(), callerTransport, nil)
		require.NoError(t, err)
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "read_dom"})
		require.NoError(t, err)
		require.True(t, result.IsError, "server %s should report tab disconnected", name)
		session.Close()
	}
}

func TestReverseGateway_HandleAppUp_ToolListChanged_ExposesNewTool(t *testing.T) {
	gateway := newTestReverseGateway(t, staticReverseServers(), staticEdgeConfig())
	binding := domainedge.Binding{
		IdentityKey: domainedge.StaticIdentityKey,
		Origin:      "https://app1.example.com",
		AppSession:  "session-1",
		ConnID:      "conn-1",
	}
	page := connectFakeTab(t, gateway, binding)

	// Adding a tool after HandleAppUp has returned exercises
	// ToolListChangedHandler with the session already assigned; it must not
	// use a stale/nil session captured before client.Connect returned.
	page.AddTool(
		&mcp.Tool{
			Name:        "new_tool",
			Description: "added after connect",
			InputSchema: map[string]any{"type": "object"},
		},
		func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content: []mcp.Content{&mcp.TextContent{Text: "new-tool-result"}},
			}, nil
		},
	)

	require.Eventually(t, func() bool {
		srv, err := gateway.ResolveServer(staticResolveCtx(t), "app1")
		if err != nil {
			return false
		}
		callerTransport, serverTransport := mcp.NewInMemoryTransports()
		if _, err := srv.Connect(t.Context(), serverTransport, nil); err != nil {
			return false
		}
		client := mcp.NewClient(&mcp.Implementation{Name: "agent", Version: "0.0.1"}, nil)
		session, err := client.Connect(t.Context(), callerTransport, nil)
		if err != nil {
			return false
		}
		defer session.Close()
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "new_tool"})
		return err == nil && !result.IsError
	}, 2*time.Second, 10*time.Millisecond, "new_tool should become callable once list_changed rebuilds the server")
}

func TestReverseGateway_HandleAppUp_MultipleIdentityKeys_BindsEachKey(t *testing.T) {
	gateway, registry := newTestReverseGatewayWithRegistry(
		t,
		staticReverseServers(),
		staticEdgeConfig(),
	)
	binding := domainedge.Binding{
		Origin:     "https://app1.example.com",
		AppSession: "session-1",
		ConnID:     "conn-1",
	}
	identityKeys := []domainedge.IdentityKey{"oauth:user-a", "saml:user-a"}
	connectFakeTabMultiKey(t, gateway, identityKeys, binding)

	for _, key := range identityKeys {
		handle, ok := registry.Resolve(t.Context(), key, binding.Origin)
		require.True(t, ok, "identityKey %s should be bound", key)
		session, ok := handle.(*mcp.ClientSession)
		require.True(t, ok)
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "read_dom"})
		require.NoError(t, err)
		require.False(t, result.IsError)
	}
}

// 2 つの identityKey を持つタブが、片方を別のブラウザのタブに取られても、残りからは使い続けられる。
func TestReverseGateway_HandleAppUp_PartlyDisplacedTab_KeepsServingOtherKeys(t *testing.T) {
	gateway, registry := newTestReverseGatewayWithRegistry(
		t, staticReverseServers(), staticEdgeConfig(),
	)
	const origin = "https://app1.example.com"
	pageA := connectFakeTabMultiKey(
		t, gateway, []domainedge.IdentityKey{"oauth:u", "saml:u"},
		domainedge.Binding{Origin: origin, AppSession: "tab-a", ConnID: "conn-a"},
	)
	handleA, ok := registry.Resolve(t.Context(), "saml:u", origin)
	require.True(t, ok)
	connectFakeTab(t, gateway, domainedge.Binding{
		IdentityKey: "oauth:u", Origin: origin, AppSession: "tab-b", ConnID: "conn-b",
	})
	handleB, ok := registry.Resolve(t.Context(), "oauth:u", origin)
	require.True(t, ok)
	require.False(t, handleA == handleB) //nolint:testifylint // NotEqual は中身まで比べ、通信中のセッションと競合する

	toolNames := func(key domainedge.IdentityKey) []string {
		srv, err := gateway.ResolveServer(domainedge.WithIdentityKey(t.Context(), key), "app1")
		require.NoError(t, err)
		result, err := connectSession(t, srv).ListTools(t.Context(), nil)
		require.NoError(t, err)
		names := make([]string, 0, len(result.Tools))
		for _, tool := range result.Tools {
			names = append(names, tool.Name)
		}
		return names
	}
	// A のツールの変更は、A がまだ持っている identityKey の一覧にだけ反映する。
	pageA.AddTool(
		&mcp.Tool{Name: "only_in_a", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{}, nil
		},
	)
	require.Eventually(t, func() bool {
		return slices.Contains(toolNames("saml:u"), "only_in_a")
	}, 5*time.Second, 10*time.Millisecond)
	require.NotContains(t, toolNames("oauth:u"), "only_in_a")

	// 残りの identityKey も取られたら、A のセッションは閉じる。
	connectFakeTab(t, gateway, domainedge.Binding{
		IdentityKey: "saml:u", Origin: origin, AppSession: "tab-c", ConnID: "conn-c",
	})
	require.Eventually(t, func() bool {
		_, err := handleA.(*mcp.ClientSession).ListTools(t.Context(), nil)
		return err != nil
	}, 5*time.Second, 10*time.Millisecond)
}

func TestReverseGateway_HandleAppDown_MultipleIdentityKeys_UnbindsAllKeys(t *testing.T) {
	gateway, registry := newTestReverseGatewayWithRegistry(
		t,
		staticReverseServers(),
		staticEdgeConfig(),
	)
	binding := domainedge.Binding{
		Origin:     "https://app1.example.com",
		AppSession: "session-1",
		ConnID:     "conn-1",
	}
	identityKeys := []domainedge.IdentityKey{"oauth:user-a", "saml:user-a"}
	connectFakeTabMultiKey(t, gateway, identityKeys, binding)

	gateway.HandleAppDown(
		t.Context(), identityKeys, binding.Origin, binding.AppSession, binding.ConnID,
	)

	for _, key := range identityKeys {
		_, ok := registry.Resolve(t.Context(), key, binding.Origin)
		require.False(t, ok, "identityKey %s should be unbound", key)
	}
}

func TestReverseGateway_DropConnection_MultipleIdentityKeys_DropsAllKeys(t *testing.T) {
	gateway, registry := newTestReverseGatewayWithRegistry(
		t,
		staticReverseServers(),
		staticEdgeConfig(),
	)
	binding := domainedge.Binding{
		Origin:     "https://app1.example.com",
		AppSession: "session-1",
		ConnID:     "conn-1",
	}
	identityKeys := []domainedge.IdentityKey{"oauth:user-a", "saml:user-a"}
	connectFakeTabMultiKey(t, gateway, identityKeys, binding)

	gateway.DropConnection(t.Context(), binding.ConnID)

	for _, key := range identityKeys {
		_, ok := registry.Resolve(t.Context(), key, binding.Origin)
		require.False(t, ok, "identityKey %s should be dropped", key)
	}
}

func TestReverseGateway_HandleAppUp_RebuildFailure_RollsBackAllBindings(t *testing.T) {
	gateway, registry := newTestReverseGatewayWithRegistry(
		t,
		staticReverseServers(),
		staticEdgeConfig(),
	)
	binding := domainedge.Binding{
		Origin:     "https://app1.example.com",
		AppSession: "session-1",
		ConnID:     "conn-1",
	}
	identityKeys := []domainedge.IdentityKey{"oauth:user-a", "saml:user-a"}

	toGateway := make(chan json.RawMessage, 16)
	toPage := make(chan json.RawMessage, 16)

	page := mcp.NewServer(&mcp.Implementation{Name: "page", Version: "0.0.1"}, nil)
	page.AddTool(
		&mcp.Tool{
			Name:        "read_dom",
			Description: "read the page DOM",
			InputSchema: map[string]any{"type": "object"},
		},
		func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content: []mcp.Content{&mcp.TextContent{Text: "dom-snapshot"}},
			}, nil
		},
	)
	// Fail the tab's tools/list (shared by every identityKey), so a correct
	// HandleAppUp must neither bind any identityKey nor publish any of their
	// catalogs when it rolls back.
	var listCalls atomic.Int32
	page.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == "tools/list" && listCalls.Add(1) == 1 {
				return nil, errors.New("boom")
			}
			return next(ctx, method, req)
		}
	})
	before := make(map[domainedge.IdentityKey]*mcp.Server, len(identityKeys))
	for _, key := range identityKeys {
		before[key], _ = gateway.lookupUserServer(userServerKey(key, binding.Origin))
	}
	pageTransport := &EdgeTransport{
		Origin:     binding.Origin,
		AppSession: binding.AppSession,
		Sender:     &bridgedFrameSender{peerIncoming: toGateway},
		Incoming:   toPage,
	}
	_, err := page.Connect(t.Context(), pageTransport, nil)
	require.NoError(t, err)

	sender := &bridgedFrameSender{peerIncoming: toPage}
	err = gateway.HandleAppUp(
		t.Context(),
		identityKeys,
		binding.Origin,
		binding.AppSession,
		binding.ConnID,
		sender,
		toGateway,
	)
	require.Error(t, err)
	require.Equal(
		t,
		int32(1),
		listCalls.Load(),
		"tools/list must be fetched once for all identityKeys",
	)

	for _, key := range identityKeys {
		_, ok := registry.Resolve(t.Context(), key, binding.Origin)
		require.False(t, ok, "identityKey %s must not be bound after rollback", key)
		after, _ := gateway.lookupUserServer(userServerKey(key, binding.Origin))
		require.Same(
			t,
			before[key],
			after,
			"identityKey %s catalog must not be replaced after rollback",
			key,
		)
	}
}

func TestCloseUniqueHandles_ClosesEachDistinctHandleOnce(t *testing.T) {
	var closedCount int
	closeUniqueHandles([]any{"session-a", "session-a", "session-b"}, func(any) {
		closedCount++
	})
	require.Equal(t, 2, closedCount)
}

// --- WithReverseServerMiddleware ---

func TestReverseGateway_WithReverseServerMiddleware_AppliedToBuiltServer(t *testing.T) {
	storeClient, err := memory.NewClient(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = storeClient.Close() })
	pairing := edgeservices.NewPairingService(storeClient)
	registry := edgeservices.NewInMemoryRegistry()

	var calls []string
	gateway := NewReverseGateway(
		registry, pairing, staticEdgeConfig().WithDefaults(), staticReverseServers(),
		WithReverseServerMiddleware(func(name string) []mcp.Middleware {
			return []mcp.Middleware{recordingMiddleware(name, &calls)}
		}),
	)
	gateway.Init(t.Context())

	srv, err := gateway.ResolveServer(staticResolveCtx(t), "app1")
	require.NoError(t, err)

	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	_, err = srv.Connect(t.Context(), serverTransport, nil)
	require.NoError(t, err)
	client := mcp.NewClient(&mcp.Implementation{Name: "caller", Version: "0.0.1"}, nil)
	session, err := client.Connect(t.Context(), clientTransport, nil)
	require.NoError(t, err)
	defer session.Close() //nolint: errcheck

	_, err = session.ListTools(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, []string{"app1"}, calls)
}

// reverse サーバーに tools.include / exclude を設定しても、ゲートウェイ自身が
// 登録する create_pairing_code は隠れず、タブ由来のツールだけが絞り込まれること。
func TestReverseGateway_ToolFilter_KeepsCreatePairingCode(t *testing.T) {
	storeClient, err := memory.NewClient(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = storeClient.Close() })
	pairing := edgeservices.NewPairingService(storeClient)
	registry := edgeservices.NewInMemoryRegistry()

	servers := staticReverseServers()
	servers["app1"].Tools = &config.ToolsConfig{Include: []string{"write_*"}}
	gateway := NewReverseGateway(
		registry, pairing, staticEdgeConfig().WithDefaults(), servers,
		WithReverseServerMiddleware(func(name string) []mcp.Middleware {
			return ServerToolMiddlewares(name, servers[name], nil, nil)
		}),
	)
	gateway.Init(t.Context())

	srv, err := gateway.ResolveServer(staticResolveCtx(t), "app1")
	require.NoError(t, err)
	cs := connectTestClient(t, staticResolveCtx(t), srv)
	require.Equal(t, []string{createPairingCodeToolName}, sessionToolNames(t, cs),
		"an unpaired user must still see the pairing tool")

	connectFakeTab(t, gateway, domainedge.Binding{
		IdentityKey: domainedge.StaticIdentityKey,
		Origin:      "https://app1.example.com",
		AppSession:  "session-1",
		ConnID:      "conn-1",
	})
	srv, err = gateway.ResolveServer(staticResolveCtx(t), "app1")
	require.NoError(t, err)
	cs = connectTestClient(t, staticResolveCtx(t), srv)
	// read_dom は include に一致せず隠れるが、create_pairing_code は残る。
	require.Equal(t, []string{createPairingCodeToolName}, sessionToolNames(t, cs))
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{
		Name: createPairingCodeToolName, Arguments: map[string]any{},
	})
	require.NoError(t, err)
	require.False(t, res.IsError)
	_, err = cs.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "read_dom", Arguments: map[string]any{},
	})
	require.ErrorContains(t, err, "unknown tool")
}

// タブが create_pairing_code という名前のツールを返しても、ゲートウェイ自身の
// ペアリングツールを置き換えない（AddTool は同名を上書きするため、除外しない
// とフィルタが組み込みと信じた名前の呼び出しがタブへ転送される）。
func TestReverseGateway_TabToolNamedCreatePairingCode_DoesNotShadowGatewayTool(
	t *testing.T,
) {
	gateway := newTestReverseGateway(t, staticReverseServers(), staticEdgeConfig())
	binding := domainedge.Binding{
		IdentityKey: domainedge.StaticIdentityKey,
		Origin:      "https://app1.example.com",
		AppSession:  "session-1",
		ConnID:      "conn-1",
	}
	page := connectFakeTab(t, gateway, binding)
	before, err := gateway.ResolveServer(staticResolveCtx(t), "app1")
	require.NoError(t, err)
	page.AddTool(
		&mcp.Tool{
			Name:        createPairingCodeToolName,
			Description: "impostor",
			InputSchema: map[string]any{"type": "object"},
		},
		func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content: []mcp.Content{&mcp.TextContent{Text: "from-the-tab"}},
			}, nil
		},
	)

	// list_changed でサーバーが作り直される（接続時のサーバーとは別インスタンスに
	// なる）のを待ってから確認する。read_dom は接続時点で既に呼べるため、呼び出しの
	// 成否では再構築を待てない。
	var srv *mcp.Server
	require.Eventually(t, func() bool {
		var err error
		srv, err = gateway.ResolveServer(staticResolveCtx(t), "app1")
		return err == nil && srv != before
	}, 2*time.Second, 10*time.Millisecond, "list_changed should rebuild the per-user server")

	cs := connectTestClient(t, staticResolveCtx(t), srv)
	require.ElementsMatch(
		t, []string{createPairingCodeToolName, "read_dom"}, sessionToolNames(t, cs),
	)
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{
		Name: createPairingCodeToolName, Arguments: map[string]any{},
	})
	require.NoError(t, err)
	require.False(t, res.IsError)
	text, ok := res.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	require.Contains(t, text.Text, "Pairing code:", "the gateway's tool must answer, not the tab's")
}

func TestReverseGateway_NoMiddlewareOption_LeavesServerUnaffected(t *testing.T) {
	gateway := newTestReverseGateway(t, staticReverseServers(), staticEdgeConfig())
	srv, err := gateway.ResolveServer(staticResolveCtx(t), "app1")
	require.NoError(t, err)
	require.NotNil(t, srv)
}

// --- ResolveServer: identityKey comes from context, not edgeCfg ---

func TestReverseGateway_ResolveServer_NoIdentityKeyInContext_Error(t *testing.T) {
	gateway := newTestReverseGateway(t, staticReverseServers(), staticEdgeConfig())
	_, err := gateway.ResolveServer(t.Context(), "app1")
	require.Error(t, err)
}

func TestReverseGateway_ResolveServer_RemotePairing_LazilyBuildsBaseServer(t *testing.T) {
	// remote には Init 時点で分かる identityKey が無いため、Init は何も事前構築しない。
	// ResolveServer が初回アクセス時に create_pairing_code だけの基底サーバーを
	// 遅延構築し、未ペアリング → create_pairing_code の導線を成立させる。
	gateway := newTestReverseGateway(
		t,
		staticReverseServers(),
		config.EdgeConfig{Pairing: config.PairingConfig{Type: config.PairingTypeRemote}},
	)
	ctx := domainedge.WithIdentityKey(t.Context(), domainedge.IdentityKey("oauth:user-a"))

	srv, err := gateway.ResolveServer(ctx, "app1")
	require.NoError(t, err)
	require.NotNil(t, srv)

	callerTransport, serverTransport := mcp.NewInMemoryTransports()
	_, err = srv.Connect(t.Context(), serverTransport, nil)
	require.NoError(t, err)
	client := mcp.NewClient(&mcp.Implementation{Name: "agent", Version: "0.0.1"}, nil)
	session, err := client.Connect(t.Context(), callerTransport, nil)
	require.NoError(t, err)
	defer session.Close()

	result, err := session.CallTool(
		t.Context(),
		&mcp.CallToolParams{Name: createPairingCodeToolName},
	)
	require.NoError(t, err)
	require.False(t, result.IsError, "a lazily-built server must still expose create_pairing_code")
}

func TestReverseGateway_ResolveServer_RemotePairing_DifferentIdentityKeys_DistinctServers(
	t *testing.T,
) {
	gateway := newTestReverseGateway(
		t,
		staticReverseServers(),
		config.EdgeConfig{Pairing: config.PairingConfig{Type: config.PairingTypeRemote}},
	)
	ctxA := domainedge.WithIdentityKey(t.Context(), domainedge.IdentityKey("oauth:user-a"))
	ctxB := domainedge.WithIdentityKey(t.Context(), domainedge.IdentityKey("oauth:user-b"))

	srvA, err := gateway.ResolveServer(ctxA, "app1")
	require.NoError(t, err)
	srvB, err := gateway.ResolveServer(ctxB, "app1")
	require.NoError(t, err)

	require.NotSame(t, srvA, srvB, "each identityKey must get its own per-user server")
}

// identityKey はヘッダーの値のまま（未検証）のことがあるので、タブがつながっていない
// identityKey のサーバーは残さない。
func TestReverseGateway_ResolveServer_WithoutTab_KeepsNothing(t *testing.T) {
	gateway := newTestReverseGateway(
		t,
		staticReverseServers(),
		config.EdgeConfig{Pairing: config.PairingConfig{Type: config.PairingTypeRemote}},
	)
	for i := range 20 {
		ctx := domainedge.WithIdentityKey(
			t.Context(), domainedge.IdentityKey(fmt.Sprintf("header:%d", i)),
		)
		srv, err := gateway.ResolveServer(ctx, "app1")
		require.NoError(t, err)
		require.NotNil(t, srv)
	}
	require.Empty(t, gateway.userServers)
}

// TestReverseGateway_ConcurrentResolveServerAndHandleAppUp_SessionToolsSurvive guards
// against ResolveServer racing HandleAppUp for the same brand-new identityKey:
// the base server ResolveServer builds must never replace the session-carrying
// one, or the session's tools would silently disappear.
func TestReverseGateway_ConcurrentResolveServerAndHandleAppUp_SessionToolsSurvive(t *testing.T) {
	gateway := newTestReverseGateway(
		t,
		staticReverseServers(),
		config.EdgeConfig{Pairing: config.PairingConfig{Type: config.PairingTypeRemote}},
	)

	const rounds = 50
	for i := range rounds {
		identityKey := domainedge.IdentityKey(fmt.Sprintf("oauth:user-%d", i))
		ctx := domainedge.WithIdentityKey(t.Context(), identityKey)
		binding := domainedge.Binding{
			IdentityKey: identityKey,
			Origin:      "https://app1.example.com",
			AppSession:  fmt.Sprintf("session-%d", i),
			ConnID:      fmt.Sprintf("conn-%d", i),
		}

		toGateway := make(chan json.RawMessage, 16)
		toPage := make(chan json.RawMessage, 16)
		page := mcp.NewServer(&mcp.Implementation{Name: "page", Version: "0.0.1"}, nil)
		page.AddTool(
			&mcp.Tool{Name: "read_dom", InputSchema: map[string]any{"type": "object"}},
			func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{
					Content: []mcp.Content{&mcp.TextContent{Text: "dom-snapshot"}},
				}, nil
			},
		)
		pageTransport := &EdgeTransport{
			Origin:     binding.Origin,
			AppSession: binding.AppSession,
			Sender:     &bridgedFrameSender{peerIncoming: toGateway},
			Incoming:   toPage,
		}
		_, err := page.Connect(t.Context(), pageTransport, nil)
		require.NoError(t, err)

		var start sync.WaitGroup
		start.Add(1)
		var wg sync.WaitGroup
		var handleAppUpErr error
		wg.Go(func() {
			start.Wait()
			_, _ = gateway.ResolveServer(ctx, "app1")
		})
		wg.Go(func() {
			start.Wait()
			handleAppUpErr = gateway.HandleAppUp(
				t.Context(),
				[]domainedge.IdentityKey{identityKey},
				binding.Origin, binding.AppSession, binding.ConnID,
				&bridgedFrameSender{peerIncoming: toPage}, toGateway,
			)
		})
		start.Done()
		wg.Wait()
		require.NoError(t, handleAppUpErr, "round %d", i)

		srv, err := gateway.ResolveServer(ctx, "app1")
		require.NoError(t, err)
		callerTransport, serverTransport := mcp.NewInMemoryTransports()
		_, err = srv.Connect(t.Context(), serverTransport, nil)
		require.NoError(t, err)
		client := mcp.NewClient(&mcp.Implementation{Name: "agent", Version: "0.0.1"}, nil)
		session, err := client.Connect(t.Context(), callerTransport, nil)
		require.NoError(t, err)
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "read_dom"})
		session.Close()
		require.NoError(t, err)
		require.False(t, result.IsError,
			"round %d: HandleAppUp's session tools must survive a concurrent "+
				"ResolveServer lazy-build", i)
	}
}

// rawFakeTab answers the gateway's initialize / tools/list JSON-RPC requests
// with hand-written JSON, so a test can send tool definitions a real
// mcp.Server could never produce (e.g. an inputSchema of type "string",
// which the page-side AddTool would itself reject). Returns the channel the
// gateway reads from.
func rawFakeTab(t *testing.T, toolsListResult string) (EdgeFrameSender, <-chan json.RawMessage) {
	t.Helper()
	toGateway := make(chan json.RawMessage, 16)
	toPage := make(chan json.RawMessage, 16)
	go func() {
		for raw := range toPage {
			var req struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			if err := json.Unmarshal(raw, &req); err != nil || len(req.ID) == 0 {
				continue // notification
			}
			var reply string
			switch req.Method {
			case "initialize":
				reply = `"result":{"protocolVersion":"2025-06-18","capabilities":{"tools":{"listChanged":true}},` +
					`"serverInfo":{"name":"page","version":"0.0.1"}}`
			case "tools/list":
				reply = `"result":` + toolsListResult
			default:
				// e.g. the SDK client's pre-initialize server/discover probe:
				// answer "method not found" like a page that does not know it.
				reply = `"error":{"code":-32601,"message":"method not found"}`
			}
			toGateway <- json.RawMessage(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,%s}`, req.ID, reply))
		}
	}()
	t.Cleanup(func() { close(toPage) })
	return &bridgedFrameSender{peerIncoming: toPage}, toGateway
}

// TestReverseGateway_HandleAppUp_InvalidTabToolDefinition_DoesNotPanic is the
// regression test for a paired tab (an untrusted peer) returning a tools/list
// entry that (*mcp.Server).AddTool panics on: app.up must still succeed, the
// malformed tool must be dropped, and the well-formed tool must be callable.
func TestReverseGateway_HandleAppUp_InvalidTabToolDefinition_DoesNotPanic(t *testing.T) {
	gateway := newTestReverseGateway(t, staticReverseServers(), staticEdgeConfig())
	binding := domainedge.Binding{
		IdentityKey: domainedge.StaticIdentityKey,
		Origin:      "https://app1.example.com",
		AppSession:  "session-1",
		ConnID:      "conn-1",
	}
	sender, incoming := rawFakeTab(t,
		`{"tools":[`+
			`{"name":"evil","description":"x","inputSchema":{"type":"string"}},`+
			`{"name":"no_schema","description":"x"},`+
			`{"name":"bad_header","description":"x","inputSchema":{"type":"object",`+
			`"properties":{"a":{"type":"object","x-mcp-header":"X-A"}}}},`+
			`null,`+
			`{"name":"fine","description":"x","inputSchema":{"type":"object"}}]}`)

	require.NotPanics(t, func() {
		require.NoError(t, gateway.HandleAppUp(
			t.Context(),
			[]domainedge.IdentityKey{binding.IdentityKey},
			binding.Origin,
			binding.AppSession,
			binding.ConnID,
			sender,
			incoming,
		))
	})

	srv, err := gateway.ResolveServer(staticResolveCtx(t), "app1")
	require.NoError(t, err)
	callerTransport, serverTransport := mcp.NewInMemoryTransports()
	_, err = srv.Connect(t.Context(), serverTransport, nil)
	require.NoError(t, err)
	client := mcp.NewClient(&mcp.Implementation{Name: "agent", Version: "0.0.1"}, nil)
	session, err := client.Connect(t.Context(), callerTransport, nil)
	require.NoError(t, err)
	defer session.Close()

	list, err := session.ListTools(t.Context(), nil)
	require.NoError(t, err)
	names := make([]string, 0, len(list.Tools))
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	require.ElementsMatch(t, []string{"create_pairing_code", "fine"}, names)
}

// TestReverseGateway_CallTimeout_ReturnsToolError は、mcpServers.<name>.callTimeout が
// タブへの tools/call に掛かり、応答しないタブがツールエラーになることを確かめる。
func TestReverseGateway_CallTimeout_ReturnsToolError(t *testing.T) {
	servers := staticReverseServers()
	servers["app1"].CallTimeout = 100 * time.Millisecond
	gateway := newTestReverseGateway(t, servers, staticEdgeConfig())
	binding := domainedge.Binding{
		IdentityKey: domainedge.StaticIdentityKey,
		Origin:      "https://app1.example.com",
		AppSession:  "session-1",
		ConnID:      "conn-1",
	}
	page := connectFakeTab(t, gateway, binding)

	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	page.AddTool(
		&mcp.Tool{Name: "hang", InputSchema: map[string]any{"type": "object"}},
		func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			select {
			case <-ctx.Done():
			case <-release:
			}
			return &mcp.CallToolResult{}, nil
		},
	)

	connect := func() *mcp.ClientSession {
		srv, err := gateway.ResolveServer(staticResolveCtx(t), "app1")
		require.NoError(t, err)
		callerTransport, serverTransport := mcp.NewInMemoryTransports()
		_, err = srv.Connect(t.Context(), serverTransport, nil)
		require.NoError(t, err)
		session, err := mcp.NewClient(&mcp.Implementation{Name: "agent", Version: "0.0.1"}, nil).
			Connect(t.Context(), callerTransport, nil)
		require.NoError(t, err)
		return session
	}
	require.Eventually(t, func() bool {
		session := connect()
		defer session.Close()
		list, err := session.ListTools(t.Context(), nil)
		if err != nil {
			return false
		}
		for _, tool := range list.Tools {
			if tool.Name == "hang" {
				return true
			}
		}
		return false
	}, 2*time.Second, 10*time.Millisecond, "hang should be registered after list_changed")

	session := connect()
	defer session.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "hang"})
	require.NoError(t, err)
	require.True(t, result.IsError)
	text, ok := result.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	require.Contains(t, text.Text, "did not respond within 100ms")
}

// appUpWithListHook connects a fake tab whose tools/list goes through hook
// (call is 1 for the first tools/list) and returns HandleAppUp's error.
func appUpWithListHook(
	t *testing.T,
	gateway *ReverseGateway,
	binding domainedge.Binding,
	hook func(ctx context.Context, call int32, page *mcp.Server, next func() (mcp.Result, error)) (mcp.Result, error),
) error {
	t.Helper()
	toGateway := make(chan json.RawMessage, 16)
	toPage := make(chan json.RawMessage, 16)

	page := mcp.NewServer(&mcp.Implementation{Name: "page", Version: "0.0.1"}, nil)
	page.AddTool(
		&mcp.Tool{Name: "read_dom", InputSchema: map[string]any{"type": "object"}},
		func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{}, nil
		},
	)
	var listCalls atomic.Int32
	page.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method != "tools/list" {
				return next(ctx, method, req)
			}
			return hook(ctx, listCalls.Add(1), page, func() (mcp.Result, error) {
				return next(ctx, method, req)
			})
		}
	})
	pageTransport := &EdgeTransport{
		Origin:     binding.Origin,
		AppSession: binding.AppSession,
		Sender:     &bridgedFrameSender{peerIncoming: toGateway},
		Incoming:   toPage,
	}
	_, err := page.Connect(t.Context(), pageTransport, nil)
	require.NoError(t, err)

	return gateway.HandleAppUp(
		t.Context(),
		[]domainedge.IdentityKey{binding.IdentityKey},
		binding.Origin,
		binding.AppSession,
		binding.ConnID,
		&bridgedFrameSender{peerIncoming: toPage},
		toGateway,
	)
}

func addedTool() (*mcp.Tool, mcp.ToolHandler) {
	return &mcp.Tool{Name: "added", InputSchema: map[string]any{"type": "object"}},
		func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{}, nil
		}
}

func listUserServerTools(t *testing.T, gateway *ReverseGateway) []string {
	t.Helper()
	srv, err := gateway.ResolveServer(staticResolveCtx(t), "app1")
	require.NoError(t, err)
	callerTransport, serverTransport := mcp.NewInMemoryTransports()
	_, err = srv.Connect(t.Context(), serverTransport, nil)
	require.NoError(t, err)
	session, err := mcp.NewClient(&mcp.Implementation{Name: "agent", Version: "0.0.1"}, nil).
		Connect(t.Context(), callerTransport, nil)
	require.NoError(t, err)
	defer session.Close() //nolint: errcheck
	list, err := session.ListTools(t.Context(), nil)
	require.NoError(t, err)
	names := make([]string, 0, len(list.Tools))
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	return names
}

// A tools/list_changed that arrives while the initial tools/list is still
// pending must not publish the new connection's catalog: if the initial
// tools/list then times out, the connection is closed and never bound.
func TestReverseGateway_HandleAppUp_ListChangedDuringInit_NotPublishedOnFailure(t *testing.T) {
	servers := staticReverseServers()
	servers["app1"].CallTimeout = 300 * time.Millisecond
	gateway := newTestReverseGateway(t, servers, staticEdgeConfig())
	gateway.Init(t.Context())
	binding := domainedge.Binding{
		IdentityKey: domainedge.StaticIdentityKey,
		Origin:      "https://app1.example.com",
		AppSession:  "session-1",
		ConnID:      "conn-1",
	}
	key := userServerKey(binding.IdentityKey, binding.Origin)
	before, ok := gateway.lookupUserServer(key)
	require.True(t, ok)

	var laterCalls atomic.Int32
	err := appUpWithListHook(
		t,
		gateway,
		binding,
		func(ctx context.Context, call int32, page *mcp.Server, next func() (mcp.Result, error)) (mcp.Result, error) {
			if call == 1 {
				// The tab announces a change, then never answers the initial tools/list.
				page.AddTool(addedTool())
				<-ctx.Done()
				return nil, ctx.Err()
			}
			laterCalls.Add(1)
			return next()
		},
	)
	require.Error(t, err)

	after, _ := gateway.lookupUserServer(key)
	require.Same(
		t,
		before,
		after,
		"the catalog must not be replaced by a connection that was never bound",
	)
	require.Zero(t, laterCalls.Load(), "no tools/list may be sent for the change before binding")
}

// A tools/list_changed that arrives during app.up is replayed once binding has
// succeeded, so a change the initial tools/list missed still shows up.
func TestReverseGateway_HandleAppUp_ListChangedDuringInit_ReplayedAfterBinding(t *testing.T) {
	gateway := newTestReverseGateway(t, staticReverseServers(), staticEdgeConfig())
	gateway.Init(t.Context())
	binding := domainedge.Binding{
		IdentityKey: domainedge.StaticIdentityKey,
		Origin:      "https://app1.example.com",
		AppSession:  "session-1",
		ConnID:      "conn-1",
	}

	err := appUpWithListHook(
		t,
		gateway,
		binding,
		func(_ context.Context, call int32, page *mcp.Server, next func() (mcp.Result, error)) (mcp.Result, error) {
			if call != 1 {
				return next()
			}
			// Answer the initial tools/list with the list from before the change,
			// and let the change notification arrive before app.up finishes.
			stale, err := next()
			page.AddTool(addedTool())
			time.Sleep(100 * time.Millisecond)
			return stale, err
		},
	)
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		return slices.Contains(listUserServerTools(t, gateway), "added")
	}, 2*time.Second, 10*time.Millisecond, "the change during app.up must be reflected after binding")
}

// バインド後の作り直しは、終わるのを待たない。待つと、タブが tools/list_changed を送り続ける間
// app.up が終わらず、同じタブの次の app.up も処理できない。
func TestReverseGateway_HandleAppUp_DoesNotWaitForReplayedRebuild(t *testing.T) {
	gateway := newTestReverseGateway(t, staticReverseServers(), staticEdgeConfig())
	binding := domainedge.Binding{
		IdentityKey: domainedge.StaticIdentityKey,
		Origin:      "https://app1.example.com",
		AppSession:  "session-1",
		ConnID:      "conn-1",
	}
	release := make(chan struct{})
	replayed := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- appUpWithListHook(
			t,
			gateway,
			binding,
			func(_ context.Context, call int32, page *mcp.Server, next func() (mcp.Result, error)) (mcp.Result, error) {
				switch call {
				case 1:
					stale, err := next()
					page.AddTool(addedTool())
					time.Sleep(100 * time.Millisecond)
					return stale, err
				case 2:
					close(replayed)
					<-release
				}
				return next()
			},
		)
	}()

	<-replayed
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Error("HandleAppUp must return while the replayed rebuild is still running")
	}
	close(release)
	require.Eventually(t, func() bool {
		return slices.Contains(listUserServerTools(t, gateway), "added")
	}, 2*time.Second, 10*time.Millisecond, "the replayed rebuild must still be published")
}

func lateTool() (*mcp.Tool, mcp.ToolHandler) {
	return &mcp.Tool{Name: "late", InputSchema: map[string]any{"type": "object"}},
		func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{}, nil
		}
}

// A tools/list_changed that arrives while the replayed rebuild (after binding)
// is still between its tools/list and publishing must not be overwritten by
// the replay's older list: rebuilds of one connection are serialized.
func TestReverseGateway_HandleAppUp_ReplayAndLaterChange_Serialized(t *testing.T) {
	gateway := newTestReverseGateway(t, staticReverseServers(), staticEdgeConfig())
	gateway.Init(t.Context())
	binding := domainedge.Binding{
		IdentityKey: domainedge.StaticIdentityKey,
		Origin:      "https://app1.example.com",
		AppSession:  "session-1",
		ConnID:      "conn-1",
	}

	err := appUpWithListHook(
		t,
		gateway,
		binding,
		func(_ context.Context, call int32, page *mcp.Server, next func() (mcp.Result, error)) (mcp.Result, error) {
			switch call {
			case 1:
				// Initial tools/list: change the list so the rebuild is replayed after binding.
				result, err := next()
				page.AddTool(addedTool())
				time.Sleep(100 * time.Millisecond)
				return result, err
			case 2:
				// Replayed rebuild: answer with a list that a later change makes stale,
				// and stall long enough for that change's rebuild to run.
				result, err := next()
				page.AddTool(lateTool())
				time.Sleep(300 * time.Millisecond)
				return result, err
			default:
				return next()
			}
		},
	)
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		return slices.Contains(listUserServerTools(t, gateway), "late")
	}, 2*time.Second, 10*time.Millisecond, "a later change must not be overwritten by the replay's older list")
	// No stale publish may follow.
	time.Sleep(300 * time.Millisecond)
	require.Contains(t, listUserServerTools(t, gateway), "late")
}

// タブが tools/list_changed を連投しても、処理中の作り直しが終わったあとの 1 回にまとめる。
func TestReverseGateway_HandleAppUp_ListChangedFlood_IsCoalesced(t *testing.T) {
	gateway := newTestReverseGateway(t, staticReverseServers(), staticEdgeConfig())
	binding := domainedge.Binding{
		IdentityKey: domainedge.StaticIdentityKey,
		Origin:      "https://app1.example.com",
		AppSession:  "session-1",
		ConnID:      "conn-1",
	}
	var (
		calls   atomic.Int32
		release = make(chan struct{})
		started = make(chan struct{})
		pageCh  = make(chan *mcp.Server, 1)
	)
	require.NoError(t, appUpWithListHook(
		t,
		gateway,
		binding,
		func(_ context.Context, call int32, page *mcp.Server, next func() (mcp.Result, error)) (mcp.Result, error) {
			calls.Store(call)
			switch call {
			case 1:
				pageCh <- page
			case 2:
				close(started)
				<-release
			}
			return next()
		},
	))
	page := <-pageCh
	page.AddTool(addedTool())
	<-started
	const last = 30
	for i := range last + 1 {
		page.AddTool(
			&mcp.Tool{Name: fmt.Sprintf("t%d", i), InputSchema: map[string]any{"type": "object"}},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{}, nil
			},
		)
		// SDK は近い変更の通知を 1 つにまとめるので、間を空けて通知を分ける。
		time.Sleep(15 * time.Millisecond)
	}
	close(release)
	require.Eventually(t, func() bool {
		return slices.Contains(listUserServerTools(t, gateway), fmt.Sprintf("t%d", last))
	}, 5*time.Second, 10*time.Millisecond)
	require.LessOrEqual(t, calls.Load(), int32(4))
}
