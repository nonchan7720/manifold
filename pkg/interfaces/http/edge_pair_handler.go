package httphandler

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"

	"github.com/n-creativesystem/go-packages/lib/trace"
	"github.com/netinternet/remoteaddr"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/interfaces/http/middleware"
	edgeservices "github.com/nonchan7720/manifold/pkg/services/edge"
)

var (
	xForwardedForHeaders  = []string{"X-Forwarded-For"}
	cfConnectingIPHeaders = []string{"CF-Connecting-IP"}
)

// EdgePairHandler serves POST /edge/pair, exchanging a pairing code (issued
// via the create_pairing_code tool) for a long-lived edge token.
type EdgePairHandler struct {
	pairing         *edgeservices.PairingService
	forwarderGroups []*remoteaddr.Addr
	// onUnpair は、token を失効させたあとに、その deviceId を渡して呼ぶ。nil なら何もしない。
	onUnpair func(ctx context.Context, deviceID string)
}

// EdgePairHandlerOption は NewEdgePairHandler の任意の設定。
type EdgePairHandlerOption func(*EdgePairHandler)

// WithOnUnpair は、/edge/unpair で token を失効させたあとに fn を呼ぶ。接続をその場で切り、公開して
// いたツールの一覧を消すのに使う。
func WithOnUnpair(fn func(ctx context.Context, deviceID string)) EdgePairHandlerOption {
	return func(h *EdgePairHandler) { h.onUnpair = fn }
}

// NewEdgePairHandler creates an EdgePairHandler backed by pairing. Each
// trusted-proxy group gets its own remoteaddr.Addr scoped to the single
// header that group's proxy actually sets: RFC1918 (always, since it can't
// be spoofed over the internet) and edge.trustedForwarders (an
// operator-supplied CIDR, e.g. an ALB/Ingress subnet) both read
// X-Forwarded-For, while Cloudflare's published ranges — opt-in via
// edgeCfg.TrustCloudflare — read CF-Connecting-IP. Keeping the headers
// scoped per group stops a request that only arrives through one trusted
// proxy from forging the header another group would trust — see
// docs/design/webmcp-reverse-gateway-phase2_ja.md「Phase 1 からの持ち越し判断事項」.
func NewEdgePairHandler(
	pairing *edgeservices.PairingService,
	edgeCfg config.EdgeConfig,
	opts ...EdgePairHandlerOption,
) *EdgePairHandler {
	groups := []*remoteaddr.Addr{
		remoteaddr.Parse().SetForwarders(rfc1918Forwarders).SetHeaders(xForwardedForHeaders),
	}
	if edgeCfg.TrustCloudflare {
		groups = append(groups, remoteaddr.Parse().
			SetForwarders(cloudflareForwarders).
			SetHeaders(cfConnectingIPHeaders))
	}
	if len(edgeCfg.TrustedForwarders) > 0 {
		groups = append(groups, remoteaddr.Parse().
			SetForwarders(edgeCfg.TrustedForwarders).
			SetHeaders(xForwardedForHeaders))
	}
	h := &EdgePairHandler{pairing: pairing, forwarderGroups: groups}
	for _, opt := range opts {
		opt(h)
	}
	return h
}

// resolveIP returns r's caller IP for /edge/pair rate limiting: the raw TCP
// peer address, unless it falls within a trusted group's forwarders, in
// which case that group's own header is trusted instead (see
// NewEdgePairHandler).
func (h *EdgePairHandler) resolveIP(r *http.Request) string {
	raw, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	for _, group := range h.forwarderGroups {
		if ip, _ := group.IP(r); ip != "" && ip != raw {
			return ip
		}
	}
	return raw
}

// Pair handles POST /edge/pair {"code": "12345678", "token": "<existing edge
// token, optional>"} -> {"token": "...", "deviceId": "..."}. deviceId is what a
// device app sends back in device.up; the browser extension ignores it. A device app
// adds "provider": "device" so that a code for browser tabs is refused, not used up.
func (h *EdgePairHandler) Pair(w http.ResponseWriter, r *http.Request) {
	ctx := trace.StartSpan(r.Context(), "httphandler/EdgePairHandler/Pair")
	var err error
	defer func() { trace.EndSpan(ctx, err) }()

	writeError := func(status int, code string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
	}

	// /edge/pair は拡張とデバイスのアプリ専用。Web ページからの要求は、レート制限の枠を消費させずに拒否する
	// （CORS の応答ヘッダーは読み取りを防ぐだけで、要求そのものは届く）。
	if middleware.RejectWebPageOrigin(w, r) {
		return
	}

	ip := h.resolveIP(r)
	if err = h.pairing.RateLimitPairAttempt(ctx, ip); err != nil {
		if errors.Is(err, edgeservices.ErrIPRateLimited) {
			writeError(http.StatusTooManyRequests, "rate_limited")
		} else {
			writeError(http.StatusInternalServerError, "internal_error")
		}
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<10)
	var req struct {
		Code     string                 `json:"code"`
		Token    string                 `json:"token"`
		Provider config.ReverseProvider `json:"provider"`
	}
	if err = json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(http.StatusBadRequest, "invalid_request")
		return
	}
	if req.Code == "" || (req.Provider != "" && req.Provider != config.ReverseProviderDevice) {
		writeError(http.StatusBadRequest, "invalid_request")
		return
	}

	exchange := h.pairing.ExchangeCode
	switch {
	case r.Header.Get("Origin") != "":
		// Web ページは上で断ったので、Origin を送るのはブラウザ拡張だけ。
		exchange = h.pairing.ExchangeExtensionCode
	case req.Provider == config.ReverseProviderDevice:
		exchange = h.pairing.ExchangeDeviceCode
	}
	token, err := exchange(ctx, req.Code, req.Token)
	if err != nil {
		switch {
		case errors.Is(err, edgeservices.ErrInvalidCode):
			writeError(http.StatusBadRequest, "invalid_code")
		case errors.Is(err, edgeservices.ErrDeviceCode):
			writeError(http.StatusBadRequest, "device_code")
		case errors.Is(err, edgeservices.ErrWebMCPCode):
			writeError(http.StatusBadRequest, "webmcp_code")
		default:
			writeError(http.StatusInternalServerError, "internal_error")
		}
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{
		"token": token, "deviceId": edgeservices.DeviceID(token),
	})
}

// Unpair は POST /edge/unpair {"token": "<edge token>"} を処理し、token を失効させる。
// token を持っていること自体が失効させる権限になる（RFC 7009 と同じ）。知らない token でも
// 204 を返し、有効かどうかを教えない。
func (h *EdgePairHandler) Unpair(w http.ResponseWriter, r *http.Request) {
	ctx := trace.StartSpan(r.Context(), "httphandler/EdgePairHandler/Unpair")
	var err error
	defer func() { trace.EndSpan(ctx, err) }()

	writeError := func(status int, code string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
	}
	if middleware.RejectWebPageOrigin(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<10)
	var req struct {
		Token string `json:"token"`
	}
	if err = json.NewDecoder(r.Body).Decode(&req); err != nil || req.Token == "" {
		writeError(http.StatusBadRequest, "invalid_request")
		return
	}
	// アプリは、終了の間際に送って応答を待たずに切ることがある。途中で止めずに済ませる。
	revokeCtx := context.WithoutCancel(ctx)
	err = h.pairing.Revoke(revokeCtx, req.Token)
	// 後片付けだけが残ったときも、token はもう使えないので接続を切る。応答は 500 にして、アプリに
	// やり直させる。
	if h.onUnpair != nil && (err == nil || errors.Is(err, edgeservices.ErrRevokeIncomplete)) {
		h.onUnpair(revokeCtx, edgeservices.DeviceID(req.Token))
	}
	if err != nil {
		slog.ErrorContext(ctx, "edge: could not revoke the edge token", slog.Any("error", err))
		writeError(http.StatusInternalServerError, "internal_error")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
