package edge

import (
	"context"
	"errors"
	"fmt"
	"testing"

	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
	"github.com/nonchan7720/manifold/pkg/infrastructure/store"
	"github.com/stretchr/testify/require"
)

func pairDevice(t *testing.T, s *PairingService, identityKey domainedge.IdentityKey) string {
	t.Helper()
	token, err := s.ExchangeCode(t.Context(), seedPairingCode(t, s, identityKey), "")
	require.NoError(t, err)
	return token
}

func TestPairingService_RevokeDevice_RevokesOnlyThatDevice(t *testing.T) {
	s := newTestPairingService(t)
	const alice domainedge.IdentityKey = "oauth:alice"
	lost, kept := pairDevice(t, s, alice), pairDevice(t, s, alice)
	for _, token := range []string{lost, kept} {
		keys := []domainedge.IdentityKey{alice}
		require.NoError(t, s.RecordDevice(t.Context(), token, keys, "android", "SC-54G"))
	}

	// 運用者は別のプロセスから失効させる。
	operator := NewPairingService(s.store)
	revoked, err := operator.RevokeDevice(t.Context(), DeviceID(lost))
	require.NoError(t, err)
	require.Equal(t, "SC-54G", revoked.Model)
	_, err = operator.RevokeDevice(t.Context(), DeviceID(lost))
	require.NoError(t, err, "revoking twice is not an error")

	_, err = s.Authenticate(t.Context(), lost)
	require.ErrorIs(t, err, ErrInvalidToken)
	_, err = s.Authenticate(t.Context(), kept)
	require.NoError(t, err)

	// 失効した token を添えてペアリングしても、生き返らない。
	token, err := s.ExchangeCode(t.Context(), seedPairingCode(t, s, alice), lost)
	require.NoError(t, err)
	require.NotEqual(t, lost, token)

	devices, err := operator.Devices(t.Context(), alice)
	require.NoError(t, err)
	require.Len(t, devices, 2)
	require.Equal(t, DeviceID(kept), devices[0].ID)
	require.False(t, devices[0].Revoked)
	require.Equal(t, DeviceID(lost), devices[1].ID)
	require.True(t, devices[1].Revoked)
}

// 別のレプリカが、消したエントリを書き戻しても生き返らない。旧形式のキーが残っていても同じ。
func TestPairingService_RevokeDevice_StaysRevokedWhenEntryIsWrittenBack(t *testing.T) {
	for name, key := range map[string]func(string) string{
		"hashed key": edgeTokenKey, "legacy key": legacyEdgeTokenKey,
	} {
		t.Run(name, func(t *testing.T) {
			s := newTestPairingService(t)
			token := pairDevice(t, s, "oauth:alice")
			raw, err := s.store.Get(t.Context(), edgeTokenKey(token))
			require.NoError(t, err)
			require.NoError(t, s.RecordDevice(t.Context(), token, nil, "", ""))
			_, err = s.RevokeDevice(t.Context(), DeviceID(token))
			require.NoError(t, err)

			require.NoError(t, s.store.Set(t.Context(), key(token), raw, edgeTokenSlidingTTL))
			_, err = s.Authenticate(t.Context(), token)
			require.ErrorIs(t, err, ErrInvalidToken)
		})
	}
}

func TestPairingService_RevokeDevice_UnknownDevice_Error(t *testing.T) {
	s := newTestPairingService(t)
	_, err := s.RevokeDevice(t.Context(), DeviceID("never connected"))
	require.ErrorIs(t, err, ErrUnknownDevice)

	inner := s.store
	s.store = &failingGetStore{Client: inner, keyPrefix: deviceKeyPrefix, err: errors.New("down")}
	_, err = s.RevokeDevice(t.Context(), DeviceID("never connected"))
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrUnknownDevice, "a store outage is not an unknown device")
}

type failingDelStore struct{ store.Client }

func (failingDelStore) Del(context.Context, string) error { return errors.New("down") }

// 後片付けに失敗しても失効は済んでいることを、運用者が見分けられる。
func TestPairingService_RevokeDevice_CleanupFails_IsStillRevoked(t *testing.T) {
	s := newTestPairingService(t)
	token := pairDevice(t, s, "oauth:alice")
	require.NoError(t, s.RecordDevice(t.Context(), token, nil, "", ""))

	_, err := NewPairingService(failingDelStore{s.store}).RevokeDevice(t.Context(), DeviceID(token))
	require.ErrorIs(t, err, ErrRevokeIncomplete)
	_, err = s.Authenticate(t.Context(), token)
	require.ErrorIs(t, err, ErrInvalidToken)
}

func TestPairingService_RecordDevice_StoresNoToken(t *testing.T) {
	s := newTestPairingService(t)
	token := pairDevice(t, s, "oauth:alice")
	require.NoError(t, s.RecordDevice(
		t.Context(), token, []domainedge.IdentityKey{"oauth:alice"}, "android", "x"))
	raw, err := s.store.Get(t.Context(), deviceKey(DeviceID(token)))
	require.NoError(t, err)
	require.NotContains(t, raw, token)
}

// 上限を超えたら、最も長く見ていないものから落とす。同じデバイスは 2 つ載せない。
func TestPairingService_Devices_KeepsMostRecentlySeen(t *testing.T) {
	s := newTestPairingService(t)
	keys := []domainedge.IdentityKey{"oauth:alice"}
	record := func(i int) {
		require.NoError(t, s.RecordDevice(t.Context(), fmt.Sprintf("token%d", i), keys, "", ""))
	}
	for i := range maxDevicesPerIdentity {
		record(i)
	}
	record(0)                     // 使い続けている
	record(maxDevicesPerIdentity) // token1 が落ちる

	devices, err := s.Devices(t.Context(), "oauth:alice")
	require.NoError(t, err)
	require.Len(t, devices, maxDevicesPerIdentity)
	require.Equal(t, DeviceID(fmt.Sprintf("token%d", maxDevicesPerIdentity)), devices[0].ID)
	require.Equal(t, DeviceID("token0"), devices[1].ID)
	require.Equal(t, DeviceID("token2"), devices[len(devices)-1].ID)

	devices, err = s.Devices(t.Context(), "oauth:bob")
	require.NoError(t, err)
	require.Empty(t, devices)
}
