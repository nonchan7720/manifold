package edge

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/n-creativesystem/go-packages/lib/trace"
	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
	"github.com/nonchan7720/manifold/pkg/infrastructure/store"
)

const (
	deviceKeyPrefix        = "edge:device:"
	identityDevicesPrefix  = "edge:identity_devices:"
	maxDevicesPerIdentity  = 100
	deviceRecordSlidingTTL = revokedTokenTTL
)

var errCorruptDeviceList = errors.New("edge: decode the device list")

// deviceKey は、デバイスの記録を置くキー。deviceID は秘匿値ではない（ログにも出す）。
func deviceKey(deviceID string) string { return deviceKeyPrefix + deviceID }

// identityDevicesKey は、identityKey のデバイスの一覧を置くキー。identityKey は、プロファイルの
// 設定によっては資格情報から作られるので、ハッシュにする。
func identityDevicesKey(identityKey domainedge.IdentityKey) string {
	return store.SecretKey(identityDevicesPrefix, string(identityKey))
}

// deviceData は、接続したことのあるデバイスの記録。運用者が deviceId だけで失効させるために残す。
//
// token そのものは保存しない。TokenHash は edge token のエントリのキーに使うものと同じハッシュで、
// 失効の印を置くキーも、ここから作れる。
type deviceData struct {
	TokenHash string    `json:"tokenHash"`
	Platform  string    `json:"platform,omitempty"`
	Model     string    `json:"model,omitempty"`
	LastSeen  time.Time `json:"lastSeen"`
}

// keyLocks は、キーごとのロック。別のキーどうしも、まれに同じロックになる。1 つにまとめると、多くの
// デバイスが一度につなぎ直したときに、関係の無い利用者まで待たせる。同じロックに当たって止まるので、
// 2 つを同時に持たないこと。
type keyLocks [64]sync.Mutex

func (l *keyLocks) lock(key string) (unlock func()) {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	mu := &l[h.Sum32()%uint32(len(l))]
	mu.Lock()
	return mu.Unlock
}

// Device は、接続したことのあるデバイス。Platform と Model はデバイスの申告で、信用できない。
type Device struct {
	ID       string
	Platform string
	Model    string
	LastSeen time.Time
	Revoked  bool
	// Expired は、失効の操作をしていないが、edge token がもう使えないこと。長くつないでいないか、
	// 運用者がストアのキーを消した。
	Expired bool
}

// RecordDevice は、token で接続しているデバイスを、identityKeys の一覧に記録する。接続している間は
// 繰り返し呼ぶこと。記録は、token の有効期間（最後の認証から edgeTokenSlidingTTL）より長く残す。
// 先に消えると、まだ使える token を運用者が失効させられない（extendDeviceRecord）。
//
// platform と model は、分からなければ空にする。前の記録にあれば、それを残す（別のレプリカの記録と
// 重なると消えることがある。次にデバイスが申告したときに戻る）。
func (s *PairingService) RecordDevice(
	ctx context.Context,
	token string,
	identityKeys []domainedge.IdentityKey,
	platform, model string,
) (rErr error) {
	ctx = trace.StartSpan(ctx, "edge/PairingService/RecordDevice")
	defer func() { trace.EndSpan(ctx, rErr) }()

	// 一覧はあとに書く。上限に達した一覧に足すと、最も古いデバイスが落ちる。先に足すと、記録を残せずに
	// 接続を断ったデバイスが、ほかのデバイスを一覧から落としてしまう。
	if err := s.storeDevice(ctx, token, platform, model); err != nil {
		return err
	}
	for _, identityKey := range identityKeys {
		if err := s.addIdentityDevice(ctx, identityKey, DeviceID(token)); err != nil {
			return err
		}
	}
	return nil
}

func (s *PairingService) storeDevice(ctx context.Context, token, platform, model string) error {
	id := DeviceID(token)
	defer s.deviceLocks.lock(deviceKey(id))()
	if platform == "" || model == "" {
		// 読めなくても、記録そのものは作る。機種などは表示だけに使う。
		previous, _ := s.getDevice(ctx, id)
		if platform == "" || platform == previous.Platform {
			model = cmp.Or(model, previous.Model)
		}
		platform = cmp.Or(platform, previous.Platform)
	}
	raw, err := json.Marshal(deviceData{
		TokenHash: strings.TrimPrefix(
			edgeTokenKey(token), store.SecretKeyPrefix(edgeTokenKeyPrefix),
		),
		Platform: platform,
		Model:    model,
		LastSeen: time.Now().UTC().Truncate(time.Second),
	})
	if err != nil {
		return err
	}
	if err := s.store.Set(ctx, deviceKey(id), raw, deviceRecordSlidingTTL); err != nil {
		return fmt.Errorf("edge: store device: %w", err)
	}
	return nil
}

// extendDeviceRecord は、token のデバイスの記録と、identityKeys の一覧の期限を延ばす。どれかが無ければ
// false を返す。
//
// token の期限を延ばす前に呼ぶこと。記録を書けない状態が続いても（Redis のメモリ不足など）、token が
// 記録より長く残らないようにする。
//
// 一覧にこのデバイスが載っているかは見ない。1 人の利用者（static ではすべてのデバイス）が上限を超えて
// 同時につないでいると、つながっていても一覧から落ちている時間があり、token が期限切れになってしまう。
// 載っていなくても、deviceId での失効はできる。
func (s *PairingService) extendDeviceRecord(
	ctx context.Context,
	token string,
	identityKeys []domainedge.IdentityKey,
) (bool, error) {
	keys := []string{deviceKey(DeviceID(token))}
	for _, identityKey := range identityKeys {
		keys = append(keys, identityDevicesKey(identityKey))
	}
	extended := true
	for _, key := range keys {
		err := s.store.Expire(ctx, key, deviceRecordSlidingTTL)
		if errors.Is(err, store.ErrNotFound) {
			extended = false
		} else if err != nil {
			return false, fmt.Errorf("edge: slide device record ttl: %w", err)
		}
	}
	return extended, nil
}

// DeviceRecorded は、token のデバイスの記録があり、identityKeys のどの利用者の一覧にも載っているかを
// 返す。true なら、運用者がどの利用者からでもデバイスを見つけて失効させられる。
func (s *PairingService) DeviceRecorded(
	ctx context.Context,
	token string,
	identityKeys []domainedge.IdentityKey,
) (_ bool, rErr error) {
	ctx = trace.StartSpan(ctx, "edge/PairingService/DeviceRecorded")
	defer func() { trace.EndSpan(ctx, rErr) }()

	id := DeviceID(token)
	_, err := s.getDevice(ctx, id)
	if errors.Is(err, ErrUnknownDevice) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, identityKey := range identityKeys {
		ids, err := s.identityDevices(ctx, identityKey)
		if err != nil || !slices.Contains(ids, id) {
			return false, err
		}
	}
	return true, nil
}

// addIdentityDevice は identityKey の一覧の末尾に id を置く。並びは最後に見た順なので、上限を
// 超えたときは、最も長く見ていないものから落ちる。
//
// 別のレプリカの更新と重なると、片方の id が落ちることがある（deviceLocks）。つながっていれば次の記録で
// 戻り、落ちている間も deviceId での失効はできる。
func (s *PairingService) addIdentityDevice(
	ctx context.Context,
	identityKey domainedge.IdentityKey,
	id string,
) error {
	defer s.deviceLocks.lock(identityDevicesKey(identityKey))()
	ids, err := s.identityDevices(ctx, identityKey)
	if err != nil && !errors.Is(err, errCorruptDeviceList) {
		return err
	}
	// 壊れた一覧は作り直す。残すと、この利用者のデバイスがどれもつなげなくなる。
	ids = append(slices.DeleteFunc(ids, func(other string) bool { return other == id }), id)
	ids = ids[max(0, len(ids)-maxDevicesPerIdentity):]
	raw, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	err = s.store.Set(ctx, identityDevicesKey(identityKey), raw, deviceRecordSlidingTTL)
	if err != nil {
		return fmt.Errorf("edge: store the device list: %w", err)
	}
	return nil
}

func (s *PairingService) identityDevices(
	ctx context.Context,
	identityKey domainedge.IdentityKey,
) (ids []string, err error) {
	raw, err := s.store.Get(ctx, identityDevicesKey(identityKey))
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("edge: get the device list: %w", err)
	}
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil, fmt.Errorf("%w: %w", errCorruptDeviceList, err)
	}
	return ids, nil
}

// Devices は、identityKey で接続したことのあるデバイスを、最後に見たのが新しい順に返す。
func (s *PairingService) Devices(
	ctx context.Context,
	identityKey domainedge.IdentityKey,
) (_ []Device, rErr error) {
	ctx = trace.StartSpan(ctx, "edge/PairingService/Devices")
	defer func() { trace.EndSpan(ctx, rErr) }()

	ids, err := s.identityDevices(ctx, identityKey)
	if err != nil {
		return nil, err
	}
	devices := make([]Device, 0, len(ids))
	for _, id := range slices.Backward(ids) {
		data, err := s.getDevice(ctx, id)
		if errors.Is(err, ErrUnknownDevice) {
			// 期限が切れた。token は先に切れているが、記録を延ばさない旧バージョンで使い続けた
			// デバイスでは、まだ使えることがある。
			continue
		}
		if err != nil {
			return nil, err
		}
		device := data.device(id)
		// 失効は印を置いてから token を消す。逆の順に読めば、その間に失効しても見落とさない。
		_, err = s.store.Get(ctx, store.SecretKeyPrefix(edgeTokenKeyPrefix)+data.TokenHash)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("edge: check edge token: %w", err)
		}
		gone := err != nil
		_, err = s.store.Get(ctx, revokedTokenHashKey(data.TokenHash))
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, fmt.Errorf("edge: check edge token revocation: %w", err)
		}
		device.Revoked = err == nil
		device.Expired = gone && !device.Revoked
		devices = append(devices, device)
	}
	return devices, nil
}

// RevokeDevice は、deviceID のデバイスの edge token を失効させる。token を知らなくてもよい。
// 接続したことの無いデバイスは ErrUnknownDevice。すでに失効していてもエラーにしない。
// 失効の印を残せたあとの失敗は、Revoke と同じく ErrRevokeIncomplete になる。
//
// 動いているゲートウェイとは別のプロセスから呼べる。接続中のデバイスは、ゲートウェイが次に
// token を確かめ直したときに切れる。
func (s *PairingService) RevokeDevice(
	ctx context.Context,
	deviceID string,
) (_ Device, rErr error) {
	ctx = trace.StartSpan(ctx, "edge/PairingService/RevokeDevice")
	defer func() { trace.EndSpan(ctx, rErr) }()

	data, err := s.getDevice(ctx, deviceID)
	if err != nil {
		return Device{}, err
	}
	// 印を先に置く。token のエントリを消すだけでは、書き戻されて生き返ることがある（Revoke）。
	err = s.store.Set(ctx, revokedTokenHashKey(data.TokenHash), "1", revokedTokenTTL)
	if err != nil {
		return Device{}, fmt.Errorf("edge: mark edge token as revoked: %w", err)
	}
	err = s.store.Del(ctx, store.SecretKeyPrefix(edgeTokenKeyPrefix)+data.TokenHash)
	if err != nil {
		return Device{}, fmt.Errorf("%w: %w", ErrRevokeIncomplete, err)
	}
	device := data.device(deviceID)
	device.Revoked = true
	return device, nil
}

// revokedTokenHashKey は、token のハッシュから revokedTokenKey と同じキーを作る。
func revokedTokenHashKey(tokenHash string) string {
	return store.SecretKeyPrefix(revokedTokenKeyPrefix) + tokenHash
}

func (s *PairingService) getDevice(ctx context.Context, deviceID string) (deviceData, error) {
	var data deviceData
	raw, err := s.store.Get(ctx, deviceKey(deviceID))
	if errors.Is(err, store.ErrNotFound) {
		return data, ErrUnknownDevice
	}
	if err != nil {
		return data, fmt.Errorf("edge: get device: %w", err)
	}
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		return data, fmt.Errorf("edge: decode device: %w", err)
	}
	if data.TokenHash == "" {
		return data, errors.New("edge: the device record has no token hash")
	}
	return data, nil
}

func (d deviceData) device(id string) Device {
	return Device{ID: id, Platform: d.Platform, Model: d.Model, LastSeen: d.LastSeen}
}
