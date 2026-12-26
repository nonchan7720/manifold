package mcpsrv

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/stretchr/testify/require"
)

// 設定した url のパスやクエリには API キーが入ることがある。接続の失敗は呼び出し元への応答・
// /mcp/list・監査ログに載るので、キーを残さない。
func TestMCPBackendClient_ConnectError_RedactsURL(t *testing.T) {
	t.Setenv("TEST", "true")
	hs := httptest.NewServer(http.NotFoundHandler())
	hs.Close()
	c := &MCPBackendClient{name: "backend", cfg: &config.Server{
		Transport: config.MCPTransportHTTP,
		URL:       hs.URL + "/s/PATHSECRET/mcp?custom=QUERYSECRET",
	}}
	t.Cleanup(c.Close)

	_, listErr := c.ListTools(t.Context(), nil)
	_, callErr := c.CallTool(t.Context(), "echo", nil)
	_, infoErr := c.ListToolInfos(t.Context())
	_, resErr := c.ListResources(t.Context(), nil)
	for _, err := range []error{listErr, callErr, infoErr, resErr} {
		require.ErrorContains(t, err, hs.URL)
		require.NotContains(t, err.Error(), "SECRET")
	}
}

func TestA2ABackendClient_ConnectError_RedactsURL(t *testing.T) {
	stub := newStubA2AAgent(t, false)
	// クエリは SDK も伏せるので、パスにも入れる。
	stub.rpcSuffix = "/SECRET?custom=SECRET"
	server := stubAgentServer(stub)
	c := NewA2ABackendClient("translator", server, nil)
	t.Cleanup(c.Close)
	_, err := c.EnsureCard(t.Context())
	require.NoError(t, err)
	stub.srv.Close()

	res, err := c.CallTool(t.Context(), stubSkillTranslate, callArgs(t, map[string]any{
		"sessionId": "s", "message": "m",
	}))
	require.NoError(t, err)
	require.True(t, res.IsError)
	require.ErrorContains(t, res.GetError(), stub.srv.URL)
	require.NotContains(t, res.GetError().Error(), "SECRET")

	server.URL += "?custom=SECRET"
	unreachable := NewA2ABackendClient("translator", server, nil)
	t.Cleanup(unreachable.Close)
	_, err = unreachable.EnsureCard(t.Context())
	require.ErrorContains(t, err, stub.srv.URL)
	require.NotContains(t, err.Error(), "SECRET")
}
