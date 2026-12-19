package authz

import "context"

// ToolRef identifies a single MCP tool by its owning server and tool name.
// Service is the server's service code (config.Server.ServiceCode), passed to
// the PDP alongside Server so a policy can grant a whole service at once.
type ToolRef struct {
	Server  string
	Service string
	Name    string
}

// serviceCode returns Service, falling back to Server when unset — the same
// default config.Server.ServiceCode applies to a server without a service.
func (t ToolRef) serviceCode() string {
	if t.Service == "" {
		return t.Server
	}
	return t.Service
}

// CatalogScope はカタログ閲覧の判定の対象範囲。ゼロ値は全サーバーの一覧
// （GET /mcp/list?tools=true）で、Server を指定すると、そのサーバー 1 つに絞った一覧
// （&server=<name>）の判定になる。Service は ToolRef と同じく、空なら Server を使う。
type CatalogScope struct {
	Server  string
	Service string
}

// serviceCode は ToolRef.serviceCode と同じ規則で、Service が未設定なら Server を返す。
func (c CatalogScope) serviceCode() string {
	return ToolRef{Server: c.Server, Service: c.Service}.serviceCode()
}

// Decider is the PEP-facing interface for a tool-authorization PDP.
type Decider interface {
	// Allow reports whether p may call t.
	Allow(ctx context.Context, p Principal, t ToolRef) (bool, error)

	// AllowedTools filters tools down to the subset p may call, preserving
	// the input order.
	AllowedTools(ctx context.Context, p Principal, tools []ToolRef) ([]ToolRef, error)

	// AllowCatalog reports whether p may read the unfiltered tool catalog
	// (GET /mcp/list?tools=true). scope がゼロ値なら全件、Server 付きなら
	// そのサーバーのカタログの判定になる。
	AllowCatalog(ctx context.Context, p Principal, scope CatalogScope) (bool, error)
}
