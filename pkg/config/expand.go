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
	// 1 つの値に誤りが複数あると、まとめて返る。直して起動し直すのを繰り返さなくて済むよう、すべて示す。
	errs := []error{err}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		errs = joined.Unwrap()
	}
	var reasons []error
	malformed := false
	for _, err := range errs {
		if missing, ok := errors.AsType[*template.MissingRequiredError](err); ok {
			reasons = append(reasons, fmt.Errorf("%s: %w", key, *missing))
		} else if !malformed {
			malformed = true
			reasons = append(reasons, fmt.Errorf(
				"%s: malformed ${VAR} reference in the value (write $$ for a literal $)", key,
			))
		}
	}
	return "", errors.Join(reasons...)
}
