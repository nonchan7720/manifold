package oastomcptool

import (
	"encoding/json"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/oasdiff/yaml"
)

// localRefReader は、ローカル（または ConfigMap）の spec の外部 $ref を読む。
//
// ローカルの文書は運用者が管理しているので、そこからの参照はローカルファイルも http(s) も読む。
// http(s) で取得した文書の中身は配布元が決めるので、そこからの参照は制限する
// （externalRefReader）。ReadFromURIFunc は参照元の文書を知らされないため、ローカルの文書自身が
// 参照しているファイルとオリジンを記録し、それ以外を制限の対象にする。リモートの文書の側を
// 調べる方法は、kin-openapi と解釈がずれると見落とすので採らない。
type localRefReader struct {
	readHTTP openapi3.ReadFromURIFunc
	// files と origins は、ローカルの文書が参照しているローカルファイルのパスと、http(s) の
	// URL（オリジンごとに 1 つ）。ローカルの文書からローカルの文書への参照は、解決を始める前に
	// すべてたどっておく。解決しながら記録すると、参照の解決順で許可の範囲が変わる。
	files   map[string]struct{}
	origins []*url.URL
	// remoteRead は、http(s) の文書を 1 つでも読んだかどうか。読むまでは、参照元はすべて
	// ローカルの文書なので、files に無いファイルも読む。
	remoteRead bool
}

func newLocalRefReader(root *url.URL, raw []byte) *localRefReader {
	r := &localRefReader{files: map[string]struct{}{}}
	r.readHTTP = newRefHTTPReader(r.isReferencedOrigin)
	r.addReferences(root, raw)
	return r
}

func (r *localRefReader) isReferencedOrigin(u *url.URL) bool {
	return slices.ContainsFunc(r.origins, func(o *url.URL) bool { return sameOrigin(o, u) })
}

func (r *localRefReader) read(loader *openapi3.Loader, location *url.URL) ([]byte, error) {
	if isHTTPScheme(location.Scheme) && location.Host != "" {
		r.remoteRead = true
		return r.readHTTP(loader, location)
	}
	if _, ok := r.files[path.Clean(location.Path)]; !ok && r.remoteRead {
		return nil, localRefError(location)
	}
	raw, err := openapi3.ReadFromFile(loader, location)
	if err != nil {
		return nil, err
	}
	r.addReferences(location, raw)
	return raw, nil
}

// addReferences は、location にあるローカルの文書 raw の参照先を記録する。
func (r *localRefReader) addReferences(location *url.URL, raw []byte) {
	var doc any
	if converted, err := yaml.YAMLToJSON(
		raw,
	); err != nil ||
		json.Unmarshal(converted, &doc) != nil {
		if json.Unmarshal(raw, &doc) != nil {
			return // 解析できない文書はローダーも読めない
		}
	}
	walkRefs(doc, func(ref string) { r.addReference(location, ref) })
}

// addReference は、location にあるローカルの文書が持つ参照 ref の参照先を記録する。参照先が
// ローカルの文書なら、その先の参照も記録する。
// パスの解決の仕方は kin-openapi（Loader.resolvePath）に合わせる。
func (r *localRefReader) addReference(location *url.URL, ref string) {
	target, err := url.Parse(ref)
	if err != nil {
		return
	}
	if isHTTPScheme(target.Scheme) && target.Host != "" {
		if !r.isReferencedOrigin(target) {
			r.origins = append(r.origins, target)
		}
		return
	}
	if target.Path == "" || target.Host != "" || (target.Scheme != "" && target.Scheme != "file") {
		return
	}
	p := target.Path
	if !path.IsAbs(p) {
		p = path.Join(path.Dir(location.Path), p)
	}
	p = path.Clean(p)
	if _, seen := r.files[p]; seen {
		return
	}
	r.files[p] = struct{}{}
	file := &url.URL{Path: p}
	raw, err := openapi3.ReadFromFile(nil, file)
	if err != nil {
		return // 実際に参照されるファイルなら、ローダーが読むときにエラーになる
	}
	r.addReferences(file, raw)
}

// walkRefs は、doc の中の参照（$ref と discriminator.mapping の値）ごとに fn を呼ぶ。
// kin-openapi は mapping の値が指す文書も読む。
func walkRefs(doc any, fn func(ref string)) {
	switch v := doc.(type) {
	case map[string]any:
		for key, value := range v {
			if ref, ok := value.(string); ok && strings.EqualFold(key, "$ref") {
				fn(ref)
				continue
			}
			if mapping, ok := value.(map[string]any); ok && strings.EqualFold(key, "mapping") {
				for _, target := range mapping {
					if ref, ok := target.(string); ok {
						fn(ref)
					}
				}
			}
			walkRefs(value, fn)
		}
	case []any:
		for _, value := range v {
			walkRefs(value, fn)
		}
	}
}
