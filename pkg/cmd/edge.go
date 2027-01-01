package cmd

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"runtime"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	domainedge "github.com/nonchan7720/manifold/pkg/domain/edge"
	"github.com/nonchan7720/manifold/pkg/infrastructure/sqlite"
	"github.com/nonchan7720/manifold/pkg/infrastructure/store"
	edgeservices "github.com/nonchan7720/manifold/pkg/services/edge"
	"github.com/nonchan7720/manifold/pkg/services/identity"
	"github.com/spf13/cobra"
)

// edgeStoreTimeout は、edge のサブコマンドがストアの応答を待つ上限。
const edgeStoreTimeout = 30 * time.Second

var (
	deviceIDRegex  = regexp.MustCompile(`^dev_[0-9a-f]{32}$`)
	percentEncoded = regexp.MustCompile(`%[0-9A-Fa-f]{2}`)
	windowsDrive   = regexp.MustCompile(`^/[A-Za-z]:`)
)

// newEdgeCmd は、ペアリング済みのデバイスを運用者が管理するコマンドを返す。
//
// HTTP の API にしないのは、ゲートウェイに管理者を認証する仕組みが無いため。設定ファイルとストアに
// 触れる人だけが使える。
func newEdgeCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "edge",
		Short: "Manage devices paired with the reverse gateway (provider: device)",
	}
	cmd.AddCommand(newEdgeDevicesCmd(), newEdgeRevokeCmd())
	return cmd
}

func newEdgeDevicesCmd() *cobra.Command {
	var profile, user, identityKey string
	cmd := &cobra.Command{
		Use:   "devices",
		Short: "List the devices a user has connected",
		Long: "Lists the devices a user has connected, most recently seen first. Name the user with " +
			"--profile and --user, or with --identity (the identity field of the audit log). " +
			"Neither is needed with edge.pairing.type: static.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			key, err := edgeIdentityKey(profile, user, identityKey)
			if err != nil {
				return err
			}
			return withPairingService(cmd.Context(),
				func(ctx context.Context, pairing *edgeservices.PairingService) error {
					devices, err := pairing.Devices(ctx, key)
					if err != nil {
						return err
					}
					if len(devices) == 0 {
						fmt.Fprintln(
							cmd.ErrOrStderr(),
							"no device is recorded for this user; check "+
								"the user, and that this config points to the store the gateway uses",
						)
						return nil
					}
					return printDevices(cmd.OutOrStdout(), devices)
				})
		},
	}
	cmd.Flags().StringVar(&profile, "profile", "", "identities profile that identifies the user")
	cmd.Flags().StringVar(&user, "user", "", "user as the profile resolves it (e.g. the sub claim)")
	cmd.Flags().StringVar(&identityKey, "identity", "", "identity field of the audit log")
	cmd.MarkFlagsRequiredTogether("profile", "user")
	cmd.MarkFlagsMutuallyExclusive("identity", "profile")
	cmd.MarkFlagsMutuallyExclusive("identity", "user")
	return cmd
}

func newEdgeRevokeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "revoke <deviceId>",
		Short: "Revoke one device, e.g. a lost phone",
		Long: "Revokes the edge token of one device. The device cannot connect again until it is " +
			"paired anew. A connected device is disconnected when the gateway next checks its token: " +
			"within 2 minutes, or later if the gateway cannot read the store. Other devices are " +
			"unaffected. Find the deviceId with `manifold edge devices`.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !deviceIDRegex.MatchString(args[0]) {
				return errors.New("deviceId must be dev_ followed by 32 hexadecimal digits")
			}
			return withPairingService(cmd.Context(),
				func(ctx context.Context, pairing *edgeservices.PairingService) error {
					device, err := pairing.RevokeDevice(ctx, args[0])
					if errors.Is(err, edgeservices.ErrUnknownDevice) {
						return fmt.Errorf("%w; check the deviceId, and that this config points to "+
							"the store the gateway uses", err)
					}
					if err != nil {
						return err
					}
					fmt.Fprintln(
						cmd.OutOrStdout(),
						"revoked; if the device is connected, it is disconnected within 2 minutes, or "+
							"later if the gateway cannot read the store",
					)
					return printDevices(cmd.OutOrStdout(), []edgeservices.Device{device})
				})
		},
	}
}

// edgeIdentityKey は、フラグで指定された利用者の identityKey を返す。
func edgeIdentityKey(profile, user, identityKey string) (domainedge.IdentityKey, error) {
	static := globalConfig.Gateway.Edge.WithDefaults().IsStaticPairing()
	switch {
	case identityKey != "":
		return domainedge.IdentityKey(identityKey), nil
	case static && profile == "":
		return domainedge.StaticIdentityKey, nil
	case static:
		return "", errors.New("edge.pairing.type is static: every device belongs to the same " +
			"user, so omit --profile and --user")
	case profile == "" || user == "":
		return "", errors.New("name the user with --profile and --user, or with --identity")
	}
	p, ok := globalConfig.Identities[profile]
	if !ok {
		// 設定ファイルのキーは小文字で読み込まれ、identityKey もその名前で作られる。
		profile = strings.ToLower(profile)
		p, ok = globalConfig.Identities[profile]
	}
	if !ok || p == nil {
		return "", fmt.Errorf("identities has no profile %q", profile)
	}
	if p.Hash {
		// 値は資格情報なので、コマンドの引数（シェルの履歴やプロセスの一覧に残る）では受け取らない。
		return "", fmt.Errorf(
			"profile %q hashes its value; use --identity with the value in the audit log", profile,
		)
	}
	return identity.Key(profile, user), nil
}

// withPairingService は、ゲートウェイと同じストアを開いて fn を呼ぶ。
func withPairingService(
	ctx context.Context,
	fn func(context.Context, *edgeservices.PairingService) error,
) error {
	ctx, cancel := context.WithTimeout(ctx, edgeStoreTimeout)
	defer cancel()
	storeClient, err := openSharedStore(ctx)
	if err != nil {
		return err
	}
	defer storeClient.Close()
	return fn(ctx, edgeservices.NewPairingService(storeClient))
}

// openSharedStore は、動いているゲートウェイと共有しているストアを開く。共有していないストアを
// 開くと、何も失効していないのに成功したように見えるので、エラーにする。
func openSharedStore(ctx context.Context) (store.Client, error) {
	errNotShared := errors.New("the in-memory store is not shared with the running gateway; " +
		"restarting the gateway revokes every device")
	path := ""
	if globalConfig.SQLite != nil {
		path = globalConfig.SQLite.Path
	}
	if globalConfig.UsesEphemeralStore() || strings.Contains(path, ":memory:") {
		return nil, errNotShared
	}
	if path != "" {
		// 無いファイルは新しく作られてしまう。相対パスを別のディレクトリで使ったときに起こる。
		if _, err := os.Stat(sqliteFile(path, runtime.GOOS)); err != nil {
			return nil, fmt.Errorf("open the gateway's sqlite database: %w", err)
		}
	}
	client, err := newStoreClient(ctx)
	if err != nil {
		return nil, err
	}
	if db, ok := client.(*sqlite.Client); ok {
		inMemory, err := db.InMemory(ctx)
		if err == nil && inMemory {
			err = errNotShared
		}
		if err != nil {
			client.Close()
			return nil, err
		}
	}
	return client, nil
}

// sqliteFile は、sqlite.path が指すファイルの名前を、SQLite と同じ規則で返す。file: で始まるものは
// URI なので、% のエンコードを戻し、ホスト（空か localhost）を除く。
func sqliteFile(path, goos string) string {
	file, _, _ := strings.Cut(path, "?")
	if uri, isURI := strings.CutPrefix(file, "file:"); isURI {
		uri, _, _ = strings.Cut(uri, "#")
		if rest, ok := strings.CutPrefix(uri, "//"); ok {
			uri = strings.TrimPrefix(rest, "localhost")
		}
		// エンコードになっていない % は、そのまま残る。url.PathUnescape はエラーにする。
		file = percentEncoded.ReplaceAllStringFunc(uri, func(s string) string {
			b, _ := hex.DecodeString(s[1:])
			return string(b)
		})
	}
	if goos == "windows" && windowsDrive.MatchString(file) {
		file = file[1:] // /C:/data/k.db は C:/data/k.db
	}
	return file
}

func printDevices(w io.Writer, devices []edgeservices.Device) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "DEVICE ID\tPLATFORM\tMODEL\tLAST SEEN\tSTATUS")
	for _, d := range devices {
		status := "active"
		switch {
		case d.Revoked:
			status = "revoked"
		case d.Expired:
			status = "expired"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", d.ID, printableLabel(d.Platform),
			printableLabel(d.Model), d.LastSeen.Format(time.RFC3339), status)
	}
	return tw.Flush()
}

// printableLabel は、デバイスが申告した文字列を表示できる形にする。端末の制御文字をそのまま出すと、
// 運用者の画面を書き換えられる。
func printableLabel(s string) string {
	s = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)
	if s == "" {
		return "-"
	}
	return s
}
