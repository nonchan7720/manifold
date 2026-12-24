package guardrail

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/stretchr/testify/require"
)

// fakeBedrock は ApplyGuardrail の入力を記録し、テキストごとに fn の結果を返す。
type fakeBedrock struct {
	mu     sync.Mutex
	inputs []*bedrockruntime.ApplyGuardrailInput
	fn     func(text string) (*bedrockruntime.ApplyGuardrailOutput, error)
	// ctxFn は、ctx を見るときに fn の代わりに使う。
	ctxFn func(ctx context.Context, text string) (*bedrockruntime.ApplyGuardrailOutput, error)
}

func (f *fakeBedrock) ApplyGuardrail(
	ctx context.Context, in *bedrockruntime.ApplyGuardrailInput, _ ...func(*bedrockruntime.Options),
) (*bedrockruntime.ApplyGuardrailOutput, error) {
	f.mu.Lock()
	f.inputs = append(f.inputs, in)
	f.mu.Unlock()
	text := in.Content[0].(*types.GuardrailContentBlockMemberText).Value.Text
	if f.ctxFn != nil {
		return f.ctxFn(ctx, aws.ToString(text))
	}
	return f.fn(aws.ToString(text))
}

// anonymizeEmail は "@" を含むテキストを機密情報フィルタの ANONYMIZED として書き換える。
func anonymizeEmail(text string) (*bedrockruntime.ApplyGuardrailOutput, error) {
	if !strings.Contains(text, "@") {
		return &bedrockruntime.ApplyGuardrailOutput{Action: types.GuardrailActionNone}, nil
	}
	return &bedrockruntime.ApplyGuardrailOutput{
		Action:  types.GuardrailActionGuardrailIntervened,
		Outputs: []types.GuardrailOutputContent{{Text: aws.String(`{"email":"{EMAIL}"}`)}},
		Assessments: []types.GuardrailAssessment{{
			SensitiveInformationPolicy: &types.GuardrailSensitiveInformationPolicyAssessment{
				PiiEntities: []types.GuardrailPiiEntityFilter{{
					Action: types.GuardrailSensitiveInformationPolicyActionAnonymized,
					Type:   types.GuardrailPiiEntityTypeEmail,
				}},
			},
		}},
	}, nil
}

// bedrockClient は BedrockHandler を立て、それを呼ぶ HTTPGuardrail を返す。
func bedrockClient(t *testing.T, f *fakeBedrock) *HTTPGuardrail {
	t.Helper()
	mux := http.NewServeMux()
	mux.Handle("POST "+APIPath, NewBedrockHandler(
		f, "gr-123", "1", DefaultBedrockMaxRequestBytes,
	))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return NewHTTPGuardrail(config.GuardrailConfig{URL: srv.URL + APIPath}, srv.Client())
}

func TestBedrockHandler_Anonymized(t *testing.T) {
	f := &fakeBedrock{fn: anonymizeEmail}
	g := bedrockClient(t, f)

	res, err := g.Apply(t.Context(), Request{
		Texts:     []string{`{"id":1}`, `{"email":"a@example.com"}`},
		InputType: InputTypeRequest,
	})
	require.NoError(t, err)
	require.Equal(t, ActionIntervened, res.Action)
	// texts は入力と同じ順序で、変更の無いものは元のまま返る。
	require.Equal(t, []string{`{"id":1}`, `{"email":"{EMAIL}"}`}, res.Texts)

	require.Len(t, f.inputs, 2)
	for _, in := range f.inputs {
		require.Equal(t, "gr-123", aws.ToString(in.GuardrailIdentifier))
		require.Equal(t, "1", aws.ToString(in.GuardrailVersion))
		require.Equal(t, types.GuardrailContentSourceInput, in.Source)
	}
}

func TestBedrockHandler_None(t *testing.T) {
	f := &fakeBedrock{fn: anonymizeEmail}
	res, err := bedrockClient(t, f).Apply(t.Context(), Request{
		Texts: []string{`{"id":1}`}, InputType: InputTypeResponse,
	})
	require.NoError(t, err)
	require.Equal(t, Result{Action: ActionNone}, res)
	require.Equal(t, types.GuardrailContentSourceOutput, f.inputs[0].Source)
}

func TestBedrockHandler_Blocked(t *testing.T) {
	for _, tc := range []struct {
		name       string
		out        *bedrockruntime.ApplyGuardrailOutput
		wantReason string
	}{
		{
			name: "blocking policy",
			out: &bedrockruntime.ApplyGuardrailOutput{
				Action:       types.GuardrailActionGuardrailIntervened,
				ActionReason: aws.String("Guardrail blocked."),
				Outputs:      []types.GuardrailOutputContent{{Text: aws.String("Sorry.")}},
				Assessments: []types.GuardrailAssessment{{
					ContentPolicy: &types.GuardrailContentPolicyAssessment{
						Filters: []types.GuardrailContentFilter{{
							Action: types.GuardrailContentPolicyActionBlocked,
						}},
					},
				}},
			},
			wantReason: "Guardrail blocked.",
		},
		{
			name: "intervened without outputs",
			out: &bedrockruntime.ApplyGuardrailOutput{
				Action: types.GuardrailActionGuardrailIntervened,
			},
			wantReason: "blocked by guardrail",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeBedrock{fn: func(string) (*bedrockruntime.ApplyGuardrailOutput, error) {
				return tc.out, nil
			}}
			res, err := bedrockClient(t, f).Apply(t.Context(), Request{
				Texts: []string{"x"}, InputType: InputTypeRequest,
			})
			require.NoError(t, err)
			require.Equal(t, Result{Action: ActionBlocked, BlockedReason: tc.wantReason}, res)
		})
	}
}

// 拒否と失敗の両方があれば、拒否を返す。拒否と決まったら、残りを待たない。
func TestBedrockHandler_BlockedWins(t *testing.T) {
	blocked := &bedrockruntime.ApplyGuardrailOutput{
		Action: types.GuardrailActionGuardrailIntervened,
	}
	apply := func(
		t *testing.T,
		fn func(ctx context.Context, text string) (*bedrockruntime.ApplyGuardrailOutput, error),
	) {
		t.Helper()
		res, err := bedrockClient(t, &fakeBedrock{ctxFn: fn}).Apply(t.Context(), Request{
			Texts: []string{"other", "bad"}, InputType: InputTypeRequest,
		})
		require.NoError(t, err)
		require.Equal(t, ActionBlocked, res.Action)
	}
	t.Run("over a failure", func(t *testing.T) {
		started, failed := make(chan struct{}), make(chan struct{})
		apply(t, func(
			_ context.Context, text string,
		) (*bedrockruntime.ApplyGuardrailOutput, error) {
			if text == "bad" {
				close(started)
				<-failed
				return blocked, nil
			}
			<-started
			defer close(failed)
			return nil, errors.New("ThrottlingException")
		})
	})
	t.Run("without waiting", func(t *testing.T) {
		started := make(chan struct{})
		apply(t, func(
			ctx context.Context, text string,
		) (*bedrockruntime.ApplyGuardrailOutput, error) {
			if text == "bad" {
				<-started
				return blocked, nil
			}
			close(started)
			select {
			case <-ctx.Done():
			case <-time.After(10 * time.Second):
				t.Error("the other text was not canceled")
			}
			return nil, ctx.Err()
		})
	})
}

// 1 件が失敗したら、残りは送らない。
func TestBedrockHandler_StopsAfterFailure(t *testing.T) {
	f := &fakeBedrock{fn: func(string) (*bedrockruntime.ApplyGuardrailOutput, error) {
		return nil, errors.New("ThrottlingException")
	}}
	_, err := bedrockClient(t, f).Apply(t.Context(), Request{
		Texts: make([]string, 100), InputType: InputTypeRequest,
	})
	require.Error(t, err)
	require.LessOrEqual(t, len(f.inputs), bedrockApplyConcurrency)
}

func TestBedrockHandler_Errors(t *testing.T) {
	f := &fakeBedrock{fn: func(string) (*bedrockruntime.ApplyGuardrailOutput, error) {
		return nil, errors.New("AccessDeniedException")
	}}
	_, err := bedrockClient(t, f).Apply(t.Context(), Request{
		Texts: []string{"x"}, InputType: InputTypeRequest,
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "returned status 502")

	h := NewBedrockHandler(f, "gr-123", "1", DefaultBedrockMaxRequestBytes)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(
		t.Context(), http.MethodPost, APIPath, strings.NewReader("nope"),
	))
	require.Equal(t, http.StatusBadRequest, rec.Code)

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, APIPath, nil))
	require.Equal(t, http.StatusMethodNotAllowed, rec.Code)
}

// サイドカーはファイルを検査しないが、guardrail.files を有効にすると本文に含まれて届く。
// ゲートウェイの既定の上限までのファイルで失敗しない。
func TestBedrockHandler_AcceptsLargeFile(t *testing.T) {
	require.Greater(t, DefaultBedrockMaxRequestBytes,
		base64.StdEncoding.EncodedLen(config.DefaultGuardrailFilesMaxBytes))

	f := &fakeBedrock{fn: anonymizeEmail}
	res, err := bedrockClient(t, f).Apply(t.Context(), Request{
		Texts:     []string{`{"id":1}`},
		Files:     []File{{URI: "a.bin", Data: make([]byte, 20<<20)}},
		InputType: InputTypeResponse,
	})
	require.NoError(t, err)
	require.Equal(t, ActionNone, res.Action)
}

func TestBedrockHandler_RequestTooLarge(t *testing.T) {
	h := NewBedrockHandler(&fakeBedrock{fn: anonymizeEmail}, "gr-123", "1", 64)
	body := `{"texts":["` + strings.Repeat("a", 64) + `"]}`
	req := httptest.NewRequestWithContext(
		t.Context(), http.MethodPost, APIPath, strings.NewReader(body),
	)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
}

// 書き換えた応答には送ったテキストがすべて載る。エスケープの仕方が違って膨らんでも受け取れる。
func TestHTTPGuardrail_LargeRewrittenResponse(t *testing.T) {
	text := strings.Repeat("a", 4<<20)
	escaped := `{"action":"GUARDRAIL_INTERVENED","texts":["` + strings.Repeat(
		`\u0061`,
		len(text),
	) + `"]}`
	g := newGuardrailStub(t, http.StatusOK, escaped, nil, nil)
	res, err := g.Apply(t.Context(), Request{Texts: []string{text}})
	require.NoError(t, err)
	require.True(t, res.Texts[0] == text)
}

func TestHTTPGuardrail_ResponseTooLarge(t *testing.T) {
	g := newGuardrailStub(
		t, http.StatusOK, `{"action":"NONE"}`+strings.Repeat(" ", 17<<20), nil, nil,
	)
	// files は応答に載らないので、大きなファイルを送っても上限は増えない。
	pdf := File{MIMEType: "application/pdf", Data: append([]byte("%PDF-"), make([]byte, 4<<20)...)}
	_, err := g.Apply(t.Context(), Request{Texts: []string{"x"}, Files: []File{pdf}})
	require.ErrorContains(t, err, "response exceeds")
}

func TestHTTPGuardrail_LargeImageReturned(t *testing.T) {
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 16<<20)...)
	g := newGuardrailStub(
		t,
		http.StatusOK,
		`{"action":"GUARDRAIL_INTERVENED","texts":["y"],"images":["`+
			base64.StdEncoding.EncodeToString(png)+`"]}`,
		nil,
		nil,
	)
	res, err := g.Apply(t.Context(), Request{
		Texts: []string{"x"}, Files: []File{{MIMEType: "image/png", Data: png}},
	})
	require.NoError(t, err)
	require.Equal(t, []string{"y"}, res.Texts)
	require.False(t, res.FilesRewritten)
}
