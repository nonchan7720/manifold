package mcpsrv

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"log/slog"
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

// https のエンドポイントが使えるなら、Card での並び順やプロトコルの新しさにかかわらず、平文の
// エンドポイントへは送らない。使えないときは平文へ送り、資格情報を付けないことを警告する。
func TestA2ABackendClient_PrefersHTTPSEndpoint(t *testing.T) {
	const warning = "no usable https:// endpoint"
	for name, tt := range map[string]struct {
		binding   a2a.TransportProtocol
		version   a2a.ProtocolVersion
		cleartext bool
	}{
		"same version":        {binding: a2a.TransportProtocolJSONRPC, version: a2a.Version},
		"older version":       {binding: a2a.TransportProtocolJSONRPC, version: "0.3"},
		"unsupported version": {a2a.TransportProtocolJSONRPC, "9.0", true},
		"unsupported binding": {a2a.TransportProtocolHTTPJSON, a2a.Version, true},
	} {
		t.Run(name, func(t *testing.T) {
			agent := newStubA2AAgent(t, false)
			agent.result = a2a.NewMessage(a2a.MessageRoleAgent, a2a.NewTextPart("ok"))
			card := agent.card()
			cards := httptest.NewUnstartedServer(http.HandlerFunc(
				func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(card) },
			))
			// 証明書のエラーは別のゴルーチンから標準のログに書かれ、下の logs と競合する。
			cards.Config.ErrorLog = log.New(io.Discard, "", 0)
			cards.StartTLS()
			t.Cleanup(cards.Close)
			card.SupportedInterfaces = append(card.SupportedInterfaces, &a2a.AgentInterface{
				URL: cards.URL + "/rpc", ProtocolBinding: tt.binding, ProtocolVersion: tt.version,
			})
			c := NewA2ABackendClient("translator", &config.Server{
				Name: "translator", Transport: config.MCPTransportA2A, URL: cards.URL,
				ExtraHeaders: map[string]string{"X-Api-Key": "secret"},
			}, nil)
			c.cardHTTPClient = cards.Client()
			t.Cleanup(c.Close)
			var logs bytes.Buffer
			original := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
			t.Cleanup(func() { slog.SetDefault(original) })

			res, err := c.CallTool(
				t.Context(), stubSkillTranslate, []byte(`{"sessionId":"s","message":"hi"}`),
			)
			agent.mu.Lock()
			defer agent.mu.Unlock()
			if tt.cleartext {
				require.NoError(t, err)
				require.False(t, res.IsError)
				require.Len(t, agent.headers, 1)
				require.Empty(t, agent.headers[0].Get("X-Api-Key"))
				require.Contains(t, logs.String(), warning)
				return
			}
			// テスト用の証明書は信頼されないので、https への送信は失敗する。
			require.True(t, err != nil || res.IsError)
			require.Empty(t, agent.headers)
			require.NotContains(t, logs.String(), warning)
		})
	}
}
