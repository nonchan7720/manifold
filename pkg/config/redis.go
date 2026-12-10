package config

import (
	"context"
	"errors"
	"strings"

	validation "github.com/go-ozzo/ozzo-validation/v4"
)

type RedisConfig struct {
	URL         string   `mapstructure:"url"`
	Addrs       []string `mapstructure:"addrs"`
	User        string   `mapstructure:"user"`
	Password    string   `mapstructure:"password"`
	DB          int      `mapstructure:"db"`
	MasterName  string   `mapstructure:"master_name"`
	TLS         bool     `mapstructure:"tls"`
	ClusterMode bool     `mapstructure:"cluster_mode"`
	// KeyPrefix is prepended to every key the Redis client handles. Empty by default.
	KeyPrefix string `mapstructure:"key_prefix"`

	// TLSCAFile はサーバー証明書の検証に使う CA 証明書（PEM）のファイル。指定すると、
	// システムの信頼ストアの代わりにこの CA だけで検証する。
	TLSCAFile string `mapstructure:"tls_ca_file"`
	// TLSCertFile と TLSKeyFile は、サーバーに提示するクライアント証明書と秘密鍵（PEM）の
	// ファイル（mTLS）。両方を指定する。
	TLSCertFile string `mapstructure:"tls_cert_file"`
	TLSKeyFile  string `mapstructure:"tls_key_file"`
	// TLSServerName はサーバー証明書と照合するホスト名。空なら接続先のホスト名を使う。
	TLSServerName string `mapstructure:"tls_server_name"`
}

// HasTLSOptions は TLS の詳細設定（CA、クライアント証明書、サーバー名）のどれかが
// 指定されているかを返す。
func (c RedisConfig) HasTLSOptions() bool {
	return c.TLSCAFile != "" || c.TLSCertFile != "" || c.TLSKeyFile != "" ||
		c.TLSServerName != ""
}

// usesTLS は TLS で接続する設定か（tls: true か rediss:// の URL）を返す。
// cluster_mode と master_name の構成は url を読まないので、そこでは rediss:// を数えない。
func (c RedisConfig) usesTLS() bool {
	if c.TLS {
		return true
	}
	if c.ClusterMode || c.MasterName != "" {
		return false
	}
	scheme, _, ok := strings.Cut(c.URL, "://")
	return ok && strings.EqualFold(scheme, "rediss")
}

func (c RedisConfig) ValidateWithContext(ctx context.Context) error {
	return validation.ValidateStructWithContext(ctx, &c,
		// TLS の詳細設定だけを書いて TLS を有効にし忘れると、平文で接続してしまう。
		// 黙って平文にせず、設定の誤りとして起動を止める。
		validation.Field(&c.TLS, validation.By(func(any) error {
			if c.HasTLSOptions() && !c.usesTLS() {
				return errors.New(
					"tls_ca_file, tls_cert_file, tls_key_file and tls_server_name " +
						"require tls: true, or a rediss:// url without cluster_mode and master_name",
				)
			}
			return nil
		})),
		validation.Field(&c.TLSCertFile, validation.When(c.TLSKeyFile != "",
			validation.Required.Error("tls_cert_file is required when tls_key_file is set"))),
		validation.Field(&c.TLSKeyFile, validation.When(c.TLSCertFile != "",
			validation.Required.Error("tls_key_file is required when tls_cert_file is set"))),
	)
}
