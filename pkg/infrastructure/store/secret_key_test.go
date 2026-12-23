package store

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSecretKey(t *testing.T) {
	key := SecretKey("edge:token:", "s3cr3t-token")

	// 秘匿値を含まず、SHA-256 の 16 進（64 文字）で終わる。
	require.NotContains(t, key, "s3cr3t-token")
	require.Len(t, strings.TrimPrefix(key, "sha256/edge:token:"), 64)
	require.True(t, strings.HasPrefix(key, SecretKeyPrefix("edge:token:")))

	// 同じ入力からは同じキー、違う秘匿値・違う prefix からは違うキー。
	require.Equal(t, key, SecretKey("edge:token:", "s3cr3t-token"))
	require.NotEqual(t, key, SecretKey("edge:token:", "other"))
	require.NotEqual(t, key, SecretKey("edge:pairing_code:", "s3cr3t-token"))
}

// 旧形式のキー（prefix + 秘匿値）と名前空間が重ならない。ハッシュ済みキーの後半を
// 秘匿値として渡しても、旧形式のキーはハッシュ済みキーにならない。
func TestSecretKey_DoesNotCollideWithLegacyKey(t *testing.T) {
	const prefix = "edge:token:"
	hashed := SecretKey(prefix, "token")
	suffix := strings.TrimPrefix(hashed, SecretKeyPrefix(prefix))

	require.NotEqual(t, hashed, prefix+suffix)
	require.False(t, strings.HasPrefix(prefix+"anything", hashedSecretKeyPrefix))
}
