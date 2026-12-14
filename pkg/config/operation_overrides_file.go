package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/go-viper/mapstructure/v2"
	"github.com/goccy/go-yaml"
)

// operationOverridesDocument は tools.operationOverridesFile に書く文書の形。
//
//	operationOverrides:
//	  - operationId: getPetById
//	    summary: Look up a pet
type operationOverridesDocument struct {
	OperationOverrides []OperationOverride `mapstructure:"operationOverrides"`
}

// loadOperationOverridesFiles は各サーバーの tools.operationOverridesFile を読み、
// その中の上書きを tools.operationOverrides（設定ファイルに直接書いたもの）の後ろへ
// 足す。ファイルは起動時（設定のロード時）に 1 回だけ読む。
//
// 上書きが多いと 1 つの設定ファイル（ConfigMap）に収まらなくなるため、別ファイル
// （別の ConfigMap）に分けられるようにしている。
func loadOperationOverridesFiles(servers Servers) error {
	for _, name := range slices.Sorted(maps.Keys(servers)) {
		srv := servers[name]
		if srv == nil || srv.Tools == nil || srv.Tools.OperationOverridesFile == "" {
			continue
		}
		if !srv.IsOpenAPI() {
			// OpenAPI モード以外では使えない。読み込みのエラーより先に、検証でその旨を
			// 伝える（validateOperationOverridesMode）。
			continue
		}
		overrides, err := readOperationOverridesFile(srv.Tools.OperationOverridesFile)
		if err != nil {
			return fmt.Errorf("mcpServers.%s.tools.operationOverridesFile: %w", name, err)
		}
		srv.Tools.OperationOverrides = append(
			slices.Clone(srv.Tools.OperationOverrides), overrides...,
		)
	}
	return nil
}

// readOperationOverridesFile は path の YAML（JSON も可）を読み、上書きの一覧を返す。
// 書き間違いに気づけるよう、未知のキーはエラーにする。
func readOperationOverridesFile(path string) ([]OperationOverride, error) {
	// パスは運用者が設定ファイルに書いたもので、リクエストから来る値ではない。
	raw, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	doc, err := decodeSingleYAMLDocument(raw)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	var out operationOverridesDocument
	decoder, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		ErrorUnused: true,
		Result:      &out,
	})
	if err != nil {
		return nil, err
	}
	if err := decoder.Decode(doc); err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	if err := validateOperationOverrides(out.OperationOverrides); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return out.OperationOverrides, nil
}

// decodeSingleYAMLDocument は raw を 1 つの YAML（または JSON）文書として読む。
// "---" で区切った 2 つ目以降の文書があればエラーにする。yaml.Unmarshal は最初の文書
// だけを読んで残りを黙って捨てるので、後ろの文書に書いた上書きが消えてしまう。
func decodeSingleYAMLDocument(raw []byte) (map[string]any, error) {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return map[string]any{}, nil // 空のファイル
		}
		return nil, err
	}
	var next any
	switch err := dec.Decode(&next); {
	case errors.Is(err, io.EOF):
		return doc, nil
	case err != nil:
		return nil, err
	default:
		return nil, fmt.Errorf("found more than one YAML document; put every entry in one document")
	}
}
