package mcpsrv

import (
	"context"
	"log/slog"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nonchan7720/manifold/pkg/internal/skills"
)

// Skills over MCP（SEP-2640, io.modelcontextprotocol/skills 拡張）の配信。
//
// OpenAPI モードのサーバーは、spec の x-mcp.skills で宣言したスキルを Resource として公開する。
//
//   - 各ファイルを skill://<server>/<skill>/<path> の Resource として登録する。SKILL.md は
//     skill://<server>/<skill>/SKILL.md。ファイルの本体は SDK の resources/list・resources/read が返す。
//   - skills/list・skills/get をカスタムメソッドとして実装する。resources は digest と size の配列で返す
//     （内容は静的に決まるので "dynamic" にはしない）。resources/directory/read は実装しない。
//   - capabilities.extensions["io.modelcontextprotocol/skills"] は initialize と server/discover の
//     結果に足す（newSkillsCapabilityMiddleware）。スキルは spec のリフレッシュで増減するため、
//     サーバーの作成時には決まらない。
//
// authz が有効なら、skills/list・skills/get・resources/* はすべて URI を "resource:" 付きの名前で
// 判定する（NewAuthzMiddleware と authz_skills.go）。

const (
	skillsMethodList = "skills/list"
	skillsMethodGet  = "skills/get"

	skillURIScheme = "skill://"
)

// skillURI は OpenAPI モードのスキルのファイルの URI。サーバー名を含めるのは、複数の
// バックエンドを 1 つの口に集約するホストで、別のサーバーの同名のスキルと衝突させないため。
func skillURI(server, skill, file string) string {
	return skillURIPrefix(server) + url.PathEscape(skill) + "/" + escapePath(file)
}

// skillURIPrefix は server のスキルの URI の共通の接頭辞（skill://<server>/）。
func skillURIPrefix(server string) string {
	return skillURIScheme + url.PathEscape(server) + "/"
}

func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

// skillResourceEntry は skills/list・skills/get の resources の要素。
type skillResourceEntry struct {
	URI    string `json:"uri"`
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
}

// skillEntry は skills/list・skills/get が返すスキル 1 件。
type skillEntry struct {
	URI         string               `json:"uri"`
	Frontmatter map[string]any       `json:"frontmatter"`
	Resources   []skillResourceEntry `json:"resources"`
}

type skillsListParams struct {
	mcp.ParamsBase
	Cursor string `json:"cursor,omitempty"`
}

type skillsGetParams struct {
	mcp.ParamsBase
	URI string `json:"uri"`
}

// skillsListResult は skills/list の結果。2026-07-28 以降のプロトコルでは resultType と
// SEP-2549 のキャッシュ項目を付ける。
type skillsListResult struct {
	mcp.ResultBase
	ResultType string       `json:"resultType,omitempty"`
	TTLMs      *int         `json:"ttlMs,omitempty"`
	CacheScope string       `json:"cacheScope,omitempty"`
	Skills     []skillEntry `json:"skills"`
}

type skillsGetResult struct {
	mcp.ResultBase
	ResultType string     `json:"resultType,omitempty"`
	Skill      skillEntry `json:"skill"`
}

// servedFile は skills/list の 1 ファイルと、resources/read で返す内容。
type servedFile struct {
	skill string
	file  skills.RenderedFile
}

// servedSkills はあるサーバーが今配信しているスキルの全体。作った後は変更しない。
type servedSkills struct {
	entries []skillEntry
	// entryByURI は SKILL.md の URI → スキル。
	entryByURI map[string]skillEntry
	// files はファイルの URI → 内容。
	files map[string]servedFile
	// resources は登録する Resource（URI の昇順ではなく、スキル名・ファイルの並び）。
	resources []*mcp.Resource
}

func newServedSkills(server string, bundles []SkillBundle) *servedSkills {
	s := &servedSkills{
		entryByURI: make(map[string]skillEntry, len(bundles)),
		files:      map[string]servedFile{},
	}
	for _, b := range bundles {
		r := b.Rendered
		entry := skillEntry{
			URI:         skillURI(server, r.Name, skills.SkillFile),
			Frontmatter: maps.Clone(r.Frontmatter),
		}
		for _, f := range r.Files {
			uri := skillURI(server, r.Name, f.Path)
			entry.Resources = append(entry.Resources,
				skillResourceEntry{URI: uri, Digest: f.Digest, Size: f.Size})
			s.files[uri] = servedFile{skill: r.Name, file: f}
			res := &mcp.Resource{URI: uri, Name: f.Path, MIMEType: f.MIMEType, Size: f.Size}
			if f.Path == skills.SkillFile {
				// SEP-2640: SKILL.md の name と description は frontmatter のもの。
				res.Name = r.Name
				res.Description, _ = r.Frontmatter["description"].(string)
			}
			s.resources = append(s.resources, res)
		}
		s.entries = append(s.entries, entry)
		s.entryByURI[entry.URI] = entry
	}
	return s
}

// skillServer は OpenAPI モードのサーバー 1 つ分のスキルの配信。spec のリフレッシュで
// set が呼ばれるたびに、配信する内容を入れ替える。
type skillServer struct {
	server string
	srv    *mcp.Server

	current atomic.Pointer[servedSkills]

	// mu は set を直列にし、registered を守る。
	mu         sync.Mutex
	registered bool
}

func newSkillServer(server string, srv *mcp.Server) *skillServer {
	return &skillServer{server: server, srv: srv}
}

// active はスキルを 1 つ以上配信しているかを返す。
func (s *skillServer) active() bool {
	cur := s.current.Load()
	return cur != nil && len(cur.entries) > 0
}

// set は配信するスキルを bundles に入れ替える。空なら配信をやめる。
func (s *skillServer) set(ctx context.Context, bundles []SkillBundle) {
	next := newServedSkills(s.server, bundles)

	s.mu.Lock()
	defer s.mu.Unlock()
	if len(bundles) > 0 && !s.registered {
		// 宣言の無いサーバーには skills/* を生やさない（従来どおり method not found）。
		if err := mcp.AddReceivingCustomMethod(s.srv, skillsMethodList, s.list); err != nil {
			slog.ErrorContext(ctx, "failed to register skills/list", slog.Any("error", err))
			return
		}
		if err := mcp.AddReceivingCustomMethod(s.srv, skillsMethodGet, s.get); err != nil {
			slog.ErrorContext(ctx, "failed to register skills/get", slog.Any("error", err))
			return
		}
		s.registered = true
	}
	prev := s.current.Swap(next)

	if prev != nil {
		var stale []string
		for uri := range prev.files {
			if _, ok := next.files[uri]; !ok {
				stale = append(stale, uri)
			}
		}
		if len(stale) > 0 {
			slices.Sort(stale)
			s.srv.RemoveResources(stale...)
		}
	}
	for _, res := range next.resources {
		s.srv.AddResource(res, s.read)
	}
}

func (s *skillServer) list(
	_ context.Context, ss *mcp.ServerSession, params *skillsListParams,
) (*skillsListResult, error) {
	// このハンドラは一度でもスキルを配信した後にだけ登録される。その後リフレッシュで
	// 全スキルが消えても、広告済みのセッションに method not found を返さず、空の一覧を返す。
	cur := s.current.Load()
	if cur == nil {
		cur = &servedSkills{}
	}
	if params != nil && params.Cursor != "" {
		return nil, invalidParamsError("invalid cursor")
	}
	res := &skillsListResult{Skills: append([]skillEntry{}, cur.entries...)}
	if sessionRequiresResultType(ss) {
		ttl := 0
		res.ResultType, res.TTLMs, res.CacheScope = resultTypeComplete, &ttl, "public"
	}
	return res, nil
}

func (s *skillServer) get(
	_ context.Context, ss *mcp.ServerSession, params *skillsGetParams,
) (*skillsGetResult, error) {
	// list と同じく、全スキルが消えた後は未知の URI として扱う（SEP-2640 は invalid params）。
	cur := s.current.Load()
	if cur == nil {
		cur = &servedSkills{}
	}
	if params == nil || params.URI == "" {
		return nil, invalidParamsError("uri is required")
	}
	entry, ok := cur.entryByURI[params.URI]
	if !ok {
		return nil, invalidParamsError("unknown skill")
	}
	res := &skillsGetResult{Skill: entry}
	if sessionRequiresResultType(ss) {
		res.ResultType = resultTypeComplete
	}
	return res, nil
}

// read は resources/read で、配信中のスキルのファイルを返す。
func (s *skillServer) read(
	_ context.Context, req *mcp.ReadResourceRequest,
) (*mcp.ReadResourceResult, error) {
	uri := req.Params.URI
	cur := s.current.Load()
	if cur == nil {
		return nil, mcp.ResourceNotFoundError(uri)
	}
	f, ok := cur.files[uri]
	if !ok {
		return nil, mcp.ResourceNotFoundError(uri)
	}
	contents := &mcp.ResourceContents{URI: uri, MIMEType: f.file.MIMEType}
	if utf8.Valid(f.file.Content) {
		contents.Text = string(f.file.Content)
	} else {
		contents.Blob = f.file.Content
	}
	if len(f.file.Content) == 0 {
		// 空ファイルは text も blob も JSON から省かれ、本文を持たない内容になる。
		// SEP-2640 のクライアントが取得できるよう、空の blob（"blob": ""）で返す。
		contents.Text, contents.Blob = "", []byte{}
	}
	return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{contents}}, nil
}

func invalidParamsError(msg string) error {
	return &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: msg}
}

const (
	methodInitialize = "initialize"
	methodDiscover   = "server/discover"
)

// newSkillsCapabilityMiddleware は initialize と server/discover の結果に、スキルを配信している間だけ
// Skills 拡張と resources capability を足す。
func newSkillsCapabilityMiddleware(active func() bool) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			res, err := next(ctx, method, req)
			if err != nil || (method != methodInitialize && method != methodDiscover) || !active() {
				return res, err
			}
			switch r := res.(type) {
			case *mcp.InitializeResult:
				copied := *r
				copied.Capabilities = withSkillsCapability(r.Capabilities)
				return &copied, nil
			case *mcp.DiscoverResult:
				copied := *r
				copied.Capabilities = withSkillsCapability(r.Capabilities)
				return &copied, nil
			}
			return res, nil
		}
	}
}

// withSkillsCapability は caps の複製に Skills 拡張を足す。SEP-2640 は拡張を宣言する
// サーバーに resources capability も求める。
func withSkillsCapability(caps *mcp.ServerCapabilities) *mcp.ServerCapabilities {
	var c mcp.ServerCapabilities
	if caps != nil {
		c = *caps
	}
	c.Extensions = maps.Clone(c.Extensions)
	c.AddExtension(skills.Extension, map[string]any{})
	if c.Resources == nil {
		c.Resources = &mcp.ResourceCapabilities{ListChanged: true}
	}
	return &c
}
