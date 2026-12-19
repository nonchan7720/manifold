package httphandler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/golang-jwt/jwt/v5"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/interfaces/http/middleware"
	"github.com/nonchan7720/manifold/pkg/internal/contexts"
	"github.com/nonchan7720/manifold/pkg/internal/mcpsrv"
	"github.com/nonchan7720/manifold/pkg/services/authz"
	"github.com/stretchr/testify/require"
)

// fakeToolCatalog is a ToolCataloger test double keyed by server name.
type fakeToolCatalog struct {
	infos map[string][]mcpsrv.ToolInfo
	errs  map[string]error
	// called records the server names ToolCatalog was invoked for.
	called []string
	// tokens は呼び出しごとの ctx の呼び出し元トークン（サーバー名がキー）。
	tokens map[string]string
}

func (f *fakeToolCatalog) ToolCatalog(ctx context.Context, name string) ([]mcpsrv.ToolInfo, error) {
	f.called = append(f.called, name)
	if f.tokens == nil {
		f.tokens = map[string]string{}
	}
	f.tokens[name] = contexts.FromRequestAuthHeader(ctx)
	if err, ok := f.errs[name]; ok {
		return nil, err
	}
	return f.infos[name], nil
}

// fakeCatalogDecider is an authz.Decider test double whose AllowCatalog
// result/error is configurable. Allow / AllowedTools are not exercised by
// MCPHandler and just return zero values.
type fakeCatalogDecider struct {
	allowCatalogResult bool
	allowCatalogErr    error
	calls              int
	lastPrincipal      authz.Principal
	lastScope          authz.CatalogScope
}

func (d *fakeCatalogDecider) Allow(
	context.Context, authz.Principal, authz.ToolRef,
) (bool, error) {
	return false, nil
}

func (d *fakeCatalogDecider) AllowedTools(
	context.Context, authz.Principal, []authz.ToolRef,
) ([]authz.ToolRef, error) {
	return nil, nil
}

func (d *fakeCatalogDecider) AllowCatalog(
	_ context.Context, p authz.Principal, scope authz.CatalogScope,
) (bool, error) {
	d.calls++
	d.lastPrincipal = p
	d.lastScope = scope
	return d.allowCatalogResult, d.allowCatalogErr
}

func testMCPListServers() config.Servers {
	return config.Servers{
		"petstore": {
			Name:        "petstore",
			Description: "Swagger Petstore sample API",
			Service:     &config.Service{Code: "pets", Name: "Pet Store"},
		},
		"reverse": {
			Name:        "reverse",
			Description: "browser app",
			Transport:   config.MCPTransportReverse,
			Origin:      "https://app.example.com",
		},
		"backend": {
			Name:        "backend",
			Description: "mcp backend",
			Transport:   config.MCPTransportHTTP,
			URL:         "http://backend.example.com/mcp",
		},
	}
}

// mcpListEntry decodes one /mcp/list entry, keeping Tools as json.RawMessage
// so tests can assert whether the "tools" key was present at all (nil) vs.
// present with an empty array — a distinction plain struct decoding loses.
type mcpListEntry struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Service     struct {
		Code string `json:"code"`
		Name string `json:"name"`
	} `json:"service"`
	Tools   json.RawMessage `json:"tools"`
	Dynamic bool            `json:"dynamic"`
	Error   string          `json:"error"`

	AuthRequired bool   `json:"authRequired"`
	ErrorDetails string `json:"errorDetails"`
}

func decodeMCPList(t *testing.T, rec *httptest.ResponseRecorder) []mcpListEntry {
	t.Helper()
	var body struct {
		MCP []mcpListEntry `json:"mcp"`
	}
	require.NoError(t, json.NewDecoder(rec.Body).Decode(&body))
	return body.MCP
}

func findMCPListEntry(t *testing.T, entries []mcpListEntry, name string) mcpListEntry {
	t.Helper()
	for _, e := range entries {
		if e.Name == name {
			return e
		}
	}
	t.Fatalf("no entry named %q", name)
	return mcpListEntry{}
}

func TestMCPList_WithoutToolsQuery_OmitsToolsField(t *testing.T) {
	h := NewMCPHandler(testMCPListServers(), &fakeToolCatalog{}, config.AuthzConfig{}, nil)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp/list", nil)
	rec := httptest.NewRecorder()

	h.MCPList(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	entries := decodeMCPList(t, rec)
	require.Len(t, entries, 3)
	for _, e := range entries {
		require.Nil(t, e.Tools)
		require.False(t, e.Dynamic)
	}
}

func TestMCPList_ReturnsServicePerServer(t *testing.T) {
	h := NewMCPHandler(testMCPListServers(), &fakeToolCatalog{}, config.AuthzConfig{}, nil)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp/list", nil)
	rec := httptest.NewRecorder()

	h.MCPList(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	entries := decodeMCPList(t, rec)
	petstore := findMCPListEntry(t, entries, "petstore")
	require.Equal(t, "pets", petstore.Service.Code)
	require.Equal(t, "Pet Store", petstore.Service.Name)
	// service 未設定のサーバーはサーバー名がそのままコード・表示名になる。
	backend := findMCPListEntry(t, entries, "backend")
	require.Equal(t, "backend", backend.Service.Code)
	require.Equal(t, "backend", backend.Service.Name)
}

func TestMCPList_ToolsQuery_AuthzDisabled_ReturnsToolsPerServer(t *testing.T) {
	catalog := &fakeToolCatalog{
		infos: map[string][]mcpsrv.ToolInfo{
			"petstore": {{
				Name:        "getpetbyid",
				Summary:     "Find pet by ID.",
				Description: "Returns a single pet.",
			}},
			"backend": {{Name: "ping", Description: "ping the backend"}},
		},
	}
	h := NewMCPHandler(testMCPListServers(), catalog, config.AuthzConfig{}, nil)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp/list?tools=true", nil)
	rec := httptest.NewRecorder()

	h.MCPList(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	entries := decodeMCPList(t, rec)

	petstore := findMCPListEntry(t, entries, "petstore")
	require.JSONEq(
		t,
		`[{"name":"getpetbyid","summary":"Find pet by ID.","description":"Returns a single pet."}]`,
		string(petstore.Tools),
	)
	require.False(t, petstore.Dynamic)
	require.Empty(t, petstore.Error)

	// A non-OpenAPI backend has no summary: the key is still present, as "".
	backend := findMCPListEntry(t, entries, "backend")
	require.JSONEq(
		t,
		`[{"name":"ping","summary":"","description":"ping the backend"}]`,
		string(backend.Tools),
	)
}

func TestMCPList_ToolsQuery_ReverseBackend_MarksDynamicWithoutTools(t *testing.T) {
	h := NewMCPHandler(testMCPListServers(), &fakeToolCatalog{}, config.AuthzConfig{}, nil)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp/list?tools=true", nil)
	rec := httptest.NewRecorder()

	h.MCPList(rec, req)

	entries := decodeMCPList(t, rec)
	reverse := findMCPListEntry(t, entries, "reverse")
	require.Nil(t, reverse.Tools)
	require.True(t, reverse.Dynamic)
}

func TestMCPList_ToolsQuery_CatalogError_ReturnsErrorAndOmitsTools_Status200(t *testing.T) {
	catalog := &fakeToolCatalog{
		errs: map[string]error{"backend": errors.New("connect: dial tcp: refused")},
	}
	h := NewMCPHandler(testMCPListServers(), catalog, config.AuthzConfig{}, nil)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp/list?tools=true", nil)
	rec := httptest.NewRecorder()

	h.MCPList(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	entries := decodeMCPList(t, rec)
	backend := findMCPListEntry(t, entries, "backend")
	require.Nil(t, backend.Tools)
	require.Contains(t, backend.Error, "connect: dial tcp: refused")
}

// --- authz enabled: catalog access delegated to the Decider ---

func testMCPListAuthzHeaders() config.AuthzHeaders {
	return config.AuthzHeaders{UserID: "x-user-id", UserGroups: "x-user-groups"}
}

func TestMCPList_ToolsQuery_AuthzEnabled_DeciderAllows_ReturnsTools(t *testing.T) {
	catalog := &fakeToolCatalog{
		infos: map[string][]mcpsrv.ToolInfo{
			"petstore": {{
				Name:        "getpetbyid",
				Summary:     "Find pet by ID.",
				Description: "Returns a single pet.",
			}},
		},
	}
	authzCfg := config.AuthzConfig{Enabled: true, Headers: testMCPListAuthzHeaders()}
	decider := &fakeCatalogDecider{allowCatalogResult: true}
	h := NewMCPHandler(testMCPListServers(), catalog, authzCfg, decider)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp/list?tools=true", nil)
	req.Header.Set("x-user-id", "user-1")
	req.Header.Set("x-user-groups", "team-platform")
	rec := httptest.NewRecorder()

	h.MCPList(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	entries := decodeMCPList(t, rec)
	petstore := findMCPListEntry(t, entries, "petstore")
	require.JSONEq(
		t,
		`[{"name":"getpetbyid","summary":"Find pet by ID.","description":"Returns a single pet."}]`,
		string(petstore.Tools),
	)
	require.Equal(t, 1, decider.calls)
}

func TestMCPList_ToolsQuery_AuthzEnabled_DeciderDenies_Returns403(t *testing.T) {
	authzCfg := config.AuthzConfig{Enabled: true, Headers: testMCPListAuthzHeaders()}
	decider := &fakeCatalogDecider{allowCatalogResult: false}
	h := NewMCPHandler(testMCPListServers(), &fakeToolCatalog{}, authzCfg, decider)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp/list?tools=true", nil)
	req.Header.Set("x-user-id", "user-1")
	req.Header.Set("x-user-groups", "team-billing")
	rec := httptest.NewRecorder()

	h.MCPList(rec, req)

	require.Equal(t, http.StatusForbidden, rec.Code)
	var body map[string]string
	require.NoError(t, json.NewDecoder(rec.Body).Decode(&body))
	require.Equal(t, "forbidden", body["error"])
	require.Equal(t, 1, decider.calls)
}

func TestMCPList_ToolsQuery_AuthzEnabled_DeciderErrors_Returns403(t *testing.T) {
	authzCfg := config.AuthzConfig{Enabled: true, Headers: testMCPListAuthzHeaders()}
	decider := &fakeCatalogDecider{allowCatalogErr: errors.New("opa: connection refused")}
	h := NewMCPHandler(testMCPListServers(), &fakeToolCatalog{}, authzCfg, decider)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp/list?tools=true", nil)
	req.Header.Set("x-user-id", "user-1")
	req.Header.Set("x-user-groups", "team-platform")
	rec := httptest.NewRecorder()

	h.MCPList(rec, req)

	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Equal(t, 1, decider.calls)
}

func TestMCPList_ToolsQuery_AuthzEnabled_MissingIdentityHeaders_Returns403WithoutCallingDecider(
	t *testing.T,
) {
	authzCfg := config.AuthzConfig{Enabled: true, Headers: testMCPListAuthzHeaders()}
	decider := &fakeCatalogDecider{allowCatalogResult: true}
	h := NewMCPHandler(testMCPListServers(), &fakeToolCatalog{}, authzCfg, decider)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp/list?tools=true", nil)
	rec := httptest.NewRecorder()

	h.MCPList(rec, req)

	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Zero(t, decider.calls)
}

func TestMCPList_WithoutToolsQuery_AuthzEnabled_NoIdentityRequired(t *testing.T) {
	authzCfg := config.AuthzConfig{Enabled: true, Headers: testMCPListAuthzHeaders()}
	decider := &fakeCatalogDecider{allowCatalogResult: false}
	h := NewMCPHandler(testMCPListServers(), &fakeToolCatalog{}, authzCfg, decider)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp/list", nil)
	rec := httptest.NewRecorder()

	h.MCPList(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	require.Zero(t, decider.calls)
}

// --- bypass ---

func authzCfgWithBypass() config.AuthzConfig {
	return config.AuthzConfig{
		Enabled: true,
		Headers: config.AuthzHeaders{
			UserID:     "x-user-id",
			UserGroups: "x-user-groups",
			Bypass:     "x-authz-bypass",
		},
	}
}

func TestMCPList_ToolsQuery_AuthzEnabled_BypassHeaderTrue_ReturnsToolsWithoutCallingDecider(
	t *testing.T,
) {
	catalog := &fakeToolCatalog{
		infos: map[string][]mcpsrv.ToolInfo{
			"petstore": {{
				Name:        "getpetbyid",
				Summary:     "Find pet by ID.",
				Description: "Returns a single pet.",
			}},
		},
	}
	decider := &fakeCatalogDecider{allowCatalogResult: false}
	h := NewMCPHandler(testMCPListServers(), catalog, authzCfgWithBypass(), decider)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp/list?tools=true", nil)
	req.Header.Set("x-authz-bypass", "true")
	rec := httptest.NewRecorder()

	h.MCPList(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	entries := decodeMCPList(t, rec)
	petstore := findMCPListEntry(t, entries, "petstore")
	require.JSONEq(
		t,
		`[{"name":"getpetbyid","summary":"Find pet by ID.","description":"Returns a single pet."}]`,
		string(petstore.Tools),
	)
	require.Zero(t, decider.calls)
}

// --- fromHeaders ---

func testMCPListAuthzCfgWithFromHeaders(
	fromHeaders map[string]config.AuthzInputHeaderField,
) config.AuthzConfig {
	return config.AuthzConfig{
		Enabled: true,
		Headers: testMCPListAuthzHeaders(),
		Input:   config.AuthzInput{FromHeaders: fromHeaders},
	}
}

func newMCPListIdentityRequest(t *testing.T) *http.Request {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp/list?tools=true", nil)
	req.Header.Set("x-user-id", "user-1")
	req.Header.Set("x-user-groups", "team-platform")
	return req
}

func TestMCPList_ToolsQuery_AuthzEnabled_FromHeadersMissing_Returns403WithoutCallingDecider(
	t *testing.T,
) {
	authzCfg := testMCPListAuthzCfgWithFromHeaders(map[string]config.AuthzInputHeaderField{
		"tenant": {Header: "x-tenant-id"},
	})
	decider := &fakeCatalogDecider{allowCatalogResult: true}
	h := NewMCPHandler(testMCPListServers(), &fakeToolCatalog{}, authzCfg, decider)
	rec := httptest.NewRecorder()

	h.MCPList(rec, newMCPListIdentityRequest(t))

	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Zero(t, decider.calls)
}

func TestMCPList_ToolsQuery_AuthzEnabled_OptionalFromHeadersMissing_ReachesDecider(
	t *testing.T,
) {
	required := false
	authzCfg := testMCPListAuthzCfgWithFromHeaders(map[string]config.AuthzInputHeaderField{
		"tenant": {Header: "x-tenant-id", Required: &required},
	})
	decider := &fakeCatalogDecider{allowCatalogResult: true}
	h := NewMCPHandler(testMCPListServers(), &fakeToolCatalog{}, authzCfg, decider)
	rec := httptest.NewRecorder()

	h.MCPList(rec, newMCPListIdentityRequest(t))

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, 1, decider.calls)
	require.NotContains(t, decider.lastPrincipal.Extra, "tenant")
}

func TestMCPList_ToolsQuery_AuthzEnabled_FromHeadersPresent_ForwardedToDecider(t *testing.T) {
	authzCfg := testMCPListAuthzCfgWithFromHeaders(map[string]config.AuthzInputHeaderField{
		"tenant": {Header: "x-tenant-id"},
	})
	decider := &fakeCatalogDecider{allowCatalogResult: true}
	h := NewMCPHandler(testMCPListServers(), &fakeToolCatalog{}, authzCfg, decider)
	req := newMCPListIdentityRequest(t)
	req.Header.Set("x-tenant-id", "acme")
	rec := httptest.NewRecorder()

	h.MCPList(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, map[string]any{"tenant": "acme"}, decider.lastPrincipal.Extra)
}

func TestMCPList_ToolsQuery_AuthzEnabled_BypassHeaderNotExactlyTrue_StillRequiresDeciderAllow(
	t *testing.T,
) {
	decider := &fakeCatalogDecider{allowCatalogResult: false}
	h := NewMCPHandler(testMCPListServers(), &fakeToolCatalog{}, authzCfgWithBypass(), decider)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp/list?tools=true", nil)
	req.Header.Set("x-user-id", "user-1")
	req.Header.Set("x-user-groups", "team-billing")
	req.Header.Set("x-authz-bypass", "True")
	rec := httptest.NewRecorder()

	h.MCPList(rec, req)

	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Equal(t, 1, decider.calls)
}

func TestMCPList_ToolsQuery_CallerAuthServers_AreNotQueriedAndMarkAuthRequired(t *testing.T) {
	servers := testMCPListServers()
	servers["fwd"] = &config.Server{
		Name: "fwd", Description: "forward", Transport: config.MCPTransportHTTP,
		URL: "http://fwd.example.com/mcp", ForwardCallerToken: true,
	}
	servers["oauth"] = &config.Server{
		Name: "oauth", Description: "oauth", Transport: config.MCPTransportHTTP,
		URL: "http://oauth.example.com/mcp", OAuth2: &config.OAuth2{ClientID: "id"},
	}
	servers["exchange"] = &config.Server{
		Name: "exchange", Description: "exchange", Transport: config.MCPTransportHTTP,
		URL: "http://exchange.example.com/mcp", TokenExchange: &config.TokenExchange{},
	}
	catalog := &fakeToolCatalog{}
	h := NewMCPHandler(servers, catalog, config.AuthzConfig{}, nil)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/mcp/list?tools=true", nil)
	rec := httptest.NewRecorder()

	h.MCPList(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	entries := decodeMCPList(t, rec)
	for _, name := range []string{"fwd", "oauth", "exchange"} {
		e := findMCPListEntry(t, entries, name)
		require.True(t, e.AuthRequired, name)
		require.Nil(t, e.Tools, name)
		// 旧クライアントが取得失敗と判断できるよう error を残し、内容は errorDetails で返す。
		require.Equal(t, "authentication required", e.Error, name)
		require.Contains(t, e.ErrorDetails, "/mcp/"+name, name)
		require.False(t, e.Dynamic, name)
		require.NotContains(t, catalog.called, name)
	}

	// A plain http backend is still queried and is not marked authRequired.
	backend := findMCPListEntry(t, entries, "backend")
	require.False(t, backend.AuthRequired)
	require.Empty(t, backend.ErrorDetails)
	require.NotNil(t, backend.Tools)
	require.Contains(t, catalog.called, "backend")

	// reverse stays dynamic.
	reverse := findMCPListEntry(t, entries, "reverse")
	require.True(t, reverse.Dynamic)
	require.False(t, reverse.AuthRequired)
}

// --- server 指定: 1 サーバーに絞り、そのサーバーに限り呼び出し元のトークンを使う ---

type fakeVerifier struct {
	err    error
	claims jwt.MapClaims
	got    []string
}

func (v *fakeVerifier) Verify(_ context.Context, token string) (jwt.MapClaims, error) {
	v.got = append(v.got, token)
	return v.claims, v.err
}

func testMCPListCallerAuthServers() config.Servers {
	servers := testMCPListServers()
	servers["fwd"] = &config.Server{
		Name: "fwd", Description: "forward", Transport: config.MCPTransportHTTP,
		URL: "http://fwd.example.com/mcp", ForwardCallerToken: true,
	}
	return servers
}

func getMCPList(
	t *testing.T, h *MCPHandler, target, bearer string,
) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	rec := httptest.NewRecorder()
	h.MCPList(rec, req)
	return rec
}

func TestMCPList_ServerQuery_ReturnsOnlyThatServer(t *testing.T) {
	catalog := &fakeToolCatalog{infos: map[string][]mcpsrv.ToolInfo{
		"petstore": {{Name: "getPet"}},
	}}
	h := NewMCPHandler(testMCPListServers(), catalog, config.AuthzConfig{}, nil)

	rec := getMCPList(t, h, "/mcp/list?tools=true&server=petstore", "")

	require.Equal(t, http.StatusOK, rec.Code)
	entries := decodeMCPList(t, rec)
	require.Len(t, entries, 1)
	require.Equal(t, "petstore", entries[0].Name)
	require.JSONEq(t, `[{"name":"getPet","summary":"","description":""}]`, string(entries[0].Tools))
	require.Equal(t, []string{"petstore"}, catalog.called)
}

func TestMCPList_ServerQuery_WithoutTools_ReturnsEntryWithoutTools(t *testing.T) {
	catalog := &fakeToolCatalog{}
	h := NewMCPHandler(testMCPListServers(), catalog, config.AuthzConfig{}, nil)

	rec := getMCPList(t, h, "/mcp/list?server=petstore", "tok")

	require.Equal(t, http.StatusOK, rec.Code)
	entries := decodeMCPList(t, rec)
	require.Len(t, entries, 1)
	require.Nil(t, entries[0].Tools)
	require.Empty(t, catalog.called)
}

func TestMCPList_ServerQuery_Unknown_Returns404(t *testing.T) {
	catalog := &fakeToolCatalog{}
	h := NewMCPHandler(testMCPListServers(), catalog, config.AuthzConfig{}, nil)

	rec := getMCPList(t, h, "/mcp/list?tools=true&server=nope", "")

	require.Equal(t, http.StatusNotFound, rec.Code)
	require.JSONEq(t, `{"error":"not found"}`, rec.Body.String())
	require.Empty(t, catalog.called)
}

func TestMCPList_ServerQuery_ForwardCallerToken_QueriesWithBearer(t *testing.T) {
	catalog := &fakeToolCatalog{infos: map[string][]mcpsrv.ToolInfo{"fwd": {{Name: "t"}}}}
	h := NewMCPHandler(testMCPListCallerAuthServers(), catalog, config.AuthzConfig{}, nil)

	rec := getMCPList(t, h, "/mcp/list?tools=true&server=fwd", "caller-token")

	require.Equal(t, http.StatusOK, rec.Code)
	e := decodeMCPList(t, rec)[0]
	require.False(t, e.AuthRequired)
	require.NotNil(t, e.Tools)
	require.Equal(t, "caller-token", catalog.tokens["fwd"])
}

func TestMCPList_ServerQuery_NoBearer_QueriesWithoutToken(t *testing.T) {
	catalog := &fakeToolCatalog{errs: map[string]error{"fwd": errors.New("upstream 401")}}
	h := NewMCPHandler(testMCPListCallerAuthServers(), catalog, config.AuthzConfig{}, nil)

	rec := getMCPList(t, h, "/mcp/list?tools=true&server=fwd", "")

	require.Equal(t, http.StatusOK, rec.Code)
	e := decodeMCPList(t, rec)[0]
	require.False(t, e.AuthRequired)
	require.Equal(t, "upstream 401", e.Error)
	require.Equal(t, []string{"fwd"}, catalog.called)
	require.Empty(t, catalog.tokens["fwd"])
}

func TestMCPList_ServerQuery_Verifier(t *testing.T) {
	tests := []struct {
		name       string
		verifier   *fakeVerifier
		bearer     string
		wantStatus int
		wantCalled bool
	}{
		{
			"verify fails",
			&fakeVerifier{err: errors.New("bad sig secret-detail")},
			"tok",
			401,
			false,
		},
		{"no token", &fakeVerifier{}, "", 401, false},
		{"verify ok", &fakeVerifier{claims: jwt.MapClaims{"sub": "u"}}, "tok", 200, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			catalog := &fakeToolCatalog{}
			h := NewMCPHandler(
				testMCPListCallerAuthServers(), catalog, config.AuthzConfig{}, nil,
				WithMCPTokenVerifiers(map[string]middleware.TokenVerifier{"fwd": tt.verifier}),
			)

			rec := getMCPList(t, h, "/mcp/list?tools=true&server=fwd", tt.bearer)

			require.Equal(t, tt.wantStatus, rec.Code)
			if tt.wantStatus == http.StatusUnauthorized {
				require.JSONEq(t, `{"error":"unauthorized"}`, rec.Body.String())
				require.Equal(
					t,
					`Bearer resource_metadata="http://example.com/.well-known/oauth-protected-resource/mcp/fwd"`,
					rec.Header().Get("WWW-Authenticate"),
				)
				require.NotContains(t, rec.Body.String(), "secret-detail")
				require.Empty(t, catalog.called)
				return
			}
			require.Equal(t, []string{"fwd"}, catalog.called)
			require.Equal(t, "tok", catalog.tokens["fwd"])
			require.Equal(t, []string{"tok"}, tt.verifier.got)
		})
	}
}

func TestMCPList_ServerQuery_VerifierOfOtherServer_IsNotUsed(t *testing.T) {
	catalog := &fakeToolCatalog{}
	v := &fakeVerifier{err: errors.New("must not be called")}
	h := NewMCPHandler(
		testMCPListCallerAuthServers(), catalog, config.AuthzConfig{}, nil,
		WithMCPTokenVerifiers(map[string]middleware.TokenVerifier{"fwd": v}),
	)

	rec := getMCPList(t, h, "/mcp/list?tools=true&server=backend", "tok")

	require.Equal(t, http.StatusOK, rec.Code)
	require.Empty(t, v.got)
	require.Equal(t, "tok", catalog.tokens["backend"])
}

func TestMCPList_AllServers_DoesNotForwardBearer(t *testing.T) {
	catalog := &fakeToolCatalog{}
	v := &fakeVerifier{}
	h := NewMCPHandler(
		testMCPListCallerAuthServers(), catalog, config.AuthzConfig{}, nil,
		WithMCPTokenVerifiers(map[string]middleware.TokenVerifier{"fwd": v}),
	)

	rec := getMCPList(t, h, "/mcp/list?tools=true", "leak-me")

	require.Equal(t, http.StatusOK, rec.Code)
	require.NotContains(t, catalog.called, "fwd")
	require.Empty(t, v.got)
	for name, tok := range catalog.tokens {
		require.Empty(t, tok, name)
	}
	e := findMCPListEntry(t, decodeMCPList(t, rec), "fwd")
	require.True(t, e.AuthRequired)
	require.Equal(t, "authentication required", e.Error)
	require.Contains(t, e.ErrorDetails, "server=fwd")
	require.NotContains(t, rec.Body.String(), "leak-me")
}

func TestMCPList_ServerQuery_AuthzDenied_Returns403BeforeAnything(t *testing.T) {
	authzCfg := config.AuthzConfig{Enabled: true, Headers: testMCPListAuthzHeaders()}
	decider := &fakeCatalogDecider{allowCatalogResult: false}
	catalog := &fakeToolCatalog{}
	h := NewMCPHandler(testMCPListServers(), catalog, authzCfg, decider)
	req := httptest.NewRequestWithContext(
		t.Context(), http.MethodGet, "/mcp/list?tools=true&server=nope", nil)
	req.Header.Set("Authorization", "Bearer tok")
	req.Header.Set("x-user-id", "user-1")
	req.Header.Set("x-user-groups", "team-platform")
	rec := httptest.NewRecorder()

	h.MCPList(rec, req)

	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Empty(t, catalog.called)
}

func getMCPListWithIdentity(t *testing.T, h *MCPHandler, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
	req.Header.Set("x-user-id", "user-1")
	req.Header.Set("x-user-groups", "team-platform")
	rec := httptest.NewRecorder()
	h.MCPList(rec, req)
	return rec
}

func TestMCPList_AuthzScope(t *testing.T) {
	authzCfg := config.AuthzConfig{Enabled: true, Headers: testMCPListAuthzHeaders()}
	tests := []struct {
		name      string
		target    string
		allow     bool
		wantCode  int
		wantScope authz.CatalogScope
	}{
		{
			"all servers has zero scope",
			"/mcp/list?tools=true",
			true,
			http.StatusOK,
			authz.CatalogScope{},
		},
		{
			"known server carries service code", "/mcp/list?tools=true&server=petstore", true,
			http.StatusOK, authz.CatalogScope{Server: "petstore", Service: "pets"},
		},
		{
			"server without service falls back to its name", "/mcp/list?tools=true&server=reverse",
			true, http.StatusOK, authz.CatalogScope{Server: "reverse", Service: "reverse"},
		},
		{
			"unknown server denied is 403", "/mcp/list?tools=true&server=nope", false,
			http.StatusForbidden, authz.CatalogScope{Server: "nope", Service: "nope"},
		},
		{
			"unknown server allowed is 404", "/mcp/list?tools=true&server=nope", true,
			http.StatusNotFound, authz.CatalogScope{Server: "nope", Service: "nope"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			decider := &fakeCatalogDecider{allowCatalogResult: tt.allow}
			h := NewMCPHandler(testMCPListServers(), &fakeToolCatalog{}, authzCfg, decider)

			rec := getMCPListWithIdentity(t, h, tt.target)

			require.Equal(t, tt.wantCode, rec.Code)
			require.Equal(t, 1, decider.calls)
			require.Equal(t, tt.wantScope, decider.lastScope)
		})
	}
}
