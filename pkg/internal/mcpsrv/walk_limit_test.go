package mcpsrv

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// truncatedSpec は、入力スキーマと応答の binary フィールドの探索がどちらも展開数の上限に達する
// operation（big）を持つ spec を返す。extra は追加する operationId。
func truncatedSpec(extra ...string) string {
	props := func(n int, f func(i int) string) string {
		parts := make([]string, n)
		for i := range n {
			parts[i] = f(i)
		}
		return strings.Join(parts, ",")
	}
	wide := props(200, func(i int) string {
		return fmt.Sprintf(`"p%d":{"$ref":"#/components/schemas/B"}`, i)
	})
	shared := props(100, func(i int) string {
		return fmt.Sprintf(`"q%d":{"type":"string"}`, i)
	}) + `,"zfile":{"type":"string","format":"binary"}`
	paths := []string{fmt.Sprintf(`"/big":{"post":{"operationId":"big",
	  "requestBody":{"content":{"application/json":{"schema":{"type":"object","properties":{%s}}}}},
	  "responses":{"200":{"description":"ok","content":{"application/json":{"schema":{
	    "type":"object","properties":{%s}}}}}}}}`, wide, wide)}
	for _, id := range extra {
		paths = append(paths, fmt.Sprintf(
			`"/%s":{"get":{"operationId":"%s","responses":{"200":{"description":"ok"}}}}`, id, id))
	}
	return fmt.Sprintf(`{"openapi":"3.0.0","info":{"title":"t","version":"1"},"paths":{%s},
	  "components":{"schemas":{"B":{"type":"object","properties":{%s}}}}}`,
		strings.Join(paths, ","), shared)
}

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &logs
}

const (
	inputSchemaTruncatedLog  = "deeper parts of the tool's input schema are shown as plain objects"
	binaryFieldsTruncatedLog = "fields beyond the limit are returned as base64 instead of a URL"
)

// 展開数の上限に達したツールは、採用したとき（起動時と、変わった spec に入れ替えたとき）だけ
// Warn ログに出す。spec が変わらない再取得では出さない。
func TestMCPServer_WarnsTruncatedTools_OnAdoptOnly(t *testing.T) {
	t.Setenv("TEST", "true") // client.HTTPClient() が httptest (127.0.0.1) を許可するために必要
	logs := captureLogs(t)
	spec := newSpecTestServer(t, truncatedSpec())
	s := newRefreshTestMCPServer(t, spec, nil)

	got := logs.String()
	require.Equal(t, 1, strings.Count(got, inputSchemaTruncatedLog), got)
	require.Equal(t, 1, strings.Count(got, binaryFieldsTruncatedLog), got)
	require.Contains(t, got, "server=api tool=big operation=\"POST /big\"")

	logs.Reset()
	changed, err := s.refreshServer(t.Context(), "api")
	require.NoError(t, err)
	require.False(t, changed)
	require.NotContains(t, logs.String(), inputSchemaTruncatedLog)
	require.NotContains(t, logs.String(), binaryFieldsTruncatedLog)

	spec.setBody(truncatedSpec("ping"))
	changed, err = s.refreshServer(t.Context(), "api")
	require.NoError(t, err)
	require.True(t, changed)
	got = logs.String()
	require.Equal(t, 1, strings.Count(got, inputSchemaTruncatedLog), got)
	require.Equal(t, 1, strings.Count(got, binaryFieldsTruncatedLog), got)
	require.NotContains(t, got, "tool=ping")
}
