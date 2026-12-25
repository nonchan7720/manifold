package logging

import (
	"context"
	"log/slog"

	"github.com/nonchan7720/manifold/pkg/util"
)

// redactingHandler は、記録に含まれる URL の秘匿値を伏せてから next へ渡す。
//
// net/http のエラーは、呼び出した URL をクエリごと含む。エラーを記録する箇所は多く、個々に伏せると
// 漏れるので、出口でまとめて伏せる。
type redactingHandler struct {
	next     slog.Handler
	redactor *util.URLRedactor
}

// NewRedacting は、メッセージ・文字列・エラーの属性に含まれる URL の秘匿値を伏せる slog.Handler を
// 返す。規則は util.URLRedactor を参照。構造体など、ほかの型の値は調べない。
func NewRedacting(next slog.Handler, redactor *util.URLRedactor) slog.Handler {
	return &redactingHandler{next: next, redactor: redactor}
}

func (h *redactingHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *redactingHandler) Handle(ctx context.Context, record slog.Record) error {
	redacted := slog.NewRecord(
		record.Time, record.Level, h.redactor.Text(record.Message), record.PC,
	)
	record.Attrs(func(a slog.Attr) bool {
		redacted.AddAttrs(h.attr(a))
		return true
	})
	return h.next.Handle(ctx, redacted)
}

func (h *redactingHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return NewRedacting(h.next.WithAttrs(h.attrs(attrs)), h.redactor)
}

func (h *redactingHandler) WithGroup(name string) slog.Handler {
	return NewRedacting(h.next.WithGroup(name), h.redactor)
}

func (h *redactingHandler) attrs(attrs []slog.Attr) []slog.Attr {
	out := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		out[i] = h.attr(a)
	}
	return out
}

func (h *redactingHandler) attr(a slog.Attr) slog.Attr {
	a.Value = a.Value.Resolve()
	switch a.Value.Kind() { //nolint:exhaustive // 残りは数値や時刻で、URL を含まない
	case slog.KindString:
		a.Value = slog.StringValue(h.redactor.Text(a.Value.String()))
	case slog.KindGroup:
		a.Value = slog.GroupValue(h.attrs(a.Value.Group())...)
	case slog.KindAny:
		// 伏せる必要が無ければ、エラーの型を保ったまま渡す。
		if err, ok := a.Value.Any().(error); ok && err != nil {
			if text, ok := errorText(err); ok {
				if redacted := h.redactor.Text(text); redacted != text {
					a.Value = slog.StringValue(redacted)
				}
			}
		}
	default:
	}
	return a
}

// errorText は err の文言を返す。中身が nil のポインタなど、Error が panic する値では false を返す。
// 標準のハンドラはそうした値も記録できるので、そのまま渡す。
func errorText(err error) (text string, ok bool) {
	defer func() {
		if recover() != nil {
			text, ok = "", false
		}
	}()
	return err.Error(), true
}
