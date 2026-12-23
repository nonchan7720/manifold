package oastomcptool

import (
	"fmt"
	"io"
	"net/http"
)

const (
	// maxUpstreamResponseSize は、ツール呼び出しに対する上流の応答 1 つの最大バイト数。
	maxUpstreamResponseSize = 100 << 20
	// maxSpecSize は、http(s) で取得する spec（外部 $ref の文書を含む）1 つの最大バイト数。
	maxSpecSize = 50 << 20
)

// readBody は resp のボディを読み切る。limit バイトを超えるならエラーを返す。
//
// 応答はすべてメモリに載せるので、上限が無いと、上流が大きな応答（圧縮で小さく見えるものを
// 含む）を返すだけでゲートウェイのメモリを使い切れる。
func readBody(resp *http.Response, limit int64) ([]byte, error) {
	if resp.ContentLength > limit {
		return nil, bodyTooLargeError(limit)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, bodyTooLargeError(limit)
	}
	return body, nil
}

func bodyTooLargeError(limit int64) error {
	return fmt.Errorf("response body exceeds %d bytes", limit)
}
