package agentaffinity

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"time"

	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/metric/noop"
)

// ForwardedHeader marks a request one replica forwarded to the agent's owner
// replica. Its value is signed with gateway.encryptKey (shared by every
// replica), so a client cannot forge it, and is bound to the server, the
// agent, the target replica and a timestamp. The owner serves a request
// carrying a valid one locally without consulting the registry, which rules
// out forwarding loops.
const ForwardedHeader = "X-Manifold-Stdio-Forwarded"

const (
	forwardMarkerVersion = "v1"
	// forwardMarkerMaxAge bounds how long a marker is accepted, against replay.
	forwardMarkerMaxAge = time.Minute
	// forwardMACDomain separates this MAC from any other use of encryptKey.
	forwardMACDomain = "manifold/stdio-forward"
)

// Forwarder sends each request for an agent-scoped stdio server to the
// replica that owns the agent's process.
type Forwarder struct {
	registry  *Registry
	secret    []byte
	transport http.RoundTripper
	now       func() time.Time
	forwards  metric.Int64Counter
}

// NewForwarder returns a Forwarder. secret is gateway.encryptKey (decoded),
// shared by every replica. transport sends requests to other replicas
// (client.PeerTransport).
func NewForwarder(
	registry *Registry, secret []byte, transport http.RoundTripper, mp metric.MeterProvider,
) *Forwarder {
	meter := mp.Meter("github.com/nonchan7720/manifold/pkg/services/agentaffinity")
	forwards, err := meter.Int64Counter(
		"manifold.stdio.forwards",
		metric.WithUnit("{request}"),
		metric.WithDescription(
			"requests forwarded to the replica owning the agent's stdio process, by server and result",
		),
	)
	if err != nil {
		slog.Warn("failed to create metric", slog.String("metric", "manifold.stdio.forwards"),
			slog.Any("error", err))
		forwards, _ = noop.NewMeterProvider().Meter("").Int64Counter("manifold.stdio.forwards")
	}
	return &Forwarder{
		registry:  registry,
		secret:    secret,
		transport: transport,
		now:       time.Now,
		forwards:  forwards,
	}
}

// mac signs (server, identityKey, target instance, timestamp).
func (f *Forwarder) mac(
	server string, identityKey domainedge.IdentityKey, target string, ts int64,
) string {
	h := hmac.New(sha256.New, f.secret)
	for _, part := range []string{
		forwardMACDomain, forwardMarkerVersion, server, string(identityKey), target,
		strconv.FormatInt(ts, 10),
	} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (f *Forwarder) marker(
	server string,
	identityKey domainedge.IdentityKey,
	target string,
) string {
	ts := f.now().Unix()
	return forwardMarkerVersion + "." + strconv.FormatInt(ts, 10) + "." +
		f.mac(server, identityKey, target, ts)
}

// validMarker reports whether value is a fresh marker for this replica.
func (f *Forwarder) validMarker(
	value, server string, identityKey domainedge.IdentityKey,
) bool {
	version, rest, ok := strings.Cut(value, ".")
	if !ok || version != forwardMarkerVersion {
		return false
	}
	tsStr, sig, ok := strings.Cut(rest, ".")
	if !ok {
		return false
	}
	ts, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		return false
	}
	age := f.now().Sub(time.Unix(ts, 0))
	if age > forwardMarkerMaxAge || age < -forwardMarkerMaxAge {
		return false
	}
	want := f.mac(server, identityKey, f.registry.self.Instance, ts)
	return hmac.Equal([]byte(sig), []byte(want))
}

// Wrap returns next, preceded by the forwarding decision for server. The
// request context must carry the agent's identityKey
// (domainedge.WithIdentityKey); lease is how long ownership lasts without a
// request (session.idleTimeout plus a margin).
func (f *Forwarder) Wrap(server string, lease time.Duration, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		identityKey, ok := domainedge.IdentityKeyFromContext(ctx)
		if !ok || identityKey == "" {
			// agentIdentityMiddleware が必ず載せるので、ここに来るのは配線の不具合。
			// 下の MCPBackendClient が拒否するので、そのまま渡す。
			next.ServeHTTP(w, r)
			return
		}

		marker := r.Header.Get(ForwardedHeader)
		r.Header.Del(ForwardedHeader)
		if marker != "" && f.validMarker(marker, server, identityKey) {
			// 他の Pod がこの Pod を持ち主と見て転送してきた。ループさせないよう、
			// レジストリに関係なくここで処理する。
			if err := f.registry.Touch(ctx, server, identityKey, lease); err != nil {
				slog.WarnContext(ctx, "failed to refresh stdio agent ownership",
					slog.String("server", server), slog.String("error", err.Error()))
			}
			next.ServeHTTP(w, f.withRelease(r, server, identityKey))
			return
		}

		owner, self, err := f.registry.Resolve(ctx, server, identityKey, lease)
		if err != nil {
			// ストアに届かないときは、可用性を優先してこの Pod で処理する
			// （そのエージェントのプロセスが Pod をまたいで分かれうる）。
			slog.WarnContext(ctx, "failed to resolve stdio agent owner; serving locally",
				slog.String("server", server), slog.String("error", err.Error()))
			next.ServeHTTP(w, r)
			return
		}
		if self {
			next.ServeHTTP(w, f.withRelease(r, server, identityKey))
			return
		}
		f.forward(w, r, server, identityKey, owner)
	})
}

// forward proxies r to owner, streaming the response (Streamable HTTP / SSE).
func (f *Forwarder) forward(
	w http.ResponseWriter,
	r *http.Request,
	server string,
	identityKey domainedge.IdentityKey,
	owner Peer,
) {
	ctx := r.Context()
	target, err := url.Parse(owner.URL)
	if err != nil || (target.Scheme != "http" && target.Scheme != "https") || target.Host == "" {
		// 自分たちの Pod が書いた値なので通常起きない。転送先を推測しない。
		f.record(ctx, server, "error")
		slog.ErrorContext(ctx, "invalid stdio agent owner URL",
			slog.String("server", server), slog.String("owner", owner.URL))
		writeJSONError(w, http.StatusBadGateway, "owner_unavailable")
		return
	}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = pr.In.Host
			pr.SetXForwarded()
			pr.Out.Header.Set(ForwardedHeader, f.marker(server, identityKey, owner.Instance))
		},
		Transport:     f.transport,
		FlushInterval: -1, // SSE をバッファせずに流す
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			f.record(r.Context(), server, "error")
			if errors.Is(err, context.Canceled) {
				return // 呼び出し元が切った
			}
			slog.WarnContext(r.Context(), "failed to forward to the stdio agent owner",
				slog.String("server", server), slog.String("owner", owner.URL),
				slog.String("error", err.Error()))
			writeJSONError(w, http.StatusBadGateway, "owner_unavailable")
		},
		ModifyResponse: func(*http.Response) error {
			f.record(ctx, server, "ok")
			return nil
		},
	}
	proxy.ServeHTTP(w, r)
}

func (f *Forwarder) record(ctx context.Context, server, result string) {
	f.forwards.Add(context.WithoutCancel(ctx), 1, metric.WithAttributes(
		attribute.String("server", server), attribute.String("result", result)))
}

func writeJSONError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}

// withRelease は、この Pod がエージェントのプロセスを起動できなかったときに
// 持ち主を手放す関数を r の ctx に載せる（ReleaseOwnership）。
func (f *Forwarder) withRelease(
	r *http.Request, server string, identityKey domainedge.IdentityKey,
) *http.Request {
	release := func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
		defer cancel()
		if err := f.registry.Release(ctx, server, identityKey); err != nil {
			slog.WarnContext(ctx, "failed to release stdio agent ownership",
				slog.String("server", server), slog.String("error", err.Error()))
		}
	}
	return r.WithContext(WithOwnershipRelease(r.Context(), release))
}

const releaseTimeout = 2 * time.Second

type releaseKey struct{}

// WithOwnershipRelease returns ctx carrying release, which ReleaseOwnership
// calls. Forwarder sets it for requests this pod serves as the agent's owner.
func WithOwnershipRelease(ctx context.Context, release func(context.Context)) context.Context {
	return context.WithValue(ctx, releaseKey{}, release)
}

// ReleaseOwnership gives up this pod's ownership of the agent the request is
// for, when this pod cannot start the agent's process (its process limit was
// reached). The agent's next request is then claimed by whichever pod
// receives it, instead of being forwarded to this full pod until the lease
// expires. A no-op for requests that Forwarder did not route (a single
// replica, the shared scope).
func ReleaseOwnership(ctx context.Context) {
	if release, ok := ctx.Value(releaseKey{}).(func(context.Context)); ok {
		release(ctx)
	}
}

// LeaseFor returns the owner-record lease for a server whose agent processes
// stop after idleTimeout: a little longer, so the record outlives the process.
func LeaseFor(idleTimeout time.Duration) time.Duration {
	return idleTimeout + time.Minute
}
