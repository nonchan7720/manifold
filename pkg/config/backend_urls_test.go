package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestConfig_BackendURLs(t *testing.T) {
	cfg := &Config{
		MCPServer: Servers{"a": {
			URL: "u", BaseURL: "b", Spec: "s", Prompts: &PromptsConfig{URL: "p"},
			TokenExchange: &TokenExchange{URL: "t"},
			Agents:        Agents{"n": {URL: "nested"}, "nil": nil},
		}},
		Agents: Agents{"x": {URL: "top", TokenExchange: &TokenExchange{URL: "tx"}}},
	}
	require.ElementsMatch(t,
		[]string{"u", "b", "s", "p", "t", "nested", "top", "tx"}, cfg.BackendURLs())
	require.Empty(t, (&Config{}).BackendURLs())
}
