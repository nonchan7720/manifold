package oastomcptool

import (
	"fmt"
	"net/http"
)

// UpstreamHTTPError は、上流 API が 4xx/5xx を返したことを表すエラー。
//
// ToolFunc は上流の応答ボディと Content-Type を呼び出し側へ渡す必要があるため、
// これらを Body / ContentType に持たせる。Error() にはステータスだけを含め、
// ボディは含めない（ログやトレースのスパンにボディが載らないようにするため）。
type UpstreamHTTPError struct {
	StatusCode  int
	Body        []byte
	ContentType string
}

func (e *UpstreamHTTPError) Error() string {
	return fmt.Sprintf("upstream returned HTTP %d %s", e.StatusCode, http.StatusText(e.StatusCode))
}

// newUpstreamHTTPError は 400 以上の応答から UpstreamHTTPError を作る。
// ボディが空なら http.StatusText を代わりに入れる。
func newUpstreamHTTPError(statusCode int, body []byte, contentType string) *UpstreamHTTPError {
	if len(body) == 0 {
		body = []byte(http.StatusText(statusCode))
	}
	return &UpstreamHTTPError{StatusCode: statusCode, Body: body, ContentType: contentType}
}
