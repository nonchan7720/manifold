package cmd

import (
	"context"
	"fmt"

	"github.com/nonchan7720/manifold/pkg/config"
	"github.com/nonchan7720/manifold/pkg/internal/mcpsrv"
	"github.com/spf13/cobra"
)

// openAPIValidateOptions は openapi validate のフラグ値を保持する。
type openAPIValidateOptions struct {
	serverFilter string
	fromSpec     bool
}

const openAPIValidateLong = "Checks every OpenAPI-mode server in the config without starting " +
	"the gateway, and exits non-zero when a problem is found, for CI. Loading the config " +
	"already validates it (including tools.operationOverridesFile); on top of that each " +
	"server's catalog is built the way the gateway builds it at startup, and it is a " +
	"problem when the spec (or tools.file) cannot be loaded, the base URL cannot be " +
	"resolved (the gateway refuses to start then), or a " +
	"tools.operationOverrides entry matches no operation in the spec. The gateway itself " +
	"only logs a warning for such an entry. A server with tools.file configured is checked " +
	"against that file; pass --from-spec to check against the live spec instead."

func newOpenAPIValidateCmd() *cobra.Command {
	var o openAPIValidateOptions
	return newOpenAPISubCmd(
		"validate", "Check OpenAPI-mode servers for config problems (for CI)",
		openAPIValidateLong, &o.serverFilter, o.bindFlags, o.run,
	)
}

func (o *openAPIValidateOptions) bindFlags(cmd *cobra.Command) {
	cmd.Flags().BoolVar(
		&o.fromSpec, "from-spec", false,
		"check against the live spec instead of tools.file, for servers that have one configured",
	)
}

func (o *openAPIValidateOptions) run(cmd *cobra.Command) error {
	ctx := cmd.Context()
	names, err := selectOpenAPIServers(globalConfig, o.serverFilter)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if len(names) == 0 {
		fmt.Fprintln(out, "no OpenAPI-mode servers in the config")
		return nil
	}

	failed := 0
	for _, name := range names {
		problems := validateOpenAPIServer(ctx, globalConfig.MCPServer[name], o.fromSpec)
		if len(problems) == 0 {
			fmt.Fprintf(out, "%s: ok\n", name)
			continue
		}
		failed++
		fmt.Fprintf(out, "%s: %d problem(s)\n", name, len(problems))
		for _, problem := range problems {
			fmt.Fprintf(out, "  - %s\n", problem)
		}
	}
	if failed > 0 {
		return fmt.Errorf("openapi validate: %d of %d server(s) have problems", failed, len(names))
	}
	return nil
}

// validateOpenAPIServer は srv のカタログをゲートウェイと同じ手順で作り、見つかった問題を返す。
func validateOpenAPIServer(ctx context.Context, srv *config.Server, fromSpec bool) []string {
	registry, err := buildServerRegistry(ctx, srv, fromSpec)
	if err != nil {
		return []string{err.Error()}
	}
	var problems []string
	// ゲートウェイは baseURL を解決できないカタログでは起動しないので、同じ判定で検査する。
	if err := mcpsrv.CheckCatalogBaseURL(registry); err != nil {
		problems = append(problems, err.Error())
	}
	for _, u := range registry.UnmatchedOperationOverrides() {
		problem := fmt.Sprintf(
			"tools.operationOverrides: operationId %q matches no operation in the spec",
			u.OperationID,
		)
		if u.Suggestion != "" {
			problem += fmt.Sprintf(
				" (did you mean %q? operationId is case-sensitive)",
				u.Suggestion,
			)
		}
		problems = append(problems, problem)
	}
	return problems
}
