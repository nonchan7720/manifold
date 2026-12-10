package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRedisConfig_ValidateWithContext_TLS(t *testing.T) {
	tests := []struct {
		name    string
		cfg     RedisConfig
		wantErr string
	}{
		{name: "no tls", cfg: RedisConfig{Addrs: []string{"localhost:6379"}}},
		{name: "tls only", cfg: RedisConfig{TLS: true}},
		{
			name: "ca with tls",
			cfg:  RedisConfig{TLS: true, TLSCAFile: "ca.pem"},
		},
		{
			name: "ca with rediss url",
			cfg:  RedisConfig{URL: "rediss://localhost:6380/0", TLSCAFile: "ca.pem"},
		},
		{
			name: "ca with upper-case rediss url",
			cfg:  RedisConfig{URL: "REDISS://localhost:6380/0", TLSCAFile: "ca.pem"},
		},
		{
			name: "client certificate with tls",
			cfg:  RedisConfig{TLS: true, TLSCertFile: "cert.pem", TLSKeyFile: "key.pem"},
		},
		{
			name: "server name with tls",
			cfg:  RedisConfig{TLS: true, TLSServerName: "redis.internal"},
		},
		{
			name:    "ca without tls",
			cfg:     RedisConfig{Addrs: []string{"localhost:6379"}, TLSCAFile: "ca.pem"},
			wantErr: "require tls: true, or a rediss:// url",
		},
		{
			name:    "ca with redis url without tls",
			cfg:     RedisConfig{URL: "redis://localhost:6379/0", TLSCAFile: "ca.pem"},
			wantErr: "require tls: true, or a rediss:// url",
		},
		{
			name:    "server name without tls",
			cfg:     RedisConfig{TLSServerName: "redis.internal"},
			wantErr: "require tls: true, or a rediss:// url",
		},
		{
			// cluster_mode は url を読まないので、rediss:// では TLS にならない。
			name: "ca with rediss url in cluster mode",
			cfg: RedisConfig{
				URL:         "rediss://localhost:6380/0",
				ClusterMode: true,
				Addrs:       []string{"localhost:6380"},
				TLSCAFile:   "ca.pem",
			},
			wantErr: "require tls: true, or a rediss:// url",
		},
		{
			name: "ca with rediss url with master name",
			cfg: RedisConfig{
				URL:        "rediss://localhost:6380/0",
				MasterName: "mymaster",
				Addrs:      []string{"localhost:26379"},
				TLSCAFile:  "ca.pem",
			},
			wantErr: "require tls: true, or a rediss:// url",
		},
		{
			name: "ca with tls in cluster mode",
			cfg: RedisConfig{
				ClusterMode: true,
				Addrs:       []string{"localhost:6380"},
				TLS:         true,
				TLSCAFile:   "ca.pem",
			},
		},
		{
			name:    "certificate without key",
			cfg:     RedisConfig{TLS: true, TLSCertFile: "cert.pem"},
			wantErr: "tls_key_file is required when tls_cert_file is set",
		},
		{
			name:    "key without certificate",
			cfg:     RedisConfig{TLS: true, TLSKeyFile: "key.pem"},
			wantErr: "tls_cert_file is required when tls_key_file is set",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.ValidateWithContext(t.Context())
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

// redis の設定の誤りは、設定全体の検証でも起動前に検出される。
func TestConfig_ValidateWithContext_RedisTLSOptionsWithoutTLS(t *testing.T) {
	cfg := &Config{
		Gateway: Gateway{EncryptKey: validEncryptKey},
		Redis:   &RedisConfig{Addrs: []string{"localhost:6379"}, TLSCAFile: "ca.pem"},
	}
	require.ErrorContains(t, cfg.ValidateWithContext(t.Context()), "Redis:")
}
