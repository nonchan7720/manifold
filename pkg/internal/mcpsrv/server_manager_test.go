package mcpsrv

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/infrastructure/storage"
	"github.com/nonchan7720/manifold/pkg/services/guardrail"
	"github.com/stretchr/testify/require"
)

// fakeMediaService は Enabled() を true にした状態での Do() 呼び出し内容を検証するためのテスト用スタブ。
type fakeMediaService struct {
	enabled bool
	doFunc  func(ctx context.Context, data []byte, contentType string) (string, string, error)
}

func (f *fakeMediaService) SaveContent(
	ctx context.Context,
	data []byte,
	contentType string,
) (string, string, error) {
	return f.doFunc(ctx, data, contentType)
}

func (f *fakeMediaService) AccessCheck(ctx context.Context) error { return nil }

func (f *fakeMediaService) Enabled() bool { return f.enabled }

func (f *fakeMediaService) DownloadContent(
	ctx context.Context,
	id string,
) (io.ReadCloser, string, error) {
	return nil, "", nil
}

func TestGenerateContent_BinaryImage_NoopUploader(t *testing.T) {
	raw := []byte("raw-image-bytes")

	// ImageContent.Data は JSON にするときに base64 になるので、生のバイト列を入れる。
	contents, err := generateContent(
		context.Background(),
		"image/png",
		raw,
		false, storage.NewNoopUploader(),
	)
	require.NoError(t, err)
	require.Len(t, contents, 1)

	img, ok := contents[0].(*mcp.ImageContent)
	require.True(t, ok)
	require.Equal(t, raw, img.Data)
}

// 画像でも音声でもないバイナリは、storage が無ければ base64 の text にする。
func TestGenerateContent_OtherBinary_NoopUploader_IsText(t *testing.T) {
	for _, tt := range []struct{ name, data, want string }{
		{"binary", "\xff\xfe\x00", "__4A"},
		{"readable text", "hello", "hello"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			contents, err := generateContent(
				context.Background(), "application/x-custom", []byte(tt.data),
				false, storage.NewNoopUploader(),
			)
			require.NoError(t, err)
			require.Equal(t, []mcp.Content{&mcp.TextContent{Text: tt.want}}, contents)
		})
	}
}

// バイナリを返す OpenAPI / Swagger のツールは、1.32.x までと同じく、UTF-8 として読めるものも base64 で
// 返す。クライアントは、必ずデコードすればよい。
func TestGenerateContent_AlwaysEncode_EncodesReadableBody(t *testing.T) {
	for _, tt := range []struct{ name, contentType, data, wantType string }{
		{"custom type", "application/x-custom", "hello", "application/x-custom"},
		{"detected text", "application/octet-stream", "hello, world", "text/plain"},
		{"undeclared", "", "hello, world", "text/plain"},
		{"ascii pdf", "application/pdf", "%PDF-1.7\n", "application/pdf"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := withUploadedFiles(t.Context(), true)
			contents, err := generateContent(
				ctx, tt.contentType, []byte(tt.data), true, storage.NewNoopUploader(),
			)
			require.NoError(t, err)
			want := base64.URLEncoding.EncodeToString([]byte(tt.data))
			require.Equal(t, []mcp.Content{&mcp.TextContent{Text: want}}, contents)
			_, ok := takeEncodedText(ctx, want)
			require.True(t, ok)
			require.Equal(t, []guardrail.File{{MIMEType: tt.wantType, Data: []byte(tt.data)}},
				uploadedFilesFrom(ctx))
		})
	}
	contents, err := generateContent(
		t.Context(), "application/pdf", nil, true, storage.NewNoopUploader(),
	)
	require.NoError(t, err)
	require.Equal(t, []mcp.Content{&mcp.TextContent{}}, contents)
}

// base64 として読める中身も、そのまま渡す。型も、返す中身から判定する。
func TestGenerateContent_Base64LookingBody_NoopUploader(t *testing.T) {
	contents, err := generateContent(
		t.Context(), "audio/L16;rate=8000", []byte("QUJD"), false, storage.NewNoopUploader(),
	)
	require.NoError(t, err)
	require.Equal(t, []byte("QUJD"), contents[0].(*mcp.AudioContent).Data)

	png := base64.URLEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n...."))
	contents, err = generateContent(
		t.Context(), "application/octet-stream", []byte(png), false, storage.NewNoopUploader(),
	)
	require.NoError(t, err)
	require.Equal(t, png, contents[0].(*mcp.TextContent).Text)
}

// テキストで返すもののうち、テキストとして検査しても中身が分からないものは、ファイルとして記録する。
// base64 にしたときだけ、そのテキストを検査から外す。
func TestGenerateContent_TextForm_RecordsFile(t *testing.T) {
	utf16 := "\xff\xfeh\x00i\x00"
	for _, tc := range []struct {
		name, contentType, body string
		encoded                 bool
		wantType                string // 空なら記録しない
	}{
		{name: "pdf", contentType: "application/pdf", body: "%PDF-1.7\n\xff",
			encoded: true, wantType: "application/pdf"},
		{name: "ascii pdf", contentType: "application/pdf", body: "%PDF-1.7\n",
			wantType: "application/pdf"},
		{name: "detected rtf", contentType: "application/octet-stream",
			body: `{\rtf1 \'68\'69}`, wantType: "text/rtf"},
		{name: "undeclared rtf", body: `{\rtf1 \'68\'69}`, wantType: "text/rtf"},
		{name: "declared text/rtf", contentType: "text/rtf",
			body: `{\rtf1 \'68\'69}`, wantType: "text/rtf"},
		{name: "rtf declared as plain text", contentType: "text/plain",
			body: `{\rtf1 \'68\'69}`, wantType: "text/plain"},
		{name: "pdf declared as plain text", contentType: "text/plain",
			body: "%PDF-1.7\n", wantType: "text/plain"},
		{name: "detected text that is not utf-8", contentType: "application/octet-stream",
			body: utf16, encoded: true, wantType: "text/plain"},
		{name: "detected text", contentType: "application/octet-stream", body: "hello, world"},
		{name: "declared application/rtf", contentType: "application/rtf",
			body: `{\rtf1 \'68\'69}`, wantType: "application/rtf"},
		{name: "pdf after a newline declared as plain text", contentType: "text/plain",
			body: "\n%PDF-1.7\n<6869>", wantType: "text/plain"},
		{name: "pdf after a bom declared as json", contentType: "application/json",
			body: "\ufeff %PDF-1.7\n<6869>", wantType: "application/json"},
		{name: "form", contentType: "application/x-www-form-urlencoded",
			body: "a=%68%69", wantType: "application/x-www-form-urlencoded"},
		{name: "zip", contentType: "application/zip", body: "PK\x03\x04\xff",
			encoded: true, wantType: "application/zip"},
		{name: "csv that is not utf-8", contentType: "application/csv",
			body: "name,mail\ncaf\xe9,a@example.com\n", encoded: true, wantType: "application/csv"},
		{name: "declared text that is not utf-8", contentType: "text/csv", body: "caf\xe9\n"},
		{name: "jsonlines", contentType: "application/x-jsonlines", body: "{}\n{}\n"},
		{name: "toml", contentType: "application/toml", body: "a = 1\n"},
		{name: "javascript", contentType: "application/javascript", body: "f(1)\n"},
		{name: "yaml", contentType: "application/vnd.oai.openapi+yaml", body: "a: 1\n"},
		{name: "text about pdf", contentType: "text/markdown",
			body: "A PDF starts with %PDF-1.7 and has endobj.\n"},
		{name: "ndjson", contentType: "application/x-ndjson", body: "{}\n{}\n"},
		{name: "base64-looking ndjson", contentType: "application/x-ndjson", body: "null\n"},
		{name: "empty", contentType: "application/pdf"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := withUploadedFiles(t.Context(), true)
			contents, err := generateContent(
				ctx, tc.contentType, []byte(tc.body), false, storage.NewNoopUploader(),
			)
			require.NoError(t, err)
			want := tc.body
			if tc.encoded {
				want = base64.URLEncoding.EncodeToString([]byte(tc.body))
			}
			require.Equal(t, want, contents[0].(*mcp.TextContent).Text)
			encoded, ok := takeEncodedText(ctx, want)
			require.Equal(t, tc.encoded, ok)
			if tc.encoded {
				require.Equal(t, tc.body, string(encoded.readable))
			}
			var files []guardrail.File
			if tc.wantType != "" {
				files = []guardrail.File{{MIMEType: tc.wantType, Data: []byte(tc.body)}}
			}
			require.Equal(t, files, uploadedFilesFrom(ctx))
		})
	}
}

func TestGenerateContent_BinaryImage_EnabledUploader(t *testing.T) {
	raw := []byte("raw-image-bytes")

	var gotData []byte
	mediaService := &fakeMediaService{
		enabled: true,
		doFunc: func(ctx context.Context, data []byte, contentType string) (string, string, error) {
			gotData = data
			return "media-id", "https://example.com/media-id", nil
		},
	}

	contents, err := generateContent(context.Background(), "image/png", raw, false, mediaService)
	require.NoError(t, err)
	require.Len(t, contents, 1)

	link, ok := contents[0].(*mcp.ResourceLink)
	require.True(t, ok)
	require.Equal(t, "media-id", link.Name)
	require.Equal(t, raw, gotData)
}

// 上流 API が application/octet-stream しか返さない場合でも、実体から型を判定して
// resource_link に載せる。受け手（Claude Code）は mimeType が octet-stream のままだと
// 画像なのか文書なのかを判別できない。
func TestGenerateContent_OctetStream_DetectsTypeFromBody(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n0000000000000000")

	var gotContentType string
	mediaService := &fakeMediaService{
		enabled: true,
		doFunc: func(ctx context.Context, data []byte, contentType string) (string, string, error) {
			gotContentType = contentType
			return "media-id", "https://example.com/media-id", nil
		},
	}

	contents, err := generateContent(
		context.Background(),
		"application/octet-stream",
		png,
		false, mediaService,
	)
	require.NoError(t, err)
	require.Len(t, contents, 1)

	link, ok := contents[0].(*mcp.ResourceLink)
	require.True(t, ok)
	require.Equal(t, "image/png", link.MIMEType)
	require.Equal(t, "image/png", gotContentType)
}

// mimeType フィールドは受け手がテキストへ変換する過程で落ちるため、説明文にも
// Content-Type を書いておく。説明文は変換後も残る。
func TestGenerateContent_ResourceLinkDescriptionCarriesContentType(t *testing.T) {
	raw := []byte("raw-image-bytes")

	mediaService := &fakeMediaService{
		enabled: true,
		doFunc: func(ctx context.Context, data []byte, contentType string) (string, string, error) {
			return "media-id", "https://example.com/media-id", nil
		},
	}

	contents, err := generateContent(context.Background(), "image/png", raw, false, mediaService)
	require.NoError(t, err)
	require.Len(t, contents, 1)

	link, ok := contents[0].(*mcp.ResourceLink)
	require.True(t, ok)
	require.Contains(t, link.Description, "Content-Type: image/png")
}

// アップロード先が無効な場合も、判定した型で ImageContent に振り分ける
// （octet-stream のままだと default 分岐に落ちて TextContent になってしまう）。
func TestGenerateContent_OctetStream_NoopUploader_RoutesByDetectedType(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n0000000000000000")

	contents, err := generateContent(
		context.Background(),
		"application/octet-stream",
		png,
		false, storage.NewNoopUploader(),
	)
	require.NoError(t, err)
	require.Len(t, contents, 1)

	img, ok := contents[0].(*mcp.ImageContent)
	require.True(t, ok)
	require.Equal(t, "image/png", img.MIMEType)
}

// image/svg+xml は +xml 接尾辞を持つが画像として扱う（TextContent にしない）。
// application/atom+xml は従来どおりテキストとして扱う。
func TestGenerateContent_XMLSuffixRouting(t *testing.T) {
	data := []byte("<svg xmlns=\"http://www.w3.org/2000/svg\"></svg>")

	t.Run("image/svg+xml storage disabled is ImageContent", func(t *testing.T) {
		contents, err := generateContent(
			context.Background(), "image/svg+xml", data, false, storage.NewNoopUploader(),
		)
		require.NoError(t, err)
		require.Len(t, contents, 1)

		img, ok := contents[0].(*mcp.ImageContent)
		require.True(t, ok)
		require.Equal(t, "image/svg+xml", img.MIMEType)
		require.Equal(t, data, img.Data)
	})

	t.Run("image/svg+xml storage enabled is ResourceLink", func(t *testing.T) {
		var gotContentType string
		mediaService := &fakeMediaService{
			enabled: true,
			doFunc: func(ctx context.Context, data []byte, contentType string) (string, string, error) {
				gotContentType = contentType
				return "media-id", "https://example.com/media-id", nil
			},
		}

		contents, err := generateContent(
			context.Background(),
			"image/svg+xml",
			data,
			false, mediaService,
		)
		require.NoError(t, err)
		require.Len(t, contents, 1)

		link, ok := contents[0].(*mcp.ResourceLink)
		require.True(t, ok)
		require.Equal(t, "image/svg+xml", link.MIMEType)
		require.Equal(t, "image/svg+xml", gotContentType)
	})

	t.Run("application/atom+xml is TextContent", func(t *testing.T) {
		atom := []byte("<feed xmlns=\"http://www.w3.org/2005/Atom\"></feed>")
		contents, err := generateContent(
			context.Background(), "application/atom+xml", atom, false, storage.NewNoopUploader(),
		)
		require.NoError(t, err)
		require.Len(t, contents, 1)

		text, ok := contents[0].(*mcp.TextContent)
		require.True(t, ok)
		require.Equal(t, string(atom), text.Text)
	})
}

func TestNewMCPServer(t *testing.T) {
	servers := config.Servers{
		"test": &config.Server{Spec: "fixtures/petstore_oas.json"},
	}
	u, _ := url.Parse("https://example.com")
	s := NewMCPServer(servers, storage.NewContentManagementService(u, storage.NewNoopUploader()))
	require.NotNil(t, s)
	require.NotNil(t, s.mediaUploader)
	require.NotNil(t, s.srv)
	require.NotNil(t, s.appSrv)
	require.NotNil(t, s.backendClients)
}

func TestMCPServer_Init_OpenAPIMode(t *testing.T) {
	servers := config.Servers{
		"petstore": &config.Server{
			Spec:    "fixtures/petstore_oas.json",
			BaseURL: "https://petstore.example.com",
		},
	}
	u, _ := url.Parse("https://example.com")
	s := NewMCPServer(servers, storage.NewContentManagementService(u, storage.NewNoopUploader()))
	err := s.Init(context.Background())
	require.NoError(t, err)

	srv, err := s.Server("petstore")
	require.NoError(t, err)
	require.NotNil(t, srv)
}

func TestMCPServer_Init_SwaggerMode(t *testing.T) {
	servers := config.Servers{
		"swagger": &config.Server{
			Spec:    "fixtures/petstore_swagger.json",
			BaseURL: "https://petstore.example.com",
		},
	}
	u, _ := url.Parse("https://example.com")
	s := NewMCPServer(servers, storage.NewContentManagementService(u, storage.NewNoopUploader()))
	err := s.Init(context.Background())
	require.NoError(t, err)

	srv, err := s.Server("swagger")
	require.NoError(t, err)
	require.NotNil(t, srv)
}

func TestMCPServer_Init_MCPBackendMode(t *testing.T) {
	servers := config.Servers{
		"backend": &config.Server{
			Transport: config.MCPTransportHTTP,
			URL:       "http://backend.example.com/mcp",
		},
	}
	u, _ := url.Parse("https://example.com")
	s := NewMCPServer(servers, storage.NewContentManagementService(u, storage.NewNoopUploader()))
	err := s.Init(context.Background())
	require.NoError(t, err)

	// MCP バックエンドモードのサーバーも appSrv に登録される
	srv, err := s.Server("backend")
	require.NoError(t, err)
	require.NotNil(t, srv)

	// バックエンドクライアントも登録される
	bc, ok := s.BackendClient("backend")
	require.True(t, ok)
	require.NotNil(t, bc)
}

// spec の取得・パースに失敗しても、tools.file を使っていない限り起動は失敗させず、
// ツール 0 件でサーバーを登録する（ファイル・URL・configmap のいずれの spec 種別でも同じ）。
func TestMCPServer_Init_InvalidSpec_StartsWithNoTools(t *testing.T) {
	servers := config.Servers{
		"invalid": &config.Server{
			Spec: "fixtures/nonexistent.json",
		},
	}
	u, _ := url.Parse("https://example.com")
	s := NewMCPServer(servers, storage.NewContentManagementService(u, storage.NewNoopUploader()))
	err := s.Init(context.Background())
	require.NoError(t, err)

	srv, err := s.Server("invalid")
	require.NoError(t, err)
	require.NotNil(t, srv)
	require.Empty(t, listToolNames(t, srv))

	catalog, err := s.ToolCatalog(context.Background(), "invalid")
	require.NoError(t, err)
	require.Empty(t, catalog)
}

// tools.file（生成物）から起動する設定でのエラーは従来どおり起動を失敗させる。
func TestMCPServer_Init_InvalidSpec_ToolsFileStillFails(t *testing.T) {
	servers := config.Servers{
		"invalid": &config.Server{
			Spec:  "fixtures/nonexistent.json",
			Tools: &config.ToolsConfig{File: "fixtures/nonexistent_generated.yaml"},
		},
	}
	u, _ := url.Parse("https://example.com")
	s := NewMCPServer(servers, storage.NewContentManagementService(u, storage.NewNoopUploader()))
	err := s.Init(context.Background())
	require.Error(t, err)
}

// 起動時に失敗したサーバーも openAPIStates に登録されているので、spec が後から取得できる
// ようになれば通常のリフレッシュ経路でツールが載る。
func TestMCPServer_Init_InvalidSpec_RecoversOnRefresh(t *testing.T) {
	t.Setenv("TEST", "true") // client.HTTPClient() が httptest (127.0.0.1) を許可するために必要
	spec := newSpecTestServer(t, specWithOperations("ping"))
	spec.setStatus(http.StatusInternalServerError)

	servers := config.Servers{
		"api": &config.Server{
			Spec:    spec.URL + "/openapi.json",
			BaseURL: spec.URL,
		},
	}
	u, _ := url.Parse("https://example.com")
	s := NewMCPServer(servers, storage.NewContentManagementService(u, storage.NewNoopUploader()))
	require.NoError(t, s.Init(context.Background()))

	srv, err := s.Server("api")
	require.NoError(t, err)
	require.Empty(t, listToolNames(t, srv))

	spec.setStatus(http.StatusOK)
	changed, err := s.refreshServer(context.Background(), "api")
	require.NoError(t, err)
	require.True(t, changed)
	require.ElementsMatch(t, []string{"ping"}, listToolNames(t, srv))
}

func TestMCPServer_Server_NotFound(t *testing.T) {
	servers := config.Servers{}
	u, _ := url.Parse("https://example.com")
	s := NewMCPServer(servers, storage.NewContentManagementService(u, storage.NewNoopUploader()))
	_ = s.Init(context.Background())

	_, err := s.Server("nonexistent")
	require.Error(t, err)
	require.Contains(t, err.Error(), "not found mcp server")
}

func TestMCPServer_BackendClient_NotFound(t *testing.T) {
	servers := config.Servers{}
	u, _ := url.Parse("https://example.com")
	s := NewMCPServer(servers, storage.NewContentManagementService(u, storage.NewNoopUploader()))
	_ = s.Init(context.Background())

	bc, ok := s.BackendClient("nonexistent")
	require.False(t, ok)
	require.Nil(t, bc)
}

func TestMCPServer_Close_NoBackends(t *testing.T) {
	servers := config.Servers{
		"openapi": &config.Server{
			Spec:    "fixtures/petstore_oas.json",
			BaseURL: "https://petstore.example.com",
		},
	}
	u, _ := url.Parse("https://example.com")
	s := NewMCPServer(servers, storage.NewContentManagementService(u, storage.NewNoopUploader()))
	err := s.Init(context.Background())
	require.NoError(t, err)

	// バックエンドがない場合も Close はパニックしない
	require.NotPanics(t, func() {
		s.Close()
	})
}

func TestMCPServer_Close_WithBackend(t *testing.T) {
	servers := config.Servers{
		"backend": &config.Server{
			Transport: config.MCPTransportHTTP,
			URL:       "http://backend.example.com/mcp",
		},
	}
	u, _ := url.Parse("https://example.com")
	s := NewMCPServer(servers, storage.NewContentManagementService(u, storage.NewNoopUploader()))
	err := s.Init(context.Background())
	require.NoError(t, err)

	// 接続していないバックエンドを Close してもパニックしない
	require.NotPanics(t, func() {
		s.Close()
	})
}

func TestMCPServer_Init_ReverseServer_NotManagedByMCPServer(t *testing.T) {
	// reverse サーバーは ReverseGateway が別途処理するため、MCPServer 自身は
	// appSrv/backendClients のどちらにも登録しない。
	servers := config.Servers{
		"app1": &config.Server{
			Transport: config.MCPTransportReverse,
			Origin:    "https://app1.example.com",
		},
	}
	u, _ := url.Parse("https://example.com")
	s := NewMCPServer(servers, storage.NewContentManagementService(u, storage.NewNoopUploader()))
	err := s.Init(context.Background())
	require.NoError(t, err)

	_, err = s.Server("app1")
	require.Error(t, err)

	_, ok := s.BackendClient("app1")
	require.False(t, ok)
}

// --- WithServerMiddleware ---

// recordingMiddleware appends name to calls every time it runs, letting a
// test assert both that it ran and which server name it was built for.
// recordingMiddleware records name only for tools/list requests, ignoring
// the initialize handshake methods every client connection also sends
// through the same receiving middleware chain.
func recordingMiddleware(name string, calls *[]string) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == "tools/list" {
				*calls = append(*calls, name)
			}
			return next(ctx, method, req)
		}
	}
}

func TestMCPServer_WithServerMiddleware_AppliedToEachServer(t *testing.T) {
	servers := config.Servers{
		"oas": &config.Server{
			Spec:    "fixtures/petstore_oas.json",
			BaseURL: "https://petstore.example.com",
		},
	}
	u, _ := url.Parse("https://example.com")

	var calls []string
	s := NewMCPServer(
		servers,
		storage.NewContentManagementService(u, storage.NewNoopUploader()),
		WithServerMiddleware(func(name string) []mcp.Middleware {
			return []mcp.Middleware{recordingMiddleware(name, &calls)}
		}),
	)
	require.NoError(t, s.Init(context.Background()))

	srv, err := s.Server("oas")
	require.NoError(t, err)

	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	_, err = srv.Connect(context.Background(), serverTransport, nil)
	require.NoError(t, err)
	client := mcp.NewClient(&mcp.Implementation{Name: "caller", Version: "0.0.1"}, nil)
	session, err := client.Connect(context.Background(), clientTransport, nil)
	require.NoError(t, err)
	defer session.Close() //nolint: errcheck

	_, err = session.ListTools(context.Background(), nil)
	require.NoError(t, err)
	require.Equal(t, []string{"oas"}, calls)
}

func TestMCPServer_NoMiddlewareOption_LeavesServerUnaffected(t *testing.T) {
	servers := config.Servers{
		"oas": &config.Server{
			Spec:    "fixtures/petstore_oas.json",
			BaseURL: "https://petstore.example.com",
		},
	}
	u, _ := url.Parse("https://example.com")
	s := NewMCPServer(servers, storage.NewContentManagementService(u, storage.NewNoopUploader()))
	require.NoError(t, s.Init(context.Background()))

	srv, err := s.Server("oas")
	require.NoError(t, err)
	require.NotNil(t, srv)
}

func TestMCPServer_Init_MultipleServers(t *testing.T) {
	servers := config.Servers{
		"oas": &config.Server{
			Spec:    "fixtures/petstore_oas.json",
			BaseURL: "https://petstore1.example.com",
		},
		"swagger": &config.Server{
			Spec:    "fixtures/petstore_swagger.json",
			BaseURL: "https://petstore2.example.com",
		},
		"mcp": &config.Server{
			Transport: config.MCPTransportHTTP,
			URL:       "http://mcp.example.com/mcp",
		},
	}
	u, _ := url.Parse("https://example.com")
	s := NewMCPServer(servers, storage.NewContentManagementService(u, storage.NewNoopUploader()))
	err := s.Init(context.Background())
	require.NoError(t, err)

	// 全サーバーが登録されている
	for name := range servers {
		srv, err := s.Server(name)
		require.NoError(t, err, "server %s should be registered", name)
		require.NotNil(t, srv)
	}

	// MCP バックエンドのみ BackendClient がある
	bc, ok := s.BackendClient("mcp")
	require.True(t, ok)
	require.NotNil(t, bc)

	_, ok = s.BackendClient("oas")
	require.False(t, ok)
}

// --- MCPServer.ToolCatalog ---

func TestMCPServer_ToolCatalog_OpenAPIMode(t *testing.T) {
	servers := config.Servers{
		"petstore": &config.Server{
			Name:    "petstore",
			Spec:    "fixtures/petstore_oas.json",
			BaseURL: "https://petstore.example.com",
		},
	}
	u, _ := url.Parse("https://example.com")
	s := NewMCPServer(servers, storage.NewContentManagementService(u, storage.NewNoopUploader()))
	require.NoError(t, s.Init(context.Background()))

	tools, err := s.ToolCatalog(context.Background(), "petstore")
	require.NoError(t, err)
	require.Contains(t, tools, ToolInfo{
		Name:        "getpetbyid",
		Summary:     "Find pet by ID.",
		Description: "Returns a single pet.",
	})
}

func TestMCPServer_ToolCatalog_UnknownServer(t *testing.T) {
	servers := config.Servers{}
	u, _ := url.Parse("https://example.com")
	s := NewMCPServer(servers, storage.NewContentManagementService(u, storage.NewNoopUploader()))
	require.NoError(t, s.Init(context.Background()))

	_, err := s.ToolCatalog(context.Background(), "nonexistent")
	require.Error(t, err)
	require.Contains(t, err.Error(), "not found mcp server")
}

// newToolCatalogBackendServer は接続ハンドシェイク（旧プロトコルの initialize、
// 新プロトコルの server/discover）の回数を数えるバックエンドを返す。
// 接続が共有されているかの検証に使う。
func newToolCatalogBackendServer(
	t *testing.T,
	requestDelay time.Duration,
) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "backend", Version: "0.0.1"}, nil)
	srv.AddTool(
		&mcp.Tool{
			Name:        "ping",
			Description: "ping the backend",
			InputSchema: map[string]any{"type": "object"},
		},
		func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "pong"}}}, nil
		},
	)
	handler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{Stateless: true},
	)
	initializeCalls := &atomic.Int32{}
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		var rpc struct {
			Method string `json:"method"`
		}
		if json.Unmarshal(body, &rpc) == nil &&
			(rpc.Method == "initialize" || rpc.Method == "server/discover") {
			initializeCalls.Add(1)
		}
		time.Sleep(requestDelay)
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(httpSrv.Close)
	return httpSrv, initializeCalls
}

func TestMCPServer_ToolCatalog_MCPBackendMode_ConnectsAndReturnsTools(t *testing.T) {
	t.Setenv("TEST", "true") // client.HTTPClient() が httptest (127.0.0.1) を許可するために必要
	httpSrv, _ := newToolCatalogBackendServer(t, 0)

	servers := config.Servers{
		"backend": &config.Server{
			Name:      "backend",
			Transport: config.MCPTransportHTTP,
			URL:       httpSrv.URL,
		},
	}
	u, _ := url.Parse("https://example.com")
	s := NewMCPServer(servers, storage.NewContentManagementService(u, storage.NewNoopUploader()))
	require.NoError(t, s.Init(context.Background()))

	tools, err := s.ToolCatalog(context.Background(), "backend")
	require.NoError(t, err)
	require.Equal(t, []ToolInfo{{Name: "ping", Description: "ping the backend"}}, tools)
}

func TestMCPServer_ToolCatalog_SummaryOverride(t *testing.T) {
	t.Setenv("TEST", "true") // client.HTTPClient() が httptest (127.0.0.1) を許可するために必要
	httpSrv, _ := newToolCatalogBackendServer(t, 0)

	servers := config.Servers{
		"backend": &config.Server{
			Name:      "backend",
			Transport: config.MCPTransportHTTP,
			URL:       httpSrv.URL,
			Tools: &config.ToolsConfig{
				Overrides: map[string]config.ToolOverride{"ping": {Summary: "Ping"}},
			},
		},
	}
	u, _ := url.Parse("https://example.com")
	s := NewMCPServer(servers, storage.NewContentManagementService(u, storage.NewNoopUploader()))
	require.NoError(t, s.Init(t.Context()))

	tools, err := s.ToolCatalog(t.Context(), "backend")
	require.NoError(t, err)
	require.Equal(t, []ToolInfo{
		{Name: "ping", Summary: "Ping", Description: "ping the backend"},
	}, tools)
}

// TestMCPServer_ToolCatalog_MCPBackendMode_IndependentSessions
// は、http バックエンドへの並行アクセスがセッションを共有しない（毎回
// initialize からやり直す）ことを検証する。これがマルチテナント環境での
// アイデンティティ混線バグの修正点そのもの。旧テストは逆に「1回だけ
// initialize すればよい（=セッションが共有される）」ことを検証していたが、
// それ自体がバグだったため期待値を反転させて置き換えた。
func TestMCPServer_ToolCatalog_MCPBackendMode_IndependentSessions(t *testing.T) {
	t.Setenv("TEST", "true") // client.HTTPClient() が httptest (127.0.0.1) を許可するために必要
	httpSrv, initializeCalls := newToolCatalogBackendServer(t, 25*time.Millisecond)

	servers := config.Servers{
		"backend": &config.Server{
			Name:      "backend",
			Transport: config.MCPTransportHTTP,
			URL:       httpSrv.URL,
		},
	}
	u, _ := url.Parse("https://example.com")
	s := NewMCPServer(servers, storage.NewContentManagementService(u, storage.NewNoopUploader()))
	require.NoError(t, s.Init(context.Background()))
	t.Cleanup(s.Close)

	const callers = 16
	start := make(chan struct{})
	errs := make(chan error, callers)
	var wg sync.WaitGroup
	for range callers {
		wg.Go(func() {
			<-start
			tools, err := s.ToolCatalog(context.Background(), "backend")
			if err == nil && len(tools) != 1 {
				err = fmt.Errorf("unexpected tool count: %d", len(tools))
			}
			errs <- err
		})
	}
	close(start)
	wg.Wait()
	close(errs)

	for err := range errs {
		require.NoError(t, err)
	}
	// 16 並行呼び出しはそれぞれ独立したセッションを張るため、バックエンドへの
	// initialize は 16 回すべて発生する（1本のセッションに相乗りしない）。
	require.Equal(t, int32(callers), initializeCalls.Load())
}

// newGatedBackendServer は release が呼ばれるまで全リクエストをブロックするバックエンドを返す。
// failOnRelease の場合、解放後のリクエストは HTTP 500 で失敗する。
func newGatedBackendServer(
	t *testing.T,
	failOnRelease bool,
) (*httptest.Server, *atomic.Int32, func()) {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "backend", Version: "0.0.1"}, nil)
	srv.AddTool(
		&mcp.Tool{
			Name:        "ping",
			Description: "ping the backend",
			InputSchema: map[string]any{"type": "object"},
		},
		func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "pong"}}}, nil
		},
	)
	handler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{Stateless: true},
	)
	requestCalls := &atomic.Int32{}
	gate := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(gate) }) }
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCalls.Add(1)
		<-gate
		if failOnRelease {
			http.Error(w, "backend down", http.StatusInternalServerError)
			return
		}
		handler.ServeHTTP(w, r)
	}))
	// Cleanup は LIFO なので、httpSrv.Close の前に release が走りハンドラの詰まりを解く。
	t.Cleanup(httpSrv.Close)
	t.Cleanup(release)
	return httpSrv, requestCalls, release
}

func newSingleBackendMCPServer(t *testing.T, backendURL string) *MCPServer {
	t.Helper()
	servers := config.Servers{
		"backend": &config.Server{
			Name:      "backend",
			Transport: config.MCPTransportHTTP,
			URL:       backendURL,
		},
	}
	u, _ := url.Parse("https://example.com")
	s := NewMCPServer(servers, storage.NewContentManagementService(u, storage.NewNoopUploader()))
	require.NoError(t, s.Init(context.Background()))
	t.Cleanup(s.Close)
	return s
}

// 以下の EnsureConnected 系テストは、リーダー/待機者の接続共有という低レベル
// な並行処理プリミティブそのものを検証する。本番コードでこのプリミティブを
// 実際に使うのは stdio バックエンドのみ（http は ListTools 等が操作ごとに
// 独立したセッションを張るためこのメソッドを経由しない。pkg/cmd/server.go の
// resolveMCPServer も IsPersistent() が true の場合、つまり stdio のときだけ
// 呼び出す）。ここでは決定的にゲート可能なテスト用バックエンドとして http の
// httptest サーバーを使っているだけで、EnsureConnected の並行処理ロジック
// 自体はトランスポートに依存しない。
func TestMCPBackendClient_EnsureConnected_WaiterHonorsContext(t *testing.T) {
	t.Setenv("TEST", "true") // client.HTTPClient() が httptest (127.0.0.1) を許可するために必要
	httpSrv, requestCalls, release := newGatedBackendServer(t, false)
	s := newSingleBackendMCPServer(t, httpSrv.URL)
	bc, ok := s.BackendClient("backend")
	require.True(t, ok)

	leaderCtx := t.Context()
	leaderErr := make(chan error, 1)
	go func() { leaderErr <- bc.EnsureConnected(leaderCtx) }()
	require.Eventually(t, func() bool { return requestCalls.Load() >= 1 },
		5*time.Second, 5*time.Millisecond, "leader should start connecting")

	// 接続試行が進行中でも、待機者は自分の ctx の期限で抜けられる
	waitCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err := bc.EnsureConnected(waitCtx)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	release()
	require.NoError(t, <-leaderErr)
	require.NoError(t, bc.EnsureConnected(context.Background()))
}

func TestMCPBackendClient_Close_DoesNotBlockOnInflightConnect(t *testing.T) {
	t.Setenv("TEST", "true") // client.HTTPClient() が httptest (127.0.0.1) を許可するために必要
	httpSrv, requestCalls, release := newGatedBackendServer(t, false)
	s := newSingleBackendMCPServer(t, httpSrv.URL)
	bc, ok := s.BackendClient("backend")
	require.True(t, ok)

	leaderErr := make(chan error, 1)
	go func() { leaderErr <- bc.EnsureConnected(context.Background()) }()
	require.Eventually(t, func() bool { return requestCalls.Load() >= 1 },
		5*time.Second, 5*time.Millisecond, "leader should start connecting")

	closed := make(chan struct{})
	go func() {
		s.Close()
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("Close should return without waiting for the in-flight connect")
	}

	// 接続完了後もセッションは採用されず、以降の接続要求は拒否される
	release()
	require.ErrorContains(t, <-leaderErr, "client closed")
	require.ErrorContains(t, bc.EnsureConnected(context.Background()), "client closed")
}

func TestMCPBackendClient_EnsureConnected_WaitersShareLeaderFailure(t *testing.T) {
	t.Setenv("TEST", "true") // client.HTTPClient() が httptest (127.0.0.1) を許可するために必要
	httpSrv, requestCalls, release := newGatedBackendServer(t, true)
	s := newSingleBackendMCPServer(t, httpSrv.URL)
	bc, ok := s.BackendClient("backend")
	require.True(t, ok)

	leaderErr := make(chan error, 1)
	go func() { leaderErr <- bc.EnsureConnected(context.Background()) }()
	require.Eventually(t, func() bool { return requestCalls.Load() >= 1 },
		5*time.Second, 5*time.Millisecond, "leader should start connecting")

	const waiters = 8
	errs := make(chan error, waiters)
	for range waiters {
		go func() { errs <- bc.EnsureConnected(context.Background()) }()
	}
	// 全待機者が進行中の試行に合流したことを確認してから失敗させる
	require.Eventually(t, func() bool { return bc.waiting.Load() == waiters },
		5*time.Second, 5*time.Millisecond, "all waiters should join the in-flight attempt")
	release()

	require.ErrorContains(t, <-leaderErr, "connect")
	for range waiters {
		require.ErrorContains(t, <-errs, "connect")
	}
	sharedPhaseCalls := requestCalls.Load()

	// 1 試行あたりの HTTP リクエスト数は SDK の内部リトライで変わるため、
	// 単独の失敗試行を実測してベースラインにする。
	require.ErrorContains(t, bc.EnsureConnected(context.Background()), "connect")
	singleAttemptCalls := requestCalls.Load() - sharedPhaseCalls
	require.Positive(t, singleAttemptCalls)

	// リーダー+待機者 9 呼び出しでもバックエンドに到達するのはリーダーの
	// 1 試行分のみ。待機者は失敗を共有し、各自が接続をやり直さない。
	require.Equal(t, singleAttemptCalls, sharedPhaseCalls)
}

// TestMCPServer_MCPBackendMode_ToolsPassthrough は、MCP バックエンドの
// tools/list・tools/call がゲートウェイのレジストリを介さず毎回バックエンドへ
// 転送されること（後から追加されたツールが即時見える・呼べる）を検証する。
func TestMCPServer_MCPBackendMode_ToolsPassthrough(t *testing.T) {
	t.Setenv("TEST", "true") // client.HTTPClient() が httptest (127.0.0.1) を許可するために必要
	httpSrv, backendSrv := newBackendCatalogServer(t)
	s := newSingleBackendMCPServer(t, httpSrv.URL)

	gwSrv, err := s.Server("backend")
	require.NoError(t, err)

	clientTransport, serverTransport := mcp.NewInMemoryTransports()
	_, err = gwSrv.Connect(t.Context(), serverTransport, nil)
	require.NoError(t, err)
	client := mcp.NewClient(&mcp.Implementation{Name: "caller", Version: "0.0.1"}, nil)
	session, err := client.Connect(t.Context(), clientTransport, nil)
	require.NoError(t, err)
	defer session.Close()

	toolNames := func(tools []*mcp.Tool) []string {
		names := make([]string, len(tools))
		for i, tool := range tools {
			names[i] = tool.Name
		}
		return names
	}

	result, err := session.ListTools(t.Context(), nil)
	require.NoError(t, err)
	require.Equal(t, []string{"ping"}, toolNames(result.Tools))

	// 接続後にバックエンドへ追加されたツールが tools/list に即時反映され、呼び出せる
	backendSrv.AddTool(
		&mcp.Tool{
			Name:        "echo",
			Description: "echo the input",
			InputSchema: map[string]any{"type": "object"},
		},
		func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content: []mcp.Content{&mcp.TextContent{Text: "echoed"}},
			}, nil
		},
	)

	result, err = session.ListTools(t.Context(), nil)
	require.NoError(t, err)
	require.Contains(t, toolNames(result.Tools), "echo")

	callResult, err := session.CallTool(t.Context(), &mcp.CallToolParams{
		Name:      "echo",
		Arguments: map[string]any{},
	})
	require.NoError(t, err)
	require.False(t, callResult.IsError)
	text, ok := callResult.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	require.Equal(t, "echoed", text.Text)
}

func TestMCPServer_ToolCatalog_MCPBackendMode_ConnectError(t *testing.T) {
	servers := config.Servers{
		"backend": &config.Server{
			Name:      "backend",
			Transport: config.MCPTransportHTTP,
			URL:       "http://127.0.0.1:1/mcp",
		},
	}
	u, _ := url.Parse("https://example.com")
	s := NewMCPServer(servers, storage.NewContentManagementService(u, storage.NewNoopUploader()))
	require.NoError(t, s.Init(context.Background()))

	_, err := s.ToolCatalog(context.Background(), "backend")
	require.Error(t, err)
}

// spec が設定されていれば baseURL は省略できるが、ローカルファイルの spec に
// 絶対 URL の servers が無い（相対 URL だけ、または servers 自体が無い）場合は
// 導出できず、全 tools/call が失敗する。黙ってツールを登録せず起動を止めること。
func TestMCPServer_Init_LocalSpecWithoutAbsoluteBaseURL_Error(t *testing.T) {
	noServers := filepath.Join(t.TempDir(), "api.yaml")
	require.NoError(t, os.WriteFile(noServers, []byte(`openapi: 3.0.0
info: {title: api, version: 1.0.0}
paths:
  /ping:
    get:
      operationId: ping
      responses:
        "200": {description: ok}
`), 0o600))

	tests := []struct {
		name string
		spec string
	}{
		{name: "no servers entry", spec: noServers},
		{name: "relative servers entry", spec: "fixtures/petstore_oas.json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			servers := config.Servers{"api": &config.Server{Name: "api", Spec: tt.spec}}
			u, _ := url.Parse("https://example.com")
			s := NewMCPServer(
				servers, storage.NewContentManagementService(u, storage.NewNoopUploader()),
			)
			err := s.Init(t.Context())
			require.ErrorIs(t, err, errBaseURLUnresolved)
			require.ErrorContains(t, err, `server "api"`)
		})
	}

	t.Run("configured baseURL wins", func(t *testing.T) {
		servers := config.Servers{"api": &config.Server{
			Name: "api", Spec: noServers, BaseURL: "https://api.example.com",
		}}
		u, _ := url.Parse("https://example.com")
		s := NewMCPServer(
			servers,
			storage.NewContentManagementService(u, storage.NewNoopUploader()),
		)
		require.NoError(t, s.Init(t.Context()))
		srv, err := s.Server("api")
		require.NoError(t, err)
		require.ElementsMatch(t, []string{"ping"}, listToolNames(t, srv))
	})
}

func TestCheckCatalogBaseURL(t *testing.T) {
	for baseURL, wantErr := range map[string]bool{
		"https://api.example.com":  false,
		"http://127.0.0.1:8080/v1": false,
		"":                         true,
		"/api/v3":                  true,
		"api.example.com":          true,
		"https:///api":             true, // スキームはあってもホストが無い
		"http://":                  true,
		"ftp://api.example.com":    true,
	} {
		r := NewMCPToolRegistry()
		r.setBaseURL(baseURL)
		err := CheckCatalogBaseURL(r)
		if wantErr {
			require.ErrorIs(t, err, errBaseURLUnresolved, baseURL)
		} else {
			require.NoError(t, err, baseURL)
		}
	}
}
