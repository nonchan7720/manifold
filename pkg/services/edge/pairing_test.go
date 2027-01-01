package edge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
	"github.com/nonchan7720/manifold/pkg/infrastructure/memory"
	"github.com/nonchan7720/manifold/pkg/infrastructure/store"
	"github.com/stretchr/testify/require"
)

func newTestPairingService(t *testing.T) *PairingService {
	t.Helper()
	storeClient, err := memory.NewClient(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = storeClient.Close() })
	return NewPairingService(storeClient)
}

// failingGetStore wraps a store.Client and fails Get for keys matching
// keyPrefix with a non-ErrNotFound error, simulating a backend outage
// (as opposed to a genuinely absent key) isolated to one key space.
type failingGetStore struct {
	store.Client
	keyPrefix string
	err       error
}

func (s *failingGetStore) Get(ctx context.Context, key string) (string, error) {
	if strings.HasPrefix(key, s.keyPrefix) {
		return "", s.err
	}
	return s.Client.Get(ctx, key)
}

// seedPairingCode stores a pairing code bound to identityKey directly,
// bypassing IssueCode's per-identityKey rate limit.
func seedPairingCode(t *testing.T, s *PairingService, identityKey domainedge.IdentityKey) string {
	t.Helper()
	code, err := generateNumericCode(pairingCodeDigits)
	require.NoError(t, err)
	raw, err := json.Marshal(pairingCodeData{IdentityKey: string(identityKey)})
	require.NoError(t, err)
	require.NoError(t, s.store.Set(t.Context(), pairingCodeKey(code), raw, pairingCodeTTL))
	return code
}

func TestPairingService_IssueCode_ReturnsEightDigitCode(t *testing.T) {
	s := newTestPairingService(t)
	code, err := s.IssueCode(t.Context(), domainedge.StaticIdentityKey)
	require.NoError(t, err)
	require.Len(t, code, 8)
	for _, r := range code {
		require.True(t, r >= '0' && r <= '9', "code must be all digits, got %q", code)
	}
}

func TestPairingService_ExchangeCode_ValidCode_ReturnsToken(t *testing.T) {
	s := newTestPairingService(t)
	code, err := s.IssueCode(t.Context(), domainedge.StaticIdentityKey)
	require.NoError(t, err)

	token, err := s.ExchangeCode(t.Context(), code, "")
	require.NoError(t, err)
	require.NotEmpty(t, token)
}

func TestPairingService_ExchangeCode_UnknownCode_Error(t *testing.T) {
	s := newTestPairingService(t)
	_, err := s.ExchangeCode(t.Context(), "00000000", "")
	require.ErrorIs(t, err, ErrInvalidCode)
}

func TestPairingService_ExchangeCode_SingleUse(t *testing.T) {
	s := newTestPairingService(t)
	code, err := s.IssueCode(t.Context(), domainedge.StaticIdentityKey)
	require.NoError(t, err)

	_, err = s.ExchangeCode(t.Context(), code, "")
	require.NoError(t, err)

	_, err = s.ExchangeCode(t.Context(), code, "")
	require.ErrorIs(t, err, ErrInvalidCode)
}

// 同じコードの交換が同時に来ても、token を受け取れるのは 1 つだけ。
func TestPairingService_ExchangeCode_SingleUseUnderConcurrency(t *testing.T) {
	s := newTestPairingService(t)
	code, err := s.IssueCode(t.Context(), "user-1")
	require.NoError(t, err)

	const attempts = 20
	errs := make([]error, attempts)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range attempts {
		wg.Go(func() {
			<-start
			_, errs[i] = s.ExchangeCode(t.Context(), code, "")
		})
	}
	close(start)
	wg.Wait()

	issued := 0
	for _, err := range errs {
		if err == nil {
			issued++
			continue
		}
		require.ErrorIs(t, err, ErrInvalidCode)
	}
	require.Equal(t, 1, issued)
}

func TestPairingService_ExchangeCode_WithValidExistingToken_AppendsBinding(t *testing.T) {
	s := newTestPairingService(t)
	firstCode, err := s.IssueCode(t.Context(), domainedge.IdentityKey("oauth:user-a"))
	require.NoError(t, err)
	token, err := s.ExchangeCode(t.Context(), firstCode, "")
	require.NoError(t, err)

	secondCode, err := s.IssueCode(t.Context(), domainedge.IdentityKey("saml:user-a"))
	require.NoError(t, err)
	returnedToken, err := s.ExchangeCode(t.Context(), secondCode, token)
	require.NoError(t, err)
	require.Equal(t, token, returnedToken, "appending a binding must reuse the same edge token")

	keys, err := s.Authenticate(t.Context(), token)
	require.NoError(t, err)
	require.ElementsMatch(
		t,
		[]domainedge.IdentityKey{"oauth:user-a", "saml:user-a"},
		keys.WebMCP,
	)
}

func TestPairingService_ExchangeCode_WithValidExistingToken_SameIdentityIsIdempotent(t *testing.T) {
	s := newTestPairingService(t)
	firstCode, err := s.IssueCode(t.Context(), domainedge.IdentityKey("oauth:user-a"))
	require.NoError(t, err)
	token, err := s.ExchangeCode(t.Context(), firstCode, "")
	require.NoError(t, err)

	// IssueCode rate-limits repeat codes for the same identityKey, which is
	// irrelevant to what this test exercises (ExchangeCode's dedup), so the
	// second code is seeded directly rather than through IssueCode.
	secondCode := seedPairingCode(t, s, domainedge.IdentityKey("oauth:user-a"))
	_, err = s.ExchangeCode(t.Context(), secondCode, token)
	require.NoError(t, err)

	keys, err := s.Authenticate(t.Context(), token)
	require.NoError(t, err)
	require.Equal(
		t,
		[]domainedge.IdentityKey{"oauth:user-a"},
		keys.WebMCP,
		"re-pairing the same identity must not duplicate the binding",
	)
}

func TestPairingService_ExchangeCode_WithInvalidExistingToken_IssuesNewToken(t *testing.T) {
	s := newTestPairingService(t)
	code, err := s.IssueCode(t.Context(), domainedge.IdentityKey("oauth:user-a"))
	require.NoError(t, err)

	token, err := s.ExchangeCode(t.Context(), code, "bogus-existing-token")
	require.NoError(t, err)
	require.NotEmpty(t, token)

	keys, err := s.Authenticate(t.Context(), token)
	require.NoError(t, err)
	require.Equal(t, []domainedge.IdentityKey{"oauth:user-a"}, keys.WebMCP)
}

// ストアの障害で新しい token を発行しない。拡張が使える token を置き換えてしまうため。
func TestPairingService_ExchangeCode_StoreFailureOnExistingToken_IssuesNothing(t *testing.T) {
	s := newTestPairingService(t)
	token, err := s.ExchangeCode(t.Context(), seedPairingCode(t, s, "jwt:a"), "")
	require.NoError(t, err)
	inner := s.store
	for _, key := range []string{edgeTokenKey(token), revokedTokenKey(token)} {
		code := seedPairingCode(t, s, "jwt:b")
		s.store = &failingGetStore{Client: inner, keyPrefix: key, err: errors.New("redis down")}
		got, err := s.ExchangeCode(t.Context(), code, token)
		require.Error(t, err)
		require.NotErrorIs(t, err, ErrInvalidCode)
		require.NotContains(t, err.Error(), token)
		require.Empty(t, got)
		s.store = inner
	}
	keys, err := s.Authenticate(t.Context(), token)
	require.NoError(t, err)
	require.Len(t, keys.WebMCP, 1)
}

func TestPairingService_ExchangeCode_ConcurrentAppendBinding_BothBindingsPersist(t *testing.T) {
	s := newTestPairingService(t)
	firstCode, err := s.IssueCode(t.Context(), domainedge.IdentityKey("oauth:user-a"))
	require.NoError(t, err)
	token, err := s.ExchangeCode(t.Context(), firstCode, "")
	require.NoError(t, err)

	secondCode := seedPairingCode(t, s, domainedge.IdentityKey("saml:user-a"))
	thirdCode := seedPairingCode(t, s, domainedge.IdentityKey("oidc:user-a"))

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, code := range []string{secondCode, thirdCode} {
		wg.Add(1)
		go func(code string) {
			defer wg.Done()
			_, err := s.ExchangeCode(t.Context(), code, token)
			errs <- err
		}(code)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	keys, err := s.Authenticate(t.Context(), token)
	require.NoError(t, err)
	require.ElementsMatch(
		t,
		[]domainedge.IdentityKey{"oauth:user-a", "saml:user-a", "oidc:user-a"},
		keys.WebMCP,
		"both concurrent appends must persist, not just the last writer",
	)
}

func TestPairingService_Authenticate_DuringConcurrentAppendBinding_DoesNotDropBinding(
	t *testing.T,
) {
	s := newTestPairingService(t)
	firstCode, err := s.IssueCode(t.Context(), domainedge.IdentityKey("oauth:user-a"))
	require.NoError(t, err)
	token, err := s.ExchangeCode(t.Context(), firstCode, "")
	require.NoError(t, err)

	secondCode := seedPairingCode(t, s, domainedge.IdentityKey("saml:user-a"))

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = s.ExchangeCode(t.Context(), secondCode, token)
	}()
	go func() {
		defer wg.Done()
		for range 20 {
			_, _ = s.Authenticate(t.Context(), token)
		}
	}()
	wg.Wait()

	keys, err := s.Authenticate(t.Context(), token)
	require.NoError(t, err)
	require.ElementsMatch(
		t,
		[]domainedge.IdentityKey{"oauth:user-a", "saml:user-a"},
		keys.WebMCP,
		"Authenticate sliding the TTL must not overwrite a concurrent append",
	)
}

func TestPairingService_ExchangeCode_BindingsAreIsolatedBetweenTokens(t *testing.T) {
	s := newTestPairingService(t)
	codeA, err := s.IssueCode(t.Context(), domainedge.IdentityKey("oauth:user-a"))
	require.NoError(t, err)
	tokenA, err := s.ExchangeCode(t.Context(), codeA, "")
	require.NoError(t, err)

	codeB, err := s.IssueCode(t.Context(), domainedge.IdentityKey("oauth:user-b"))
	require.NoError(t, err)
	tokenB, err := s.ExchangeCode(t.Context(), codeB, "")
	require.NoError(t, err)

	require.NotEqual(t, tokenA, tokenB)
	keysA, err := s.Authenticate(t.Context(), tokenA)
	require.NoError(t, err)
	require.Equal(t, []domainedge.IdentityKey{"oauth:user-a"}, keysA.WebMCP)

	keysB, err := s.Authenticate(t.Context(), tokenB)
	require.NoError(t, err)
	require.Equal(t, []domainedge.IdentityKey{"oauth:user-b"}, keysB.WebMCP)
}

func TestPairingService_IssueCode_RateLimited(t *testing.T) {
	s := newTestPairingService(t)
	_, err := s.IssueCode(t.Context(), domainedge.StaticIdentityKey)
	require.NoError(t, err)

	_, err = s.IssueCode(t.Context(), domainedge.StaticIdentityKey)
	require.ErrorIs(t, err, ErrRateLimited)
}

func TestPairingService_IssueCode_RateLimitIsPerIdentity(t *testing.T) {
	s := newTestPairingService(t)
	_, err := s.IssueCode(t.Context(), domainedge.IdentityKey("oauth:user-a"))
	require.NoError(t, err)

	_, err = s.IssueCode(t.Context(), domainedge.IdentityKey("oauth:user-b"))
	require.NoError(t, err, "rate limit must not leak across identities")
}

func TestPairingService_Authenticate_ValidToken_ReturnsIdentityKeys(t *testing.T) {
	s := newTestPairingService(t)
	code, err := s.IssueCode(t.Context(), domainedge.StaticIdentityKey)
	require.NoError(t, err)
	token, err := s.ExchangeCode(t.Context(), code, "")
	require.NoError(t, err)

	keys, err := s.Authenticate(t.Context(), token)
	require.NoError(t, err)
	require.Equal(t, []domainedge.IdentityKey{domainedge.StaticIdentityKey}, keys.WebMCP)
}

func TestPairingService_Authenticate_UnknownToken_Error(t *testing.T) {
	s := newTestPairingService(t)
	_, err := s.Authenticate(t.Context(), "bogus-token")
	require.ErrorIs(t, err, ErrInvalidToken)
}

func TestPairingService_Authenticate_RevokedToken_Error(t *testing.T) {
	s := newTestPairingService(t)
	code, err := s.IssueCode(t.Context(), domainedge.StaticIdentityKey)
	require.NoError(t, err)
	token, err := s.ExchangeCode(t.Context(), code, "")
	require.NoError(t, err)

	require.NoError(t, s.Revoke(t.Context(), token))

	_, err = s.Authenticate(t.Context(), token)
	require.ErrorIs(t, err, ErrInvalidToken)
}

func TestPairingService_Authenticate_TokenWithNoBindings_ErrNotPaired(t *testing.T) {
	s := newTestPairingService(t)
	const token = "zero-binding-token"
	raw, err := json.Marshal(edgeTokenData{IdentityKeys: []string{}})
	require.NoError(t, err)
	require.NoError(t, s.store.Set(t.Context(), edgeTokenKey(token), raw, edgeTokenSlidingTTL))

	_, err = s.Authenticate(t.Context(), token)
	require.ErrorIs(t, err, ErrNotPaired)
}

// --- RateLimitPairAttempt: IP 単位の固定窓レート制限（/edge/pair 総当たり対策） ---

func TestPairingService_RateLimitPairAttempt_AllowsUpToTenWithinWindow(t *testing.T) {
	s := newTestPairingService(t)
	for i := range 10 {
		require.NoError(t, s.RateLimitPairAttempt(t.Context(), "203.0.113.1"), "attempt %d", i+1)
	}
}

func TestPairingService_RateLimitPairAttempt_EleventhWithinWindow_RateLimited(t *testing.T) {
	s := newTestPairingService(t)
	for range 10 {
		require.NoError(t, s.RateLimitPairAttempt(t.Context(), "203.0.113.1"))
	}

	err := s.RateLimitPairAttempt(t.Context(), "203.0.113.1")
	require.ErrorIs(t, err, ErrIPRateLimited)
}

func TestPairingService_RateLimitPairAttempt_IndependentPerIP(t *testing.T) {
	s := newTestPairingService(t)
	for range 10 {
		require.NoError(t, s.RateLimitPairAttempt(t.Context(), "203.0.113.1"))
	}

	require.NoError(
		t,
		s.RateLimitPairAttempt(t.Context(), "203.0.113.2"),
		"rate limit must not leak across IPs",
	)
}

// IPv6 は /64 の中のアドレスを変えても同じ相手として数え、/48 全体にも上限がある。
func TestPairingService_RateLimitPairAttempt_IPv6CountsPrefixes(t *testing.T) {
	s := newTestPairingService(t)
	for i := range pairIPRateLimitMax {
		require.NoError(
			t,
			s.RateLimitPairAttempt(t.Context(), fmt.Sprintf("2001:db8:1:1::%x", i+1)),
		)
	}
	// 断られた試行は /48 の分には数えない。
	for range pairIPv6SiteRateLimitMax {
		require.ErrorIs(
			t,
			s.RateLimitPairAttempt(t.Context(), "2001:db8:1:1::ffff"),
			ErrIPRateLimited,
		)
	}
	for i := range pairIPv6SiteRateLimitMax - pairIPRateLimitMax {
		require.NoError(
			t,
			s.RateLimitPairAttempt(t.Context(), fmt.Sprintf("2001:db8:1:%x::1", i+2)),
		)
	}
	require.ErrorIs(t, s.RateLimitPairAttempt(t.Context(), "2001:db8:1:ffff::1"), ErrIPRateLimited)
	require.NoError(t, s.RateLimitPairAttempt(t.Context(), "2001:db8:2:1::1"))
}

func TestIPRateLimits_Keys(t *testing.T) {
	for _, tc := range []struct {
		name, ip string
		want     []string
	}{
		{"ipv4", "203.0.113.1", []string{"203.0.113.1"}},
		{"ipv4-mapped", "::ffff:203.0.113.1", []string{"203.0.113.1"}},
		{"nat64", "64:ff9b::203.0.113.1", []string{"203.0.113.1"}},
		{"ipv6", "2001:db8:1:2:3:4:5:6", []string{"2001:db8:1:2::/64", "2001:db8:1::/48"}},
		{"ipv6 with a zone", "fe80::1%eth0", []string{"fe80::/64", "fe80::/48"}},
		{"not an address", "@", []string{"@"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var keys []string
			for _, limit := range ipRateLimits(tc.ip) {
				keys = append(keys, limit.key)
			}
			require.Equal(t, tc.want, keys)
		})
	}
}

func TestPairingService_RateLimitPairAttempt_UnexpectedStoreError_Propagates(t *testing.T) {
	memClient, err := memory.NewClient(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = memClient.Close() })
	wantErr := errors.New("store unavailable")
	failing := &failingGetStore{Client: memClient, keyPrefix: ipRateLimitKeyPrefix, err: wantErr}
	s := NewPairingService(failing)

	err = s.RateLimitPairAttempt(t.Context(), "203.0.113.1")
	require.ErrorIs(t, err, wantErr)
	require.False(t, errors.Is(err, ErrIPRateLimited),
		"an unexpected store failure resolving the counter must not look like "+
			"a normal rate limit hit")
}

func TestPairingService_RateLimitPairAttempt_ConcurrentCallsCountExactly(t *testing.T) {
	s := newTestPairingService(t)
	const attempts = 30

	var start sync.WaitGroup
	start.Add(1)
	var wg sync.WaitGroup
	errs := make([]error, attempts)
	for i := range attempts {
		wg.Go(func() {
			start.Wait()
			errs[i] = s.RateLimitPairAttempt(t.Context(), "203.0.113.99")
		})
	}
	start.Done()
	wg.Wait()

	var allowed, limited int
	for _, err := range errs {
		switch {
		case err == nil:
			allowed++
		case errors.Is(err, ErrIPRateLimited):
			limited++
		default:
			require.NoError(t, err)
		}
	}
	require.Equal(t, pairIPRateLimitMax, allowed,
		"a non-atomic Get-modify-Set undercounts concurrent attempts, letting more than "+
			"pairIPRateLimitMax through")
	require.Equal(t, attempts-pairIPRateLimitMax, limited)
}

// --- ExchangeCode: 失敗 N 回でコード無効化（/edge/pair 総当たり対策） ---

// seedPairingCodeWithValue seeds a pairing code for an explicit code value
// (rather than one generated by generateNumericCode), so a test can force a
// collision between an attacker's earlier guesses and a later legitimately
// issued code.
func seedPairingCodeWithValue(
	t *testing.T,
	s *PairingService,
	code string,
	identityKey domainedge.IdentityKey,
) {
	t.Helper()
	raw, err := json.Marshal(pairingCodeData{IdentityKey: string(identityKey)})
	require.NoError(t, err)
	require.NoError(t, s.store.Set(t.Context(), pairingCodeKey(code), raw, pairingCodeTTL))
}

func TestPairingService_ExchangeCode_FiveFailures_BlocksSubsequentValidCode(t *testing.T) {
	s := newTestPairingService(t)
	const code = "00000042"

	for i := range 5 {
		_, err := s.ExchangeCode(t.Context(), code, "")
		require.ErrorIs(t, err, ErrInvalidCode, "failure %d", i+1)
	}

	// Even if this exact code value later becomes a legitimately issued
	// pairing code, exchange must still fail: 5 failures already blocked it
	// for the remainder of its TTL window.
	seedPairingCodeWithValue(t, s, code, domainedge.StaticIdentityKey)

	_, err := s.ExchangeCode(t.Context(), code, "")
	require.ErrorIs(t, err, ErrInvalidCode)
}

func TestPairingService_ExchangeCode_FourFailures_DoesNotBlockValidCode(t *testing.T) {
	s := newTestPairingService(t)
	const code = "00000043"

	for range 4 {
		_, err := s.ExchangeCode(t.Context(), code, "")
		require.ErrorIs(t, err, ErrInvalidCode)
	}

	seedPairingCodeWithValue(t, s, code, domainedge.StaticIdentityKey)

	_, err := s.ExchangeCode(t.Context(), code, "")
	require.NoError(t, err, "fewer than the failure limit must not block a later valid code")
}

func TestPairingService_ExchangeCode_ConcurrentFailures_BlocksAfterExactlyFiveFailures(
	t *testing.T,
) {
	s := newTestPairingService(t)
	const code = "00000099"
	const attempts = 20

	var start sync.WaitGroup
	start.Add(1)
	var wg sync.WaitGroup
	for range attempts {
		wg.Go(func() {
			start.Wait()
			_, _ = s.ExchangeCode(t.Context(), code, "")
		})
	}
	start.Done()
	wg.Wait()

	// Even if this code value later becomes legitimately issued, it must
	// stay blocked: a non-atomic failure counter could undercount concurrent
	// failures below pairFailureLimit.
	seedPairingCodeWithValue(t, s, code, domainedge.StaticIdentityKey)
	_, err := s.ExchangeCode(t.Context(), code, "")
	require.ErrorIs(t, err, ErrInvalidCode)
}

func TestPairingService_recordExchangeFailure_UnexpectedStoreError_Propagates(t *testing.T) {
	memClient, err := memory.NewClient(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = memClient.Close() })
	wantErr := errors.New("store unavailable")
	failing := &failingGetStore{
		Client:    memClient,
		keyPrefix: store.SecretKeyPrefix(pairFailureKeyPrefix),
		err:       wantErr,
	}
	s := NewPairingService(failing)

	err = s.recordExchangeFailure(t.Context(), "00000000")
	require.ErrorIs(t, err, wantErr)
}

func TestPairingService_ExchangeCode_RecordFailureStoreError_DoesNotWriteFailureCounter(
	t *testing.T,
) {
	memClient, err := memory.NewClient(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = memClient.Close() })
	failing := &failingGetStore{
		Client:    memClient,
		keyPrefix: store.SecretKeyPrefix(pairFailureKeyPrefix),
		err:       errors.New("store unavailable"),
	}
	s := NewPairingService(failing)

	_, err = s.ExchangeCode(t.Context(), "00000000", "")
	require.ErrorIs(t, err, ErrInvalidCode,
		"the code itself is invalid regardless of the failure-counter store's health")

	_, getErr := memClient.Get(t.Context(), pairFailureKey("00000000"))
	require.ErrorIs(t, getErr, store.ErrNotFound,
		"recordExchangeFailure must not silently write a fresh counter over an "+
			"unexpected store failure")
}

func TestPairingService_ExchangeCode_UnexpectedStoreError_Propagates(t *testing.T) {
	memClient, err := memory.NewClient(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = memClient.Close() })
	wantErr := errors.New("store unavailable")
	failing := &failingGetStore{
		Client:    memClient,
		keyPrefix: store.SecretKeyPrefix(pairingCodeKeyPrefix),
		err:       wantErr,
	}
	s := NewPairingService(failing)

	_, err = s.ExchangeCode(t.Context(), "00000000", "")
	require.ErrorIs(t, err, wantErr,
		"an unexpected store failure resolving the pairing code itself must not "+
			"be reported as an invalid code")
	require.NotErrorIs(t, err, ErrInvalidCode)
}

func TestPairingService_ExchangeCode_Success_DoesNotCreateFailureCounter(t *testing.T) {
	s := newTestPairingService(t)
	code, err := s.IssueCode(t.Context(), domainedge.StaticIdentityKey)
	require.NoError(t, err)

	_, err = s.ExchangeCode(t.Context(), code, "")
	require.NoError(t, err)

	_, err = s.store.Get(t.Context(), pairFailureKey(code))
	require.ErrorIs(t, err, store.ErrNotFound,
		"a successful exchange must not create a failure counter entry")
}

// --- ストアキー: 秘匿値（ペアリングコード、edge token）をキーに含めない ---

// recordingStore は呼ばれたキーをすべて記録する。
type recordingStore struct {
	store.Client

	mu   sync.Mutex
	keys []string
}

func (s *recordingStore) record(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys = append(s.keys, key)
}

func (s *recordingStore) Set(ctx context.Context, key string, value any, ttl time.Duration) error {
	s.record(key)
	return s.Client.Set(ctx, key, value, ttl)
}

func (s *recordingStore) SetIfAbsent(
	ctx context.Context, key string, value any, ttl time.Duration,
) (bool, error) {
	s.record(key)
	return s.Client.SetIfAbsent(ctx, key, value, ttl)
}

func (s *recordingStore) Get(ctx context.Context, key string) (string, error) {
	s.record(key)
	return s.Client.Get(ctx, key)
}

func (s *recordingStore) Expire(ctx context.Context, key string, ttl time.Duration) error {
	s.record(key)
	return s.Client.Expire(ctx, key, ttl)
}

func (s *recordingStore) Del(ctx context.Context, key string) error {
	s.record(key)
	return s.Client.Del(ctx, key)
}

func TestPairingService_StoreKeys_DoNotContainCodeOrToken(t *testing.T) {
	memClient, err := memory.NewClient(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = memClient.Close() })
	rec := &recordingStore{Client: memClient}
	s := NewPairingService(rec)

	code, err := s.IssueCode(t.Context(), "user-a")
	require.NoError(t, err)
	token, err := s.ExchangeCode(t.Context(), code, "")
	require.NoError(t, err)
	_, err = s.Authenticate(t.Context(), token)
	require.NoError(t, err)

	code2 := seedPairingCode(t, s, "user-b")
	_, err = s.ExchangeCode(t.Context(), code2, token)
	require.NoError(t, err)

	for _, key := range rec.keys {
		require.NotContains(t, key, code)
		require.NotContains(t, key, code2)
		require.NotContains(t, key, token)
	}
}

// 1.32.x 以前が書いた edge token（値そのものがキー）でも認証でき、以後はハッシュ済みキーで
// 読み書きする。旧形式のキーは残す（旧バージョンのレプリカも同じ token を読めるように）。
func TestPairingService_Authenticate_LegacyTokenKey_MigratesToHashedKey(t *testing.T) {
	s := newTestPairingService(t)
	const token = "legacy-token"
	raw, err := json.Marshal(edgeTokenData{IdentityKeys: []string{"user-a"}})
	require.NoError(t, err)
	require.NoError(
		t,
		s.store.Set(t.Context(), legacyEdgeTokenKey(token), raw, edgeTokenSlidingTTL),
	)

	keys, err := s.Authenticate(t.Context(), token)
	require.NoError(t, err)
	require.Equal(t, []domainedge.IdentityKey{"user-a"}, keys.WebMCP)

	migrated, err := s.store.Get(t.Context(), edgeTokenKey(token))
	require.NoError(t, err)
	require.JSONEq(t, string(raw), migrated)
	_, err = s.store.Get(t.Context(), legacyEdgeTokenKey(token))
	require.NoError(t, err, "the legacy key is left to expire so older replicas can still read it")
}

// 旧形式の token へのバインディング追加は、ハッシュ済みキーへ引き継いでから行う。
func TestPairingService_ExchangeCode_LegacyExistingToken_AppendsBinding(t *testing.T) {
	s := newTestPairingService(t)
	const token = "legacy-token"
	raw, err := json.Marshal(edgeTokenData{IdentityKeys: []string{"user-a"}})
	require.NoError(t, err)
	require.NoError(
		t,
		s.store.Set(t.Context(), legacyEdgeTokenKey(token), raw, edgeTokenSlidingTTL),
	)

	code := seedPairingCode(t, s, "user-b")
	got, err := s.ExchangeCode(t.Context(), code, token)
	require.NoError(t, err)
	require.Equal(t, token, got)

	keys, err := s.Authenticate(t.Context(), token)
	require.NoError(t, err)
	require.Equal(t, []domainedge.IdentityKey{"user-a", "user-b"}, keys.WebMCP)
}

// Revoke は旧形式のキーも消す。残っていると、次の認証で引き継がれて token が生き返る。
func TestPairingService_Revoke_DeletesLegacyTokenKey(t *testing.T) {
	s := newTestPairingService(t)
	const token = "legacy-token"
	raw, err := json.Marshal(edgeTokenData{IdentityKeys: []string{"user-a"}})
	require.NoError(t, err)
	require.NoError(
		t,
		s.store.Set(t.Context(), legacyEdgeTokenKey(token), raw, edgeTokenSlidingTTL),
	)
	_, err = s.Authenticate(t.Context(), token)
	require.NoError(t, err)

	require.NoError(t, s.Revoke(t.Context(), token))

	_, err = s.Authenticate(t.Context(), token)
	require.ErrorIs(t, err, ErrInvalidToken)
}

// 旧形式のキーの参照が失敗しても、token を含むストアのエラー文は外へ出さない。
func TestPairingService_Authenticate_LegacyStoreError_DoesNotLeakToken(t *testing.T) {
	memClient, err := memory.NewClient(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = memClient.Close() })
	const token = "leaky-token"
	failing := &failingGetStore{
		Client:    memClient,
		keyPrefix: edgeTokenKeyPrefix,
		err:       errors.New("get " + legacyEdgeTokenKey(token) + ": connection refused"),
	}
	s := NewPairingService(failing)

	_, _, err = s.getEdgeToken(t.Context(), token)
	require.Error(t, err)
	require.NotContains(t, err.Error(), token)
}

// afterDelStore は、最初の Del の直後に hook を 1 回だけ呼ぶ。
type afterDelStore struct {
	store.Client

	once sync.Once
	hook func()
}

func (s *afterDelStore) Del(ctx context.Context, key string) error {
	err := s.Client.Del(ctx, key)
	s.once.Do(s.hook)
	return err
}

// 失効の途中に認証が割り込んでも、旧形式のキーからの引き継ぎで token が生き返らない。
func TestPairingService_Revoke_DuringConcurrentAuthenticate_StaysRevoked(t *testing.T) {
	memClient, err := memory.NewClient(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = memClient.Close() })
	const token = "legacy-token"
	hooked := &afterDelStore{Client: memClient}
	s := NewPairingService(hooked)
	raw, err := json.Marshal(edgeTokenData{IdentityKeys: []string{"user-a"}})
	require.NoError(t, err)
	require.NoError(
		t,
		memClient.Set(t.Context(), legacyEdgeTokenKey(token), raw, edgeTokenSlidingTTL),
	)
	_, err = s.Authenticate(t.Context(), token)
	require.NoError(t, err)

	done := make(chan struct{})
	hooked.hook = func() {
		go func() {
			defer close(done)
			_, _ = s.Authenticate(t.Context(), token)
		}()
		// 引き継ぎがロックで待つなら Revoke が先に進む必要があるので、終わりは待ち切らない。
		select {
		case <-done:
		case <-time.After(100 * time.Millisecond):
		}
	}
	require.NoError(t, s.Revoke(t.Context(), token))
	<-done

	_, err = s.Authenticate(t.Context(), token)
	require.ErrorIs(t, err, ErrInvalidToken)
}

// readOnlyStore は、Set だけが失敗するストア（Redis が maxmemory に達したときなど）。
type readOnlyStore struct {
	store.Client
	readOnly bool
}

func (s *readOnlyStore) SetIfAbsent(
	ctx context.Context, key string, value any, ttl time.Duration,
) (bool, error) {
	if s.readOnly {
		return false, errors.New("OOM command not allowed")
	}
	return s.Client.SetIfAbsent(ctx, key, value, ttl)
}

func (s *readOnlyStore) Set(ctx context.Context, key string, value any, ttl time.Duration) error {
	if s.readOnly {
		return errors.New("OOM command not allowed")
	}
	return s.Client.Set(ctx, key, value, ttl)
}

// ハッシュ済みキーへ写せなくても、旧形式の token は認証できる。写すのは次の機会に行う。
func TestPairingService_Authenticate_LegacyTokenKey_MigrationFails_StillAuthenticates(
	t *testing.T,
) {
	memClient, err := memory.NewClient(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = memClient.Close() })
	st := &readOnlyStore{Client: memClient}
	s := NewPairingService(st)
	const token = "legacy-token"
	raw, err := json.Marshal(edgeTokenData{IdentityKeys: []string{"user-a"}})
	require.NoError(t, err)
	require.NoError(t, st.Set(t.Context(), legacyEdgeTokenKey(token), raw, edgeTokenSlidingTTL))

	st.readOnly = true
	keys, err := s.Authenticate(t.Context(), token)
	require.NoError(t, err)
	require.Equal(t, []domainedge.IdentityKey{"user-a"}, keys.WebMCP)

	st.readOnly = false
	_, err = s.Authenticate(t.Context(), token)
	require.NoError(t, err)
	_, err = st.Get(t.Context(), edgeTokenKey(token))
	require.NoError(t, err)
}

// afterGetStore は、key を引いた直後に 1 度だけ fn を呼ぶ。
type afterGetStore struct {
	store.Client
	key string
	fn  func()
}

func (s *afterGetStore) Get(ctx context.Context, key string) (string, error) {
	raw, err := s.Client.Get(ctx, key)
	if fn := s.fn; fn != nil && key == s.key {
		s.fn = nil
		fn()
	}
	return raw, err
}

// 引き継ぎの途中で別のレプリカがバインディングを足しても、旧形式の内容で上書きしない。
func TestPairingService_Authenticate_LegacyTokenKey_KeepsBindingFromOtherReplica(t *testing.T) {
	memClient, err := memory.NewClient(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = memClient.Close() })
	const token = "legacy-token"
	raw, err := json.Marshal(edgeTokenData{IdentityKeys: []string{"user-a"}})
	require.NoError(t, err)
	require.NoError(
		t, memClient.Set(t.Context(), legacyEdgeTokenKey(token), raw, edgeTokenSlidingTTL),
	)

	other := NewPairingService(memClient)
	code := seedPairingCode(t, other, "user-b")
	s := NewPairingService(&afterGetStore{
		Client: memClient,
		key:    legacyEdgeTokenKey(token),
		fn: func() {
			_, exErr := other.ExchangeCode(t.Context(), code, token)
			require.NoError(t, exErr)
		},
	})
	keys, err := s.Authenticate(t.Context(), token)
	require.NoError(t, err)
	require.Equal(t, []domainedge.IdentityKey{"user-a", "user-b"}, keys.WebMCP)
}

// 別のレプリカは appendMu を共有しないので、失効と同時に、消す前の値を書き戻すことがある。
func TestPairingService_Revoke_StaysRevokedWhenAnotherReplicaWritesBack(t *testing.T) {
	client, err := memory.NewClient(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	s := NewPairingService(client)
	const raw = `{"identityKeys":["static"]}`
	require.NoError(t, client.Set(t.Context(), edgeTokenKey("tok"), raw, edgeTokenSlidingTTL))

	require.NoError(t, s.Revoke(t.Context(), "tok"))
	require.NoError(t, client.Set(t.Context(), edgeTokenKey("tok"), raw, edgeTokenSlidingTTL))

	_, err = s.Authenticate(t.Context(), "tok")
	require.ErrorIs(t, err, ErrInvalidToken)
	code, err := s.IssueCode(t.Context(), "static")
	require.NoError(t, err)
	token, err := s.ExchangeCode(t.Context(), code, "tok")
	require.NoError(t, err)
	require.NotEqual(t, "tok", token, "pairing must not revive a revoked token")
}

func TestPairingService_Revoke_UnknownToken_StoresNothing(t *testing.T) {
	client, err := memory.NewClient(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })

	require.NoError(t, NewPairingService(client).Revoke(t.Context(), "unknown"))

	_, err = client.Get(t.Context(), revokedTokenKey("unknown"))
	require.ErrorIs(t, err, store.ErrNotFound)
}

// 知らない token の要求が、ほかの利用者のペアリングや失効と同じロックを待たない。
func TestPairingService_UnknownToken_DoesNotTakeTheLock(t *testing.T) {
	client, err := memory.NewClient(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	s := NewPairingService(client)
	s.appendMu.Lock()
	defer s.appendMu.Unlock()

	done := make(chan error, 2)
	go func() {
		_, err := s.Authenticate(t.Context(), "unknown")
		done <- err
		done <- s.Revoke(t.Context(), "unknown")
	}()
	for _, want := range []error{ErrInvalidToken, nil} {
		select {
		case err := <-done:
			require.ErrorIs(t, err, want)
		case <-time.After(5 * time.Second):
			t.Fatal("blocked on the lock")
		}
	}
}

// コードを発行したサーバーの種類ごとに、token の用途を分ける。
func TestPairingService_Authenticate_SeparatesWebMCPAndDeviceBindings(t *testing.T) {
	s := newTestPairingService(t)
	user := domainedge.IdentityKey("oauth:user-a")
	code, err := s.IssueDeviceCode(t.Context(), user)
	require.NoError(t, err)
	device, err := s.ExchangeCode(t.Context(), code, "")
	require.NoError(t, err)
	bindings, err := s.Authenticate(t.Context(), device)
	require.NoError(t, err)
	require.Empty(t, bindings.WebMCP)
	require.Equal(t, []domainedge.IdentityKey{user}, bindings.Device)

	extension, err := s.ExchangeCode(t.Context(), seedPairingCode(t, s, user), "")
	require.NoError(t, err)
	bindings, err = s.Authenticate(t.Context(), extension)
	require.NoError(t, err)
	require.Equal(t, []domainedge.IdentityKey{user}, bindings.WebMCP)
	require.Empty(t, bindings.Device)

	// 同じ token に両方のコードを使えば、両方に使える。
	got, err := s.ExchangeCode(t.Context(), seedPairingCode(t, s, user), device)
	require.NoError(t, err)
	require.Equal(t, device, got)
	bindings, err = s.Authenticate(t.Context(), device)
	require.NoError(t, err)
	require.Equal(t, Bindings{
		WebMCP: []domainedge.IdentityKey{user}, Device: []domainedge.IdentityKey{user},
	}, bindings)
}

// 用途を分ける前に発行した token とコードは、拡張用として扱う。
func TestPairingService_Authenticate_TokenWithoutKind_IsForWebMCP(t *testing.T) {
	s := newTestPairingService(t)
	require.NoError(t, s.store.Set(t.Context(), edgeTokenKey("tok"),
		`{"identityKeys":["static"],"revoked":false}`, edgeTokenSlidingTTL))
	require.NoError(t, s.store.Set(t.Context(), pairingCodeKey("12345678"),
		`{"identityKey":"oauth:user-a"}`, pairingCodeTTL))
	_, err := s.ExchangeCode(t.Context(), "12345678", "tok")
	require.NoError(t, err)
	bindings, err := s.Authenticate(t.Context(), "tok")
	require.NoError(t, err)
	require.Equal(t, []domainedge.IdentityKey{"static", "oauth:user-a"}, bindings.WebMCP)
	require.Empty(t, bindings.Device)
}

// 1.33.x 以前のレプリカが混在していても（ロールバック後も）、デバイス用のコードと token が
// 拡張用にならず、結び付きも失わない。旧バージョンは identityKeys 以外の項目を捨てて書き戻す。
func TestPairingService_DeviceBinding_SurvivesOldVersion(t *testing.T) {
	s := newTestPairingService(t)
	user := domainedge.IdentityKey("dXNlcg:YQ")
	code, err := s.IssueDeviceCode(t.Context(), user)
	require.NoError(t, err)
	raw, err := s.store.Get(t.Context(), pairingCodeKey(code))
	require.NoError(t, err)
	var oldCode struct {
		IdentityKey string `json:"identityKey"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &oldCode))
	// 旧バージョンは、コードの値と一致する利用者にだけツールを公開する。
	require.NotEqual(t, string(user), oldCode.IdentityKey)

	// 旧バージョンがコードを交換し、続けて拡張用の結び付きを加える。
	oldToken, err := json.Marshal(map[string]any{
		"identityKeys": []string{oldCode.IdentityKey, "static"}, "revoked": false,
	})
	require.NoError(t, err)
	require.NoError(t, s.store.Set(t.Context(), edgeTokenKey("tok"), oldToken, edgeTokenSlidingTTL))
	bindings, err := s.Authenticate(t.Context(), "tok")
	require.NoError(t, err)
	require.Equal(t, Bindings{
		WebMCP: []domainedge.IdentityKey{"static"}, Device: []domainedge.IdentityKey{user},
	}, bindings)
}
