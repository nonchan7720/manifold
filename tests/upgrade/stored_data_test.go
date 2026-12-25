package upgrade

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/stretchr/testify/require"
)

const storedDataConfig = `
gateway:
  port: {{port}}
  encryptKey: ` + encryptKey + `
  shutdown: {drainDelay: 1ms}
  edge: {auth: pairing, pairing: {type: static}}
mcpServers:
  explicit:
    description: MCP backend with an explicit OAuth client
    transport: http
    url: {{upstream}}/protected
    oauth2:
      clientID: gateway-client
      clientSecret: gateway-secret
      authURL: {{upstream}}/authorize
      tokenURL: {{upstream}}/token
      scopes: [read, write]
  discovered:
    description: MCP backend whose authorization server is discovered
    transport: http
    url: {{upstream}}/protected
  tab:
    description: tools of a browser tab
    transport: reverse
    origin: http://localhost:5173
`

// TestStoredData は、片方のゲートウェイが保存したデータ（クライアントの登録、ログイン中のデータ、
// 認可コード、トークン、ペアリング）を、もう片方が読めることを確かめる。
func TestStoredData(t *testing.T) {
	t.Parallel()
	baseline, current := releases(t)
	for _, store := range []string{"sqlite", "redis"} {
		for _, tt := range []struct {
			name     string
			from, to release
			// mixed は、ローリングアップデート中のように、両方を同時に動かす。
			mixed bool
		}{
			{"restart", current, current, false},
			{"upgrade", baseline, current, false},
			{"rollback", current, baseline, false},
			{"mixed-old-to-new", baseline, current, true},
			{"mixed-new-to-old", current, baseline, true},
		} {
			// SQLite のファイルは、複数のプロセスで共有しない。
			if tt.mixed && store == "sqlite" {
				continue
			}
			t.Run(store+"/"+tt.name, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				config := strings.ReplaceAll(
					storedDataConfig,
					"{{upstream}}",
					newFakeUpstream(t).url,
				)
				if store == "redis" {
					config += fmt.Sprintf("redis: {addrs: [%q]}\n", miniredis.RunT(t).Addr())
				} else {
					config += "sqlite: {path: ./stored.db}\n"
				}

				from := startGateway(t, tt.from, dir, config)
				var to *gatewayProcess
				if tt.mixed {
					to = startGateway(t, tt.to, dir, config)
				}
				checks := []func(*gatewayProcess, func(string, string)){
					prepareLogins(t, from, "explicit"),
					prepareLogins(t, from, "discovered"),
					preparePairing(t, from),
				}
				if !tt.mixed {
					from.stop()
					to = startGateway(t, tt.to, dir, config)
				}
				for _, check := range checks {
					check(to, func(name, result string) {
						expectSame(t, "stored/"+store+"/"+tt.name+"/"+name, "ok", result)
					})
				}
			})
		}
	}
}

// prepareLogins は、from でログインの各段階のデータを作り、別のゲートウェイで続きができるかを確かめる
// 関数を返す。
func prepareLogins(
	t *testing.T, from *gatewayProcess, server string,
) func(to *gatewayProcess, report func(name, result string)) {
	t.Helper()
	completed := newOAuthLogin(server)
	require.Equal(t, "ok", completed.register(t, from))
	require.Equal(t, "ok", completed.start(t, from))
	require.Equal(t, "ok", completed.callback(t, from))
	require.Equal(t, "ok", completed.redeem(t, from))
	require.Equal(t, "ok", completed.call(t, from))

	started := newOAuthLogin(server)
	started.clientID = completed.clientID
	require.Equal(t, "ok", started.start(t, from))

	authorized := newOAuthLogin(server)
	authorized.clientID = completed.clientID
	require.Equal(t, "ok", authorized.start(t, from))
	require.Equal(t, "ok", authorized.callback(t, from))

	return func(to *gatewayProcess, report func(name, result string)) {
		// 自動検出の結果はプロセスのメモリにあるので、起動してから誰かがログインするまで、検出した
		// サーバーは呼べない。先に新しいログインを通しておく。
		again := newOAuthLogin(server)
		again.clientID = completed.clientID
		report(server+"/login-with-registered-client", firstFailure(
			again.start(t, to), again.callback(t, to), again.redeem(t, to), again.call(t, to),
		))
		report(server+"/access-token", completed.call(t, to))
		report(
			server+"/refresh-token",
			firstFailure(completed.refresh(t, to), completed.call(t, to)),
		)
		report(server+"/callback-of-started-login", started.callback(t, to))
		report(
			server+"/issued-code",
			firstFailure(authorized.redeem(t, to), authorized.call(t, to)),
		)
	}
}

// preparePairing は、from でブラウザ拡張をペアリングし、別のゲートウェイでも使えるかを確かめる関数を返す。
func preparePairing(
	t *testing.T, from *gatewayProcess,
) func(to *gatewayProcess, report func(name, result string)) {
	t.Helper()
	issued := callMCP(t, from, mcpCall{server: "tab", method: "tools/call", params: map[string]any{
		"name": "create_pairing_code", "arguments": map[string]any{},
	}})
	code := regexp.MustCompile(`Pairing code: (\d+)`).FindStringSubmatch(issued.body)
	require.NotNil(t, code, issued.body)
	paired := send(t, http.MethodPost, from.url+"/edge/pair",
		http.Header{"Content-Type": {"application/json"}}, fmt.Sprintf(`{"code":%q}`, code[1]))
	require.Equal(t, http.StatusOK, paired.status, paired.body)
	var body struct {
		Token string `json:"token"`
	}
	require.NoError(t, json.Unmarshal([]byte(paired.body), &body))
	require.Equal(t, "ok", connectExtension(t, from, body.Token))

	return func(to *gatewayProcess, report func(name, result string)) {
		report("edge/token", connectExtension(t, to, body.Token))
	}
}

// connectExtension は、ブラウザ拡張と同じように edge token で接続する。
func connectExtension(t *testing.T, g *gatewayProcess, token string) string {
	t.Helper()
	conn, _, err := websocket.Dial( //nolint:bodyclose // 接続に成功したら本文は無い
		t.Context(), strings.Replace(g.url, "http", "ws", 1)+"/edge/ws", nil,
	)
	require.NoError(t, err)
	defer conn.CloseNow() //nolint:errcheck
	require.NoError(t, wsjson.Write(t.Context(), conn, map[string]any{
		"v": 1, "type": "auth", "token": token,
	}))
	var frame struct {
		Type string `json:"type"`
	}
	if err := wsjson.Read(t.Context(), conn, &frame); err != nil {
		return fmt.Sprintf("closed with %d", websocket.CloseStatus(err))
	}
	if frame.Type != "ready" {
		return "received " + frame.Type
	}
	return "ok"
}

func firstFailure(results ...string) string {
	for _, result := range results {
		if result != "ok" {
			return result
		}
	}
	return "ok"
}

func okOrStatus(r reply, want int) string {
	if r.status == want {
		return "ok"
	}
	return fmt.Sprintf("status %d", r.status)
}

// oauthLogin は、MCP クライアントとしての 1 回のログイン。各段階を別のゲートウェイで行える。
type oauthLogin struct {
	server, clientID, verifier string
	callbackTarget, code       string
	accessToken, refreshToken  string
	// upstream は、ゲートウェイから見た認可サーバーの URL に、テストからは接続できないときに指定する。
	upstream *fakeUpstream
}

const clientRedirectURI = "http://127.0.0.1:7777/callback"

func newOAuthLogin(server string) *oauthLogin {
	verifier := fmt.Sprintf("%x", sha256.Sum256([]byte(time.Now().String())))
	return &oauthLogin{server: server, verifier: verifier}
}

func (l *oauthLogin) register(t *testing.T, g *gatewayProcess) string {
	t.Helper()
	answer := send(t, http.MethodPost, g.url+"/"+l.server+"/auth/clients",
		http.Header{"Content-Type": {"application/json"}},
		fmt.Sprintf(`{"client_name":"c","redirect_uris":[%q],"token_endpoint_auth_method":"none"}`,
			clientRedirectURI))
	var body struct {
		ClientID string `json:"client_id"`
	}
	_ = json.Unmarshal([]byte(answer.body), &body)
	l.clientID = body.ClientID
	return okOrStatus(answer, http.StatusCreated)
}

// start は、ログインを始めて上流で認可を受け、ゲートウェイのコールバックへ戻る直前まで進める。
func (l *oauthLogin) start(t *testing.T, g *gatewayProcess) string {
	t.Helper()
	challenge := sha256.Sum256([]byte(l.verifier))
	answer := send(t, http.MethodGet, g.url+"/"+l.server+"/auth/login?"+url.Values{
		"client_id": {l.clientID}, "redirect_uri": {clientRedirectURI}, "response_type": {"code"},
		"state": {"client-state"}, "code_challenge_method": {"S256"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"resource":       {g.url + "/mcp/" + l.server},
	}.Encode(), nil, "")
	if answer.status != http.StatusFound {
		return okOrStatus(answer, http.StatusFound)
	}
	location := answer.header.Get("Location")
	if l.upstream != nil {
		location = strings.Replace(location, l.upstream.url, l.upstream.local, 1)
	}
	authorized := send(t, http.MethodGet, location, nil, "")
	callback, err := url.Parse(authorized.header.Get("Location"))
	require.NoError(t, err)
	l.callbackTarget = callback.RequestURI()
	return okOrStatus(authorized, http.StatusFound)
}

func (l *oauthLogin) callback(t *testing.T, g *gatewayProcess) string {
	t.Helper()
	answer := send(t, http.MethodGet, g.url+l.callbackTarget, nil, "")
	if answer.status != http.StatusFound {
		return okOrStatus(answer, http.StatusFound)
	}
	redirect, err := url.Parse(answer.header.Get("Location"))
	require.NoError(t, err)
	if state := redirect.Query().Get("state"); state != "client-state" {
		return fmt.Sprintf("returned state %q", state)
	}
	l.code = redirect.Query().Get("code")
	return "ok"
}

func (l *oauthLogin) redeem(t *testing.T, g *gatewayProcess) string {
	t.Helper()
	return l.requestToken(t, g, url.Values{
		"grant_type": {"authorization_code"}, "code": {l.code}, "redirect_uri": {clientRedirectURI},
		"client_id": {l.clientID}, "code_verifier": {l.verifier},
	})
}

func (l *oauthLogin) refresh(t *testing.T, g *gatewayProcess) string {
	t.Helper()
	return l.requestToken(t, g, url.Values{
		"grant_type": {
			"refresh_token",
		},
		"refresh_token": {l.refreshToken},
		"client_id":     {l.clientID},
	})
}

func (l *oauthLogin) requestToken(t *testing.T, g *gatewayProcess, form url.Values) string {
	t.Helper()
	answer := send(t, http.MethodPost, g.url+"/"+l.server+"/auth/token",
		http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}, form.Encode())
	var body struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	if answer.status != http.StatusOK {
		return okOrStatus(answer, http.StatusOK)
	}
	if err := json.Unmarshal([]byte(answer.body), &body); err != nil {
		return "unreadable token response: " + err.Error()
	}
	if body.AccessToken == "" || body.RefreshToken == "" {
		return "token response without a token"
	}
	l.accessToken, l.refreshToken = body.AccessToken, body.RefreshToken
	return "ok"
}

// call は、手元のトークンでツールを呼び、上流に上流のトークンが届いたことを確かめる。
func (l *oauthLogin) call(t *testing.T, g *gatewayProcess) string {
	t.Helper()
	answer := callMCP(t, g, mcpCall{
		server: l.server, method: "tools/call", token: l.accessToken,
		params: map[string]any{"name": "whoami", "arguments": map[string]any{}},
	})
	if !strings.Contains(answer.body, upstreamTokenPrefix) {
		return fmt.Sprintf("status %d: %s", answer.status, strings.TrimSpace(answer.body))
	}
	return "ok"
}
