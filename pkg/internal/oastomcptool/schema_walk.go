package oastomcptool

// maxSchemaWalkNodes は、入力スキーマの組み立て・フォームパラメータの構築・フィールドの要約が、
// 1 回の呼び出しで展開するスキーマの数の上限。
//
// これらの処理はスキーマを入れ子のまま展開する。spec は外部から来る入力で、同じ定義を複数の
// プロパティから参照する spec（a: D, b: D を何段も重ねたもの）では、展開する数そのものが
// 指数的に増え、ツールの登録が終わらなくなる。上限に達したあとのスキーマは、循環参照のときと
// 同じ浅い表現にする（ツールの登録は止めない）。
const maxSchemaWalkNodes = 10000

// schemaWalk は、スキーマを再帰的にたどる処理が共有する状態。
type schemaWalk[S comparable] struct {
	// onPath は現在の再帰経路にあるスキーマ。kin-openapi の Loader は $ref をポインタ循環として
	// 解決するので、自己参照・相互参照するスキーマで無限に再帰しないようにする。
	onPath map[S]bool
	// budget は、あと何個のスキーマを展開してよいか。
	budget int
	// refused は、展開数の上限で展開を断った回数。ある範囲を組み立てる前後で比べると、その範囲で
	// 打ち切りがあったか分かる（budget が 0 でも、最後のスキーマまで展開できたことはある）。
	refused int
	// shallow は、展開できないスキーマの浅い解析（shallowFormSchemaN）の結果。展開数の上限に
	// 達したあとで、同じ定義を参照するプロパティごとに解析し直さない。
	shallow map[S]shallowSchema
	// shallowBudget は、浅い解析があと何個のスキーマをたどってよいか（1 回の走査で共有する）。
	shallowBudget int
}

func newSchemaWalk[S comparable]() *schemaWalk[S] {
	return &schemaWalk[S]{
		onPath:        map[S]bool{},
		budget:        maxSchemaWalkNodes,
		shallow:       map[S]shallowSchema{},
		shallowBudget: maxSchemaWalkNodes,
	}
}

// enter は s を展開してよいかを返す。s が経路上にある（循環参照）か、上限に達していれば false。
// true を返したら、呼び出し側は展開を終えたところで leave を呼ぶ。
func (w *schemaWalk[S]) enter(s S) bool {
	if w.onPath[s] {
		return false
	}
	if w.budget <= 0 {
		w.refused++
		return false
	}
	w.budget--
	w.onPath[s] = true
	return true
}

// spend は、経路に積まずに展開上限から 1 つ使う（葉のフィールドなど）。上限に達していれば false。
func (w *schemaWalk[S]) spend() bool {
	if w.budget <= 0 {
		w.refused++
		return false
	}
	w.budget--
	return true
}

func (w *schemaWalk[S]) leave(s S) {
	delete(w.onPath, s)
}
