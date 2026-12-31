package util

import (
	"testing"

	"github.com/stretchr/testify/require"
)

const testMediaID = "01931b1e-7c4a-7000-8000-0123456789ab.pdf"

// 保存したファイルは、ID を知っていれば認証なしで取得できるので、ログとトレースに ID を残さない。
func TestRedactMediaID(t *testing.T) {
	for _, tt := range []struct{ name, in, want string }{
		{"path", "/media/download/" + testMediaID, "/media/download/REDACTED"},
		{"trailing slash", "/media/download/" + testMediaID + "/", "/media/download/REDACTED/"},
		{
			"repeated path", "/media/download/media/download/" + testMediaID,
			"/media/download/media/download/REDACTED",
		},
		{"repeated slashes", "//media//download//" + testMediaID, "//media//download//REDACTED"},
		{
			"url in text",
			"open https://gw.example/x/media/download/" + testMediaID + "?a=1 now",
			"open https://gw.example/x/media/download/REDACTED?a=1 now",
		},
		{
			"escaped url",
			"next=https%3A%2F%2Fgw.example%2Fmedia%2Fdownload%2F" + testMediaID + "&a=1",
			"next=https%3A%2F%2Fgw.example%2Fmedia%2Fdownload%2FREDACTED&a=1",
		},
		{
			"double escaped url",
			"%252fmedia%252fdownload%252f" + testMediaID,
			"%252fmedia%252fdownload%252fREDACTED",
		},
		{
			"escaped slashes in json",
			`{"url":"https:\/\/gw.example\/media\/download\/` + testMediaID + `","n":1}`,
			`{"url":"https:\/\/gw.example\/media\/download\/REDACTED","n":1}`,
		},
		{"several", "/media/download/a.png,/media/download/b.png", "/media/download/REDACTED,/media/download/REDACTED"},
		{"route pattern", "/media/download/{id}", "/media/download/{id}"},
		{"no id", "/media/download/", "/media/download/"},
		{"other path", "/media/downloads/" + testMediaID, "/media/downloads/" + testMediaID},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := RedactMediaID(tt.in)
			require.Equal(t, tt.want, got)
			require.Equal(t, got, RedactMediaID(got))
		})
	}
}

// storage.hostURL が未設定なら、ツールの結果に S3 の署名付き URL が載る。その ID でも
// /media/download/{id} から取得できる。
func TestRedactMediaID_PresignedURL(t *testing.T) {
	const query = "X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Expires=3600&x-id=GetObject"
	const otherID = "01931b1e-7c4a-7000-8000-ffffffffffff.pdf"
	for _, tt := range []struct{ name, in, want string }{
		{
			"path style", "http://s3.example/bkt/files/" + testMediaID + "?" + query,
			"http://s3.example/bkt/files/REDACTED?" + query,
		},
		{
			"virtual host in text", `Get "https://bkt.s3.amazonaws.com/a/b/` + testMediaID + "?" + query + `": EOF`,
			`Get "https://bkt.s3.amazonaws.com/a/b/REDACTED?` + query + `": EOF`,
		},
		{
			"no extension", "https://b.example/files/" + testMediaID[:36] + "?" + query,
			"https://b.example/files/REDACTED?" + query,
		},
		{
			"compound extension", "https://b.example/files/" + testMediaID[:36] + ".tar.gz?" + query,
			"https://b.example/files/REDACTED?" + query,
		},
		{
			"escaped url", "url=https%3A%2F%2Fb.example%2Ffiles%2F" + testMediaID + "%3FX-Amz-Algorithm%3Da",
			"url=https%3A%2F%2Fb.example%2Ffiles%2FREDACTED%3FX-Amz-Algorithm%3Da",
		},
		{
			"double escaped url", "%252Ffiles%252F" + testMediaID + "%253FX-Amz-Algorithm%253Da",
			"%252Ffiles%252FREDACTED%253FX-Amz-Algorithm%253Da",
		},
		{
			"escaped slashes in json", `"https:\/\/b.example\/files\/` + testMediaID + `?X-Amz-Date=1"`,
			`"https:\/\/b.example\/files\/REDACTED?X-Amz-Date=1"`,
		},
		{
			"same id elsewhere", "copy files/" + testMediaID + " to https://b.example/" + testMediaID + "/" +
				testMediaID + "?" + query + ": " + testMediaID[:36] + " exists",
			"copy files/REDACTED.pdf to https://b.example/REDACTED.pdf/REDACTED?" + query + ": REDACTED exists",
		},
		{
			"same id right after another uuid", "https://b.example/" + otherID[:36] + "." + testMediaID[:36] + "/" +
				testMediaID + "?" + query,
			"https://b.example/" + otherID[:36] + ".REDACTED/REDACTED?" + query,
		},
		{
			"same id overlapping another uuid", "11111111-2222-3333-4444-5555" + testMediaID[:36] + " " +
				"https://b.example/" + testMediaID + "?" + query,
			"11111111-2222-3333-4444-5555REDACTED https://b.example/REDACTED?" + query,
		},
		{
			"id of another file", "https://b.example/files/" + testMediaID + "?X-Amz-Date=1 " + otherID,
			"https://b.example/files/REDACTED?X-Amz-Date=1 " + otherID,
		},
		{
			"unsigned url", "https://api.example/orders/" + testMediaID + "?v=1",
			"https://api.example/orders/" + testMediaID + "?v=1",
		},
		{
			"other object name", "https://b.example/reports/2026.csv?" + query,
			"https://b.example/reports/2026.csv?" + query,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := RedactMediaID(tt.in)
			require.Equal(t, tt.want, got)
			require.Equal(t, got, RedactMediaID(got))
		})
	}
}

func TestRedactRequestURI_MediaID(t *testing.T) {
	for _, tt := range []struct{ name, in, want string }{
		{"path", "/media/download/" + testMediaID, "/media/download/REDACTED"},
		{
			"keeps query", "/media/download/" + testMediaID + "?v=1&token=t",
			"/media/download/REDACTED?token=REDACTED&v=1",
		},
		{"escaped route", "/medi%61/download/" + testMediaID, "/media/download/REDACTED"},
		{"escaped id", "/media/download/%30" + testMediaID[1:], "/media/download/REDACTED"},
		{"query value", "/x?next=%2Fmedia%2Fdownload%2F" + testMediaID, "/x?next=%2Fmedia%2Fdownload%2FREDACTED"},
		{"other escaped path is unchanged", "/a%20b/c%2Fd?x=1", "/a%20b/c%2Fd?x=1"},
		{"broken escape", "/media/download/" + testMediaID + "%zz", "/media/download/REDACTED"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.want, RedactRequestURI(tt.in))
		})
	}
}

func TestURLRedactor_MediaID(t *testing.T) {
	const rawURL = "https://gw.example/media/download/" + testMediaID
	for name, r := range map[string]*URLRedactor{
		"nil": nil, "configured": NewURLRedactor("https://gw.example/s/SECRETKEY"),
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, "https://gw.example/media/download/REDACTED", r.URL(rawURL))
			require.Equal(
				t,
				"GET https://gw.example/media/download/REDACTED: EOF",
				r.Text("GET "+rawURL+": EOF"),
			)
			require.NotContains(t, r.Query("url="+rawURL), testMediaID)
		})
	}
	// 応答にも使う RedactText は、ダウンロード URL を変えない。
	require.Equal(t, rawURL, RedactText(rawURL))
}
