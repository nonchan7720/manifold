package upgrade

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// upstreamTokenPrefix は、偽の認可サーバーが発行するアクセストークンの先頭。
const upstreamTokenPrefix = "upstream-access-"

// onePixelPNG は、画像の応答に使う 1x1 の PNG（base64）。
const onePixelPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

// fakeUpstream は、ゲートウェイの上流をまとめて演じるサーバー。認可サーバー、MCP バックエンド、
// OpenAPI バックエンド、A2A エージェント、LLM を 1 つの URL で提供し、届いた要求を記録する。
type fakeUpstream struct {
	url     string // ゲートウェイから見た URL
	local   string // テストから見た URL
	handler http.Handler

	mu       sync.Mutex
	issued   int
	received []string
}

func newFakeUpstream(t *testing.T) *fakeUpstream {
	t.Helper()
	return newFakeUpstreamAt(t, "127.0.0.1", "127.0.0.1")
}

// newFakeUpstreamAt は、listenHost で待ち受け、ゲートウェイには publicHost として見せる。
func newFakeUpstreamAt(t *testing.T, listenHost, publicHost string) *fakeUpstream {
	t.Helper()
	u := &fakeUpstream{}
	mux := http.NewServeMux()

	mux.HandleFunc("GET /.well-known/oauth-authorization-server", u.serveIssuerMetadata)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/protected", u.serveResourceMetadata)
	mux.HandleFunc("POST /register", u.serveRegister)
	mux.HandleFunc("GET /authorize", u.serveAuthorize)
	mux.HandleFunc("POST /token", u.serveToken)

	mux.HandleFunc("/open", serveBackendMCP)
	mux.HandleFunc("/protected", func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer "+upstreamTokenPrefix) {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(
				`Bearer resource_metadata="%s/.well-known/oauth-protected-resource/protected", scope="read"`,
				u.url,
			))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		serveBackendMCP(w, r)
	})

	// S3 の代わり。保存と起動時の確認（一覧）に、成功だけを返す。
	mux.HandleFunc("/bucket/", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /bucket", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		_, _ = io.WriteString(w, "<ListBucketResult></ListBucketResult>")
	})
	mux.HandleFunc("POST /text-guardrail", u.serveTextGuardrail)

	mux.HandleFunc("GET /agent/.well-known/agent-card.json", u.serveAgentCard)
	mux.HandleFunc("POST /agent/messages", serveAgentMessage)
	mux.HandleFunc("POST /gemini/", serveGemini)
	mux.HandleFunc("POST /azure/openai/v1/responses", serveAzure)

	mux.HandleFunc("GET /openapi.json", u.serveSpec)
	for path, body := range map[string]struct{ contentType, data string }{
		"/api/png":  {"image/png", mustDecodeBase64(onePixelPNG)},
		"/api/csv":  {"text/csv", "a,b\n1,2\n"},
		"/api/bin":  {"application/octet-stream", "\x00\x01\x02\xfe\xff"},
		"/api/pdf":  {"application/pdf", "%PDF-1.4\n%\xe2\xe3\xcf\xd3\n1 0 obj\n"},
		"/api/text": {"text/plain; charset=utf-8", "こんにちは"},
	} {
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", body.contentType)
			_, _ = io.WriteString(w, body.data)
		})
	}
	mux.HandleFunc("GET /api/error", func(w http.ResponseWriter, _ *http.Request) {
		respondJSON(w, http.StatusBadRequest, map[string]any{"error": "bad"})
	})
	mux.HandleFunc("GET /api/redirect", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/api/items/redirected", http.StatusFound)
	})
	mux.HandleFunc("GET /api/slow", func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(slowResponse)
		respondJSON(w, http.StatusOK, map[string]any{"slow": true})
	})
	mux.HandleFunc("GET /api/large", func(w http.ResponseWriter, _ *http.Request) {
		respondJSON(w, http.StatusOK, map[string]any{"data": strings.Repeat("x", 30<<20)})
	})
	mux.HandleFunc("DELETE /api/items/{id}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/api/", echoRequest)

	listener, err := net.Listen("tcp", net.JoinHostPort(listenHost, "0")) //nolint:noctx
	require.NoError(t, err)
	srv := &httptest.Server{Listener: listener, Config: &http.Server{Handler: mux}}
	srv.Start()
	t.Cleanup(srv.Close)
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	u.url = "http://" + net.JoinHostPort(publicHost, port)
	u.local = "http://" + net.JoinHostPort("127.0.0.1", port)
	u.handler = mux
	return u
}

// slowResponse は、/api/slow が応答するまでの時間。
const slowResponse = 7 * time.Second

func (u *fakeUpstream) next() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.issued++
	return u.issued
}

// record は、認可サーバーに届いた要求のうち、毎回変わる値を伏せたものを残す。
func (u *fakeUpstream) record(kind string, r *http.Request, params url.Values) {
	masked := maps.Clone(params)
	for _, k := range []string{"state", "code_challenge", "code", "code_verifier", "refresh_token"} {
		if masked.Has(k) {
			masked.Set(k, "***")
		}
	}
	// 資格情報はテスト用の固定値なので、そのまま残して比べる。
	clientID, clientSecret, _ := r.BasicAuth()
	u.mu.Lock()
	defer u.mu.Unlock()
	u.received = append(u.received, fmt.Sprintf(
		"%s auth=%q:%q %s", kind, clientID, clientSecret, masked.Encode(),
	))
}

// takeReceived は、前回の呼び出しから後に届いた要求を返す。
func (u *fakeUpstream) takeReceived() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	received := strings.Join(u.received, "\n")
	u.received = nil
	return received
}

func (u *fakeUpstream) serveIssuerMetadata(w http.ResponseWriter, _ *http.Request) {
	respondJSON(w, http.StatusOK, map[string]any{
		"issuer":                           u.url,
		"authorization_endpoint":           u.url + "/authorize",
		"token_endpoint":                   u.url + "/token",
		"registration_endpoint":            u.url + "/register",
		"response_types_supported":         []string{"code"},
		"grant_types_supported":            []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported": []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{
			"client_secret_basic",
			"client_secret_post",
		},
		"scopes_supported": []string{"read", "write", "admin"},
	})
}

func (u *fakeUpstream) serveResourceMetadata(w http.ResponseWriter, _ *http.Request) {
	respondJSON(w, http.StatusOK, map[string]any{
		"resource":              u.url + "/protected",
		"authorization_servers": []string{u.url},
		"scopes_supported":      []string{"read", "write"},
	})
}

func (u *fakeUpstream) serveRegister(w http.ResponseWriter, r *http.Request) {
	var metadata map[string]any
	if err := json.NewDecoder(r.Body).Decode(&metadata); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	metadata["client_id"] = "registered-client"
	metadata["client_secret"] = "registered-secret"
	respondJSON(w, http.StatusCreated, metadata)
}

func (u *fakeUpstream) serveAuthorize(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	u.record("authorize", r, query)
	answer := url.Values{
		"code":  {fmt.Sprintf("upstream-code-%d", u.next())},
		"state": {query.Get("state")},
	}
	http.Redirect(w, r, query.Get("redirect_uri")+"?"+answer.Encode(), http.StatusFound)
}

func (u *fakeUpstream) serveToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	u.record("token", r, r.PostForm)
	respondJSON(w, http.StatusOK, map[string]any{
		"access_token":  fmt.Sprintf("%s%d", upstreamTokenPrefix, u.next()),
		"refresh_token": fmt.Sprintf("upstream-refresh-%d", u.next()),
		"token_type":    "Bearer",
		"expires_in":    3600,
		"scope":         "read write",
	})
}

// serveBackendMCP は、最小の Streamable HTTP の MCP サーバー。SDK を使わず、ゲートウェイの SDK を
// 更新しても上流の応答が変わらないようにする。
func serveBackendMCP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req backendRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	answer := req.answer(r.Header)
	if answer == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	respondJSON(w, http.StatusOK, answer)
}

// backendRequest は、MCP バックエンドに届く JSON-RPC の要求。
type backendRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params map[string]any  `json:"params"`
}

// answer は要求への応答を返す。通知なら nil を返す。
func (req backendRequest) answer(header http.Header) map[string]any {
	if len(req.ID) == 0 {
		return nil
	}
	answer := map[string]any{"jsonrpc": "2.0", "id": req.ID}
	if result := backendResult(header, req.Method, req.Params); result != nil {
		answer["result"] = result
	} else {
		answer["error"] = map[string]any{"code": -32601, "message": "method not found"}
	}
	return answer
}

// stdioBackendEnv を設定してこのテストを起動すると、標準入出力の MCP サーバーになる。viper が設定
// ファイルのキーを小文字にするので、名前は小文字にしておく。
const stdioBackendEnv = "upgrade_stdio_backend"

// TestStdioBackend はテストではなく、stdio のバックエンドとしてゲートウェイから起動される。
func TestStdioBackend(t *testing.T) {
	if os.Getenv(stdioBackendEnv) == "" {
		t.Skip("started by the gateway as a stdio backend")
	}
	requests := json.NewDecoder(os.Stdin)
	responses := json.NewEncoder(os.Stdout)
	for {
		var req backendRequest
		if requests.Decode(&req) != nil {
			return
		}
		if answer := req.answer(nil); answer != nil {
			_ = responses.Encode(answer)
		}
	}
}

// backendResult は、MCP バックエンドの結果を返す。知らないメソッドなら nil を返す。
func backendResult(header http.Header, method string, params map[string]any) map[string]any {
	text := func(s string) []any { return []any{map[string]any{"type": "text", "text": s}} }
	switch method {
	case "initialize":
		return map[string]any{
			"protocolVersion": params["protocolVersion"],
			"capabilities": map[string]any{
				"tools":     map[string]any{},
				"resources": map[string]any{},
				"prompts":   map[string]any{},
			},
			"serverInfo": map[string]any{"name": "backend", "version": "1"},
		}
	case "ping":
		return map[string]any{}
	case "tools/list":
		return map[string]any{"tools": []any{
			map[string]any{
				"name": "whoami", "description": "returns the credentials it received",
				"inputSchema": map[string]any{
					"type":       "object",
					"properties": map[string]any{"x": map[string]any{"type": "string"}},
				},
			},
			map[string]any{"name": "image", "inputSchema": map[string]any{"type": "object"}},
		}}
	case "tools/call":
		if params["name"] == "image" {
			return map[string]any{"content": []any{
				map[string]any{"type": "image", "data": onePixelPNG, "mimeType": "image/png"},
			}}
		}
		arguments, _ := json.Marshal(params["arguments"])
		return map[string]any{
			"content": text(fmt.Sprintf(
				"authorization=%q x-api-key=%q arguments=%s",
				header.Get("Authorization"), header.Get("X-Api-Key"), arguments,
			)),
			"structuredContent": map[string]any{"n": 1},
		}
	case "resources/list":
		return map[string]any{"resources": []any{map[string]any{"uri": "mem://a", "name": "a"}}}
	case "resources/templates/list":
		return map[string]any{"resourceTemplates": []any{
			map[string]any{"uriTemplate": "mem://{id}", "name": "t"},
		}}
	case "resources/read":
		return map[string]any{
			"contents": []any{map[string]any{"uri": params["uri"], "text": "hello"}},
		}
	case "prompts/list":
		return map[string]any{"prompts": []any{map[string]any{"name": "p"}}}
	case "prompts/get":
		return map[string]any{"messages": []any{map[string]any{
			"role": "user", "content": map[string]any{"type": "text", "text": "hi"},
		}}}
	}
	return nil
}

// serveTextGuardrail は、csv の中身（1,2）を含むテキストだけを拒否するガードレール。
func (u *fakeUpstream) serveTextGuardrail(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	u.mu.Lock()
	u.received = append(u.received, "text-guardrail "+string(body))
	u.mu.Unlock()
	if strings.Contains(string(body), "1,2") {
		respondJSON(w, http.StatusOK, map[string]any{
			"action": "BLOCKED", "blocked_reason": "denied by the text guardrail",
		})
		return
	}
	respondJSON(w, http.StatusOK, map[string]any{"action": "NONE"})
}

// serveAgentCard は、スキルを 1 つ持つ A2A エージェント（v0.3）の Agent Card を返す。
func (u *fakeUpstream) serveAgentCard(w http.ResponseWriter, _ *http.Request) {
	respondJSON(w, http.StatusOK, map[string]any{
		"name": "agent", "description": "an A2A agent", "version": "1", "protocolVersion": "0.3.0",
		"url": u.url + "/agent/messages", "preferredTransport": "JSONRPC",
		"capabilities":      map[string]any{},
		"defaultInputModes": []string{"text/plain"}, "defaultOutputModes": []string{"text/plain"},
		"skills": []any{
			map[string]any{
				"id":          "translate",
				"name":        "Translate",
				"description": "translates a text",
				"tags":        []string{"t"},
			},
		},
	})
}

// serveAgentMessage は、届いたメッセージの内容と資格情報を答える A2A エージェント。
func serveAgentMessage(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Message struct {
				ContextID string `json:"contextId"`
				Parts     []any  `json:"parts"`
			} `json:"message"`
		} `json:"params"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	parts, _ := json.Marshal(req.Params.Message.Parts)
	respondJSON(
		w,
		http.StatusOK,
		map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{
			"kind": "message", "role": "agent", "messageId": "answer",
			"contextId": req.Params.Message.ContextID,
			"parts": []any{map[string]any{"kind": "text", "text": fmt.Sprintf(
				"method=%s authorization=%q parts=%s",
				req.Method,
				r.Header.Get("Authorization"),
				parts,
			)}},
		}},
	)
}

// transcript は、偽の LLM によるファイルの書き起こし。PDF には、serveTextGuardrail が拒否する
// 文字列があることにする。
func transcript(r *http.Request) string {
	body, _ := io.ReadAll(r.Body)
	if strings.Contains(string(body), "application/pdf") {
		return "1,2"
	}
	return "a harmless picture"
}

// serveGemini は、Gemini API の generateContent。
func serveGemini(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Goog-Api-Key") != "gemini-key" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	respondJSON(w, http.StatusOK, map[string]any{"candidates": []any{map[string]any{
		"finishReason": "STOP",
		"content": map[string]any{
			"role": "model", "parts": []any{map[string]any{"text": transcript(r)}},
		},
	}}})
}

// serveAzure は、Azure OpenAI の Responses API。
func serveAzure(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Api-Key") != "azure-key" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	respondJSON(w, http.StatusOK, map[string]any{"status": "completed", "output": []any{
		map[string]any{"type": "message", "content": []any{
			map[string]any{"type": "output_text", "text": transcript(r)},
		}},
	}})
}

// echoRequest は、届いた要求の内容をそのまま JSON で返す。
func echoRequest(w http.ResponseWriter, r *http.Request) {
	contentType := r.Header.Get("Content-Type")
	var body any
	if strings.HasPrefix(contentType, "multipart/") {
		// 境界の文字列と部品の順は毎回変わるので、部品に分けて並べ直す。
		contentType, _, _ = strings.Cut(contentType, ";")
		parts := []string{}
		if reader, err := r.MultipartReader(); err == nil {
			for {
				part, err := reader.NextPart()
				if err != nil {
					break
				}
				data, _ := io.ReadAll(part)
				parts = append(
					parts,
					fmt.Sprintf("%s %q %q", part.FormName(), part.FileName(), data),
				)
			}
		}
		slices.Sort(parts)
		body = parts
	} else {
		data, _ := io.ReadAll(r.Body)
		body = string(data)
	}
	respondJSON(w, http.StatusOK, map[string]any{
		"method": r.Method, "path": r.URL.EscapedPath(), "query": r.URL.RawQuery,
		"contentType": contentType, "body": body,
		"authorization": r.Header.Get("Authorization"),
		"apiKey":        r.Header.Get("X-Api-Key"), "tag": r.Header.Get("X-Tag"),
		"cookie": r.Header.Get("Cookie"),
	})
}

func (u *fakeUpstream) serveSpec(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, strings.ReplaceAll(backendSpec, "{{url}}", u.url))
}

func respondJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func mustDecodeBase64(s string) string {
	data, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return string(data)
}

// backendSpec は、引数の渡し方と応答の種類を一通り含む spec。
const backendSpec = `{
  "openapi": "3.0.3",
  "info": {"title": "backend", "version": "1"},
  "servers": [{"url": "{{url}}/api"}],
  "paths": {
    "/items/{id}": {
      "get": {"operationId": "getItem", "summary": "Get an item", "parameters": [
        {"name": "id", "in": "path", "required": true, "schema": {"type": "string"}},
        {"name": "q", "in": "query", "schema": {"type": "array", "items": {"type": "string"}}},
        {"name": "limit", "in": "query", "schema": {"type": "integer", "default": 10}},
        {"name": "X-Tag", "in": "header", "schema": {"type": "string"}}
      ], "responses": {"200": {"description": "ok", "content": {"application/json": {"schema": {
        "type": "object", "properties": {"path": {"type": "string"}}}}}}}},
      "delete": {"operationId": "deleteItem", "parameters": [
        {"name": "id", "in": "path", "required": true, "schema": {"type": "string"}}
      ], "responses": {"204": {"description": "deleted"}}}
    },
    "/items": {"post": {"operationId": "createItem", "requestBody": {"required": true, "content": {
      "application/json": {"schema": {"type": "object", "required": ["name"], "properties": {
        "name": {"type": "string"}, "n": {"type": "integer"},
        "nested": {"type": "object", "properties": {"a": {"type": "string"}}}}}}}},
      "responses": {"201": {"description": "created"}}}},
    "/form": {"post": {"operationId": "submitForm", "requestBody": {"content": {
      "application/x-www-form-urlencoded": {"schema": {"type": "object", "properties": {
        "a": {"type": "string"}, "b": {"type": "string"}}}}}}, "responses": {"200": {"description": "ok"}}}},
    "/upload": {"post": {"operationId": "uploadFile", "requestBody": {"content": {
      "multipart/form-data": {"schema": {"type": "object", "properties": {
        "file": {"type": "string", "format": "binary"}, "title": {"type": "string"}}}}}},
      "responses": {"200": {"description": "ok"}}}},
    "/png": {"get": {"operationId": "getPNG", "responses": {"200": {"description": "ok", "content": {
      "image/png": {"schema": {"type": "string", "format": "binary"}}}}}}},
    "/csv": {"get": {"operationId": "getCSV", "responses": {"200": {"description": "ok", "content": {
      "text/csv": {"schema": {"type": "string"}}}}}}},
    "/slow": {"get": {"operationId": "getSlow", "responses": {"200": {"description": "ok"}}}},
    "/bin": {"get": {"operationId": "getBinary", "responses": {"200": {"description": "ok", "content": {
      "application/octet-stream": {"schema": {"type": "string", "format": "binary"}}}}}}},
    "/pdf": {"get": {"operationId": "getPDF", "responses": {"200": {"description": "ok", "content": {
      "application/pdf": {"schema": {"type": "string", "format": "binary"}}}}}}},
    "/text": {"get": {"operationId": "getText", "responses": {"200": {"description": "ok"}}}},
    "/error": {"get": {"operationId": "getError", "responses": {
      "200": {"description": "ok"}, "400": {"description": "bad"}}}},
    "/redirect": {"get": {"operationId": "getRedirect", "responses": {"200": {"description": "ok"}}}},
    "/large": {"get": {"operationId": "getLarge", "responses": {"200": {"description": "ok"}}}}
  }
}`
