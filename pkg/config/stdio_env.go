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

// restore は、各サーバーの env に、設定ファイルに書かれた大文字小文字のままの名前を足す。環境変数の
// 名前は大文字小文字を区別するので、小文字だけだと GITHUB_TOKEN と書いてもプロセスに届かない。
//
// 1.32.x までは小文字にした名前だけを渡していたので、それに頼る設定（args のシェルで読み替えるなど）が
// 動き続けるように、小文字の名前と値はそのまま残す。書いた名前の値が空なら足さない。これまで
// 引き継いでいた、ゲートウェイの同じ名前の環境変数を消さないため。
//
// HTTP_PROXY と http_proxy のように、小文字にすると同じになるキーは、viper が 1 つの値（大文字を含む
// ほう）しか残さない。
// その場合は書かれた値から作り直し、それぞれの値を渡す。ただし、環境変数での上書きがあれば、どの
// 名前でもその値を渡す（上書きは設定ファイルより優先する）。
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
		restored := maps.Clone(srv.Env)
		for key, rawValue := range raw {
			if rawValue == nil {
				continue // 値を書かずに名前だけを書いたもの。1.32.x までも渡していない。
			}
			lower := strings.ToLower(key)
			value, ok := srv.Env[lower]
			settingKey := fmt.Sprintf("mcpServers.%s.env.%s", name, key)
			if !ok || (spellings[lower] > 1 && !hasEnvOverride(settingKey)) {
				var err error
				value, err = expandEnvValue(settingKey, rawValue)
				if err != nil {
					return err
				}
			}
			if key == lower || value != "" {
				restored[key] = value
			}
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
