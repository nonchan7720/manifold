package sqlite_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/nonchan7720/manifold/pkg/infrastructure/sqlite"
	"github.com/nonchan7720/manifold/pkg/infrastructure/store"
	"github.com/nonchan7720/manifold/pkg/infrastructure/store/storetest"
	"github.com/stretchr/testify/require"
)

func newTestClient(t *testing.T) *sqlite.Client {
	t.Helper()
	c, err := sqlite.NewClient(t.Context(), ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { c.Close() })
	return c
}

func TestNewClient_Memory(t *testing.T) {
	c, err := sqlite.NewClient(t.Context(), ":memory:")
	require.NoError(t, err)
	require.NotNil(t, c)
	require.NoError(t, c.Close())
}

// TestSQLiteClient_StoreContract は store.Client の共通契約を sqlite 実装で検証する。
// expires_at は秒単位なので、Expire の検証は既定の TTL（待たずに Get）で行う。
func TestSQLiteClient_StoreContract(t *testing.T) {
	storetest.Run(t, func(t *testing.T) store.Client { return newTestClient(t) }, storetest.Options{
		NegativeTTLExpires: true,
		ValueTypes:         true,
		NotFoundMessage:    true,
	})
}

func TestDeleteExpired(t *testing.T) {
	ctx := t.Context()
	c := newTestClient(t)

	require.NoError(t, c.Set(ctx, "live", "val", time.Minute))
	require.NoError(t, c.Set(ctx, "dead", "val", -time.Second))

	require.NoError(t, c.DeleteExpired(ctx))

	_, err := c.Get(ctx, "live")
	require.NoError(t, err)

	_, err = c.Get(ctx, "dead")
	require.Error(t, err)
}

func TestStartCleanup(t *testing.T) {
	ctx := t.Context()
	c := newTestClient(t)

	require.NoError(t, c.Set(ctx, "cleanup_key", "val", -time.Second))

	c.StartCleanup(ctx, 50*time.Millisecond)
	time.Sleep(200 * time.Millisecond)

	_, err := c.Get(ctx, "cleanup_key")
	require.Error(t, err)
}

// ほかのプロセスが書いている間は、すぐに失敗せずに待つ。
func TestSQLiteClient_Set_WaitsForAnotherWriter(t *testing.T) {
	for name, query := range map[string]string{"plain path": "", "path with query": "?mode=rwc"} {
		t.Run(name, func(t *testing.T) {
			// 待ち時間を指定したと見なすのは、クエリにあるときだけ。
			path := filepath.Join(t.TempDir(), "busy_timeout.db")
			c, err := sqlite.NewClient(t.Context(), path+query)
			require.NoError(t, err)
			defer c.Close()

			other, err := sql.Open("sqlite", path)
			require.NoError(t, err)
			defer other.Close()
			other.SetMaxOpenConns(1)
			_, err = other.ExecContext(t.Context(), "BEGIN IMMEDIATE")
			require.NoError(t, err)
			released := make(chan error, 1)
			go func() {
				time.Sleep(200 * time.Millisecond)
				_, err := other.ExecContext(context.Background(), "COMMIT")
				released <- err
			}()

			require.NoError(t, c.Set(t.Context(), "k", "v", time.Minute))
			require.NoError(t, <-released)
			require.FileExists(t, path)
		})
	}
}

// 運用者が待つ時間を指定していれば、既定の値で上書きしない。
func TestSQLiteClient_Set_KeepsConfiguredBusyTimeout(t *testing.T) {
	for _, query := range []string{
		"?_timeout=1", "?_busy_timeout=1", "?_pragma=busy_timeout(1)", "?_pragma=busy_timeout%3D1",
	} {
		t.Run(query, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "kv.db")
			c, err := sqlite.NewClient(t.Context(), path+query)
			require.NoError(t, err)
			defer c.Close()

			other, err := sql.Open("sqlite", path)
			require.NoError(t, err)
			defer other.Close()
			other.SetMaxOpenConns(1)
			_, err = other.ExecContext(t.Context(), "BEGIN IMMEDIATE")
			require.NoError(t, err)

			start := time.Now()
			require.Error(t, c.Set(t.Context(), "k", "v", time.Minute))
			require.Less(t, time.Since(start), 3*time.Second)
		})
	}
}
