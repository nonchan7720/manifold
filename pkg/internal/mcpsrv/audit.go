package mcpsrv

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/config"
	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
	"github.com/nonchan7720/manifold/pkg/internal/contexts"
	"github.com/nonchan7720/manifold/pkg/util"
)

// Audit outcomes recorded in the "outcome" field.
const (
	AuditOutcomeSuccess   = "success"
	AuditOutcomeToolError = "tool_error"
	AuditOutcomeDenied    = "denied"
	AuditOutcomeError     = "error"
)

// AuditLogger writes one JSON line per tools/call, resources/read and device event to its output (see
// config.AuditConfig). It is independent of the application log, so audit
// records can be shipped and retained separately.
type AuditLogger struct {
	logger           *slog.Logger
	headers          config.AuthzHeaders
	includeArguments bool
	redactor         *auditRedactor
	closer           io.Closer
	now              func() time.Time
}

// NewAuditLogger opens cfg's output and returns the logger. Callers check
// cfg.Enabled first. headers names the request headers carrying the
// caller's user ID and groups (authz.headers, whether or not authz is on).
func NewAuditLogger(cfg config.AuditConfig, headers config.AuthzHeaders) (*AuditLogger, error) {
	var (
		w      io.Writer
		closer io.Closer
	)
	switch output := cfg.OutputOrDefault(); output {
	case config.AuditOutputStdout:
		w = os.Stdout
	case config.AuditOutputStderr:
		w = os.Stderr
	default:
		f, err := os.OpenFile(output, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint: gosec
		if err != nil {
			return nil, fmt.Errorf("open audit output %q: %w", output, err)
		}
		w, closer = f, f
	}
	redactor, err := newAuditRedactor(cfg.Redact)
	if err != nil {
		if closer != nil {
			_ = closer.Close()
		}
		return nil, err
	}
	l := newAuditLoggerTo(w, headers, cfg.IncludeArguments)
	l.redactor = redactor
	l.closer = closer
	return l, nil
}

func newAuditLoggerTo(
	w io.Writer,
	headers config.AuthzHeaders,
	includeArguments bool,
) *AuditLogger {
	// 既定のキー名だけで伏せる redactor は、正規表現が無いので失敗しない。
	redactor, _ := newAuditRedactor(config.AuditRedactConfig{})
	return &AuditLogger{
		logger:           slog.New(slog.NewJSONHandler(w, nil)),
		headers:          headers,
		includeArguments: includeArguments,
		redactor:         redactor,
		now:              time.Now,
	}
}

// Close closes the output file, if Output named one.
func (l *AuditLogger) Close() error {
	if l == nil || l.closer == nil {
		return nil
	}
	return l.closer.Close()
}

// tokenFingerprint identifies the caller's bearer token without recording
// it: the first 12 hex characters of its SHA-256.
func tokenFingerprint(token string) string {
	if token == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])[:12]
}

func auditOutcome(res mcp.Result, err error) string {
	switch {
	case errors.Is(err, errToolNotAllowedByPolicy):
		return AuditOutcomeDenied
	case err != nil:
		return AuditOutcomeError
	}
	if callRes, ok := res.(*mcp.CallToolResult); ok && callRes.IsError {
		return AuditOutcomeToolError
	}
	return AuditOutcomeSuccess
}

// auditTarget は記録する要求の内容。
type auditTarget struct {
	event     string
	name      slog.Attr
	arguments json.RawMessage
	// uri は、エラーから伏せるリソースの URI。resource にそのまま記録する URI なら空。
	uri string
}

// target は req が記録の対象（tools/call か resources/read）なら、その内容を返す。
func (l *AuditLogger) target(method string, req mcp.Request) (auditTarget, bool) {
	switch method {
	case authzMethodToolsCall:
		if params, ok := req.GetParams().(*mcp.CallToolParamsRaw); ok {
			return auditTarget{
				event: "tool_call", name: slog.String("tool", params.Name),
				arguments: params.Arguments,
			}, true
		}
	case authzMethodResourcesRead:
		if params, ok := req.GetParams().(*mcp.ReadResourceParams); ok && params != nil {
			logged := l.redactor.redactResourceURI(params.URI)
			target := auditTarget{
				event: "resource_read", name: slog.String("resource", logged),
			}
			if logged != params.URI {
				target.uri = params.URI
			}
			return target, true
		}
	}
	return auditTarget{}, false
}

func (l *AuditLogger) record(
	ctx context.Context,
	server, service string,
	req mcp.Request,
	target auditTarget,
	start time.Time,
	res mcp.Result,
	err error,
) {
	attrs := []slog.Attr{
		slog.String("event", target.event),
		slog.String("server", server),
		slog.String("service", service),
		target.name,
		slog.String("outcome", auditOutcome(res, err)),
		slog.Int64("duration_ms", l.now().Sub(start).Milliseconds()),
	}
	if extra := req.GetExtra(); extra != nil && extra.Header != nil {
		if user := extra.Header.Get(l.headers.UserID); user != "" {
			attrs = append(attrs, slog.String("user", user))
		}
		if groups := extra.Header.Get(l.headers.UserGroups); groups != "" {
			attrs = append(attrs, slog.String("groups", groups))
		}
	}
	if fp := tokenFingerprint(contexts.FromRequestAuthHeader(ctx)); fp != "" {
		attrs = append(attrs, slog.String("token", fp))
	}
	// 逆方向（WebMCP）のエンドポイントは JWT を検証しないので user / groups /
	// token が空になる。呼び出し元は identityKey でしか分からない。
	if key, ok := domainedge.IdentityKeyFromContext(ctx); ok && key != "" {
		attrs = append(attrs, slog.String("identity", string(key)))
	}
	if err != nil {
		attrs = append(attrs, slog.String(
			"error", l.redactor.redactString(util.RedactError(err, target.uri).Error()),
		))
	}
	if l.includeArguments && len(target.arguments) > 0 {
		attrs = append(attrs, slog.Any("arguments", l.redactor.redactArguments(target.arguments)))
	}
	// 呼び出し元がキャンセルしても監査記録は残す。
	l.logger.LogAttrs(context.WithoutCancel(ctx), slog.LevelInfo, "audit", attrs...)
}

// recordDeviceEvent は、デバイスが送ったイベントを 1 行書く。data には通知の本文などの個人情報が
// 入りうるので、引数と同じく includeArguments のときだけ、伏せたうえで記録する。書けなければエラーを返す。
func (l *AuditLogger) recordDeviceEvent(
	ctx context.Context,
	identityKey domainedge.IdentityKey,
	deviceID string,
	event deviceEvent,
) error {
	if l == nil {
		return nil
	}
	attrs := []slog.Attr{
		slog.String("event", "device_event"),
		slog.String("type", l.redactor.redactString(event.Type)),
		slog.String("device", deviceID),
		slog.String("identity", string(identityKey)),
	}
	if event.At != "" {
		attrs = append(attrs, slog.String("at", l.redactor.redactString(event.At)))
	}
	switch {
	case !l.includeArguments:
	case event.omittedBytes > 0:
		attrs = append(attrs, slog.Int("data_omitted_bytes", event.omittedBytes))
	case len(event.Data) > 0:
		attrs = append(attrs, slog.Any("data", l.redactor.redactArguments(event.Data)))
	}
	// Logger のメソッドは書き込みのエラーを捨てるので、Handler を直接呼ぶ。
	record := slog.NewRecord(time.Now(), slog.LevelInfo, "audit", 0)
	record.AddAttrs(attrs...)
	return l.logger.Handler().Handle(context.WithoutCancel(ctx), record)
}

// newAuditMiddleware returns the middleware recording every tools/call and resources/read on
// server, or nil when l is nil. It sits outside authz so denied calls are
// recorded too.
func newAuditMiddleware(server, service string, l *AuditLogger) mcp.Middleware {
	if l == nil {
		return nil
	}
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			target, ok := l.target(method, req)
			if !ok {
				return next(ctx, method, req)
			}
			start := l.now()
			res, err := next(ctx, method, req)
			l.record(ctx, server, service, req, target, start, res, err)
			return res, err
		}
	}
}
