package cmd

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nonchan7720/manifold/pkg/config"
	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
	"github.com/nonchan7720/manifold/pkg/infrastructure/sqlite"
	edgeservices "github.com/nonchan7720/manifold/pkg/services/edge"
	"github.com/nonchan7720/manifold/pkg/services/identity"
	"github.com/stretchr/testify/require"
)

func execEdge(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	cmd := newEdgeCmd()
	var outBuf, errBuf bytes.Buffer
	cmd.SetOut(&outBuf)
	cmd.SetErr(&errBuf)
	cmd.SetArgs(args)
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	err = cmd.ExecuteContext(t.Context())
	return outBuf.String(), errBuf.String(), err
}

// edgeCmdFixture は、動いているゲートウェイと同じ sqlite を使う設定を globalConfig に置き、
// ゲートウェイの側の PairingService を返す。
func edgeCmdFixture(t *testing.T, pairing config.PairingType) *edgeservices.PairingService {
	t.Helper()
	path := filepath.Join(t.TempDir(), "manifold.db")
	gatewayStore, err := sqlite.NewClient(t.Context(), path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = gatewayStore.Close() })
	withGlobalConfig(t, &config.Config{
		SQLite: &config.SQLiteConfig{Path: path},
		Gateway: config.Gateway{
			Edge: config.EdgeConfig{Pairing: config.PairingConfig{Type: pairing}},
		},
		Identities: map[string]*config.IdentityProfile{
			"oauth":  {Source: config.IdentitySourceJWT},
			"apikey": {Source: config.IdentitySourceHeader, Hash: true},
		},
	})
	return edgeservices.NewPairingService(gatewayStore)
}

func connectDevice(
	t *testing.T, pairing *edgeservices.PairingService, identityKey domainedge.IdentityKey,
) (token string) {
	t.Helper()
	code, err := pairing.IssueDeviceCode(t.Context(), identityKey)
	require.NoError(t, err)
	token, err = pairing.ExchangeCode(t.Context(), code, "")
	require.NoError(t, err)
	require.NoError(t, pairing.RecordDevice(t.Context(), token,
		[]domainedge.IdentityKey{identityKey}, "android", "SC-54G\x1b[2J"))
	return token
}

func TestEdgeCmd_ListAndRevokeDevice(t *testing.T) {
	pairing := edgeCmdFixture(t, config.PairingTypeRemote)
	alice, bob := identity.Key("oauth", "alice"), identity.Key("oauth", "bob")
	lost, other := connectDevice(t, pairing, alice), connectDevice(t, pairing, bob)
	id := edgeservices.DeviceID(lost)

	for _, args := range [][]string{
		{"devices", "--profile", "OAuth", "--user", "alice"},
		{"devices", "--identity", string(alice)},
	} {
		stdout, _, err := execEdge(t, args...)
		require.NoError(t, err)
		require.Regexp(t, id+` +android +SC-54G\[2J +\S+ +active`, stdout)
		require.NotContains(t, stdout, "\x1b", "control characters must not reach the terminal")
		require.NotContains(t, stdout, edgeservices.DeviceID(other))
	}

	stdout, _, err := execEdge(t, "revoke", id)
	require.NoError(t, err)
	require.Contains(t, stdout, "revoked")
	_, err = pairing.Authenticate(t.Context(), lost)
	require.ErrorIs(t, err, edgeservices.ErrInvalidToken)
	_, err = pairing.Authenticate(t.Context(), other)
	require.NoError(t, err)
	stdout, _, err = execEdge(t, "devices", "--identity", string(alice))
	require.NoError(t, err)
	require.Regexp(t, id+`.* revoked`, stdout)
}

func TestEdgeCmd_StaticPairing_NeedsNoUser(t *testing.T) {
	pairing := edgeCmdFixture(t, config.PairingTypeStatic)
	token := connectDevice(t, pairing, domainedge.StaticIdentityKey)

	stdout, _, err := execEdge(t, "devices")
	require.NoError(t, err)
	require.Contains(t, stdout, edgeservices.DeviceID(token))
	_, _, err = execEdge(t, "devices", "--profile", "oauth", "--user", "alice")
	require.ErrorContains(t, err, "static")
}

func TestEdgeCmd_Errors(t *testing.T) {
	edgeCmdFixture(t, config.PairingTypeRemote)
	unknown := edgeservices.DeviceID("unknown")
	for name, tt := range map[string]struct {
		args []string
		want string
	}{
		"no user":         {[]string{"devices"}, "--profile and --user"},
		"profile only":    {[]string{"devices", "--profile", "oauth"}, "user"},
		"unknown profile": {[]string{"devices", "--profile", "x", "--user", "a"}, "no profile"},
		"hashed profile": {
			[]string{"devices", "--profile", "apikey", "--user", "a"}, "--identity",
		},
		"malformed deviceId": {[]string{"revoke", "phone"}, "dev_"},
		"unknown device":     {[]string{"revoke", unknown}, "no device with this deviceId"},
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := execEdge(t, tt.args...)
			require.ErrorContains(t, err, tt.want)
		})
	}
}

func TestEdgeCmd_Devices_ShowsExpiredToken(t *testing.T) {
	pairing := edgeCmdFixture(t, config.PairingTypeStatic)
	connectDevice(t, pairing, domainedge.StaticIdentityKey)
	db, err := sql.Open("sqlite", globalConfig.SQLite.Path)
	require.NoError(t, err)
	defer db.Close()
	_, err = db.ExecContext(t.Context(),
		"DELETE FROM kv_store WHERE key LIKE 'sha256/edge:token:%'")
	require.NoError(t, err)

	stdout, _, err := execEdge(t, "devices")
	require.NoError(t, err)
	require.Regexp(t, `dev_\S+.* expired`, stdout)
}

// sqlite が実際に開くファイルと同じ名前になる。
func TestSQLiteFile(t *testing.T) {
	for path, want := range map[string]string{
		"k%20.db?mode=rwc":        "k%20.db",
		"a#b.db":                  "a#b.db",
		"file:my%20data/k.db":     "my data/k.db",
		"file:k%23.db#frag?x":     "k#.db",
		"file:100%/my%20d.db?x=1": "100%/my d.db",
	} {
		require.Equal(t, want, sqliteFile(path, "linux"), path)
	}
	for _, path := range []string{
		"file:///C:/data/k.db", "file:///C%3A/data/k.db", "file:C:/data/k.db", "/C:/data/k.db",
		"C:/data/k.db",
	} {
		require.Equal(t, "C:/data/k.db", sqliteFile(path, "windows"), path)
	}
	require.Equal(t, "/C:/data/k.db", sqliteFile("file:///C:/data/k.db", "linux"))
}

func TestEdgeCmd_SQLiteURI(t *testing.T) {
	for name, uri := range map[string]func(file string) string{
		"no authority":        func(file string) string { return "file:" + file },
		"empty authority":     func(file string) string { return "file://" + file },
		"localhost and query": func(file string) string { return "file://localhost" + file + "?mode=rwc" },
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "my data")
			require.NoError(t, os.Mkdir(dir, 0o700))
			path := uri(strings.ReplaceAll(filepath.Join(dir, "k.db"), " ", "%20"))
			cfg := &config.Config{SQLite: &config.SQLiteConfig{Path: path}}
			cfg.Gateway.Edge.Pairing.Type = config.PairingTypeStatic
			withGlobalConfig(t, cfg)
			gatewayStore, err := sqlite.NewClient(t.Context(), path)
			require.NoError(t, err)
			defer gatewayStore.Close()
			token := connectDevice(t, edgeservices.NewPairingService(gatewayStore),
				domainedge.StaticIdentityKey)
			_, _, err = execEdge(t, "revoke", edgeservices.DeviceID(token))
			require.NoError(t, err)
		})
	}
}

// ゲートウェイと共有していないストアでは、失効したと見せかけずにエラーにする。
func TestEdgeCmd_StoreNotSharedWithGateway_Error(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.db")
	existing := filepath.Join(t.TempDir(), "k.db")
	require.NoError(t, os.WriteFile(existing, nil, 0o600))
	for name, cfg := range map[string]*config.Config{
		"no store":         {},
		"memory":           {Memory: &config.MemoryConfig{Enabled: true}},
		"in-memory sqlite": {SQLite: &config.SQLiteConfig{Path: ":memory:"}},
		"in-memory uri": {SQLite: &config.SQLiteConfig{
			Path: "file:" + existing + "?mode=memory&cache=shared",
		}},
		"in-memory uri, escaped": {SQLite: &config.SQLiteConfig{
			Path: "file:" + existing + "?m%6Fde=memory",
		}},
		"in-memory vfs": {SQLite: &config.SQLiteConfig{
			Path: "file:" + existing + "?vfs=memdb",
		}},
		"missing file":     {SQLite: &config.SQLiteConfig{Path: missing}},
		"missing file uri": {SQLite: &config.SQLiteConfig{Path: "file:" + missing + "?mode=rwc"}},
	} {
		t.Run(name, func(t *testing.T) {
			withGlobalConfig(t, cfg)
			_, _, err := execEdge(t, "revoke", edgeservices.DeviceID("token"))
			want := "not shared with the running gateway"
			if strings.HasPrefix(name, "missing") {
				want = "open the gateway's sqlite database"
			}
			require.ErrorContains(t, err, want)
			require.NoFileExists(t, missing)
		})
	}
}
