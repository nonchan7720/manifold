package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// 環境変数の名前は大文字小文字を区別する。1.32.x までが渡していた小文字の名前も残す。
func TestLoadInternal_StdioEnv_PreservesKeyCase(t *testing.T) {
	t.Setenv("TEST_TOK", "secret")
	t.Setenv("TEST_PROXY", "http://upper")
	cfg, err := loadFromYAML(t, `
mcpServers:
  GitHub:
    description: g
    transport: stdio
    command: x
    env:
      GITHUB_TOKEN: ${TEST_TOK}
      mixedCase: plain
      HTTP_PROXY: ${TEST_PROXY}
      http_proxy: http://lower
      PORT: 8080
  other:
    description: o
    transport: stdio
    command: x
`)
	require.NoError(t, err)
	require.Equal(t, map[string]string{
		"GITHUB_TOKEN": "secret", "mixedCase": "plain", "PORT": "8080",
		"github_token": "secret", "mixedcase": "plain", "port": "8080",
		"HTTP_PROXY": "http://upper", "http_proxy": "http://lower",
	}, cfg.MCPServer["github"].Env)
	require.Empty(t, cfg.MCPServer["other"].Env)
}

// 環境変数での上書き（MCPSERVERS_<名前>_ENV_<キー>）は設定ファイルより優先する。大文字小文字だけが違う
// 名前を並べて書いても同じで、使われない設定ファイルの値は評価しない。
func TestLoadInternal_StdioEnv_EnvironmentOverrideWins(t *testing.T) {
	t.Setenv("MCPSERVERS_A_ENV_HTTP_PROXY", "http://override")
	t.Setenv("MCPSERVERS_A_ENV_TOKEN", "override")
	cfg, err := loadFromYAML(t, `
mcpServers:
  a:
    description: a
    transport: stdio
    command: x
    env:
      HTTP_PROXY: ${1INVALID}
      http_proxy: http://lower
      TOKEN: file
      NO_PROXY: upper
      no_proxy: lower
`)
	require.NoError(t, err)
	require.Equal(t, map[string]string{
		"HTTP_PROXY": "http://override", "http_proxy": "http://override",
		"TOKEN": "override", "token": "override",
		"NO_PROXY": "upper", "no_proxy": "lower",
	}, cfg.MCPServer["a"].Env)
}

// 値が空の環境変数は、ゲートウェイから引き継ぐ同じ名前の値を上書きしない。小文字の名前は、
// 1.32.x までと同じく空で渡す。
func TestLoadInternal_StdioEnv_EmptyValue_KeepsInherited(t *testing.T) {
	cfg, err := loadFromYAML(t, `
mcpServers:
  mixed:
    description: m
    transport: stdio
    command: x
    env:
      GITHUB_TOKEN:
      EMPTY: ""
      HTTP_PROXY:
      http_proxy: http://lower
  only:
    description: o
    transport: stdio
    command: x
    env:
      GITHUB_TOKEN:
`)
	require.NoError(t, err)
	require.Equal(t,
		map[string]string{"empty": "", "http_proxy": "http://lower"}, cfg.MCPServer["mixed"].Env)
	require.Empty(t, cfg.MCPServer["only"].Env)
}

func TestLoadInternal_StdioEnv_FromJSONAndInclude(t *testing.T) {
	t.Setenv("TEST_ENV_JSON", `{"GITHUB_TOKEN":"secret"}`)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "extra.yaml"), []byte(`
mcpServers:
  included:
    description: i
    transport: stdio
    command: x
    env: {API_KEY: k}
`), 0o600))
	cfg, err := loadFromYAML(t, `
include: ["`+filepath.Join(dir, "extra.yaml")+`"]
mcpServers:
  json:
    description: j
    transport: stdio
    command: x
    env: ${TEST_ENV_JSON}
`)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"GITHUB_TOKEN": "secret"}, cfg.MCPServer["json"].Env)
	require.Equal(t,
		map[string]string{"API_KEY": "k", "api_key": "k"}, cfg.MCPServer["included"].Env)
}

// 起動時のエラーはログに出るので、設定の値を含めない。
func TestLoadInternal_MalformedReference_DoesNotLeakValue(t *testing.T) {
	for name, tt := range map[string]struct{ yaml, wantKey string }{
		"string": {`
mcpServers:
  a:
    description: d
    transport: http
    url: http://backend
    authValue: {header: X-Api-Key, value: "hunter2${x"}
`, "mcpservers.a.authvalue.value"},
		"list": {`
mcpServers:
  a:
    description: d
    transport: http
    url: http://backend
    oauth2:
      clients: [{downstreamClientID: c, clientID: u, clientSecret: "hunter2${x"}]
`, "mcpservers.a.oauth2.clients.clientsecret"},
		"duplicate env key": {`
mcpServers:
  a:
    description: d
    transport: stdio
    command: x
    env: {TOKEN: "hunter2${x", token: "hunter2${x"}
`, "mcpservers.a.env.token"},
		"include": {`include: ["hunter2${x"]`, "include"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := loadFromYAML(t, tt.yaml)
			require.ErrorContains(t, err, "malformed ${VAR} reference")
			require.ErrorContains(t, err, tt.wantKey)
			require.NotContains(t, err.Error(), "hunter2")
		})
	}

	_, err := loadFromYAML(t, `
storage: {type: "${TEST_UNSET_VALUE:?set the storage type}"}
`)
	require.ErrorContains(t, err, "TEST_UNSET_VALUE")
	require.ErrorContains(t, err, "set the storage type")

	// 1 つの値の誤りは、すべて示す。
	_, err = loadFromYAML(t, `
storage: {type: "hunter2${TEST_UNSET_A:?set a}${TEST_UNSET_B:?set b}${x"}
`)
	require.ErrorContains(t, err, "TEST_UNSET_A is missing a value: set a")
	require.ErrorContains(t, err, "TEST_UNSET_B is missing a value: set b")
	require.ErrorContains(t, err, "malformed ${VAR} reference")
	require.NotContains(t, err.Error(), "hunter2")
}

func TestAuthValue_Problem(t *testing.T) {
	require.Empty(t, (*AuthValue)(nil).Problem())
	for name, tt := range map[string]struct {
		auth AuthValue
		want string
	}{
		"valid":             {AuthValue{Header: "Authorization", Prefix: "Bearer", Value: "tok"}, ""},
		"no header":         {AuthValue{Value: "tok"}, "header"},
		"bad header":        {AuthValue{Header: "X Api:", Value: "tok"}, "header"},
		"unset variable":    {AuthValue{Header: "Authorization", Prefix: "Bearer"}, "empty"},
		"trailing newline":  {AuthValue{Header: "X-Api-Key", Value: "hunter2\n"}, "newline"},
		"newline in prefix": {AuthValue{Header: "X-Api-Key", Prefix: "a\nb", Value: "v"}, "newline"},
	} {
		t.Run(name, func(t *testing.T) {
			got := tt.auth.Problem()
			require.NotContains(t, got, "hunter2")
			if tt.want == "" {
				require.Empty(t, got)
				return
			}
			require.Contains(t, got, tt.want)
		})
	}
}
