package sqlite

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// 運用者が待つ時間を指定していれば、その値を使う。
func TestNewClient_BusyTimeout(t *testing.T) {
	for query, want := range map[string]int{
		"":                             5000,
		"?mode=rwc":                    5000,
		"?_timeout=1234":               1234,
		"?_busy_timeout=1234":          1234,
		"?_pragma=busy_timeout(1234)":  1234,
		"?_pragma=busy_timeout%3D1234": 1234,
		"?mode=rwc&_timeout=0":         0,
	} {
		t.Run(query, func(t *testing.T) {
			c, err := NewClient(t.Context(), filepath.Join(t.TempDir(), "kv.db")+query)
			require.NoError(t, err)
			defer c.Close()
			var got int
			require.NoError(t,
				c.db.QueryRowContext(t.Context(), "PRAGMA busy_timeout").Scan(&got))
			require.Equal(t, want, got)
		})
	}
}
