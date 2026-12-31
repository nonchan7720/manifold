package edge

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDeviceID(t *testing.T) {
	id := DeviceID("token-a")
	require.Regexp(t, `^dev_[0-9a-f]{32}$`, id)
	require.Equal(t, id, DeviceID("token-a"))
	require.NotEqual(t, id, DeviceID("token-b"))
	// ストアのキーや監査ログの指紋と突き合わせられる値にしない。
	require.NotContains(t, edgeTokenKey("token-a"), id[len("dev_"):])
}
