package redis_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/infrastructure/redis"
	"github.com/stretchr/testify/require"
)

// testCA はテスト用の CA。発行した証明書と鍵は PEM ファイルとして t.TempDir() に書く。
type testCA struct {
	cert    *x509.Certificate
	key     *ecdsa.PrivateKey
	certPEM []byte
	serial  int64
}

func newTestCA(t *testing.T) *testCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "manifold test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	require.NoError(t, err)
	cert, err := x509.ParseCertificate(der)
	require.NoError(t, err)
	return &testCA{
		cert:    cert,
		key:     key,
		certPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		serial:  1,
	}
}

// issued は CA が発行した証明書。
type issued struct {
	tlsCert  tls.Certificate
	certFile string
	keyFile  string
	keyPEM   []byte
}

// issue は CA で署名した証明書を発行する。dnsNames が空なら 127.0.0.1 の IP SAN を付ける。
func (ca *testCA) issue(t *testing.T, usage x509.ExtKeyUsage, dnsNames ...string) issued {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	ca.serial++
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(ca.serial),
		Subject:      pkix.Name{CommonName: "manifold test"},
		DNSNames:     dnsNames,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{usage},
	}
	if len(dnsNames) == 0 {
		tmpl.IPAddresses = []net.IP{net.ParseIP("127.0.0.1")}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, &key.PublicKey, ca.key)
	require.NoError(t, err)
	keyDER, err := x509.MarshalECPrivateKey(key)
	require.NoError(t, err)

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	tlsCert, err := tls.X509KeyPair(certPEM, keyPEM)
	require.NoError(t, err)
	return issued{
		tlsCert:  tlsCert,
		certFile: writeTempFile(t, "cert.pem", certPEM),
		keyFile:  writeTempFile(t, "key.pem", keyPEM),
		keyPEM:   keyPEM,
	}
}

func (ca *testCA) certFile(t *testing.T) string {
	t.Helper()
	return writeTempFile(t, "ca.pem", ca.certPEM)
}

func writeTempFile(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	require.NoError(t, os.WriteFile(path, data, 0o600))
	return path
}

// startTLSMiniredis は serverCert を提示する TLS の miniredis を起動する。
// clientCA を渡すと、その CA が発行したクライアント証明書を必須にする（mTLS）。
func startTLSMiniredis(t *testing.T, serverCert issued, clientCA *testCA) *miniredis.Miniredis {
	t.Helper()
	cfg := &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{serverCert.tlsCert},
	}
	if clientCA != nil {
		pool := x509.NewCertPool()
		pool.AddCert(clientCA.cert)
		cfg.ClientCAs = pool
		cfg.ClientAuth = tls.RequireAndVerifyClientCert
	}
	mr := miniredis.NewMiniRedis()
	require.NoError(t, mr.StartTLS(cfg))
	t.Cleanup(mr.Close)
	return mr
}

// requireUsable は接続できたクライアントで読み書きできることを確かめる。
func requireUsable(t *testing.T, c *redis.Client, err error) {
	t.Helper()
	require.NoError(t, err)
	t.Cleanup(func() { c.Close() })
	require.NoError(t, c.Set(t.Context(), "k", "v", time.Minute))
	got, err := c.Get(t.Context(), "k")
	require.NoError(t, err)
	require.Equal(t, "v", got)
}

// tls: true のとき、redis:// の URL でも TLS で接続し、サーバー証明書を検証する。
// テスト用の CA はシステムの信頼ストアにないので、TLS で接続して検証したことが
// x509 のエラーでわかる。
func TestNewClient_TLS(t *testing.T) {
	ca := newTestCA(t)
	mr := startTLSMiniredis(t, ca.issue(t, x509.ExtKeyUsageServerAuth), nil)

	tests := []struct {
		name string
		cfg  *config.RedisConfig
	}{
		{
			name: "redis url with tls",
			cfg:  &config.RedisConfig{URL: "redis://" + mr.Addr() + "/0", TLS: true},
		},
		{name: "rediss url", cfg: &config.RedisConfig{URL: "rediss://" + mr.Addr() + "/0"}},
		{name: "addrs with tls", cfg: &config.RedisConfig{Addrs: []string{mr.Addr()}, TLS: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := redis.NewClient(t.Context(), tt.cfg)
			require.ErrorContains(t, err, "failed to connect to redis")
			require.ErrorContains(t, err, "x509")
		})
	}
}

// tls_ca_file を指定すると、その CA が発行したサーバー証明書を信頼して接続できる。
func TestNewClient_TLSCustomCA(t *testing.T) {
	ca := newTestCA(t)
	mr := startTLSMiniredis(t, ca.issue(t, x509.ExtKeyUsageServerAuth), nil)
	caFile := ca.certFile(t)

	tests := []struct {
		name string
		cfg  *config.RedisConfig
	}{
		{
			name: "redis url with tls",
			cfg: &config.RedisConfig{
				URL: "redis://" + mr.Addr() + "/0", TLS: true, TLSCAFile: caFile,
			},
		},
		{
			name: "rediss url",
			cfg:  &config.RedisConfig{URL: "rediss://" + mr.Addr() + "/0", TLSCAFile: caFile},
		},
		{
			name: "addrs with tls",
			cfg:  &config.RedisConfig{Addrs: []string{mr.Addr()}, TLS: true, TLSCAFile: caFile},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := redis.NewClient(t.Context(), tt.cfg)
			requireUsable(t, c, err)
		})
	}
}

// 別の CA を tls_ca_file に指定すると、サーバー証明書を信頼しない。
// tls_ca_file はシステムの信頼ストアに足すのではなく、置き換える。
func TestNewClient_TLSCustomCA_Untrusted(t *testing.T) {
	mr := startTLSMiniredis(t, newTestCA(t).issue(t, x509.ExtKeyUsageServerAuth), nil)
	_, err := redis.NewClient(t.Context(), &config.RedisConfig{
		Addrs:     []string{mr.Addr()},
		TLS:       true,
		TLSCAFile: newTestCA(t).certFile(t),
	})
	require.ErrorContains(t, err, "x509")
}

// サーバー証明書のホスト名が接続先と違うときは、tls_server_name で照合するホスト名を指定する。
func TestNewClient_TLSServerName(t *testing.T) {
	ca := newTestCA(t)
	mr := startTLSMiniredis(t, ca.issue(t, x509.ExtKeyUsageServerAuth, "redis.internal"), nil)
	caFile := ca.certFile(t)

	t.Run("mismatch without server name", func(t *testing.T) {
		_, err := redis.NewClient(t.Context(), &config.RedisConfig{
			Addrs: []string{mr.Addr()}, TLS: true, TLSCAFile: caFile,
		})
		require.ErrorContains(t, err, "x509")
	})
	t.Run("addrs with server name", func(t *testing.T) {
		c, err := redis.NewClient(t.Context(), &config.RedisConfig{
			Addrs:         []string{mr.Addr()},
			TLS:           true,
			TLSCAFile:     caFile,
			TLSServerName: "redis.internal",
		})
		requireUsable(t, c, err)
	})
	t.Run("rediss url with server name", func(t *testing.T) {
		// rediss:// では URL のホスト名がサーバー名になるが、tls_server_name が優先する。
		c, err := redis.NewClient(t.Context(), &config.RedisConfig{
			URL:           "rediss://" + mr.Addr() + "/0",
			TLSCAFile:     caFile,
			TLSServerName: "redis.internal",
		})
		requireUsable(t, c, err)
	})
}

// tls_cert_file と tls_key_file で、クライアント証明書を求めるサーバーに接続できる（mTLS）。
func TestNewClient_TLSClientCertificate(t *testing.T) {
	ca := newTestCA(t)
	mr := startTLSMiniredis(t, ca.issue(t, x509.ExtKeyUsageServerAuth), ca)
	caFile := ca.certFile(t)
	client := ca.issue(t, x509.ExtKeyUsageClientAuth)

	t.Run("with client certificate", func(t *testing.T) {
		c, err := redis.NewClient(t.Context(), &config.RedisConfig{
			Addrs:       []string{mr.Addr()},
			TLS:         true,
			TLSCAFile:   caFile,
			TLSCertFile: client.certFile,
			TLSKeyFile:  client.keyFile,
		})
		requireUsable(t, c, err)
	})
	t.Run("rediss url with client certificate", func(t *testing.T) {
		c, err := redis.NewClient(t.Context(), &config.RedisConfig{
			URL:         "rediss://" + mr.Addr() + "/0",
			TLSCAFile:   caFile,
			TLSCertFile: client.certFile,
			TLSKeyFile:  client.keyFile,
		})
		requireUsable(t, c, err)
	})
	t.Run("without client certificate", func(t *testing.T) {
		_, err := redis.NewClient(t.Context(), &config.RedisConfig{
			Addrs: []string{mr.Addr()}, TLS: true, TLSCAFile: caFile,
		})
		require.ErrorContains(t, err, "failed to connect to redis")
	})
}

// 証明書のファイルを読めないときは接続せずにエラーを返し、秘密鍵の中身をエラー文に出さない。
func TestNewClient_TLSFileErrors(t *testing.T) {
	ca := newTestCA(t)
	client := ca.issue(t, x509.ExtKeyUsageClientAuth)
	other := ca.issue(t, x509.ExtKeyUsageClientAuth)
	notPEM := writeTempFile(t, "not.pem", []byte("not a certificate"))
	missing := filepath.Join(t.TempDir(), "missing.pem")

	tests := []struct {
		name    string
		cfg     config.RedisConfig
		wantErr string
	}{
		{
			name:    "missing ca file",
			cfg:     config.RedisConfig{TLSCAFile: missing},
			wantErr: "redis tls_ca_file",
		},
		{
			name:    "ca file without certificates",
			cfg:     config.RedisConfig{TLSCAFile: notPEM},
			wantErr: "no PEM certificates found",
		},
		{
			name:    "missing key file",
			cfg:     config.RedisConfig{TLSCertFile: client.certFile, TLSKeyFile: missing},
			wantErr: "redis tls_cert_file / tls_key_file",
		},
		{
			name:    "key does not match certificate",
			cfg:     config.RedisConfig{TLSCertFile: client.certFile, TLSKeyFile: other.keyFile},
			wantErr: "redis tls_cert_file / tls_key_file",
		},
		{
			name:    "key file given as certificate",
			cfg:     config.RedisConfig{TLSCertFile: client.keyFile, TLSKeyFile: client.keyFile},
			wantErr: "redis tls_cert_file / tls_key_file",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := tt.cfg
			// 接続先は使われない（証明書の読み込みで失敗する）。
			cfg.Addrs = []string{"127.0.0.1:1"}
			cfg.TLS = true
			c, err := redis.NewClient(t.Context(), &cfg)
			require.Nil(t, c)
			require.ErrorContains(t, err, tt.wantErr)
			require.NotContains(t, err.Error(), string(client.keyPEM))
			require.NotContains(t, err.Error(), string(other.keyPEM))
		})
	}
}
