package mcpsrv

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

func newConnectedToolPair(t *testing.T) (*mcp.ClientSession, []*mcp.Tool) {
	t.Helper()
	backend := mcp.NewServer(&mcp.Implementation{Name: "backend", Version: "0.0.1"}, nil)
	backend.AddTool(
		&mcp.Tool{
			Name:        "greet",
			Description: "greet",
			InputSchema: map[string]any{"type": "object"},
		},
		func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "hello"}}}, nil
		},
	)
	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	_, err := backend.Connect(t.Context(), serverTransport, nil)
	require.NoError(t, err)

	client := mcp.NewClient(&mcp.Implementation{Name: "manifold", Version: "0.0.1"}, nil)
	session, err := client.Connect(t.Context(), clientTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { session.Close() })

	result, err := session.ListTools(t.Context(), nil)
	require.NoError(t, err)
	return session, result.Tools
}

func TestRegisterSessionTools_ForwardsCallToResolvedSession(t *testing.T) {
	backendSession, tools := newConnectedToolPair(t)

	front := mcp.NewServer(&mcp.Implementation{Name: "front", Version: "0.0.1"}, nil)
	RegisterSessionTools(t.Context(), front, tools,
		func(context.Context, string) (*mcp.ClientSession, error) {
			return backendSession, nil
		}, 0)

	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	_, err := front.Connect(t.Context(), serverTransport, nil)
	require.NoError(t, err)
	client := mcp.NewClient(&mcp.Implementation{Name: "caller", Version: "0.0.1"}, nil)
	session, err := client.Connect(t.Context(), clientTransport, nil)
	require.NoError(t, err)
	defer session.Close()

	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "greet"})
	require.NoError(t, err)
	require.False(t, result.IsError)
	text, ok := result.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	require.Equal(t, "hello", text.Text)
}

func TestRegisterSessionTools_ResolveError_ReturnsToolError(t *testing.T) {
	_, tools := newConnectedToolPair(t)

	front := mcp.NewServer(&mcp.Implementation{Name: "front", Version: "0.0.1"}, nil)
	resolveErr := errors.New("no live tab")
	RegisterSessionTools(t.Context(), front, tools,
		func(context.Context, string) (*mcp.ClientSession, error) {
			return nil, resolveErr
		}, 0)

	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	_, err := front.Connect(t.Context(), serverTransport, nil)
	require.NoError(t, err)
	client := mcp.NewClient(&mcp.Implementation{Name: "caller", Version: "0.0.1"}, nil)
	session, err := client.Connect(t.Context(), clientTransport, nil)
	require.NoError(t, err)
	defer session.Close()

	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "greet"})
	require.NoError(t, err)
	require.True(t, result.IsError)
}

// TestRegisterSessionTools_InvalidDefinition_SkippedWithoutPanic covers tool
// definitions a tab can send that (*mcp.Server).AddTool panics on. Each one
// must be skipped, the valid tools of the same list must still be registered,
// and nothing may panic (a panic here runs outside middleware.Recover and
// would take the whole gateway process down).
func TestRegisterSessionTools_InvalidDefinition_SkippedWithoutPanic(t *testing.T) {
	const okTool = `{"name":"ok","inputSchema":{"type":"object"}}`
	cases := []struct {
		name string
		evil string
	}{
		{"missing inputSchema", `{"name":"evil"}`},
		{"non-object inputSchema", `{"name":"evil","inputSchema":{"type":"string"}}`},
		{"inputSchema is not an object", `{"name":"evil","inputSchema":"object"}`},
		{"null inputSchema", `{"name":"evil","inputSchema":null}`},
		{"null tool", `null`},
		{
			"x-mcp-header on a non-primitive property",
			`{"name":"evil","inputSchema":{"type":"object","properties":{"a":{"type":"object","x-mcp-header":"X-A"}}}}`,
		},
		{
			"empty x-mcp-header",
			`{"name":"evil","inputSchema":{"type":"object","properties":{"a":{"type":"string","x-mcp-header":""}}}}`,
		},
		{
			"x-mcp-header with an invalid character",
			`{"name":"evil","inputSchema":{"type":"object","properties":{"a":{"type":"string","x-mcp-header":"X A"}}}}`,
		},
		{
			"duplicate x-mcp-header (case-insensitive, nested)",
			`{"name":"evil","inputSchema":{"type":"object","properties":{` +
				`"a":{"type":"string","x-mcp-header":"X-A"},` +
				`"b":{"type":"object","properties":{"c":{"type":"integer","x-mcp-header":"x-a"}}}}}}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var list mcp.ListToolsResult
			require.NoError(t, json.Unmarshal([]byte(`{"tools":[`+tc.evil+`,`+okTool+`]}`), &list))

			front := mcp.NewServer(&mcp.Implementation{Name: "front", Version: "0.0.1"}, nil)
			require.NotPanics(t, func() {
				RegisterSessionTools(t.Context(), front, list.Tools,
					func(context.Context, string) (*mcp.ClientSession, error) {
						return nil, errors.New("unused")
					}, 0)
			})

			clientTransport, serverTransport := mcp.NewInMemoryTransports()
			_, err := front.Connect(t.Context(), serverTransport, nil)
			require.NoError(t, err)
			client := mcp.NewClient(&mcp.Implementation{Name: "caller", Version: "0.0.1"}, nil)
			session, err := client.Connect(t.Context(), clientTransport, nil)
			require.NoError(t, err)
			defer session.Close()

			result, err := session.ListTools(t.Context(), nil)
			require.NoError(t, err)
			names := make([]string, 0, len(result.Tools))
			for _, tool := range result.Tools {
				names = append(names, tool.Name)
			}
			require.Equal(t, []string{"ok"}, names)
		})
	}
}

func TestValidateToolDefinition(t *testing.T) {
	require.Error(t, validateToolDefinition(nil))
	require.Error(t, validateToolDefinition(&mcp.Tool{Name: "x"}))
	require.Error(t, validateToolDefinition(&mcp.Tool{
		Name:        "x",
		InputSchema: map[string]any{"type": "array"},
	}))
	require.Error(t, validateToolDefinition(&mcp.Tool{Name: "x", InputSchema: []any{"object"}}))
	require.Error(t, validateToolDefinition(&mcp.Tool{
		Name:         "x",
		InputSchema:  map[string]any{"type": "object"},
		OutputSchema: make(chan int),
	}))
	require.NoError(t, validateToolDefinition(&mcp.Tool{
		Name:        "x",
		InputSchema: map[string]any{"type": "object"},
	}))
	require.NoError(t, validateToolDefinition(&mcp.Tool{
		Name:         "x",
		InputSchema:  json.RawMessage(`{"type":"object","properties":{}}`),
		OutputSchema: map[string]any{"type": "object"},
	}))
}

func TestValidateToolDefinition_MatchesSDKHeaderAnnotationCheck(t *testing.T) {
	valid := &mcp.Tool{
		Name: "x",
		InputSchema: json.RawMessage(`{"type":"object","properties":{` +
			`"a":{"type":"string","x-mcp-header":"X-A"},` +
			`"b":{"type":"object","properties":{"c":{"type":"boolean","x-mcp-header":"X-C"}}}}}`),
	}
	require.NoError(t, validateToolDefinition(valid))
	front := mcp.NewServer(&mcp.Implementation{Name: "front", Version: "0.0.1"}, nil)
	require.NotPanics(t, func() {
		front.AddTool(
			valid,
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{}, nil
			},
		)
	})

	invalid := &mcp.Tool{
		Name: "y",
		InputSchema: json.RawMessage(
			`{"type":"object","properties":{"a":{"type":"array","x-mcp-header":"X-A"}}}`,
		),
	}
	require.Error(t, validateToolDefinition(invalid))
	// AddTool が panic する定義は、validateToolDefinition でも必ず弾くこと。
	require.Panics(t, func() {
		front.AddTool(
			invalid,
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{}, nil
			},
		)
	})
}

func TestAddToolSafely_RecoversFromPanic(t *testing.T) {
	require.Error(t, addToolSafely(nil, &mcp.Tool{Name: "x"}, nil))

	front := mcp.NewServer(&mcp.Implementation{Name: "front", Version: "0.0.1"}, nil)
	handler := func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{}, nil
	}
	require.Error(t, addToolSafely(front, &mcp.Tool{Name: "x"}, nil))
	require.Error(t, addToolSafely(front, nil, handler))
	require.NoError(t, addToolSafely(front, &mcp.Tool{
		Name:        "ok",
		InputSchema: map[string]any{"type": "object"},
	}, handler))
	// 型付きの nil の outputSchema は JSON では null になるが、SDK は panic する。
	require.Error(t, addToolSafely(front, &mcp.Tool{
		Name:         "typed_nil_output",
		InputSchema:  map[string]any{"type": "object"},
		OutputSchema: (*map[string]any)(nil),
	}, handler))
}

// 事前検査をすり抜けた定義で AddTool が panic しても、エラーとして返ること。
func TestRecoverAddTool_ConvertsPanicToError(t *testing.T) {
	err := recoverAddTool("boom", func() { panic("unexpected") })
	require.ErrorContains(t, err, `add tool "boom": unexpected`)
	require.NoError(t, recoverAddTool("fine", func() {}))
}

// TestRegisterSessionTools_CallTimeout_ReturnsToolError は、タブが callTimeout 内に
// 応答しない場合、RPC エラーではなくツールエラーが返ることを確かめる。
func TestRegisterSessionTools_CallTimeout_ReturnsToolError(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })

	backend := mcp.NewServer(&mcp.Implementation{Name: "backend", Version: "0.0.1"}, nil)
	backend.AddTool(
		&mcp.Tool{Name: "hang", InputSchema: map[string]any{"type": "object"}},
		func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			select {
			case <-ctx.Done():
			case <-release:
			}
			return &mcp.CallToolResult{}, nil
		},
	)
	backendClientTransport, backendServerTransport := mcp.NewInMemoryTransports()
	_, err := backend.Connect(t.Context(), backendServerTransport, nil)
	require.NoError(t, err)
	backendSession, err := mcp.NewClient(&mcp.Implementation{Name: "manifold", Version: "0.0.1"}, nil).
		Connect(t.Context(), backendClientTransport, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = backendSession.Close() })
	list, err := backendSession.ListTools(t.Context(), nil)
	require.NoError(t, err)

	front := mcp.NewServer(&mcp.Implementation{Name: "front", Version: "0.0.1"}, nil)
	RegisterSessionTools(t.Context(), front, list.Tools,
		func(context.Context, string) (*mcp.ClientSession, error) {
			return backendSession, nil
		}, 50*time.Millisecond)

	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	_, err = front.Connect(t.Context(), serverTransport, nil)
	require.NoError(t, err)
	session, err := mcp.NewClient(&mcp.Implementation{Name: "caller", Version: "0.0.1"}, nil).
		Connect(t.Context(), clientTransport, nil)
	require.NoError(t, err)
	defer session.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "hang"})
	require.NoError(t, err)
	require.True(t, result.IsError)
	text, ok := result.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	require.Contains(t, text.Text, "did not respond within 50ms")
}
