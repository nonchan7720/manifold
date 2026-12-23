package extract

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/stretchr/testify/require"
)

func TestNormalizeMIME(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n")
	for _, tc := range []struct {
		name     string
		declared string
		data     []byte
		want     string
	}{
		{name: "declared", declared: "Application/PDF", data: png, want: "application/pdf"},
		{name: "parameters are dropped", declared: "text/plain; charset=utf-8", want: "text/plain"},
		{
			name: "invalid parameters are ignored", data: []byte("PK\x03\x04"),
			declared: "application/vnd.ms-excel;name=見積 書.xls", want: "application/vnd.ms-excel",
		},
		{name: "empty is sniffed", data: png, want: "image/png"},
		{name: "octet-stream is sniffed", declared: "application/octet-stream", data: png, want: "image/png"},
		{name: "malformed is sniffed", declared: ";;", data: []byte("%PDF-1.7"), want: "application/pdf"},
		{name: "unknown bytes", data: []byte{0x00, 0x01}, want: "application/octet-stream"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, NormalizeMIME(tc.declared, tc.data))
		})
	}
}

// Text は、検査するテキストを返す。検査できないものは false。
func TestText(t *testing.T) {
	const secret = "秘密"
	utf16le := func(s string) []byte {
		var out []byte
		for _, u := range utf16.Encode([]rune(s)) {
			out = append(out, byte(u), byte(u>>8))
		}
		return out
	}
	utf16be := func(s string) []byte {
		out := utf16le(s)
		for i := 0; i < len(out); i += 2 {
			out[i], out[i+1] = out[i+1], out[i]
		}
		return out
	}
	for _, tc := range []struct {
		name, declared string
		data           []byte
		want           string
		wantOK         bool
	}{
		{"markdown", "text/markdown", []byte("# 見出し"), "# 見出し", true},
		{"json", "application/json", []byte(`{}`), `{}`, true},
		{"json suffix", "application/ld+json", []byte(`{}`), `{}`, true},
		{"svg", "image/svg+xml", []byte(`<svg/>`), `<svg/>`, true},
		{"declared utf-8", "text/plain; charset=UTF-8", []byte(secret), secret, true},
		{"pdf", "application/pdf", []byte("%PDF-1.7"), "", false},
		{"invalid utf-8", "text/plain", []byte{0xff, 0xff}, "", false},

		{"shift_jis", "text/csv; charset=Shift_JIS", []byte{0x94, 0xe9, 0x96, 0xa7}, secret, true},
		{
			"iso-2022-jp is valid ascii", "text/plain; charset=iso-2022-jp",
			[]byte("\x1b$BHkL)\x1b(B"), "\x1b$BHkL)\x1b(B\n" + secret, true,
		},
		{"utf-16 with a BOM", "text/plain", append([]byte{0xff, 0xfe}, utf16le("a")...), "a", true},
		{"utf-16 without a declaration", "text/plain", utf16le("secret"), "", false},
		{"charset does not match", "text/plain; charset=euc-jp", []byte{0xff, 0xff}, "", false},
		{"utf-7 is not supported", "text/plain; charset=utf-7", []byte("+eTVbxg-"), "", false},
		{"unreadable charset", "text/plain; charset", []byte("x"), "", false},
		{
			"charset next to an invalid parameter", "text/csv;name=見積.csv;charset=\"Shift_JIS\"",
			[]byte{0x94, 0xe9, 0x96, 0xa7}, secret, true,
		},
		{
			"two charsets", "text/csv;name=見積.csv;charset=utf-8;charset=utf-7",
			[]byte("x"), "", false,
		},
		{"pdf declared as text", "text/plain", []byte("%PDF-1.7"), "", false},
		{"text about pdf", "text/plain", []byte("see %PDF-1.7"), "see %PDF-1.7", true},
		{"text that looks like a bmp", "text/plain", []byte("BMW"), "BMW", true},
		{"utf-8 with a replacement character", "text/plain", []byte("a\ufffd"), "a\ufffd", true},

		// BOM は申告より優先する
		{
			"big-endian mark with charset utf-16", "text/plain; charset=utf-16",
			append([]byte{0xfe, 0xff}, utf16be("secret")...), "secret", true,
		},
		{
			"big-endian mark with charset utf-16le", "text/plain; charset=utf-16le",
			append([]byte{0xfe, 0xff}, utf16be("secret")...), "secret", true,
		},
		// どんなバイト列もデコードできる文字コード
		{
			"png", "text/plain; charset=koi8-r",
			[]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), "", false,
		},
		{"zip", "text/plain; charset=koi8-r", []byte("PK\x03\x04\x14\x00\xff"), "", false},
		{"unknown binary", "text/plain; charset=koi8-r", []byte("abc\x01\xff"), "", false},
		{"utf-16 as koi8-r", "text/plain; charset=koi8-r", utf16le("secret"), "", false},
		{
			"pdf after a newline", "text/plain; charset=koi8-r",
			[]byte("\n%PDF-1.7\n1 0 obj\n\xff\nendobj"), "", false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := Text(NewSourceFile("", tc.declared, tc.data))
			require.Equal(t, tc.wantOK, ok)
			require.Equal(t, tc.want, strings.TrimPrefix(got, "\ufeff"))
		})
	}
	// 申告が誤っていて、中身が UTF-8 でも、UTF-8 としてのテキストを検査から落とさない。
	got, ok := Text(NewSourceFile("", "text/plain; charset=iso-8859-1", []byte(secret)))
	require.True(t, ok)
	require.Contains(t, got, secret)

	// バイト順の分からない UTF-16 は、両方の順で読む。
	got, ok = Text(NewSourceFile("", "text/plain; charset=utf-16", utf16be(secret)))
	require.True(t, ok)
	require.Contains(t, got, secret)

	// 種類の分かる中身は、その種類の Extractor に渡す。
	require.Equal(t, "image/png", NewSourceFile("", "text/plain; charset=koi8-r",
		[]byte("\x89PNG\r\n\x1a\n\x00\xff")).MIMEType)
	require.Equal(t, "application/pdf",
		NewSourceFile("", "text/plain", []byte("%PDF-1.7")).MIMEType)
}

func TestStatusError(t *testing.T) {
	for _, status := range []int{400, 413, 415, 422} {
		require.ErrorIs(t, StatusError("x", status), ErrUnreadable)
	}
	for _, status := range []int{401, 403, 404, 429, 500, 503} {
		require.NotErrorIs(t, StatusError("x", status), ErrUnreadable)
	}
	require.ErrorIs(t, ErrNoTranscript, ErrUnreadable)
}

func TestMatchMIME(t *testing.T) {
	patterns := []string{"application/pdf", " Image/* "}
	require.True(t, MatchMIME(patterns, "application/pdf"))
	require.True(t, MatchMIME(patterns, "image/tiff"))
	require.False(t, MatchMIME(patterns, "audio/mpeg"))
	require.True(t, MatchMIME([]string{"*/*"}, "audio/mpeg"))
	require.False(t, MatchMIME(nil, "application/pdf"))
}

func TestTranscript(t *testing.T) {
	got, err := Transcript("  " + NoTextMarker + "\n")
	require.NoError(t, err)
	require.Empty(t, got)

	got, err = Transcript(" hello\n")
	require.NoError(t, err)
	require.Equal(t, "hello", got)

	// 何も出力されなかったら、テキスト無しとしては扱わない。
	_, err = Transcript(" \n")
	require.ErrorIs(t, err, ErrNoTranscript)
}

// 通信の失敗は種類だけにして、URL（認証用のクエリを含みうる）を残さない。
func TestRequestFailure(t *testing.T) {
	wrap := func(err error) error {
		return &url.Error{Op: "Post", URL: "https://ocr.example.com/v1?api_key=secret", Err: err}
	}
	require.Equal(t, "timed out", RequestFailure(wrap(context.DeadlineExceeded)))
	require.Equal(t, "canceled", RequestFailure(fmt.Errorf("x: %w", wrap(context.Canceled))))
	got := RequestFailure(wrap(errors.New("dial tcp: connection refused")))
	require.Equal(t, "request failed", got)
	require.NotContains(t, got, "secret")
}
