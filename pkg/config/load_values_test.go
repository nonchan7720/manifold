package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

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
}
