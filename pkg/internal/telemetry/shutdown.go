package telemetry

import (
	"context"
	"log/slog"
	"time"
)

// shutdownTimeout は、終了時に残りのデータを送り終えるのを待つ時間の上限。
const shutdownTimeout = 5 * time.Second

// shutdownFunc は、provider の Shutdown を呼ぶ後始末の関数を返す。呼ばれるのは起動時の ctx が
// 終わったあとなので、独立した ctx を使う。
func shutdownFunc(shutdown func(context.Context) error) func() {
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := shutdown(ctx); err != nil {
			slog.Warn(err.Error())
		}
	}
}
