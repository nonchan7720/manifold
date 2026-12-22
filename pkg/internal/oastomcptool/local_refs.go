package oastomcptool

import (
	"encoding/json"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/oasdiff/yaml"
)

// localRefReader は、ローカル（または ConfigMap）の spec の外部 $ref を読む。
//
// ローカルの文書は運用者が管理しているので、ローカルファイルと http(s) の両方を読む。ただし
// http(s) で取得した文書の中身は配布元が決めるので、そこからローカルファイルを読ませない。
// ReadFromURIFunc は参照元の文書を知らされないため、次のように判定する: http(s) の文書を
// 1 つでも読んだ後は、ローカルの文書自身が参照しているファイルだけを読む。リモートの文書の
// 側を調べる方法は、kin-openapi と解釈がずれると見落とすので採らない。
type localRefReader struct {
	readHTTP openapi3.ReadFromURIFunc
	// referenced は、これまでに読んだローカルの文書が参照しているローカルファイルのパス。
	referenced map[string]struct{}
	remoteRead bool
}

func newLocalRefReader(client *http.Client, root *url.URL, raw []byte) *localRefReader {
	r := &localRefReader{
		readHTTP:   openapi3.ReadFromHTTP(client),
		referenced: map[string]struct{}{},
	}
	r.addReferences(root, raw)
	return r
}

func (r *localRefReader) read(loader *openapi3.Loader, location *url.URL) ([]byte, error) {
	if isHTTPScheme(location.Scheme) && location.Host != "" {
		r.remoteRead = true
		return r.readHTTP(loader, location)
	}
	if _, ok := r.referenced[path.Clean(location.Path)]; !ok && r.remoteRead {
		return nil, localRefError(location)
	}
	raw, err := openapi3.ReadFromFile(loader, location)
	if err != nil {
		return nil, err
	}
	r.addReferences(location, raw)
	return raw, nil
}

// addReferences は、location にあるローカルの文書 raw が参照するローカルファイルを記録する。
// パスの解決の仕方は kin-openapi（Loader.resolvePath）に合わせる。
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
	walkRefs(doc, func(ref string) {
		target, err := url.Parse(ref)
		if err != nil || target.Path == "" || target.Host != "" ||
			(target.Scheme != "" && target.Scheme != "file") {
			return
		}
		p := target.Path
		if !path.IsAbs(p) {
			p = path.Join(path.Dir(location.Path), p)
		}
		r.referenced[path.Clean(p)] = struct{}{}
	})
}

// walkRefs は、doc の中の $ref の値ごとに fn を呼ぶ。
func walkRefs(doc any, fn func(ref string)) {
	switch v := doc.(type) {
	case map[string]any:
		for key, value := range v {
			if ref, ok := value.(string); ok && strings.EqualFold(key, "$ref") {
				fn(ref)
				continue
			}
			walkRefs(value, fn)
		}
	case []any:
		for _, value := range v {
			walkRefs(value, fn)
		}
	}
}
