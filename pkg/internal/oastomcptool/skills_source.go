package oastomcptool

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/n-creativesystem/go-packages/lib/trace"
	"github.com/nonchan7720/manifold/pkg/internal/client"
	"github.com/nonchan7720/manifold/pkg/internal/skills"
)

// xMCPExtension は spec のルートの x-mcp 拡張。無ければ nil。OpenAPI 3.x と Swagger 2.x の
// どちらの文書でも読む。
func (s *SpecSource) xMCPExtension() any {
	switch {
	case s.OpenAPI != nil:
		return s.OpenAPI.Extensions["x-mcp"]
	case s.Swagger != nil:
		return s.Swagger.Extensions["x-mcp"]
	default:
		return nil
	}
}

// SkillDeclarations は spec のルートの x-mcp.skills を読んで検証する。宣言が無ければ nil。
func (s *SpecSource) SkillDeclarations() ([]skills.Declaration, error) {
	return skills.ParseDeclarations(s.xMCPExtension())
}

// ResolveSkills は x-mcp.skills の $ref（instructions と files）を読み、レンダリング前の
// スキルにする。相対パスの $ref は spec の場所から解決する。
func (s *SpecSource) ResolveSkills(
	ctx context.Context, decls []skills.Declaration,
) ([]skills.Skill, error) {
	return skills.Resolve(ctx, decls, s.skillRefReader())
}

// skillRefReader は spec の場所を基準に $ref を読む RefReader。spec が URL なら
// 相対 $ref を URL として解決して取得し、ファイルなら spec のあるディレクトリからの
// パスとして読む。configmap:// の spec は、キーにディレクトリが無く相対 $ref を解決できないので、
// $ref を使えない。
//
// 読み込みは limit バイトまでに抑える（全体を読んでから判定しない）。
func (s *SpecSource) skillRefReader() skills.RefReader {
	return func(ctx context.Context, ref string, limit int64) (_ []byte, rErr error) {
		ctx = trace.StartSpan(ctx, "oastomcptool/readSkillRef")
		defer func() { trace.EndSpan(ctx, rErr) }()

		target, err := resolveSkillRef(s.SpecPath, ref)
		if err != nil {
			return nil, err
		}
		if !isHTTPURL(target) {
			raw, err := readFileLimited(target, limit)
			if err != nil {
				// *fs.PathError はパスをそのまま文面に含めるので、原因（err.Err）だけを残す。
				if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
					err = pathErr.Err
				}
				return nil, fmt.Errorf("read $ref %q: %w", skills.RedactRef(ref), err)
			}
			return raw, nil
		}
		raw, err := fetchLimited(ctx, s.skillRefClient(target), target, limit)
		switch {
		case errors.Is(err, errRefTooLarge):
			return nil, fmt.Errorf("$ref %q: exceeds the remaining %d byte limit",
				skills.RedactRef(target), limit)
		case err != nil:
			return nil, &skills.FetchError{Ref: skills.RedactRef(target), Err: unwrapURLError(err)}
		}
		return raw, nil
	}
}

var errRefTooLarge = errors.New("$ref exceeds the size limit")

func isHTTPURL(u string) bool {
	return strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://")
}

// skillRefClient は target（http(s) の URL）の取得に使うクライアントを返す。
//
// $ref の宛先は spec の作者が決めるので、運用者が設定した URL 向けのクライアントを
// そのまま使うと、SKIP_SECURE_CLIENT で IP フィルタが外れた環境で内部ネットワークの内容を
// resources/read で返し得る（SSRF）。そこで次のように分ける。
//
//   - 解決後の URL が spec と同じオリジン（スキーム・ホスト・ポート）になる $ref: 運用者が
//     spec の取得先として選んだオリジンなので、spec 自体と同じクライアントで取得する（クラスタ内の
//     プライベートな spec サーバーでも使える）。リダイレクトは同じオリジン内に限る。
//     判定は解決後のオリジンで行い、相対か絶対かの書き方は問わない。同じオリジンを指すなら、
//     どちらで書いても到達できる宛先は変わらず、書き方で分けても防げるものがないため。
//   - それ以外（別オリジンの絶対 URL、別オリジンになる "//host/..."、ファイルの spec 内の
//     http(s) URL など）: StrictHTTPClient。
//     SKIP_SECURE_CLIENT でも無効にできず、プライベート・ループバック・リンクローカルへは
//     接続しない。
func (s *SpecSource) skillRefClient(target string) *http.Client {
	specURL, err1 := url.Parse(s.SpecPath)
	targetURL, err2 := url.Parse(target)
	if err1 != nil || err2 != nil || !isHTTPURL(s.SpecPath) || !sameOrigin(specURL, targetURL) {
		return client.StrictHTTPClient()
	}
	c := client.HTTPClient()
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		if !sameOrigin(specURL, req.URL) {
			return errors.New("redirect to a different origin is not allowed for a skill $ref")
		}
		return nil
	}
	return c
}

func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

// fetchLimited は c で target を GET し、limit バイトまでを読む。超えるなら errRefTooLarge。
func fetchLimited(ctx context.Context, c *http.Client, target string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	res, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close() //nolint: errcheck
	if res.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP error: %s", res.Status)
	}
	return readLimited(res.Body, limit)
}

func readFileLimited(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path) //nolint: gosec // spec の作者（運用者の設定した spec）が指す相対パス
	if err != nil {
		return nil, err
	}
	defer f.Close() //nolint: errcheck
	raw, err := readLimited(f, limit)
	if errors.Is(err, errRefTooLarge) {
		return nil, fmt.Errorf("file exceeds the remaining %d byte limit", limit)
	}
	return raw, err
}

// readLimited は r を limit バイトまで読む。それを超える内容があれば errRefTooLarge。
func readLimited(r io.Reader, limit int64) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, errRefTooLarge
	}
	return raw, nil
}

// unwrapURLError は *url.Error の URL（クエリに秘匿値を含み得る）を落とし、原因だけにする。
// 不正なリダイレクト先の Location は net/http が原因の文面にそのまま入れるので（クエリに
// 秘匿値を含み得る）、その場合は文面ごと固定の文に置き換える。
func unwrapURLError(err error) error {
	if ue, ok := errors.AsType[*url.Error](err); ok {
		err = ue.Err
	}
	if strings.Contains(err.Error(), "Location header") {
		return errors.New("invalid redirect Location header")
	}
	return err
}

// resolveSkillRef は spec の場所 specPath を基準に ref を取得先（ファイルパスか http(s) の URL）にする。
func resolveSkillRef(specPath, ref string) (string, error) {
	refURL, err := url.Parse(ref)
	if err != nil {
		return "", fmt.Errorf("invalid $ref %q: %w", skills.RedactRef(ref), unwrapURLError(err))
	}
	switch refURL.Scheme {
	case "", "http", "https":
	default:
		return "", fmt.Errorf(
			"$ref %q: scheme %q is not supported (use a relative path or http(s) URL)",
			skills.RedactRef(ref),
			refURL.Scheme,
		)
	}
	if refURL.Scheme != "" {
		return ref, nil
	}
	switch {
	case strings.HasPrefix(specPath, configMapSpecPrefix):
		return "", fmt.Errorf(
			"$ref %q: not supported for a configmap:// spec; inline the instructions or use a file or URL spec",
			skills.RedactRef(ref),
		)
	case specPath == "":
		return "", fmt.Errorf(
			"$ref %q: the spec has no location to resolve it against",
			skills.RedactRef(ref),
		)
	case strings.HasPrefix(specPath, "http://"), strings.HasPrefix(specPath, "https://"):
		base, err := url.Parse(specPath)
		if err != nil {
			return "", fmt.Errorf("invalid spec URL %q: %w", specPath, err)
		}
		return base.ResolveReference(refURL).String(), nil
	default:
		// 相対パスと同じく、クエリや fragment を除いたパス部分だけを使う（ファイルパスに
		// クエリは意味を持たず、残すとエラー文に秘匿値が載り得る）。
		if filepath.IsAbs(refURL.Path) {
			return filepath.Clean(filepath.FromSlash(refURL.Path)), nil
		}
		return filepath.Join(filepath.Dir(specPath), filepath.FromSlash(refURL.Path)), nil
	}
}
