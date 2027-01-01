package edge

import "errors"

var (
	// ErrInvalidCode is returned when a pairing code is unknown, expired, or
	// already consumed.
	ErrInvalidCode = errors.New("edge: invalid or expired pairing code")

	// ErrDeviceCode は、デバイス（provider: device）用のコードをブラウザ拡張で使おうとしたときに返す。
	ErrDeviceCode = errors.New("edge: this pairing code is for a device app")

	// ErrWebMCPCode は、ブラウザのタブ（provider: webmcp）用のコードをデバイスのアプリで使おうとしたときに
	// 返す。
	ErrWebMCPCode = errors.New("edge: this pairing code is for the browser extension")

	// ErrInvalidToken is returned when an edge token is unknown, expired, or
	// revoked.
	ErrInvalidToken = errors.New("edge: invalid or expired edge token")

	// ErrUnknownDevice is returned when no device with the given deviceId has
	// connected (or its record has expired, which its edge token does first).
	ErrUnknownDevice = errors.New("edge: no device with this deviceId has connected")

	// ErrRevokeIncomplete は、edge token は失効した（もう認証されない）が、古いエントリを消せなかった
	// ときに返す。同じ token で Revoke をやり直すと、残りを消せる。
	ErrRevokeIncomplete = errors.New("edge: the edge token is revoked, but its entries remain")

	// ErrRateLimited is returned when a pairing code is requested again for
	// the same identityKey within the rate-limit window.
	ErrRateLimited = errors.New("edge: pairing code requested too soon, try again shortly")

	// ErrIPRateLimited is returned when more than pairIPRateLimitMax
	// /edge/pair exchange attempts have been seen from the same IP within
	// pairIPRateLimitWindow (brute-force guard, independent of the
	// per-code failure counter below).
	ErrIPRateLimited = errors.New("edge: too many pairing attempts from this IP, try again later")

	// ErrNotPaired is returned when an edge token carries no identityKey
	// binding at all. Callers should surface the create_pairing_code tool as
	// the way to resolve it.
	ErrNotPaired = errors.New(
		"edge: token is not paired with any identity; call create_pairing_code and " +
			"pair the browser extension with the issued code",
	)
)
