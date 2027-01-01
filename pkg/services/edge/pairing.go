package edge

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/n-creativesystem/go-packages/lib/trace"
	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
	"github.com/nonchan7720/manifold/pkg/infrastructure/store"
)

const (
	pairingCodeDigits    = 8
	pairingCodeTTL       = 5 * time.Minute
	pairingRateLimitTTL  = 30 * time.Second
	edgeTokenSlidingTTL  = 30 * 24 * time.Hour
	pairingCodeKeyPrefix = "edge:pairing_code:"
	pairingUsedKeyPrefix = "edge:pairing_used:"
	rateLimitKeyPrefix   = "edge:pairing_ratelimit:"
	edgeTokenKeyPrefix   = "edge:token:"

	// pairIPRateLimitWindow/Max bound /edge/pair calls per source IP (see the
	// 持ち越し判断事項 #4 in docs/design/webmcp-reverse-gateway-phase2_ja.md).
	pairIPRateLimitWindow = time.Minute
	pairIPRateLimitMax    = 10
	// pairIPv6SiteRateLimitMax は、IPv6 の /48 全体での上限。/48 は 1 契約で手に入るので、
	// /64 ごとの上限だけでは、/64 を変えながら 65,536 倍まで試せる。
	pairIPv6SiteRateLimitMax = 100
	ipRateLimitKeyPrefix     = "edge:pair_ratelimit:"

	// pairFailureLimit is how many ErrInvalidCode exchanges against the same
	// code value block it for the rest of its TTL window.
	pairFailureLimit      = 5
	pairFailureKeyPrefix  = "edge:pair_fail:"
	revokedTokenKeyPrefix = "edge:revoked:"
)

// 秘匿値（ペアリングコード、edge token）から作るストアキー。値そのものをキーに含めると、
// ストア層のスパン・Redis のコマンド・永続化されたデータに平文で現れるため、
// store.SecretKey でハッシュにする。
//
// ペアリングコードは数字 8 桁しかなく、ハッシュから総当たりで元に戻せる。ハッシュ化で
// 防げるのはコードが平文のまま残ることだけで、キーを読める相手からコードを守るものではない。
// そちらは有効期間（pairingCodeTTL）と単回使用で抑える。
func pairingCodeKey(code string) string { return store.SecretKey(pairingCodeKeyPrefix, code) }
func pairingUsedKey(code string) string { return store.SecretKey(pairingUsedKeyPrefix, code) }
func pairFailureKey(code string) string { return store.SecretKey(pairFailureKeyPrefix, code) }
func edgeTokenKey(token string) string  { return store.SecretKey(edgeTokenKeyPrefix, token) }

// revokedTokenKey は、失効させた edge token の印を置くキー。
func revokedTokenKey(token string) string { return store.SecretKey(revokedTokenKeyPrefix, token) }

// legacyEdgeTokenKey は 1.32.x 以前の edge token のキー（値そのものを含む）。
func legacyEdgeTokenKey(token string) string { return edgeTokenKeyPrefix + token }

// deviceIDPrefix は DeviceID のハッシュに混ぜる用途名。ストアのキーや監査ログの指紋と、同じ
// token から同じ値が出ないようにする。
const deviceIDPrefix = "edge:device_id:"

// DeviceID は、edge token に対応するデバイスの識別子を返す。
//
// token はペアリングごとに 1 つ発行するので、token から計算すれば、保存するデータを増やさずに
// 済む（導入前に発行した token にも、旧バージョンのレプリカが発行した token にも同じ値が付く）。
// token は 122 ビットの乱数なので、ハッシュから元には戻せない。
func DeviceID(token string) string {
	sum := sha256.Sum256([]byte(deviceIDPrefix + token))
	return "dev_" + hex.EncodeToString(sum[:16])
}

// deviceBindingPrefix は、ストアに書く identityKey のうち、デバイス（provider: device）用のものに
// 付ける印。identityKey は "static" か base64url を ":" でつないだものなので、実際の値とは重ならない。
//
// 別の項目に分けずに値へ付けるのは、項目を知らない旧バージョン（1.33.x 以前）が混在していても、
// 用途が変わらないようにするため。旧バージョンは印の付いた値をそのまま運ぶので、コードを交換しても、
// token に結び付きを加えても、印は残る。旧バージョンでは、どの利用者の identityKey とも一致しない。
const deviceBindingPrefix = "device/"

type pairingCodeData struct {
	// IdentityKey は、デバイス用のコードでは deviceBindingPrefix が付く。
	IdentityKey string `json:"identityKey"`
}

// ipRateLimitData is RateLimitPairAttempt's fixed-window counter payload.
// ExpiresAt is fixed at the window's first request so incrementing the
// count on later requests (Set requires a TTL parameter) never slides the
// window forward.
type ipRateLimitData struct {
	Count     int       `json:"count"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type edgeTokenData struct {
	// IdentityKeys のうち、デバイス用のものには deviceBindingPrefix が付く。
	IdentityKeys []string `json:"identityKeys"`
	Revoked      bool     `json:"revoked"`
}

// Bindings は、edge token が結び付いている identityKey。コードを発行したサーバーの provider ごとに
// 分かれていて、もう一方の用途には使えない。デバイスのアプリに渡した token で、利用者のタブに
// なりすましてツールを公開されないようにするため（逆も同じ）。
type Bindings struct {
	// WebMCP は、ブラウザのタブをつなぐのに使えるもの。
	WebMCP []domainedge.IdentityKey
	// Device は、デバイスをつなぐのに使えるもの。
	Device []domainedge.IdentityKey
}

func newBindings(stored []string) (b Bindings) {
	for _, key := range stored {
		if deviceKey, ok := strings.CutPrefix(key, deviceBindingPrefix); ok {
			b.Device = append(b.Device, domainedge.IdentityKey(deviceKey))
		} else {
			b.WebMCP = append(b.WebMCP, domainedge.IdentityKey(key))
		}
	}
	return b
}

// PairingService issues short-lived pairing codes and exchanges them for
// long-lived edge tokens (see the "pairing モード" section of
// docs/design/webmcp-reverse-gateway_ja.md).
type PairingService struct {
	store store.Client

	// appendMu serializes appendBinding's Get-modify-Set against the store,
	// since store.Client has no CAS/transaction to make that sequence atomic
	// on its own. Correct as long as this is the only PairingService writing
	// edge tokens for a deployment (v1: single replica or a sticky LB in
	// front of several); cross-replica atomicity needs store-side CAS and is
	// Phase 3.
	appendMu sync.Mutex

	// rateLimitMu and failureMu serialize RateLimitPairAttempt's and
	// recordExchangeFailure's own Get-modify-Set counters the same way as
	// appendMu, and carry the same v1 single-replica/sticky-LB caveat.
	// Separate locks since the two counters guard unrelated key spaces (IP
	// vs. pairing code) and serializing one must not block the other.
	rateLimitMu sync.Mutex
	failureMu   sync.Mutex

	// deviceLocks は、デバイスの記録と、利用者ごとの一覧の Get-modify-Set を、キーごとに直列にする。
	// ほかのレプリカとは直列にならない（appendMu と同じ制約）。
	deviceLocks keyLocks
}

// NewPairingService creates a PairingService backed by storeClient.
func NewPairingService(storeClient store.Client) *PairingService {
	return &PairingService{store: storeClient}
}

// IssueCode generates an 8-digit, single-use, 5-minute pairing code bound to
// identityKey, for a browser extension. Returns ErrRateLimited if called again
// for the same identityKey within the rate-limit window.
func (s *PairingService) IssueCode(
	ctx context.Context,
	identityKey domainedge.IdentityKey,
) (string, error) {
	return s.issueCode(ctx, identityKey, "")
}

// IssueDeviceCode は、デバイスのアプリ（provider: device）用のコードを発行する。それ以外は IssueCode と
// 同じで、発行の間隔の制限も共通。
func (s *PairingService) IssueDeviceCode(
	ctx context.Context,
	identityKey domainedge.IdentityKey,
) (string, error) {
	return s.issueCode(ctx, identityKey, deviceBindingPrefix)
}

func (s *PairingService) issueCode(
	ctx context.Context,
	identityKey domainedge.IdentityKey,
	bindingPrefix string,
) (_ string, rErr error) {
	ctx = trace.StartSpan(ctx, "edge/PairingService/IssueCode")
	defer func() { trace.EndSpan(ctx, rErr) }()

	rateLimitKey := rateLimitKeyPrefix + string(identityKey)
	if _, err := s.store.Get(ctx, rateLimitKey); err == nil {
		return "", ErrRateLimited
	}
	if err := s.store.Set(ctx, rateLimitKey, "1", pairingRateLimitTTL); err != nil {
		return "", fmt.Errorf("edge: set pairing rate limit guard: %w", err)
	}

	code, err := generateNumericCode(pairingCodeDigits)
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(pairingCodeData{IdentityKey: bindingPrefix + string(identityKey)})
	if err != nil {
		return "", err
	}
	if err := s.store.Set(ctx, pairingCodeKey(code), raw, pairingCodeTTL); err != nil {
		return "", fmt.Errorf("edge: store pairing code: %w", err)
	}
	return code, nil
}

// ipRateLimit は、key で数える試行回数の上限。
type ipRateLimit struct {
	key string
	max int
}

// nat64Prefix は、IPv4 のアドレスを下位 32 ビットに埋め込む IPv6 の範囲（RFC 6052）。
var nat64Prefix = netip.MustParsePrefix("64:ff9b::/96")

// ipRateLimits は、ip からの試行を数える単位を、狭いものから順に返す。
//
// IPv6 は 1 台の端末でも /64 の中のアドレスを自由に使えるので、アドレス単位では制限に
// ならない。/64 と、それを束ねた /48 で数える。
func ipRateLimits(ip string) []ipRateLimit {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return []ipRateLimit{{key: ip, max: pairIPRateLimitMax}}
	}
	addr = addr.Unmap().WithZone("")
	if nat64Prefix.Contains(addr) {
		b := addr.As16()
		addr = netip.AddrFrom4([4]byte(b[12:]))
	}
	if addr.Is4() {
		return []ipRateLimit{{key: addr.String(), max: pairIPRateLimitMax}}
	}
	prefix := func(bits int) string { return netip.PrefixFrom(addr, bits).Masked().String() }
	return []ipRateLimit{
		{key: prefix(64), max: pairIPRateLimitMax},
		{key: prefix(48), max: pairIPv6SiteRateLimitMax},
	}
}

// RateLimitPairAttempt increments fixed one-minute-window counters for ip
// (the caller of POST /edge/pair) and returns ErrIPRateLimited once more than
// the allowed attempts have been seen within the window (see ipRateLimits). This
// bounds brute-force volume independently of ExchangeCode's per-code failure
// counter (see 持ち越し判断事項 #4 in
// docs/design/webmcp-reverse-gateway-phase2_ja.md). An unexpected store
// failure resolving the current count is propagated rather than silently
// restarting the counter at 1.
func (s *PairingService) RateLimitPairAttempt(ctx context.Context, ip string) (rErr error) {
	ctx = trace.StartSpan(ctx, "edge/PairingService/RateLimitPairAttempt")
	defer func() { trace.EndSpan(ctx, rErr) }()

	s.rateLimitMu.Lock()
	defer s.rateLimitMu.Unlock()

	// 狭い単位で断った試行は、広い単位では数えない。数えると、1 つの /64 からの連打で
	// 同じ /48 の他の利用者まで止まる。
	for _, limit := range ipRateLimits(ip) {
		if err := s.countPairAttempt(ctx, limit); err != nil {
			return err
		}
	}
	return nil
}

// countPairAttempt は limit の試行を 1 つ数える。呼び出し側が rateLimitMu を持つこと。
func (s *PairingService) countPairAttempt(ctx context.Context, limit ipRateLimit) error {
	key := ipRateLimitKeyPrefix + limit.key
	data := ipRateLimitData{Count: 1, ExpiresAt: time.Now().Add(pairIPRateLimitWindow)}
	ttl := pairIPRateLimitWindow

	stored, err := s.store.Get(ctx, key)
	switch {
	case err == nil:
		if err := json.Unmarshal([]byte(stored), &data); err != nil {
			return fmt.Errorf("edge: decode ip rate limit data: %w", err)
		}
		if data.Count >= limit.max {
			return ErrIPRateLimited
		}
		data.Count++
		if ttl = time.Until(data.ExpiresAt); ttl <= 0 {
			ttl = pairIPRateLimitWindow
		}
	case !errors.Is(err, store.ErrNotFound):
		return fmt.Errorf("edge: get ip rate limit: %w", err)
	}

	payload, err := json.Marshal(data)
	if err != nil {
		return err
	}
	if err := s.store.Set(ctx, key, payload, ttl); err != nil {
		return fmt.Errorf("edge: store ip rate limit: %w", err)
	}
	return nil
}

// ExchangeCode validates and consumes a pairing code (single use), binding
// the code's identityKey to an edge token.
//
// If existingToken is non-empty and still valid (unrevoked, not expired),
// the identityKey is appended to that token's existing bindings (a no-op if
// already present) and the same token is returned, so a browser extension
// that already holds a token from another server sharing the profile needs
// no second pairing round. Any other existingToken value (empty, unknown,
// expired, or revoked) issues a brand-new token carrying only this
// identityKey, letting the extension self-heal by swapping its stored token.
func (s *PairingService) ExchangeCode(
	ctx context.Context,
	code string,
	existingToken string,
) (string, error) {
	return s.exchangeCode(ctx, code, existingToken, anyCode)
}

// ExchangeExtensionCode は、ブラウザ拡張からの ExchangeCode。デバイス用のコードは、使わずに
// ErrDeviceCode で断る。拡張は token を受け取るとペアリング済みと表示するが、デバイス用の token
// ではタブをつなげないので、利用者が間違いに気づけない。
func (s *PairingService) ExchangeExtensionCode(
	ctx context.Context,
	code string,
	existingToken string,
) (string, error) {
	return s.exchangeCode(ctx, code, existingToken, webMCPCodeOnly)
}

// ExchangeDeviceCode は、デバイスのアプリからの ExchangeCode。タブ用のコードは、使わずに
// ErrWebMCPCode で断る。existingToken にデバイス用の結び付きがすでにあると、つないで確かめても、
// 今回のコードで増えたのがタブ用のものだと気づけない。
func (s *PairingService) ExchangeDeviceCode(
	ctx context.Context,
	code string,
	existingToken string,
) (string, error) {
	return s.exchangeCode(ctx, code, existingToken, deviceCodeOnly)
}

// acceptedCode は、exchangeCode が受け付けるコードの種類。
type acceptedCode int

const (
	anyCode acceptedCode = iota
	webMCPCodeOnly
	deviceCodeOnly
)

func (s *PairingService) exchangeCode(
	ctx context.Context,
	code string,
	existingToken string,
	accepted acceptedCode,
) (_ string, rErr error) {
	ctx = trace.StartSpan(ctx, "edge/PairingService/ExchangeCode")
	defer func() { trace.EndSpan(ctx, rErr) }()

	if s.isPairCodeBlocked(ctx, code) {
		return "", ErrInvalidCode
	}

	key := pairingCodeKey(code)
	raw, err := s.store.Get(ctx, key)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			return "", fmt.Errorf("edge: get pairing code: %w", err)
		}
		if recErr := s.recordExchangeFailure(ctx, code); recErr != nil {
			slog.ErrorContext(ctx, "edge: failed to record pairing code failure",
				slog.String("error", recErr.Error()))
		}
		return "", ErrInvalidCode
	}
	var data pairingCodeData
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		return "", fmt.Errorf("edge: decode pairing code data: %w", err)
	}
	forDevice := strings.HasPrefix(data.IdentityKey, deviceBindingPrefix)
	switch {
	case accepted == webMCPCodeOnly && forDevice:
		return "", ErrDeviceCode
	case accepted == deviceCodeOnly && !forDevice:
		return "", ErrWebMCPCode
	}
	// 読み出しと削除の間に同じコードの要求が並ぶと両方が通るので、先に使用済みの印を取った
	// 要求だけを進める（別レプリカの要求も含めて 1 回だけ使える）。
	claimed, err := s.store.SetIfAbsent(ctx, pairingUsedKey(code), "1", pairingCodeTTL)
	if err != nil {
		return "", fmt.Errorf("edge: claim pairing code: %w", err)
	}
	if !claimed {
		return "", ErrInvalidCode
	}
	_ = s.store.Del(ctx, key)

	if existingToken != "" {
		token, err := s.appendBinding(ctx, existingToken, data.IdentityKey)
		switch {
		case err == nil:
			return token, nil
		case !errors.Is(err, errTokenNotAppendable):
			return "", err
		}
	}

	token := uuid.NewString()
	tokenRaw, err := json.Marshal(edgeTokenData{IdentityKeys: []string{data.IdentityKey}})
	if err != nil {
		return "", err
	}
	err = s.store.Set(ctx, edgeTokenKey(token), tokenRaw, edgeTokenSlidingTTL)
	if err != nil {
		return "", fmt.Errorf("edge: store edge token: %w", err)
	}
	return token, nil
}

// errTokenNotAppendable is appendBinding's internal signal that
// existingToken is unusable (unknown, expired, or revoked); ExchangeCode
// treats it as "fall back to issuing a new token", not a hard failure.
var errTokenNotAppendable = errors.New("edge: existing token not usable for append")

// appendBinding adds identityKey to token's binding set (a no-op if already
// present) if token is valid.
func (s *PairingService) appendBinding(
	ctx context.Context,
	token string,
	identityKey string,
) (_ string, rErr error) {
	ctx = trace.StartSpan(ctx, "edge/PairingService/appendBinding")
	defer func() { trace.EndSpan(ctx, rErr) }()

	s.appendMu.Lock()
	defer s.appendMu.Unlock()

	key := edgeTokenKey(token)
	// ストアの障害では errTokenNotAppendable を返さない。新しい token を発行すると、拡張が
	// 使える token を置き換えてしまい、ペアリング済みのほかのサーバーが切れる。
	raw, _, err := s.getEdgeTokenLocked(ctx, token)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return "", errTokenNotAppendable
	case err != nil:
		return "", fmt.Errorf("edge: get edge token: %w", err)
	}
	switch err := s.checkNotRevoked(ctx, token); {
	case errors.Is(err, ErrInvalidToken):
		return "", errTokenNotAppendable
	case err != nil:
		return "", err
	}
	var data edgeTokenData
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		return "", fmt.Errorf("edge: decode edge token data: %w", err)
	}
	if data.Revoked {
		return "", errTokenNotAppendable
	}

	if !slices.Contains(data.IdentityKeys, identityKey) {
		data.IdentityKeys = append(data.IdentityKeys, identityKey)
	}
	tokenRaw, err := json.Marshal(data)
	if err != nil {
		return "", err
	}
	// まだ接続していないデバイスには記録が無い。新しい token を発行したときと同じ。
	deviceKeys := newBindings(data.IdentityKeys).Device
	if _, err := s.extendDeviceRecord(ctx, token, deviceKeys); err != nil {
		return "", err
	}
	if err := s.store.Set(ctx, key, tokenRaw, edgeTokenSlidingTTL); err != nil {
		return "", fmt.Errorf("edge: store edge token: %w", err)
	}
	return token, nil
}

// isPairCodeBlocked reports whether code has already accumulated
// pairFailureLimit exchange failures, regardless of whether a pairing code
// currently exists under that value — a guess that later collides with a
// legitimately (re)issued code must still be rejected.
func (s *PairingService) isPairCodeBlocked(ctx context.Context, code string) bool {
	ctx = trace.StartSpan(ctx, "edge/PairingService/isPairCodeBlocked")
	defer func() { trace.EndSpan(ctx, nil) }()

	raw, err := s.store.Get(ctx, pairFailureKey(code))
	if err != nil {
		return false
	}
	count, err := strconv.Atoi(raw)
	return err == nil && count >= pairFailureLimit
}

// recordExchangeFailure increments code's failure counter (TTL matches
// pairingCodeTTL, so the block expires alongside the code space it guards).
// Counting failures against a code that never existed is intentional and
// harmless — the counter key just expires with the TTL (持ち越し判断事項 #4).
// An unexpected store failure resolving the current count is propagated
// rather than silently restarting the counter at 1.
func (s *PairingService) recordExchangeFailure(ctx context.Context, code string) (rErr error) {
	ctx = trace.StartSpan(ctx, "edge/PairingService/recordExchangeFailure")
	defer func() { trace.EndSpan(ctx, rErr) }()

	s.failureMu.Lock()
	defer s.failureMu.Unlock()

	key := pairFailureKey(code)
	count := 1
	stored, err := s.store.Get(ctx, key)
	switch {
	case err == nil:
		if n, convErr := strconv.Atoi(stored); convErr == nil {
			count = n + 1
		}
	case !errors.Is(err, store.ErrNotFound):
		return fmt.Errorf("edge: get pairing code failure count: %w", err)
	}
	if err := s.store.Set(ctx, key, strconv.Itoa(count), pairingCodeTTL); err != nil {
		return fmt.Errorf("edge: record pairing code failure: %w", err)
	}
	if count >= pairFailureLimit {
		_ = s.store.Del(ctx, pairingCodeKey(code))
	}
	return nil
}

// Authenticate validates an edge token, slides its TTL forward, and returns
// the identityKey(s) bound to it.
func (s *PairingService) Authenticate(
	ctx context.Context,
	token string,
) (_ Bindings, rErr error) {
	ctx = trace.StartSpan(ctx, "edge/PairingService/Authenticate")
	defer func() { trace.EndSpan(ctx, rErr) }()

	raw, key, err := s.getEdgeToken(ctx, token)
	if err != nil {
		// ストアの障害を「無効な token」にすると、拡張が再接続をやめてしまう。
		if errors.Is(err, store.ErrNotFound) {
			return Bindings{}, ErrInvalidToken
		}
		return Bindings{}, fmt.Errorf("edge: get edge token: %w", err)
	}
	if err := s.checkNotRevoked(ctx, token); err != nil {
		return Bindings{}, err
	}
	var data edgeTokenData
	if err := json.Unmarshal([]byte(raw), &data); err != nil {
		return Bindings{}, fmt.Errorf("edge: decode edge token data: %w", err)
	}
	if data.Revoked {
		return Bindings{}, ErrInvalidToken
	}
	if len(data.IdentityKeys) == 0 {
		return Bindings{}, ErrNotPaired
	}
	bindings := newBindings(data.IdentityKeys)
	if len(bindings.Device) > 0 {
		extended, err := s.extendDeviceRecord(ctx, token, bindings.Device)
		if err != nil {
			return Bindings{}, err
		}
		if !extended {
			return bindings, nil // 記録はこのあとに作られるので、token は次の認証で延ばす
		}
	}
	// Expire (not Set) so this doesn't overwrite the payload with what was
	// read here, which would silently drop a binding appendBinding wrote
	// concurrently.
	if err := s.store.Expire(ctx, key, edgeTokenSlidingTTL); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return Bindings{}, ErrInvalidToken // 読んだ直後に失効した
		}
		if key == legacyEdgeTokenKey(token) {
			// 旧形式のキーは token そのものを含むので、エラーの文言は使わない。
			return Bindings{}, errors.New("edge: slide legacy edge token ttl")
		}
		return Bindings{}, fmt.Errorf("edge: slide edge token ttl: %w", err)
	}

	return bindings, nil
}

// getEdgeToken は edge token のエントリを引く。ハッシュ済みキーに無ければ、旧形式
// （1.32.x 以前。値そのものがキー）から引き継ぐ。key は、エントリが今あるキー。
func (s *PairingService) getEdgeToken(
	ctx context.Context,
	token string,
) (raw, key string, err error) {
	key = edgeTokenKey(token)
	raw, err = s.store.Get(ctx, key)
	if err == nil || !errors.Is(err, store.ErrNotFound) {
		return raw, key, err
	}
	// 知らない token はロックを取らずに断る。でたらめな token を送り続けるだけで、ほかの利用者の
	// ペアリングや失効を待たせられるため。旧形式のキーは token そのものを含むので、エラーの文言は
	// 使わない。
	if _, err := s.store.Get(ctx, legacyEdgeTokenKey(token)); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return "", "", store.ErrNotFound
		}
		return "", "", errors.New("edge: get legacy edge token")
	}
	// 引き継ぎの Set が appendBinding の Get-modify-Set に割り込むと、追加された
	// バインディングを旧形式の内容で上書きしてしまうので、同じロックの下で行う。
	s.appendMu.Lock()
	defer s.appendMu.Unlock()
	return s.getEdgeTokenLocked(ctx, token)
}

// getEdgeTokenLocked は getEdgeToken の本体。appendMu を持って呼ぶ。
//
// 旧形式のキーで見つかったエントリは、ハッシュ済みキーへ写す。以後の読み書き（TTL の延長、
// バインディングの追加）はハッシュ済みキーだけを使う。旧形式のキーは消さず、延長もしない。
// 最後に延長した時点から edgeTokenSlidingTTL で消えるので、それまでは 1.32.x 以前の
// レプリカ（ローリングアップデート中、ロールバック後）も同じ token を認証できる。
//
// 写した後に 1.32.x 以前のレプリカが旧形式のキーへ追加したバインディングは引き継がない。
// 引き継ぐには認証のたびに旧形式のキー（token そのもの）を読む必要があり、そのキーが
// ストア層のスパンに出続ける。追加し直しは再ペアリングで済む（docs/upgrading_ja.md）。
//
// 写せなかった場合（ストアが読み取りだけ受け付けるときなど）は、旧形式のキーのまま使い、
// 次の認証で写し直す。ここで失敗させると、有効な token が無効と扱われ、拡張が再接続をやめる。
func (s *PairingService) getEdgeTokenLocked(
	ctx context.Context,
	token string,
) (raw, key string, err error) {
	key = edgeTokenKey(token)
	raw, err = s.store.Get(ctx, key)
	if err == nil || !errors.Is(err, store.ErrNotFound) {
		return raw, key, err
	}
	legacyKey := legacyEdgeTokenKey(token)
	raw, err = s.store.Get(ctx, legacyKey)
	if err != nil {
		// 旧形式のキーは token そのものを含み、ストアのエラー文に出得るので、文言は使わない。
		if errors.Is(err, store.ErrNotFound) {
			return "", "", store.ErrNotFound
		}
		return "", "", errors.New("edge: get legacy edge token")
	}
	// appendMu は別のレプリカには効かない。別のレプリカが先に引き継いでバインディングを足して
	// いれば、上書きせずにその内容を使う。
	stored, err := s.store.SetIfAbsent(ctx, key, raw, edgeTokenSlidingTTL)
	if err != nil {
		slog.WarnContext(ctx, "edge: could not migrate edge token; using the legacy entry",
			slog.Any("error", err))
		return raw, legacyKey, nil
	}
	if !stored {
		raw, err = s.store.Get(ctx, key)
		return raw, key, err
	}
	return raw, key, nil
}

// revokedTokenTTL は失効の印を残す期間。失効と同時に別のレプリカが書き戻したエントリ
// （最長 edgeTokenSlidingTTL 残る）より先に消えると、その token が生き返る。
const revokedTokenTTL = 2 * edgeTokenSlidingTTL

// Revoke invalidates an edge token immediately.
//
// エントリを消すだけでは足りない。appendMu は別のレプリカには効かないので、消す前の値を読んだ
// レプリカが、旧形式からの引き継ぎやバインディングの追加で書き戻すことがある。そのため、
// 書き戻されても認証しないように、別のキーに印を残す。印を残せたあとの失敗は ErrRevokeIncomplete になる。
func (s *PairingService) Revoke(ctx context.Context, token string) (rErr error) {
	ctx = trace.StartSpan(ctx, "edge/PairingService/Revoke")
	defer func() { trace.EndSpan(ctx, rErr) }()

	// 知らない token には印を残さない（適当な値を送り続けるだけで、ストアを埋められるため）。
	if _, _, err := s.getEdgeToken(ctx, token); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		return err
	}
	s.appendMu.Lock()
	defer s.appendMu.Unlock()
	if err := s.store.Set(ctx, revokedTokenKey(token), "1", revokedTokenTTL); err != nil {
		return fmt.Errorf("edge: mark edge token as revoked: %w", err)
	}
	// 旧形式のキーは 1.32.x 以前のレプリカが認証に使うので、必ず消す。キーは token そのものを
	// 含むので、その Del のエラー文は使わない。
	legacyErr := s.store.Del(ctx, legacyEdgeTokenKey(token))
	if err := s.store.Del(ctx, edgeTokenKey(token)); err != nil {
		return fmt.Errorf("%w: %w", ErrRevokeIncomplete, err)
	}
	if legacyErr != nil {
		return fmt.Errorf("%w: delete legacy edge token", ErrRevokeIncomplete)
	}
	return nil
}

// checkNotRevoked は、token が Revoke されていれば ErrInvalidToken を返す。
func (s *PairingService) checkNotRevoked(ctx context.Context, token string) error {
	_, err := s.store.Get(ctx, revokedTokenKey(token))
	switch {
	case errors.Is(err, store.ErrNotFound):
		return nil
	case err != nil:
		return fmt.Errorf("edge: check edge token revocation: %w", err)
	default:
		return ErrInvalidToken
	}
}

func generateNumericCode(digits int) (string, error) {
	upperBound := big.NewInt(1)
	ten := big.NewInt(10)
	for range digits {
		upperBound.Mul(upperBound, ten)
	}
	n, err := rand.Int(rand.Reader, upperBound)
	if err != nil {
		return "", fmt.Errorf("edge: generate pairing code: %w", err)
	}
	return fmt.Sprintf("%0*d", digits, n), nil
}
