package config

import (
	"errors"
	"fmt"
	"os"

	"github.com/compose-spec/compose-go/v2/template"
)

// expandEnv は、設定 key の値 value に含まれる ${VAR} を環境変数の値に置き換える。
//
// 書式の誤りのエラーは、ライブラリの文言に値がそのまま入るので使わない。値には、設定に直接書いた
// 秘匿値が入りうる（"$" を含むパスワードなど）。代わりにキーを示す。
func expandEnv(key, value string) (string, error) {
	expanded, err := template.Substitute(value, os.LookupEnv)
	if err == nil {
		return expanded, nil
	}
	if missing, ok := errors.AsType[*template.MissingRequiredError](err); ok {
		return "", fmt.Errorf("%s: %w", key, *missing)
	}
	return "", fmt.Errorf(
		"%s: malformed ${VAR} reference in the value (write $$ for a literal $)", key,
	)
}
