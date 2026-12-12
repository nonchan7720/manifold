package redis

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"time"

	"github.com/n-creativesystem/go-packages/lib/trace"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/infrastructure/store"
	"github.com/redis/go-redis/extra/redisotel/v9"
	"github.com/redis/go-redis/v9"
)

// Client represents the Redis client wrapper
type Client struct {
	client    redis.UniversalClient
	keyPrefix string
}

// prefixed returns the key as stored in Redis, with the configured prefix applied.
func (c *Client) prefixed(key string) string {
	return c.keyPrefix + key
}

// NewClient initializes a new Redis connection based on the provided configuration.
func NewClient(ctx context.Context, cfg *config.RedisConfig) (*Client, error) {
	var tlsConfig *tls.Config
	if cfg.TLS || cfg.HasTLSOptions() {
		var err error
		if tlsConfig, err = newTLSConfig(cfg); err != nil {
			return nil, err
		}
	}

	var rdb redis.UniversalClient

	switch {
	case cfg.ClusterMode:
		rdb = redis.NewClusterClient(&redis.ClusterOptions{
			Addrs:     cfg.Addrs,
			Username:  cfg.User,
			Password:  cfg.Password,
			TLSConfig: tlsConfig,
		})
	case cfg.MasterName != "":
		rdb = redis.NewFailoverClient(&redis.FailoverOptions{
			MasterName:    cfg.MasterName,
			SentinelAddrs: cfg.Addrs,
			Username:      cfg.User,
			Password:      cfg.Password,
			DB:            cfg.DB,
			TLSConfig:     tlsConfig,
		})
	default:
		var opt *redis.Options
		if cfg.URL != "" {
			// 解析に失敗した opt（nil）を NewClient に渡すと panic するので、エラーを返す。
			parsed, err := redis.ParseURL(cfg.URL)
			if err != nil {
				return nil, fmt.Errorf("invalid redis url: %w", redactURLError(err))
			}
			opt = parsed
			// rediss:// なら ParseURL が TLS を設定する。redis:// でも tls: true なら TLS で
			// 接続する（ElastiCache の転送中の暗号化など）。証明書のホスト名は、go-redis が
			// 使う tls.Dialer が接続先のアドレスから補う。
			switch {
			case opt.TLSConfig == nil:
				opt.TLSConfig = tlsConfig
			case tlsConfig != nil:
				// rediss:// の設定（URL のホスト名、skip_verify など）は残し、
				// tls_* で指定した CA、クライアント証明書、サーバー名だけを重ねる。
				mergeTLSOptions(opt.TLSConfig, tlsConfig)
			}
		} else {
			// Single node mode
			addr := "localhost:6379"
			if len(cfg.Addrs) > 0 {
				addr = cfg.Addrs[0]
			}
			opt = &redis.Options{
				Addr:      addr,
				Username:  cfg.User,
				Password:  cfg.Password,
				DB:        cfg.DB,
				TLSConfig: tlsConfig,
			}
		}
		rdb = redis.NewClient(opt)
	}

	// db.statement にはコマンド全体（キーを含む）が載る。OAuth のセッションキーなど
	// 秘匿値から作ったキーをトレースバックエンドへ送らないよう、記録しない。
	if err := redisotel.InstrumentTracing(rdb, redisotel.WithDBStatement(false)); err != nil {
		slog.WarnContext(ctx, "failed to redisotel InstrumentTracing")
	}
	if err := redisotel.InstrumentMetrics(rdb); err != nil {
		slog.WarnContext(ctx, "failed to redisotel InstrumentMetrics")
	}

	// Ping to verify connection
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if err := rdb.Ping(pingCtx).Err(); err != nil {
		return nil, fmt.Errorf("failed to connect to redis: %w", err)
	}

	return &Client{client: rdb, keyPrefix: cfg.KeyPrefix}, nil
}

// newTLSConfig は redis の設定から TLS の設定を作る。証明書のファイルは起動時に一度だけ
// 読むので、証明書を差し替えたら再起動が要る。
func newTLSConfig(cfg *config.RedisConfig) (*tls.Config, error) {
	tlsConfig := &tls.Config{
		MinVersion: tls.VersionTLS12,
		// 空なら tls.Dialer が接続先のホスト名を使う。
		ServerName: cfg.TLSServerName,
	}
	if cfg.TLSCAFile != "" {
		pem, err := os.ReadFile(cfg.TLSCAFile)
		if err != nil {
			return nil, fmt.Errorf("redis tls_ca_file: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf(
				"redis tls_ca_file: no PEM certificates found in %s", cfg.TLSCAFile,
			)
		}
		// システムの信頼ストアの代わりに、指定した CA だけで検証する。
		tlsConfig.RootCAs = pool
	}
	if cfg.TLSCertFile != "" || cfg.TLSKeyFile != "" {
		// 秘密鍵の中身はエラー文に出ない（crypto/tls はファイルの内容を含めない）。
		cert, err := tls.LoadX509KeyPair(cfg.TLSCertFile, cfg.TLSKeyFile)
		if err != nil {
			return nil, fmt.Errorf("redis tls_cert_file / tls_key_file: %w", err)
		}
		tlsConfig.Certificates = []tls.Certificate{cert}
	}
	return tlsConfig, nil
}

// mergeTLSOptions は src の CA、クライアント証明書、サーバー名のうち、指定されたものを
// dst に重ねる。
func mergeTLSOptions(dst, src *tls.Config) {
	if src.RootCAs != nil {
		dst.RootCAs = src.RootCAs
	}
	if len(src.Certificates) > 0 {
		dst.Certificates = src.Certificates
	}
	if src.ServerName != "" {
		dst.ServerName = src.ServerName
	}
}

// redactURLError は redis.ParseURL のエラーから URL を取り除く。
// url.Parse のエラー（*url.Error）は URL 全体を含み、そこにパスワードが入り得るので、
// 中身を出さない固定の文言に置き換える。go-redis 自身のエラーはスキームや DB 番号、
// クエリのオプション名だけを含むので、そのまま返す。
func redactURLError(err error) error {
	if _, ok := errors.AsType[*url.Error](err); ok {
		return errors.New("malformed URL")
	}
	return err
}

// Set stores a value with an expiration type
func (c *Client) Set(
	ctx context.Context,
	key string,
	value any,
	expiration time.Duration,
) (rErr error) {
	ctx = trace.StartSpan(ctx, "redis/Client/Set")
	defer func() { trace.EndSpan(ctx, rErr) }()

	return c.client.Set(ctx, c.prefixed(key), value, expiration).Err()
}

// SetNX stores value only when key does not exist (SET NX), and reports
// whether it did.
func (c *Client) SetNX(
	ctx context.Context, key, value string, expiration time.Duration,
) (_ bool, rErr error) {
	ctx = trace.StartSpan(ctx, "redis/Client/SetNX")
	defer func() { trace.EndSpan(ctx, rErr) }()

	return c.client.SetNX(ctx, c.prefixed(key), value, expiration).Result()
}

// compareAndDeleteScript deletes KEYS[1] only while it still holds ARGV[1],
// atomically.
var compareAndDeleteScript = redis.NewScript(`
if redis.call("GET", KEYS[1]) == ARGV[1] then
	return redis.call("DEL", KEYS[1])
end
return 0
`)

// CompareAndDelete deletes key only when its value equals value, and reports
// whether it did.
func (c *Client) CompareAndDelete(ctx context.Context, key, value string) (_ bool, rErr error) {
	ctx = trace.StartSpan(ctx, "redis/Client/CompareAndDelete")
	defer func() { trace.EndSpan(ctx, rErr) }()

	n, err := compareAndDeleteScript.Run(ctx, c.client, []string{c.prefixed(key)}, value).Int64()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// Get retrieves a string value by key
func (c *Client) Get(ctx context.Context, key string) (_ string, rErr error) {
	ctx = trace.StartSpan(ctx, "redis/Client/Get")
	defer func() { trace.EndSpan(ctx, rErr) }()

	val, err := c.client.Get(ctx, c.prefixed(key)).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return "", fmt.Errorf("key not found: %w", store.ErrNotFound)
		}
		return "", err
	}
	return val, nil
}

// Expire updates a key's TTL without changing its value
func (c *Client) Expire(ctx context.Context, key string, expiration time.Duration) (rErr error) {
	ctx = trace.StartSpan(ctx, "redis/Client/Expire")
	defer func() { trace.EndSpan(ctx, rErr) }()

	ok, err := c.client.Expire(ctx, c.prefixed(key), expiration).Result()
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("key not found: %w", store.ErrNotFound)
	}
	return nil
}

// Del removes a key
func (c *Client) Del(ctx context.Context, key string) (rErr error) {
	ctx = trace.StartSpan(ctx, "redis/Client/Del")
	defer func() { trace.EndSpan(ctx, rErr) }()

	return c.client.Del(ctx, c.prefixed(key)).Err()
}

// Close closes the Redis connection
func (c *Client) Close() error {
	return c.client.Close()
}
