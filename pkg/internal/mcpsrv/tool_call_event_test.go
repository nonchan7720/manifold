package mcpsrv

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/domain/toolmetrics"
	"github.com/nonchan7720/manifold/pkg/internal/oastomcptool"
	"github.com/stretchr/testify/require"
)

// fakeToolCallEventRecorder は記録されたイベントをすべて集める。
type fakeToolCallEventRecorder struct {
	mu     sync.Mutex
	events []*toolmetrics.Event
}

func (r *fakeToolCallEventRecorder) Record(_ context.Context, e *toolmetrics.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

func (r *fakeToolCallEventRecorder) recorded() []*toolmetrics.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]*toolmetrics.Event(nil), r.events...)
}

// newToolCallEventTestServer は mws を受信ミドルウェアとして srv を公開し
// （pkg/cmd/server.go と同じく先頭が最も外側）、毎リクエストで headers を送る
// 接続済みセッションを返す。
func newToolCallEventTestServer(
	t *testing.T, srv *mcp.Server, headers http.Header, mws ...mcp.Middleware,
) *mcp.ClientSession {
	t.Helper()
	srv.AddReceivingMiddleware(mws...)
	httpSrv := httptest.NewServer(mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{Stateless: true},
	))
	t.Cleanup(httpSrv.Close)

	client := mcp.NewClient(&mcp.Implementation{Name: "agent", Version: "0.0.1"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint:   httpSrv.URL,
		HTTPClient: &http.Client{Transport: &headerRoundTripper{headers: headers}},
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func newToolCallEventBillingServer(t *testing.T) *mcp.Server {
	t.Helper()
	srv := newBillingServer(t)
	srv.AddTool(
		&mcp.Tool{Name: "void_invoice", InputSchema: map[string]any{"type": "object"}},
		func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				IsError: true,
				Content: []mcp.Content{&mcp.TextContent{Text: "upstream returned 409"}},
			}, nil
		},
	)
	return srv
}

func TestToolCallEventMiddleware_Success(t *testing.T) {
	rec := &fakeToolCallEventRecorder{}
	session := newToolCallEventTestServer(t, newToolCallEventBillingServer(t), identityHeaders(),
		NewToolCallEventMiddleware("billing-svc", "billing", "x-user-id", rec))

	_, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "create_invoice"})
	require.NoError(t, err)

	events := rec.recorded()
	require.Len(t, events, 1)
	e := events[0]
	id, err := uuid.Parse(e.GetMessageId())
	require.NoError(t, err)
	require.Equal(t, uuid.Version(7), id.Version())
	require.NotNil(t, e.GetTimestamp())
	require.NotNil(t, e.GetDuration())
	require.Equal(t, "billing-svc", e.Server)
	require.Equal(t, "billing", e.Service)
	require.Equal(t, "create_invoice", e.Tool)
	require.Equal(t, "user-042", e.User)
	require.Equal(t, toolmetrics.StatusSuccess, e.Status)
	require.Zero(t, e.ErrorCode)
	require.Empty(t, e.ErrorMessage)
}

func TestToolCallEventMiddleware_ToolError_RecordsResultText(t *testing.T) {
	rec := &fakeToolCallEventRecorder{}
	session := newToolCallEventTestServer(t, newToolCallEventBillingServer(t), http.Header{},
		NewToolCallEventMiddleware("billing-svc", "billing", "x-user-id", rec))

	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "void_invoice"})
	require.NoError(t, err)
	require.True(t, result.IsError)

	events := rec.recorded()
	require.Len(t, events, 1)
	require.Equal(t, toolmetrics.StatusToolError, events[0].Status)
	require.Equal(t, "upstream returned 409", events[0].ErrorMessage)
	require.Empty(t, events[0].User, "no user header was sent")
}

func TestToolCallEventMiddleware_AuthzDenied_RecordedAsError(t *testing.T) {
	rec := &fakeToolCallEventRecorder{}
	d := &fakeDecider{allowResult: false}
	session := newToolCallEventTestServer(t, newToolCallEventBillingServer(t), identityHeaders(),
		NewToolCallEventMiddleware("billing-svc", "billing", "x-user-id", rec),
		NewAuthzMiddleware("billing-svc", "billing", d, testAuthzHeaders(), nil),
	)

	_, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "delete_invoice"})
	require.Error(t, err)

	events := rec.recorded()
	require.Len(t, events, 1)
	require.Equal(t, "delete_invoice", events[0].Tool)
	require.Equal(t, toolmetrics.StatusError, events[0].Status)
	require.Equal(t, int32(jsonrpc.CodeInternalError), events[0].GetErrorCode())
	require.Equal(t, "tool not allowed by policy", events[0].ErrorMessage)
}

func TestToolCallEventMiddleware_IgnoresOtherMethods(t *testing.T) {
	rec := &fakeToolCallEventRecorder{}
	session := newToolCallEventTestServer(t, newToolCallEventBillingServer(t), http.Header{},
		NewToolCallEventMiddleware("billing-svc", "billing", "", rec))

	_, err := session.ListTools(t.Context(), nil)
	require.NoError(t, err)
	require.Empty(t, rec.recorded())
}

func TestSetToolCallEventStatus_NonJSONRPCError(t *testing.T) {
	e := &toolmetrics.Event{}
	setToolCallEventStatus(e, nil, errors.New("connection refused"))
	require.Equal(t, toolmetrics.StatusError, e.Status)
	require.Zero(t, e.ErrorCode)
	require.Equal(t, "connection refused", e.ErrorMessage)
}

func TestSetToolCallEventStatus_TruncatesLongMessage(t *testing.T) {
	e := &toolmetrics.Event{}
	setToolCallEventStatus(
		e,
		nil,
		errors.New(strings.Repeat("x", toolmetrics.MaxErrorMessageLength+10)),
	)
	require.Len(t, e.ErrorMessage, toolmetrics.MaxErrorMessageLength)
}

func TestTruncateUTF8_DoesNotSplitRune(t *testing.T) {
	// "あ" は 3 バイト。4 バイトで切ると 2 文字目の途中になるため 1 文字に丸める。
	require.Equal(t, "あ", truncateUTF8("ああ", 4))
	require.Equal(t, "ああ", truncateUTF8("ああ", 6))
	require.Equal(t, "ab", truncateUTF8("abc", 2))
}

// ヘッダーやエラー文は呼び出し元・上流が任意のバイト列を入れられる。不正な UTF-8 の
// ままだと protojson.Marshal が失敗し、送信が成功するまで再試行し続けて
// Recorder が止まる（バッファが埋まると全 tools/call が待たされる）。
func TestToolCallEventMiddleware_InvalidUTF8_EventStaysMarshalable(t *testing.T) {
	rec := &fakeToolCallEventRecorder{}
	handler := NewToolCallEventMiddleware("billing-svc", "billing", "x-user-id", rec)(
		func(context.Context, string, mcp.Request) (mcp.Result, error) {
			return nil, errors.New("upstream said \xff\xfe")
		},
	)
	req := &mcp.CallToolRequest{
		Params: &mcp.CallToolParamsRaw{Name: "create\xffinvoice"},
		Extra:  &mcp.RequestExtra{Header: http.Header{"X-User-Id": {"user\xc3"}}},
	}

	_, err := handler(t.Context(), authzMethodToolsCall, req)
	require.Error(t, err)

	events := rec.recorded()
	require.Len(t, events, 1)
	e := events[0]
	_, err = toolmetrics.Marshal(e)
	require.NoError(t, err)
	require.Equal(t, "create�invoice", e.GetTool())
	require.Equal(t, "user�", e.GetUser())
	require.Equal(t, "upstream said �", e.GetErrorMessage())
}

func TestSetToolCallEventStatus_InvalidUTF8ResultText(t *testing.T) {
	e := &toolmetrics.Event{}
	setToolCallEventStatus(e, &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: "bad \xff body"}},
	}, nil)
	require.Equal(t, toolmetrics.StatusToolError, e.Status)
	require.Equal(t, "bad � body", e.GetErrorMessage())
}

// ツール名やヘッダーは呼び出し元が任意の長さで送れる。キューのメッセージサイズ
// 上限を超えるイベントは恒久的に拒否され、再試行し続けて Recorder が止まるため、
// 切り詰めてから記録する。
func TestToolCallEventMiddleware_TruncatesLongFields(t *testing.T) {
	rec := &fakeToolCallEventRecorder{}
	long := strings.Repeat("x", 300*1024)
	handler := NewToolCallEventMiddleware(long, long, "x-user-id", rec)(
		func(context.Context, string, mcp.Request) (mcp.Result, error) {
			return &mcp.CallToolResult{}, nil
		},
	)
	req := &mcp.CallToolRequest{
		Params: &mcp.CallToolParamsRaw{Name: long},
		Extra:  &mcp.RequestExtra{Header: http.Header{"X-User-Id": {long}}},
	}

	_, err := handler(t.Context(), authzMethodToolsCall, req)
	require.NoError(t, err)

	events := rec.recorded()
	require.Len(t, events, 1)
	e := events[0]
	for _, v := range []string{e.GetServer(), e.GetService(), e.GetTool(), e.GetUser()} {
		require.Len(t, v, toolmetrics.MaxFieldLength)
	}
}

func TestToolCallEventMiddleware_UpstreamHTTPError_RecordsStatusOnly(t *testing.T) {
	srv := newBillingServer(t)
	srv.AddTool(
		&mcp.Tool{Name: "upstream_fail", InputSchema: map[string]any{"type": "object"}},
		func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return upstreamErrorResult(&oastomcptool.UpstreamHTTPError{
				StatusCode: http.StatusNotFound, Body: []byte("secret-body"),
				ContentType: "text/plain",
			}), nil
		},
	)
	rec := &fakeToolCallEventRecorder{}
	session := newToolCallEventTestServer(t, srv, http.Header{},
		NewToolCallEventMiddleware("billing-svc", "billing", "x-user-id", rec))

	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "upstream_fail"})
	require.NoError(t, err)
	require.True(t, result.IsError)

	events := rec.recorded()
	require.Len(t, events, 1)
	require.Equal(t, toolmetrics.StatusToolError, events[0].Status)
	require.Equal(t, "upstream returned HTTP 404 Not Found", events[0].ErrorMessage)
}

// A relaying gateway receives the result over JSON: there is no UpstreamHTTPError behind it,
// and _meta's status is a float64. The body must still stay out of the event.
func TestSetToolCallEventStatus_RelayedUpstreamHTTPError_RecordsStatusOnly(t *testing.T) {
	res := &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{
			&mcp.TextContent{Text: "HTTP 502 Bad Gateway"},
			&mcp.TextContent{Text: "secret-body"},
		},
		Meta: mcp.Meta{"manifold.httpStatus": float64(http.StatusBadGateway)},
	}
	var e toolmetrics.Event
	setToolCallEventStatus(&e, res, nil)
	require.Equal(t, toolmetrics.StatusToolError, e.Status)
	require.Equal(t, "upstream returned HTTP 502 Bad Gateway", e.ErrorMessage)
}

func TestSetToolCallEventStatus_ToolErrorWithoutHTTPStatus_RecordsText(t *testing.T) {
	for name, meta := range map[string]mcp.Meta{
		"no meta":       nil,
		"string status": {"manifold.httpStatus": "404"},
		"fraction":      {"manifold.httpStatus": 404.5},
		"out of range":  {"manifold.httpStatus": float64(42)},
	} {
		t.Run(name, func(t *testing.T) {
			res := &mcp.CallToolResult{
				IsError: true,
				Content: []mcp.Content{&mcp.TextContent{Text: "boom"}},
				Meta:    meta,
			}
			var e toolmetrics.Event
			setToolCallEventStatus(&e, res, nil)
			require.Equal(t, toolmetrics.StatusToolError, e.Status)
			require.Equal(t, "boom", e.ErrorMessage)
		})
	}
}
