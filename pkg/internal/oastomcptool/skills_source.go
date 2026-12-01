package oastomcptool

import (
	"context"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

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
func (s *SpecSource) skillRefReader() skills.RefReader {
	return func(ctx context.Context, ref string) ([]byte, error) {
		target, err := resolveSkillRef(s.SpecPath, ref)
		if err != nil {
			return nil, err
		}
		raw, err := FetchSpecBytes(ctx, target)
		if err != nil {
			return nil, fmt.Errorf("read $ref %q: %w", ref, err)
		}
		if len(raw) > skills.MaxTotalSize {
			return nil, fmt.Errorf("$ref %q: %d bytes exceeds the %d byte limit",
				ref, len(raw), skills.MaxTotalSize)
		}
		return raw, nil
	}
}

// resolveSkillRef は spec の場所 specPath を基準に ref を取得先（ファイルパスか http(s) の URL）にする。
func resolveSkillRef(specPath, ref string) (string, error) {
	refURL, err := url.Parse(ref)
	if err != nil {
		return "", fmt.Errorf("invalid $ref %q: %w", ref, err)
	}
	switch refURL.Scheme {
	case "", "http", "https":
	default:
		return "", fmt.Errorf(
			"$ref %q: scheme %q is not supported (use a relative path or http(s) URL)",
			ref,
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
			ref,
		)
	case specPath == "":
		return "", fmt.Errorf("$ref %q: the spec has no location to resolve it against", ref)
	case strings.HasPrefix(specPath, "http://"), strings.HasPrefix(specPath, "https://"):
		base, err := url.Parse(specPath)
		if err != nil {
			return "", fmt.Errorf("invalid spec URL %q: %w", specPath, err)
		}
		return base.ResolveReference(refURL).String(), nil
	default:
		if filepath.IsAbs(ref) {
			return filepath.Clean(ref), nil
		}
		return filepath.Join(filepath.Dir(specPath), filepath.FromSlash(refURL.Path)), nil
	}
}
