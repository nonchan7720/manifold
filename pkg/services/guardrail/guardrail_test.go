package guardrail

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/stretchr/testify/require"
)

func newGuardrailStub(
	t *testing.T, status int, response string, got *map[string]any, gotHeader *http.Header,
) *HTTPGuardrail {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if got != nil {
			_ = json.Unmarshal(raw, got)
		}
		if gotHeader != nil {
			*gotHeader = r.Header.Clone()
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(response))
	}))
	t.Cleanup(srv.Close)
	return NewHTTPGuardrail(config.GuardrailConfig{
		URL:     srv.URL + "/beta/litellm_basic_guardrail_api",
		Headers: map[string]string{"X-Api-Key": "secret"},
	}, srv.Client())
}

func TestHTTPGuardrail_Request(t *testing.T) {
	var (
		got    map[string]any
		header http.Header
	)
	g := newGuardrailStub(t, http.StatusOK, `{"action":"NONE"}`, &got, &header)
	res, err := g.Apply(t.Context(), Request{
		Texts:     []string{`{"email":"a@example.com"}`},
		InputType: InputTypeRequest,
		Params:    map[string]any{"tool": "getpet"},
	})
	require.NoError(t, err)
	require.Equal(t, ActionNone, res.Action)

	require.Equal(t, []any{`{"email":"a@example.com"}`}, got["texts"])
	require.Equal(t, "request", got["input_type"])
	require.NotEmpty(t, got["litellm_call_id"])
	require.NotEmpty(t, got["litellm_trace_id"])
	require.Equal(t, map[string]any{}, got["request_data"])
	require.Equal(t, map[string]any{"tool": "getpet"}, got["additional_provider_specific_params"])
	require.Equal(t, "application/json", header.Get("Content-Type"))
	require.Equal(t, "secret", header.Get("X-Api-Key"))
}

func TestHTTPGuardrail_Responses(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		response string
		want     Result
		wantErr  string
	}{
		{
			name:     "intervened",
			status:   http.StatusOK,
			response: `{"action":"GUARDRAIL_INTERVENED","texts":["{\"email\":\"[EMAIL]\"}"]}`,
			want:     Result{Action: ActionIntervened, Texts: []string{`{"email":"[EMAIL]"}`}},
		},
		{
			name:     "blocked",
			status:   http.StatusOK,
			response: `{"action":"BLOCKED","blocked_reason":"prohibited"}`,
			want:     Result{Action: ActionBlocked, BlockedReason: "prohibited"},
		},
		{
			name:     "intervened with mismatched texts",
			status:   http.StatusOK,
			response: `{"action":"GUARDRAIL_INTERVENED","texts":[]}`,
			wantErr:  "returned 0 texts for 1 inputs",
		},
		{
			name:     "unknown action",
			status:   http.StatusOK,
			response: `{"action":"MAYBE"}`,
			wantErr:  `unknown action "MAYBE"`,
		},
		{
			name:     "not json",
			status:   http.StatusOK,
			response: `nope`,
			wantErr:  "decode response",
		},
		{
			name:    "server error",
			status:  http.StatusInternalServerError,
			wantErr: "returned status 500",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newGuardrailStub(t, tc.status, tc.response, nil, nil)
			res, err := g.Apply(
				t.Context(),
				Request{Texts: []string{"x"}, InputType: InputTypeRequest},
			)
			if tc.wantErr != "" {
				require.Error(t, err)
				require.Contains(t, err.Error(), tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, res)
		})
	}
}

// 画像は仕様にある images（base64）で、それ以外のファイルは Manifold の拡張の files で送る。
func TestHTTPGuardrail_Files(t *testing.T) {
	var got map[string]any
	g := newGuardrailStub(t, http.StatusOK, `{"action":"NONE"}`, &got, nil)
	res, err := g.Apply(t.Context(), Request{
		Files: []File{
			{MIMEType: "image/png", Data: []byte("img")},
			{URI: "file:///doc.pdf", MIMEType: "application/pdf", Data: []byte("%PDF")},
			{Data: []byte("raw")},
		},
		InputType: InputTypeResponse,
	})
	require.NoError(t, err)
	require.Equal(t, ActionNone, res.Action)

	// ファイルだけの検査でも、仕様上必須の texts は [] で送る。
	require.Equal(t, []any{}, got["texts"])
	require.Equal(t, []any{"aW1n"}, got["images"])
	require.Equal(t, []any{
		map[string]any{
			"uri":       "file:///doc.pdf",
			"mime_type": "application/pdf",
			"data":      "JVBERg==",
		},
		map[string]any{"data": "cmF3"},
	}, got["files"])
}

// ファイルが無ければ、images / files のキーは送らない（従来のリクエストと同じ）。
func TestHTTPGuardrail_NoFiles(t *testing.T) {
	var got map[string]any
	g := newGuardrailStub(t, http.StatusOK, `{"action":"NONE"}`, &got, nil)
	_, err := g.Apply(t.Context(), Request{Texts: []string{"x"}, InputType: InputTypeRequest})
	require.NoError(t, err)
	require.NotContains(t, got, "images")
	require.NotContains(t, got, "files")
}

// ガードレールが画像の書き換えを返したら FilesRewritten を立てる。送った画像を
// そのまま返しただけなら、書き換えではない。
func TestHTTPGuardrail_FilesRewritten(t *testing.T) {
	req := Request{
		Texts:     []string{"hello"},
		Files:     []File{{MIMEType: "image/png", Data: []byte("img")}},
		InputType: InputTypeResponse,
	}
	for _, tc := range []struct {
		name string
		body string
		want bool
	}{
		{name: "rewritten image", want: true,
			body: `{"action":"GUARDRAIL_INTERVENED","texts":["hello"],"images":["bWFza2Vk"]}`},
		{name: "echoed image", want: false,
			body: `{"action":"GUARDRAIL_INTERVENED","texts":["hi"],"images":["aW1n"]}`},
		{name: "no images", want: false,
			body: `{"action":"GUARDRAIL_INTERVENED","texts":["hi"]}`},
		// 空の images は「画像をすべて取り除いた」なので、元の画像をそのまま通さない。
		{name: "removed images", want: true,
			body: `{"action":"GUARDRAIL_INTERVENED","texts":["hi"],"images":[]}`},
		// テキストを変えていなければ、書き換えたいのは画像しかない。
		{name: "unchanged text without images", want: true,
			body: `{"action":"GUARDRAIL_INTERVENED","texts":["hello"]}`},
		{name: "unchanged text with an echoed image", want: false,
			body: `{"action":"GUARDRAIL_INTERVENED","texts":["hello"],"images":["aW1n"]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newGuardrailStub(t, http.StatusOK, tc.body, nil, nil)
			res, err := g.Apply(t.Context(), req)
			require.NoError(t, err)
			require.Equal(t, ActionIntervened, res.Action)
			require.Equal(t, tc.want, res.FilesRewritten)
		})
	}

	// テキストを送っていないか、変えていなければ、書き換えの対象はファイルしかない。送った画像を
	// そのまま返したときだけ、書き換えではない。
	for _, tc := range []struct {
		name  string
		texts []string
		files []File
		body  string
		want  bool
	}{
		{name: "only a document", files: []File{{MIMEType: "application/pdf", Data: []byte("%PDF")}},
			body: `{"action":"GUARDRAIL_INTERVENED"}`, want: true},
		{name: "text and a document", texts: []string{"hello"},
			files: []File{{MIMEType: "application/pdf", Data: []byte("%PDF")}},
			body:  `{"action":"GUARDRAIL_INTERVENED","texts":["hello"]}`, want: true},
		{name: "masked text and a document", texts: []string{"hello"},
			files: []File{{MIMEType: "application/pdf", Data: []byte("%PDF")}},
			body:  `{"action":"GUARDRAIL_INTERVENED","texts":["hi"]}`, want: false},
		{name: "only an image", files: req.Files,
			body: `{"action":"GUARDRAIL_INTERVENED"}`, want: true},
		{name: "only an echoed image", files: req.Files,
			body: `{"action":"GUARDRAIL_INTERVENED","images":["aW1n"]}`, want: false},
		// 何も送っていなければ、書き換える対象が無い。
		{name: "nothing sent",
			body: `{"action":"GUARDRAIL_INTERVENED"}`, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newGuardrailStub(t, http.StatusOK, tc.body, nil, nil)
			res, err := g.Apply(t.Context(), Request{
				Texts: tc.texts, Files: tc.files, InputType: InputTypeResponse,
			})
			require.NoError(t, err)
			require.Equal(t, tc.want, res.FilesRewritten)
		})
	}
}

// 種類の申告が画像でなくても、中身が画像なら images で送る。種類は検査対象の自己申告
// なので、申告だけで振り分けると、images しか読まないガードレールの検査を外せてしまう。
func TestHTTPGuardrail_ImageDetectedFromContent(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	var got map[string]any
	g := newGuardrailStub(t, http.StatusOK, `{"action":"NONE"}`, &got, nil)
	_, err := g.Apply(t.Context(), Request{
		Files: []File{
			{MIMEType: "application/octet-stream", Data: png},
			{Data: png},
		},
		InputType: InputTypeResponse,
	})
	require.NoError(t, err)
	encoded := base64.StdEncoding.EncodeToString(png)
	require.Equal(t, []any{encoded, encoded}, got["images"])
	require.NotContains(t, got, "files")
}

// RTF と PDF は、テキストや画像と申告されていても、その申告のままでは送らない。
func TestHTTPGuardrail_DocumentIsNotSentAsText(t *testing.T) {
	var got map[string]any
	g := newGuardrailStub(t, http.StatusOK, `{"action":"NONE"}`, &got, nil)
	files := []File{
		{MIMEType: "text/rtf", Data: []byte(`{\rtf1 \'68\'69}`)},
		{MIMEType: "text/plain", Data: []byte("\xef\xbb\xbf\r\n{\\rt \\'68}")},
		{MIMEType: "text/plain", Data: []byte(`see {\rtf1}`)},
		{MIMEType: "image/png", Data: []byte(`{\rtf1 \'68}`)},
		{MIMEType: "text/plain", Data: []byte("%PDF-1.7\n<68>")},
		{MIMEType: "image/png", Data: []byte("\xef\xbb\xbf\r\n%PDF-1.7\n<68>")},
		{MIMEType: "text/plain", Data: []byte("see %PDF-1.7 endobj")},
	}
	_, err := g.Apply(t.Context(), Request{Files: files, InputType: InputTypeResponse})
	require.NoError(t, err)
	sent := got["files"].([]any)
	require.Len(t, sent, len(files))
	for i, want := range []string{
		"application/rtf", "application/rtf", "text/plain", "application/rtf",
		"application/pdf", "application/pdf", "text/plain",
	} {
		require.Equal(t, want, sent[i].(map[string]any)["mime_type"])
	}
	require.NotContains(t, got, "images")
	require.Equal(t, "text/rtf", files[0].MIMEType, "the original is not changed")
}

// 別のホストへのリダイレクトはたどらず、認証ヘッダーと検査中の本文を送らない。
func TestHTTPGuardrail_DoesNotFollowRedirectToAnotherHost(t *testing.T) {
	leaked := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		leaked = true
		_, _ = w.Write([]byte(`{"action":"NONE"}`))
	}))
	defer other.Close()
	srv := httptest.NewServer(http.RedirectHandler(
		other.URL+"/?token=s3cret", http.StatusTemporaryRedirect))
	defer srv.Close()

	_, err := NewHTTPGuardrail(config.GuardrailConfig{
		URL: srv.URL, Headers: map[string]string{"X-Api-Key": "secret"},
	}, nil).Apply(t.Context(), Request{Texts: []string{"x"}, InputType: InputTypeRequest})
	require.ErrorContains(t, err, "returned status 307")
	require.NotContains(t, err.Error(), "s3cret")
	require.False(t, leaked)
}

// 同じホストの中のリダイレクト（末尾の / を足すなど）は、これまでどおりたどる。
func TestHTTPGuardrail_FollowsRedirectOnSameHost(t *testing.T) {
	var got string
	mux := http.NewServeMux()
	mux.Handle("/check", http.RedirectHandler("/check/", http.StatusTemporaryRedirect))
	mux.HandleFunc("/check/", func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("X-Api-Key")
		_, _ = w.Write([]byte(`{"action":"NONE"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	res, err := NewHTTPGuardrail(config.GuardrailConfig{
		URL: srv.URL + "/check", Headers: map[string]string{"X-Api-Key": "secret"},
	}, nil).Apply(t.Context(), Request{Texts: []string{"x"}, InputType: InputTypeRequest})
	require.NoError(t, err)
	require.Equal(t, ActionNone, res.Action)
	require.Equal(t, "secret", got)
}

// 画像の目印（BMP の "BM"）で始まるだけのテキストは、画像として送らない。
func TestHTTPGuardrail_TextThatLooksLikeAnImage(t *testing.T) {
	var got map[string]any
	g := newGuardrailStub(t, http.StatusOK, `{"action":"NONE"}`, &got, nil)
	_, err := g.Apply(t.Context(), Request{
		Files:     []File{{MIMEType: "text/csv", Data: []byte("BMI,身長,体重\n")}},
		InputType: InputTypeResponse,
	})
	require.NoError(t, err)
	require.NotContains(t, got, "images")
	require.Len(t, got["files"], 1)
}
