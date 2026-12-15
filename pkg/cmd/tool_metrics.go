package cmd

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/config"
	domaintoolmetrics "github.com/nonchan7720/manifold/pkg/domain/toolmetrics"
	"github.com/nonchan7720/manifold/pkg/infrastructure/aws"
	"github.com/nonchan7720/manifold/pkg/infrastructure/queue"
	"github.com/nonchan7720/manifold/pkg/infrastructure/redis"
	"github.com/nonchan7720/manifold/pkg/internal/mcpsrv"
	"github.com/nonchan7720/manifold/pkg/services/toolmetrics"
)

// startToolMetrics は cfg が有効なら Recorder を起動し、停止する関数と一緒に返す。
// 無効なら Recorder は nil、停止する関数は何もしない。停止する関数は、HTTP サーバーが
// 処理中のリクエストを返し終えた後（runGatewayServer の defer）に呼ぶこと。
func startToolMetrics(
	ctx context.Context, cfg config.ToolMetricsConfig, topLevelRedis *config.RedisConfig,
) (*toolmetrics.Recorder, func(), error) {
	if !cfg.Enabled {
		return nil, func() {}, nil
	}
	rec, err := newToolMetricsRecorder(ctx, cfg, topLevelRedis)
	if err != nil {
		return nil, nil, err
	}
	stop := func() {
		// ctx はシャットダウン時点で既にキャンセル済みのため、残りの
		// イベントを送り切る猶予は独立したコンテキストで与える。
		// 猶予を超えた分は Recorder が全文を error ログに出す。
		closeCtx, cancel := context.WithTimeout(
			context.WithoutCancel(ctx), cfg.WithDefaults().ShutdownTimeout,
		)
		defer cancel()
		if err := rec.Close(closeCtx); err != nil {
			slog.ErrorContext(closeCtx,
				"tool metrics: shutdown timed out; undelivered events were logged",
				slog.Any("error", err))
		}
	}
	return rec, stop, nil
}

// newToolMetricsRecorder は cfg で設定されたキューへ tools/call のメトリクスを
// 送る Recorder を作る（cfg は有効であること）。type: redis で
// toolMetrics.redis.client が未設定の場合は topLevelRedis に接続する。
func newToolMetricsRecorder(
	ctx context.Context, cfg config.ToolMetricsConfig, topLevelRedis *config.RedisConfig,
) (*toolmetrics.Recorder, error) {
	cfg = cfg.WithDefaults()

	var pub domaintoolmetrics.Publisher
	switch cfg.Type {
	case config.ToolMetricsTypeSQS:
		awsCfg, err := aws.NewConfig(ctx)
		if err != nil {
			return nil, fmt.Errorf("tool metrics: load aws config: %w", err)
		}
		pub = queue.NewSQSPublisher(
			sqs.NewFromConfig(awsCfg), cfg.SQS.QueueURL, cfg.SQS.MessageGroupID,
		)
	case config.ToolMetricsTypeRedis:
		redisCfg := cfg.Redis.Client
		if redisCfg == nil {
			redisCfg = topLevelRedis
		}
		rdb, err := redis.NewUniversalClient(ctx, redisCfg)
		if err != nil {
			return nil, fmt.Errorf("tool metrics: %w", err)
		}
		pub = queue.NewRedisStreamPublisher(rdb, cfg.Redis.Stream, cfg.Redis.MaxLen)
	default:
		return nil, fmt.Errorf("tool metrics: unsupported type %q", cfg.Type)
	}

	return toolmetrics.NewRecorder(ctx, pub, toolmetrics.RecorderOptions{
		BufferSize:     cfg.BufferSize,
		BatchSize:      cfg.BatchSize,
		FlushInterval:  cfg.FlushInterval,
		PublishTimeout: cfg.PublishTimeout,
	}), nil
}

// toolMetricsMiddlewareFn は mcpsrv.NewToolCallEventMiddleware をサーバーごとに
// 組み込む mcp.Middleware のファクトリを返す。rec が nil なら nil を返す。
// ユーザーは authz と同じヘッダー（authz.headers.userID）から読む。
func toolMetricsMiddlewareFn(
	rec *toolmetrics.Recorder, authzCfg config.AuthzConfig, servers config.Servers,
) func(name string) []mcp.Middleware {
	if rec == nil {
		return nil
	}
	userHeader := authzCfg.WithDefaults().Headers.UserID
	return func(name string) []mcp.Middleware {
		return []mcp.Middleware{
			mcpsrv.NewToolCallEventMiddleware(name, serviceCodeOf(servers, name), userHeader, rec),
		}
	}
}
