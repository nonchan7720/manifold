package config

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func validDeviceServer() Server {
	return Server{
		Description: "device server",
		Transport:   MCPTransportReverse,
		Provider:    ReverseProviderDevice,
		Identity:    "oauth",
	}
}

func TestServer_ValidateWithContext_Device(t *testing.T) {
	for name, tc := range map[string]struct {
		edit    func(*Server)
		wantErr string
	}{
		"minimal":         {func(*Server) {}, ""},
		"packs":           {func(s *Server) { s.Packs = []string{"device", "my-pack"} }, ""},
		"origin":          {func(s *Server) { s.Origin = "https://a.example.com" }, "origin"},
		"empty packs":     {func(s *Server) { s.Packs = []string{} }, "must not be empty"},
		"blank pack":      {func(s *Server) { s.Packs = []string{""} }, "pack name"},
		"underscore pack": {func(s *Server) { s.Packs = []string{"my_pack"} }, "pack name"},
		"unknown provider": {
			func(s *Server) { s.Provider = "toaster" }, "must be a valid value",
		},
		"no identity": {func(s *Server) { s.Identity = "" }, "identity is required"},
		"packs on webmcp": {func(s *Server) {
			s.Provider, s.Origin = ReverseProviderWebMCP, "https://a.example.com"
			s.Packs = []string{"device"}
		}, "only supported for provider: device"},
		"provider on http": {func(s *Server) {
			s.Transport, s.URL = MCPTransportHTTP, "https://a.example.com"
		}, "only supported for the reverse transport"},
	} {
		t.Run(name, func(t *testing.T) {
			s := validDeviceServer()
			tc.edit(&s)
			err := s.ValidateWithContext(reverseValidationContext(t))
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestServer_AllowsDeviceTool(t *testing.T) {
	all := validDeviceServer()
	require.True(t, all.AllowsDeviceTool("files_list"))
	require.True(t, all.AllowsDeviceTool("nopack"))

	limited := validDeviceServer()
	limited.Packs = []string{"device"}
	require.True(t, limited.AllowsDeviceTool("device_info"))
	require.True(t, limited.AllowsDeviceTool("device_battery_level"))
	for _, name := range []string{
		"device", "device_", "devices_list", "Device_info", "files_device", "_info", "",
	} {
		require.False(t, limited.AllowsDeviceTool(name), name)
	}
}

// 1 台のデバイスが複数のサーバーを担当できるので、origin の重複の検査には掛からない。
func TestLoadInternal_DeviceServers(t *testing.T) {
	const head = `
gateway:
  edge:
    pairing: {type: static}
memory: {enabled: true}
mcpServers:
`
	cfg, err := loadFromYAML(t, head+`
  phone: {description: d, transport: reverse, provider: device, packs: [device, files]}
  tablet: {description: d, transport: reverse, provider: device}
`)
	require.NoError(t, err)
	require.True(t, cfg.MCPServer["phone"].IsDeviceBackend())
	require.Equal(t, []string{"device", "files"}, cfg.MCPServer["phone"].Packs)
	require.Nil(t, cfg.MCPServer["tablet"].Packs)

	// 1 つの環境変数で、カンマ区切りでも JSON の配列でも渡せる。
	for _, packs := range []string{`device,files`, `["device","files"]`} {
		t.Setenv("MANIFOLD_TEST_PACKS", packs)
		cfg, err = loadFromYAML(t, head+`
  phone: {description: d, transport: reverse, provider: device, packs: "${MANIFOLD_TEST_PACKS}"}
`)
		require.NoError(t, err, packs)
		require.Equal(t, []string{"device", "files"}, cfg.MCPServer["phone"].Packs, packs)
	}

	// 空の一覧や、未設定の環境変数で空になった値を「すべて許可」にしない。
	for _, packs := range []string{``, `null`, `~`, `[]`, `""`, `[""]`, `${MANIFOLD_TEST_UNSET_PACKS}`} {
		_, err = loadFromYAML(t, head+`
  phone: {description: d, transport: reverse, provider: device, packs: `+packs+`}
`)
		require.Error(t, err, packs)
	}

	// mcpServers 全体を、環境変数の JSON で渡したときも同じ。
	for _, packs := range []string{`null`, `[]`, `[""]`, `[null]`} {
		server := `{"description":"d","transport":"reverse","provider":"device","packs":` + packs + `}`
		t.Setenv("MANIFOLD_TEST_SERVERS", `{"phone":`+server+`}`)
		_, err = loadFromYAML(t, strings.TrimSuffix(head, "\n")+" ${MANIFOLD_TEST_SERVERS}\n")
		require.ErrorContains(t, err, "Packs", packs)
	}
	t.Setenv(
		"MANIFOLD_TEST_SERVERS",
		`{"phone":{"description":"d","transport":"reverse","provider":"device","packs":["device"]},`+
			`"tablet":{"description":"d","transport":"reverse","provider":"device"}}`,
	)
	cfg, err = loadFromYAML(t, strings.TrimSuffix(head, "\n")+" ${MANIFOLD_TEST_SERVERS}\n")
	require.NoError(t, err)
	require.Equal(t, []string{"device"}, cfg.MCPServer["phone"].Packs)
	require.Nil(t, cfg.MCPServer["tablet"].Packs)
}
