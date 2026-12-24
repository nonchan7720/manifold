package client

import (
	"fmt"
	"io"
	"mime"
	"net/http"

	"github.com/nonchan7720/manifold/pkg/config"
)

// maxResponseSize は、バックエンドの応答 1 つの最大バイト数。
//
// 応答にはファイルも載る。base64 にすると 4/3 倍になるので、50MB を超えるファイルを返す
// バックエンドでも余裕があるように、入力ファイルの既定の上限に揃えている。
const maxResponseSize = config.DefaultFileFetchMaxSize

// LimitResponseBody は、resp のボディから limit バイトまでしか読めないようにする。超えたら
// Read がエラーを返す。圧縮された応答は、展開後のバイト数で数える。
//
// 応答は、SDK も含めて読み切ってからメモリ上で処理する。上限が無いと、相手が大きな応答
// （圧縮で小さく見えるものを含む）を 1 つ返すだけで、ゲートウェイのメモリを使い切れる。
func LimitResponseBody(resp *http.Response, limit int64) {
	resp.Body = &limitedBody{ReadCloser: resp.Body, limit: limit, remaining: limit}
}

type limitedBody struct {
	io.ReadCloser
	limit, remaining int64
}

func (b *limitedBody) Read(p []byte) (int, error) {
	if b.remaining < 0 {
		return 0, b.tooLarge()
	}
	n, err := b.ReadCloser.Read(p)
	b.remaining -= int64(n)
	if b.remaining < 0 {
		return 0, b.tooLarge()
	}
	return n, err
}

func (b *limitedBody) tooLarge() error {
	return fmt.Errorf("response body exceeds %d bytes", b.limit)
}

type responseLimitRoundTripper struct {
	base             http.RoundTripper
	limit            int64
	allowEventStream bool
}

// NewResponseLimitRoundTripper は、応答のボディを maxResponseSize までに制限する RoundTripper を
// 返す。
//
// allowEventStream が真なら、成功した text/event-stream の応答は制限しない。接続を保ったまま
// 送り続けるストリームなので、合計では測れないため。イベントごとに大きさを制限して読む
// クライアント（go-sdk の StreamableClientTransport）にだけ使うこと。
func NewResponseLimitRoundTripper(base http.RoundTripper, allowEventStream bool) http.RoundTripper {
	return &responseLimitRoundTripper{
		base: base, limit: maxResponseSize, allowEventStream: allowEventStream,
	}
}

func (rt *responseLimitRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := rt.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if !rt.allowEventStream || !isEventStream(resp) {
		LimitResponseBody(resp, rt.limit)
	}
	return resp, nil
}

func isEventStream(resp *http.Response) bool {
	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	return err == nil && mediaType == "text/event-stream" && resp.StatusCode/100 == 2
}
