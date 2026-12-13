package config

import (
	"context"
	"fmt"
	"net/url"
	"time"

	validation "github.com/go-ozzo/ozzo-validation/v4"
)

// StdioSessionScope は stdio バックエンドのプロセス（= MCP セッション）を
// 呼び出し元とどう対応させるか。
type StdioSessionScope string

const (
	// StdioSessionScopeShared は 1 プロセスを全呼び出し元で共有する（既定）。
	StdioSessionScopeShared StdioSessionScope = "shared"
	// StdioSessionScopeAgent はエージェント（identity プロファイルで導出した
	// identityKey）ごとにプロセスを起動し、そのエージェントの呼び出しを同じ
	// プロセスへ送る。
	StdioSessionScopeAgent StdioSessionScope = "agent"
)

// DefaultStdioIdleTimeout は StdioSession.IdleTimeout が未設定のときの値。
const DefaultStdioIdleTimeout = 10 * time.Minute

// StdioGatewayConfig は stdio バックエンドのプロセスに関するゲートウェイ全体の設定
// （gateway.stdio）。
type StdioGatewayConfig struct {
	// MaxProcesses はこのゲートウェイ（Pod）が同時に起動しておける stdio
	// バックエンドのプロセス数の上限。全サーバー・全スコープの合計で数える。
	// 0（未設定）は無制限。
	MaxProcesses int `mapstructure:"maxProcesses"`

	// AdvertiseURL は、他のレプリカがこのレプリカへ届くための URL（例:
	// http://${POD_IP}:8081）。設定すると、agent スコープの stdio バックエンドへの
	// リクエストを、そのエージェントのプロセスを持つレプリカへ転送する。持ち主は
	// 共有ストアに記録するので redis が必要。未設定なら転送しない（単一レプリカ）。
	AdvertiseURL string `mapstructure:"advertiseURL"`
}

func (c StdioGatewayConfig) ValidateWithContext(ctx context.Context) error {
	return validation.ValidateStructWithContext(ctx, &c,
		validation.Field(&c.MaxProcesses, validation.Min(0)),
		validation.Field(&c.AdvertiseURL, validation.By(validateAdvertiseURL)),
	)
}

// validateAdvertiseURL は advertiseURL が http(s) のホスト付き URL で、パス・
// クエリ・認証情報を持たないことを確かめる（転送はリクエストのパスをそのまま
// 付けるため）。
func validateAdvertiseURL(value any) error {
	v, _ := value.(string)
	if v == "" {
		return nil
	}
	u, err := url.Parse(v)
	if err != nil {
		return fmt.Errorf("must be a valid URL: %w", err)
	}
	switch {
	case u.Scheme != "http" && u.Scheme != "https":
		return fmt.Errorf("must be an http:// or https:// URL")
	case u.Host == "":
		return fmt.Errorf("must have a host")
	case u.User != nil, u.RawQuery != "", u.Fragment != "", u.Path != "" && u.Path != "/":
		return fmt.Errorf("must not have userinfo, a path, a query or a fragment")
	}
	return nil
}

// StdioSession は stdio バックエンドのセッション（プロセス）の持ち方
// （mcpServers.<name>.session）。stdio トランスポートでのみ設定できる。
type StdioSession struct {
	// Scope は shared（既定）か agent。
	Scope StdioSessionScope `mapstructure:"scope"`
	// Identity はエージェントを識別する identities プロファイルの名前。
	// scope: agent で必須。
	Identity string `mapstructure:"identity"`
	// MaxProcesses はこのサーバーがエージェント用に同時に起動しておける
	// プロセス数の上限。0（未設定）は無制限（gateway.stdio.maxProcesses のみ）。
	// scope: agent でのみ有効。
	MaxProcesses int `mapstructure:"maxProcesses"`
	// IdleTimeout はエージェントのプロセスを、最後の呼び出しの完了からこの時間
	// 使われなければ終了する。未設定は DefaultStdioIdleTimeout。scope: agent
	// でのみ有効。
	IdleTimeout time.Duration `mapstructure:"idleTimeout"`
	// NotifyRestart は、前にプロセスを持っていたエージェントに新しいプロセスを
	// 起動したとき（アイドル回収・プロセスの異常終了・Pod の入れ替わりの後）、
	// 次の tools/call を実行せずに「状態が失われた」とエラーで知らせるか。
	// 未設定は true。scope: agent でのみ有効。
	NotifyRestart *bool `mapstructure:"notifyRestart"`
}

// NotifyRestartOrDefault は NotifyRestart の値（未設定なら true）を返す。nil でも呼べる。
func (s *StdioSession) NotifyRestartOrDefault() bool {
	if s == nil || s.NotifyRestart == nil {
		return true
	}
	return *s.NotifyRestart
}

// ScopeOrDefault returns Scope, falling back to StdioSessionScopeShared when
// unset.
func (s *StdioSession) ScopeOrDefault() StdioSessionScope {
	if s == nil || s.Scope == "" {
		return StdioSessionScopeShared
	}
	return s.Scope
}

// IdleTimeoutOrDefault returns IdleTimeout, falling back to
// DefaultStdioIdleTimeout when unset (<= 0).
func (s *StdioSession) IdleTimeoutOrDefault() time.Duration {
	if s == nil || s.IdleTimeout <= 0 {
		return DefaultStdioIdleTimeout
	}
	return s.IdleTimeout
}

func (s StdioSession) ValidateWithContext(ctx context.Context) error {
	isAgent := s.Scope == StdioSessionScopeAgent
	agentOnly := func(field string) validation.Rule {
		return validation.When(!isAgent,
			validation.Empty.Error(fmt.Sprintf("%s is only supported with scope: agent", field)),
		)
	}
	return validation.ValidateStructWithContext(
		ctx,
		&s,
		validation.Field(&s.Scope,
			validation.In(StdioSessionScopeShared, StdioSessionScopeAgent),
		),
		validation.Field(&s.Identity,
			agentOnly("identity"),
			validation.When(isAgent, validation.Required.Error(
				"is required with scope: agent (names the identities profile that identifies the agent)",
			)),
			validation.WithContext(func(ctx context.Context, value any) error {
				v, _ := value.(string)
				if !isAgent || v == "" {
					return nil
				}
				identities, _ := ctx.Value(identitiesContextKey{}).(map[string]*IdentityProfile)
				if _, ok := identities[v]; !ok {
					return fmt.Errorf("identity %q is not defined in identities", v)
				}
				return nil
			}),
		),
		validation.Field(&s.MaxProcesses, agentOnly("maxProcesses"), validation.Min(0)),
		validation.Field(
			&s.IdleTimeout,
			agentOnly("idleTimeout"),
			validation.Min(time.Duration(0)),
		),
		validation.Field(&s.NotifyRestart, validation.When(!isAgent,
			validation.Nil.Error("notifyRestart is only supported with scope: agent"),
		)),
	)
}

// IsAgentScopedStdio は、このサーバーがエージェントごとにプロセスを起動する
// stdio バックエンド（session.scope: agent）かどうかを返す。
func (s *Server) IsAgentScopedStdio() bool {
	return s.IsMCPBackend() && s.Transport == MCPTransportStdio &&
		s.Session.ScopeOrDefault() == StdioSessionScopeAgent
}

// validateSession は mcpServers.<name>.session を stdio トランスポートに限る。
func (s Server) validateSession(any) error {
	if s.Session != nil && (s.IsOpenAPI() || s.Transport != MCPTransportStdio) {
		return fmt.Errorf("is only supported for the stdio transport")
	}
	return nil
}
