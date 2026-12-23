package mcpsrv

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/stretchr/testify/require"
)

// newA2AClientWithTLSCard は、agent の Card を https で配るサーバーを url にしたクライアントを返す。
func newA2AClientWithTLSCard(
	t *testing.T, agent *stubA2AAgent, headers map[string]string,
) *A2ABackendClient {
	t.Helper()
	cards := httptest.NewTLSServer(http.HandlerFunc(agent.serveCard))
	t.Cleanup(cards.Close)
	c := NewA2ABackendClient("translator", &config.Server{
		Name:         "translator",
		Transport:    config.MCPTransportA2A,
		URL:          cards.URL,
		ExtraHeaders: headers,
	}, nil)
	c.cardHTTPClient = cards.Client()
	t.Cleanup(c.Close)
	return c
}

// url が https なら、Card が平文 http のエンドポイントを書いていても、資格情報は送らない。
func TestA2ABackendClient_CleartextEndpoint_DoesNotReceiveCredentials(t *testing.T) {
	headers := map[string]string{"Authorization": "Bearer secret", "X-Api-Key": "secret"}
	for _, legacy := range []bool{false, true} {
		agent := newStubA2AAgent(t, legacy)
		agent.result = a2a.NewMessage(a2a.MessageRoleAgent, a2a.NewTextPart("ok"))
		call := func(c *A2ABackendClient) http.Header {
			res, err := c.CallTool(
				t.Context(),
				stubSkillTranslate,
				[]byte(`{"sessionId":"s","message":"hi"}`),
			)
			require.NoError(t, err)
			require.False(t, res.IsError, resultText(t, res))
			agent.mu.Lock()
			defer agent.mu.Unlock()
			require.NotEmpty(t, agent.headers)
			return agent.headers[len(agent.headers)-1]
		}

		got := call(newA2AClientWithTLSCard(t, agent, headers))
		require.Empty(t, got.Get("Authorization"))
		require.Empty(t, got.Get("X-Api-Key"))

		// url も http なら、運用者が平文を選んでいるので送る。
		plain := NewA2ABackendClient("translator", &config.Server{
			Name: "translator", Transport: config.MCPTransportA2A, URL: agent.srv.URL,
			ExtraHeaders: headers,
		}, nil)
		t.Cleanup(plain.Close)
		require.Equal(t, "Bearer secret", call(plain).Get("Authorization"))
	}
}

func TestA2ABackendClient_PrefersHTTPSEndpoint(t *testing.T) {
	agent := newStubA2AAgent(t, false)
	card := agent.card()
	secure := *card.SupportedInterfaces[0]
	secure.URL = "https://agent.example.com/rpc"
	card.SupportedInterfaces = append(card.SupportedInterfaces, &secure)
	cards := httptest.NewTLSServer(http.HandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(card) },
	))
	t.Cleanup(cards.Close)
	c := NewA2ABackendClient("translator", &config.Server{
		Name: "translator", Transport: config.MCPTransportA2A, URL: cards.URL,
	}, nil)
	c.cardHTTPClient = cards.Client()
	t.Cleanup(c.Close)

	resolved, err := c.EnsureCard(t.Context())
	require.NoError(t, err)
	require.Equal(t, secure.URL, resolved.SupportedInterfaces[0].URL)
}
