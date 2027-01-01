package edge

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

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

// 失効の操作をしていなくても、token がもう使えない端末は、使える端末と見分けられる。
func TestPairingService_Devices_ReportsExpiredToken(t *testing.T) {
	s := newTestPairingService(t)
	const alice domainedge.IdentityKey = "oauth:alice"
	token := pairDevice(t, s, alice)
	keys := []domainedge.IdentityKey{alice}
	require.NoError(t, s.RecordDevice(t.Context(), token, keys, "", ""))
	require.NoError(t, s.store.Del(t.Context(), edgeTokenKey(token)))

	devices, err := s.Devices(t.Context(), alice)
	require.NoError(t, err)
	require.Len(t, devices, 1)
	require.True(t, devices[0].Expired)
	require.False(t, devices[0].Revoked)
}

// 壊れた一覧が残っていても、その利用者のデバイスはつなげて、一覧にも戻る。
func TestPairingService_RecordDevice_ReplacesCorruptData(t *testing.T) {
	s := newTestPairingService(t)
	const alice domainedge.IdentityKey = "oauth:alice"
	token := pairDevice(t, s, alice)
	for _, key := range []string{identityDevicesKey(alice), deviceKey(DeviceID(token))} {
		require.NoError(t, s.store.Set(t.Context(), key, "{broken", time.Minute))
	}
	require.NoError(t, s.RecordDevice(t.Context(), token, []domainedge.IdentityKey{alice}, "", ""))
	devices, err := s.Devices(t.Context(), alice)
	require.NoError(t, err)
	require.Len(t, devices, 1)
}

// interruptedStore は、key の最初の Get の直後に一度だけ interrupt を呼ぶ。
type interruptedStore struct {
	store.Client
	key       string
	interrupt func()
}

func (s *interruptedStore) Get(ctx context.Context, key string) (string, error) {
	value, err := s.Client.Get(ctx, key)
	if interrupt := s.interrupt; key == s.key && interrupt != nil {
		s.interrupt = nil
		interrupt()
	}
	return value, err
}

// 一覧を作っている間に失効しても、期限切れとは表示しない。両方を読んだあとの失効は、次に表示する。
func TestPairingService_Devices_RevokedWhileListing(t *testing.T) {
	for name, tt := range map[string]struct {
		key     func(string) string
		revoked bool
	}{
		"after reading the token": {edgeTokenKey, true},
		"after reading the mark":  {revokedTokenKey, false},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTestPairingService(t)
			token := pairDevice(t, s, "oauth:alice")
			keys := []domainedge.IdentityKey{"oauth:alice"}
			require.NoError(t, s.RecordDevice(t.Context(), token, keys, "", ""))
			operator := NewPairingService(&interruptedStore{
				Client: s.store, key: tt.key(token), interrupt: func() {
					_, err := s.RevokeDevice(t.Context(), DeviceID(token))
					require.NoError(t, err)
				},
			})
			devices, err := operator.Devices(t.Context(), "oauth:alice")
			require.NoError(t, err)
			require.Len(t, devices, 1)
			require.False(t, devices[0].Expired)
			require.Equal(t, tt.revoked, devices[0].Revoked)
		})
	}
}

// 申告の無い項目だけを、前の記録から引き継ぐ。
func TestPairingService_RecordDevice_KeepsPreviousLabelsPerField(t *testing.T) {
	s := newTestPairingService(t)
	for _, tt := range []struct{ platform, model, wantPlatform, wantModel string }{
		{"android", "SC-54G", "android", "SC-54G"},
		{"android", "", "android", "SC-54G"},
		{"", "SC-55G", "android", "SC-55G"},
		{"", "", "android", "SC-55G"},
		{"ios", "", "ios", ""}, // 別の端末の機種と組み合わせない
	} {
		require.NoError(t, s.RecordDevice(t.Context(), "token", nil, tt.platform, tt.model))
		data, err := s.getDevice(t.Context(), DeviceID("token"))
		require.NoError(t, err)
		require.Equal(t, tt.wantPlatform, data.Platform)
		require.Equal(t, tt.wantModel, data.Model)
	}
}

// 前の機種を引き継ぐ間に、同じデバイスの別の接続が機種を記録しても、消さない。
func TestPairingService_RecordDevice_ConcurrentRecordKeepsModel(t *testing.T) {
	s := newTestPairingService(t)
	token := pairDevice(t, s, "oauth:alice")
	done := make(chan error, 1)
	s.store = &interruptedStore{
		Client: s.store, key: deviceKey(DeviceID(token)), interrupt: func() {
			go func() {
				done <- s.RecordDevice(context.Background(), token, nil, "android", "SC-54G")
			}()
			select {
			case err := <-done:
				done <- err // 直列になっていない
			case <-time.After(50 * time.Millisecond):
			}
		},
	}
	require.NoError(t, s.RecordDevice(t.Context(), token, nil, "", ""))
	require.NoError(t, <-done)
	data, err := s.getDevice(t.Context(), DeviceID(token))
	require.NoError(t, err)
	require.Equal(t, "SC-54G", data.Model)
}

// あとから足した利用者の一覧に載っていなければ、記録済みとは扱わない。
func TestPairingService_DeviceRecorded_RequiresEveryUser(t *testing.T) {
	s := newTestPairingService(t)
	alice, bob := domainedge.IdentityKey("oauth:alice"), domainedge.IdentityKey("apikey:bob")
	keys := []domainedge.IdentityKey{alice}
	require.NoError(t, s.RecordDevice(t.Context(), "token", keys, "", ""))

	for _, tt := range []struct {
		token string
		keys  []domainedge.IdentityKey
		want  bool
	}{
		{"token", []domainedge.IdentityKey{alice}, true},
		{"token", []domainedge.IdentityKey{alice, bob}, false},
		{"other", []domainedge.IdentityKey{alice}, false},
	} {
		got, err := s.DeviceRecorded(t.Context(), tt.token, tt.keys)
		require.NoError(t, err)
		require.Equal(t, tt.want, got, tt)
	}
}

// addDeviceUser は、token に identityKey をデバイス用として足す。token が空なら新しく発行する。
func addDeviceUser(
	t *testing.T, s *PairingService, token string, identityKey domainedge.IdentityKey,
) string {
	t.Helper()
	code, err := s.IssueDeviceCode(t.Context(), identityKey)
	require.NoError(t, err)
	token, err = s.ExchangeDeviceCode(t.Context(), code, token)
	require.NoError(t, err)
	return token
}

// expireStore は、Expire に渡された期限を順に記録する。failKey のときは失敗する。
type expireStore struct {
	store.Client
	failKey string
	keys    []string
	ttls    []time.Duration
}

func (s *expireStore) Expire(ctx context.Context, key string, ttl time.Duration) error {
	if key == s.failKey {
		return errors.New("down")
	}
	s.keys, s.ttls = append(s.keys, key), append(s.ttls, ttl)
	return s.Client.Expire(ctx, key, ttl)
}

// token だけが残ると運用者が失効させられないので、記録と一覧の期限を延ばせたときだけ token を延ばす。
func TestPairingService_Authenticate_ExtendsRecordBeforeToken(t *testing.T) {
	const alice, bob = domainedge.IdentityKey("oauth:alice"), domainedge.IdentityKey("apikey:bob")
	keys := []domainedge.IdentityKey{alice, bob}
	setup := func(t *testing.T) (*PairingService, *expireStore, string) {
		s := newTestPairingService(t)
		token := addDeviceUser(t, s, addDeviceUser(t, s, "", alice), bob)
		st := &expireStore{Client: s.store}
		s.store = st
		return s, st, token
	}

	t.Run("recorded", func(t *testing.T) {
		s, st, token := setup(t)
		require.NoError(t, s.RecordDevice(t.Context(), token, keys, "", ""))
		_, err := s.Authenticate(t.Context(), token)
		require.NoError(t, err)
		require.Equal(t, []string{
			deviceKey(DeviceID(token)), identityDevicesKey(alice), identityDevicesKey(bob),
			edgeTokenKey(token),
		}, st.keys)
		for _, ttl := range st.ttls[:3] {
			require.Greater(t, ttl, st.ttls[3])
		}
	})
	for name, recorded := range map[string][]domainedge.IdentityKey{
		"not recorded": nil, "not listed for one user": {alice},
	} {
		t.Run(name, func(t *testing.T) {
			s, st, token := setup(t)
			if recorded != nil {
				require.NoError(t, s.RecordDevice(t.Context(), token, recorded, "", ""))
			}
			bindings, err := s.Authenticate(t.Context(), token)
			require.NoError(t, err)
			require.Equal(t, keys, bindings.Device)
			require.NotContains(t, st.keys, edgeTokenKey(token))
		})
	}
	t.Run("browser extension", func(t *testing.T) {
		s, st, _ := setup(t)
		token := pairDevice(t, s, "oauth:carol") // タブ用の結び付きだけを持つ
		_, err := s.Authenticate(t.Context(), token)
		require.NoError(t, err)
		require.Equal(t, []string{edgeTokenKey(token)}, st.keys)
	})
	t.Run("store fails", func(t *testing.T) {
		s, st, token := setup(t)
		require.NoError(t, s.RecordDevice(t.Context(), token, keys, "", ""))
		for _, key := range []string{deviceKey(DeviceID(token)), identityDevicesKey(bob)} {
			st.failKey = key
			_, err := s.Authenticate(t.Context(), token)
			require.Error(t, err)
			require.NotErrorIs(t, err, ErrInvalidToken)
			require.NotContains(t, st.keys, edgeTokenKey(token))
		}
	})
}

// 利用者を足すときも token の期限が延びるので、記録の期限も延ばす。
func TestPairingService_ExchangeCode_ExtendsDeviceRecord(t *testing.T) {
	s := newTestPairingService(t)
	token := addDeviceUser(t, s, "", "oauth:alice")
	require.NoError(t, s.RecordDevice(
		t.Context(), token, []domainedge.IdentityKey{"oauth:alice"}, "", "",
	))
	st := &expireStore{Client: s.store}
	s.store = st
	require.Equal(t, token, addDeviceUser(t, s, token, "apikey:bob"))
	require.Contains(t, st.keys, deviceKey(DeviceID(token)))
	require.Contains(t, st.keys, identityDevicesKey("oauth:alice"))
}

// 記録の期限を延ばせなければ、利用者を足さずにエラーにする。今の token はそのまま使える。
func TestPairingService_ExchangeCode_RecordNotExtended_KeepsToken(t *testing.T) {
	s := newTestPairingService(t)
	token := addDeviceUser(t, s, "", "oauth:alice")
	before, err := s.store.Get(t.Context(), edgeTokenKey(token))
	require.NoError(t, err)
	code, err := s.IssueDeviceCode(t.Context(), "apikey:bob")
	require.NoError(t, err)
	s.store = &expireStore{Client: s.store, failKey: deviceKey(DeviceID(token))}
	got, err := s.ExchangeCode(t.Context(), code, token)
	require.Error(t, err)
	require.Empty(t, got)
	after, err := s.store.Get(t.Context(), edgeTokenKey(token))
	require.NoError(t, err)
	require.Equal(t, before, after)
}

// 記録を残せなければ、一覧は変えない。足してしまうと、上限に達した一覧から別のデバイスが落ちる。
func TestPairingService_RecordDevice_RecordFails_KeepsList(t *testing.T) {
	s := newTestPairingService(t)
	keys := []domainedge.IdentityKey{"oauth:alice"}
	for i := range maxDevicesPerIdentity {
		require.NoError(t, s.RecordDevice(t.Context(), fmt.Sprintf("token-%d", i), keys, "", ""))
	}
	before, err := s.identityDevices(t.Context(), keys[0])
	require.NoError(t, err)
	require.Len(t, before, maxDevicesPerIdentity)

	inner := s.store
	s.store = &failingSetStore{Client: inner, key: deviceKey(DeviceID("new"))}
	require.Error(t, s.RecordDevice(t.Context(), "new", keys, "", ""))
	after, err := s.identityDevices(t.Context(), keys[0])
	require.NoError(t, err)
	require.Equal(t, before, after)
}

type failingSetStore struct {
	store.Client
	key string
}

func (s *failingSetStore) Set(ctx context.Context, key string, value any, ttl time.Duration) error {
	if key == s.key {
		return errors.New("OOM")
	}
	return s.Client.Set(ctx, key, value, ttl)
}

// 一覧に載せられなければ、記録済みとは扱わない。
func TestPairingService_RecordDevice_ListFails_IsNotRecorded(t *testing.T) {
	s := newTestPairingService(t)
	keys := []domainedge.IdentityKey{"oauth:alice"}
	s.store = &failingSetStore{Client: s.store, key: identityDevicesKey(keys[0])}
	require.Error(t, s.RecordDevice(t.Context(), "token", keys, "", ""))
	recorded, err := s.DeviceRecorded(t.Context(), "token", keys)
	require.NoError(t, err)
	require.False(t, recorded)
}

// 上限を超えるデバイスが同時につながっていても、使っている token は期限切れにならない。
func TestPairingService_Authenticate_BeyondListLimit_ExtendsToken(t *testing.T) {
	s := newTestPairingService(t)
	const user domainedge.IdentityKey = "static"
	keys := []domainedge.IdentityKey{user}
	token := addDeviceUser(t, s, "", user)
	require.NoError(t, s.RecordDevice(t.Context(), token, keys, "", ""))
	for i := range maxDevicesPerIdentity {
		require.NoError(t, s.RecordDevice(t.Context(), fmt.Sprintf("token-%d", i), keys, "", ""))
	}
	ids, err := s.identityDevices(t.Context(), user)
	require.NoError(t, err)
	require.NotContains(t, ids, DeviceID(token))

	st := &expireStore{Client: s.store}
	s.store = st
	_, err = s.Authenticate(t.Context(), token)
	require.NoError(t, err)
	require.Contains(t, st.keys, edgeTokenKey(token))
}

type slowGetStore struct{ store.Client }

func (s slowGetStore) Get(ctx context.Context, key string) (string, error) {
	value, err := s.Client.Get(ctx, key)
	time.Sleep(time.Millisecond)
	return value, err
}

// 同じ利用者のデバイスが一度につなぎ直しても、一覧から漏れない。
func TestPairingService_RecordDevice_ConcurrentDevicesAreAllListed(t *testing.T) {
	s := newTestPairingService(t)
	s.store = slowGetStore{s.store}
	const devices = 30
	errs := make(chan error, devices)
	for i := range devices {
		go func() {
			errs <- s.RecordDevice(context.Background(), fmt.Sprintf("token%d", i),
				[]domainedge.IdentityKey{"oauth:alice"}, "", "")
		}()
	}
	for range devices {
		require.NoError(t, <-errs)
	}
	listed, err := s.Devices(t.Context(), "oauth:alice")
	require.NoError(t, err)
	require.Len(t, listed, devices)
}

// 1 人の利用者の一覧の更新が止まっていても、別の利用者のデバイスは記録できる。
func TestPairingService_RecordDevice_DoesNotWaitForAnotherUser(t *testing.T) {
	s := newTestPairingService(t)
	done := make(chan error, 1)
	s.store = &interruptedStore{
		Client: s.store, key: identityDevicesKey("oauth:alice"), interrupt: func() {
			go func() {
				done <- s.RecordDevice(context.Background(), "bob's token",
					[]domainedge.IdentityKey{"oauth:bob"}, "", "")
			}()
			select {
			case err := <-done:
				done <- err
			case <-time.After(5 * time.Second):
				t.Error("waited for another user's list")
			}
		},
	}
	require.NoError(t, s.RecordDevice(t.Context(), "alice's token",
		[]domainedge.IdentityKey{"oauth:alice"}, "", ""))
	require.NoError(t, <-done)
}

type ttlStore struct {
	store.Client
	ttls map[string]time.Duration
}

func (s *ttlStore) Set(ctx context.Context, key string, value any, ttl time.Duration) error {
	s.ttls[key] = ttl
	return s.Client.Set(ctx, key, value, ttl)
}

// 記録が token より先に消えると失効させられず、印が先に消えると、書き戻された token が生き返る。
func TestPairingService_DeviceRecordAndRevocation_OutliveToken(t *testing.T) {
	s := newTestPairingService(t)
	recorder := &ttlStore{Client: s.store, ttls: map[string]time.Duration{}}
	s.store = recorder
	token := pairDevice(t, s, "oauth:alice")
	keys := []domainedge.IdentityKey{"oauth:alice"}
	require.NoError(t, s.RecordDevice(t.Context(), token, keys, "", ""))
	_, err := s.RevokeDevice(t.Context(), DeviceID(token))
	require.NoError(t, err)

	for _, key := range []string{
		deviceKey(DeviceID(token)), identityDevicesKey("oauth:alice"), revokedTokenKey(token),
	} {
		require.Greater(t, recorder.ttls[key], edgeTokenSlidingTTL, key)
	}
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
