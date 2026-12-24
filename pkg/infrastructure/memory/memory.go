package memory

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/nonchan7720/manifold/pkg/infrastructure/store"
)

type entry struct {
	value     string
	expiresAt time.Time
}

// Client はプロセス内メモリを使ったキーバリューストアの実装。
// 外部サービス不要で動作するが、プロセス終了とともにデータは失われる。
type Client struct {
	mu        sync.Mutex
	data      map[string]entry
	nextSweep time.Time
}

// sweepInterval は、期限切れのエントリをまとめて捨てる最短の間隔。
const sweepInterval = time.Minute

// NewClient はインメモリのClientを生成する。
func NewClient(_ context.Context) (*Client, error) {
	return &Client{
		data: make(map[string]entry),
	}, nil
}

// Set はキーに値をTTL付きで保存する。
func (c *Client) Set(_ context.Context, key string, value any, expiration time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sweepLocked()
	c.data[key] = newEntry(value, expiration)
	return nil
}

// sweepLocked は、前回から sweepInterval が過ぎていれば、期限切れのエントリを捨てる。
// Get は引かれたキーしか捨てないので、二度と引かれないキー（途中でやめたログインのセッション、
// 送信元 IP ごとのカウンタなど）は、これが無いとプロセスが終わるまで残る。
// 書き込みのときに行うので、専用のゴルーチンは要らない（書き込みが無ければ増えもしない）。
func (c *Client) sweepLocked() {
	now := time.Now()
	if now.Before(c.nextSweep) {
		return
	}
	c.nextSweep = now.Add(sweepInterval)
	for key, e := range c.data {
		if now.After(e.expiresAt) {
			delete(c.data, key)
		}
	}
}

// SetIfAbsent はキーが存在しないか期限切れのときだけ、値をTTL付きで保存する。
func (c *Client) SetIfAbsent(
	_ context.Context,
	key string,
	value any,
	expiration time.Duration,
) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.data[key]; ok && !time.Now().After(e.expiresAt) {
		return false, nil
	}
	c.sweepLocked()
	c.data[key] = newEntry(value, expiration)
	return true, nil
}

func newEntry(value any, expiration time.Duration) entry {
	var strValue string
	switch v := value.(type) {
	case string:
		strValue = v
	case []byte:
		strValue = string(v)
	default:
		strValue = fmt.Sprintf("%v", v)
	}
	return entry{value: strValue, expiresAt: time.Now().Add(expiration)}
}

// Get はキーに対応する値を返す。キーが存在しないか期限切れの場合はエラーを返す。
func (c *Client) Get(_ context.Context, key string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	e, ok := c.data[key]
	if !ok {
		return "", fmt.Errorf("key not found: %w", store.ErrNotFound)
	}
	if time.Now().After(e.expiresAt) {
		delete(c.data, key)
		return "", fmt.Errorf("key not found: %w", store.ErrNotFound)
	}
	return e.value, nil
}

// Expire はキーの値を変更せずTTLだけを更新する。キーが存在しないか期限切れの場合はエラーを返す。
func (c *Client) Expire(_ context.Context, key string, expiration time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	e, ok := c.data[key]
	if !ok || time.Now().After(e.expiresAt) {
		delete(c.data, key)
		return fmt.Errorf("key not found: %w", store.ErrNotFound)
	}
	e.expiresAt = time.Now().Add(expiration)
	c.data[key] = e
	return nil
}

// Del はキーを削除する。
func (c *Client) Del(_ context.Context, key string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.data, key)
	return nil
}

// Close は何もせずnilを返す。
func (c *Client) Close() error {
	return nil
}
