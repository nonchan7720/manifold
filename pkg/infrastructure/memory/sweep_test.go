package memory

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

// 期限が切れた後に一度も引かれないキーも、次の書き込みで捨てる。
func TestClient_SweepsExpiredEntries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, err := NewClient(t.Context())
		require.NoError(t, err)
		require.NoError(t, c.Set(t.Context(), "abandoned", "v", time.Minute))
		require.NoError(t, c.Set(t.Context(), "alive", "v", time.Hour))

		time.Sleep(2 * time.Minute)
		_, err = c.SetIfAbsent(t.Context(), "new", "v", time.Minute)
		require.NoError(t, err)
		require.NotContains(t, c.data, "abandoned")
		require.Contains(t, c.data, "alive")

		time.Sleep(2 * time.Minute)
		require.NoError(t, c.Set(t.Context(), "newer", "v", time.Minute))
		require.Len(t, c.data, 2)
	})
}
