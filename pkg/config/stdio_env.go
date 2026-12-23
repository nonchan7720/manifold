package config

import (
	"fmt"
	"maps"
	"strings"

	"github.com/go-viper/mapstructure/v2"
)

// rawServerEnv は、設定ファイルに書かれたままの mcpServers.<name>.env。サーバー名は小文字にした
// もので引く。
type rawServerEnv map[string]map[string]any

// collectServerEnv は、raw（include をまとめた設定）から各サーバーの env を写し取る。viper に渡すと
// キーが小文字になるので、その前に呼ぶ。
func collectServerEnv(raw map[string]any) rawServerEnv {
	out := rawServerEnv{}
	for name, srv := range foldMapKey(raw, "mcpServers") {
		srvMap, _ := srv.(map[string]any)
		env := foldMapKey(srvMap, "env")
		if len(env) == 0 {
			continue
		}
		out[strings.ToLower(name)] = maps.Clone(env)
	}
	return out
}

// restore は、各サーバーの env のキーを、設定ファイルに書かれた大文字小文字へ戻す。環境変数の名前は
// 大文字小文字を区別するので、小文字のままだと GITHUB_TOKEN と書いてもプロセスに届かない。
//
// HTTP_PROXY と http_proxy のように、小文字にすると同じになるキーは、viper が片方の値しか残さない。
// その場合は書かれた値から作り直し、両方を渡す。
func (r rawServerEnv) restore(servers Servers) error {
	for name, srv := range servers {
		raw := r[strings.ToLower(name)]
		if len(raw) == 0 || len(srv.Env) == 0 {
			continue
		}
		spellings := make(map[string]int, len(raw))
		for key := range raw {
			spellings[strings.ToLower(key)]++
		}
		restored := make(map[string]string, len(raw))
		for key, value := range srv.Env {
			if spellings[key] == 0 {
				restored[key] = value
			}
		}
		for key, rawValue := range raw {
			if rawValue == nil {
				// 値を書かずに名前だけを書いたもの。空で渡すと、ゲートウェイから引き継ぐ同じ名前の
				// 環境変数を消してしまう。
				continue
			}
			lower := strings.ToLower(key)
			if value, ok := srv.Env[lower]; ok && spellings[lower] == 1 {
				restored[key] = value
				continue
			}
			value, err := expandEnvValue(fmt.Sprintf("mcpServers.%s.env.%s", name, key), rawValue)
			if err != nil {
				return err
			}
			restored[key] = value
		}
		srv.Env = restored
	}
	return nil
}

// expandEnvValue は、YAML の値 raw（文字列のほか、数値や真偽値もありうる）を、ほかの設定と同じ規則で
// 文字列にする。
func expandEnvValue(key string, raw any) (string, error) {
	expanded, _, err := substituteEnvVars(key, raw)
	if err != nil {
		return "", err
	}
	var value string
	if err := mapstructure.WeakDecode(expanded, &value); err != nil {
		return "", fmt.Errorf("%s: must be a string", key)
	}
	return value, nil
}
