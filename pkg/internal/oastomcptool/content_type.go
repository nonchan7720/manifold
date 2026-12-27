package oastomcptool

import (
	"context"
	"slices"
	"strings"
	"sync/atomic"
)

// textualApplicationTypes はテキストとして扱う application/* の Content-Type。
var textualApplicationTypes = []string{
	"application/json",
	"application/xml",
	"application/yaml",
	// 非標準パターン
	"application/x-yaml",
	"application/yml",
}

// binaryMediaPrefixes は、接尾辞規則（+xml / +json）より優先して非テキストとして扱うメディア種別のプレフィックス。
// image/svg+xml のように XML 系の接尾辞を持つが画像として扱うべき型が、テキスト扱いされないようにする。
var binaryMediaPrefixes = []string{
	"image/",
	"audio/",
	"video/",
}

// IsTextContentType は Content-Type がテキスト系（text/*、JSON、XML、YAML 等）かを返す。
// パラメータ（; charset=utf-8 等）は無視し、大文字小文字も区別しない。
// 空文字は判定不能のためテキストとは見なさない。
// image/ audio/ video/ は、接尾辞が +xml / +json であってもテキストとは見なさない
// （例: image/svg+xml は画像として扱う）。
func IsTextContentType(contentType string) bool {
	baseType, _, _ := strings.Cut(contentType, ";")
	baseType = strings.ToLower(strings.TrimSpace(baseType))
	if baseType == "" {
		return false
	}
	for _, prefix := range binaryMediaPrefixes {
		if strings.HasPrefix(baseType, prefix) {
			return false
		}
	}
	return strings.HasPrefix(baseType, "text/") ||
		strings.HasSuffix(baseType, "+json") ||
		strings.HasSuffix(baseType, "+xml") ||
		slices.Contains(textualApplicationTypes, baseType)
}

type binaryReportKey struct{}

// WithBinaryReport は、ToolFunc に渡す ctx と、ToolFunc が返したボディがバイナリの応答だったかどうかを
// 返す関数を返す。ToolFunc の外からは正しく決められない（ステータスが分からず、呼び出し側が
// Content-Type を書き換えることがある）。
func WithBinaryReport(ctx context.Context) (_ context.Context, isBinary func() bool) {
	var report atomic.Bool
	return context.WithValue(ctx, binaryReportKey{}, &report), report.Load
}

// IsBinaryReported は、ctx で呼んだ ToolFunc が、バイナリの応答を返したかどうかを返す。
func IsBinaryReported(ctx context.Context) bool {
	report, ok := ctx.Value(binaryReportKey{}).(*atomic.Bool)
	return ok && report.Load()
}

// reportBinary は、バイナリの応答だったことを WithBinaryReport の呼び出し側へ伝える。
// spec がバイナリとする operation（declared）の、成功（2xx）かつ実際の Content-Type がテキスト系でない
// 応答だけを数える。ResponseIsBinary が 2xx の応答だけを見るのに合わせ、3xx（304 等）は数えない。
func reportBinary(ctx context.Context, declared bool, statusCode int, contentType string) {
	if !declared || statusCode >= 300 || IsTextContentType(contentType) {
		return
	}
	if report, ok := ctx.Value(binaryReportKey{}).(*atomic.Bool); ok {
		report.Store(true)
	}
}
