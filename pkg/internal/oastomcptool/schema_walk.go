package oastomcptool

// maxSchemaWalkNodes は、入力スキーマの組み立て・フォームパラメータの構築・フィールドの要約が、
// 1 回の呼び出しで展開するスキーマの数の上限。
//
// これらの処理はスキーマを入れ子のまま展開する。spec は外部から来る入力で、同じ定義を複数の
// プロパティから参照する spec（a: D, b: D を何段も重ねたもの）では、展開する数そのものが
// 指数的に増え、ツールの登録が終わらなくなる。上限に達したあとのスキーマは、循環参照のときと
// 同じ浅い表現にする（ツールの登録は止めない）。
//
// 上限は呼び出しごとに数える。入力スキーマ（公開する側）とフォームパラメータ（実行時に値を
// 組み立てる側）は別々に数えるので、上限を超える spec では、どこまで展開されるかが両者で
// ずれることがある。上限を超えた先の扱いは、正しさより登録が終わることを優先する。
const maxSchemaWalkNodes = 10000

// schemaWalk は、スキーマを再帰的にたどる処理が共有する状態。
type schemaWalk[S comparable] struct {
	// onPath は現在の再帰経路にあるスキーマ。kin-openapi の Loader は $ref をポインタ循環として
	// 解決するので、自己参照・相互参照するスキーマで無限に再帰しないようにする。
	onPath map[S]bool
	// budget は、あと何個のスキーマを展開してよいか。
	budget int
	// limit は、上限に達したことを記録する先（nil なら記録しない）。
	limit *walkLimit
	// merges は、あと何回 formParameter を併合してよいか（mergeFormParameter を参照）。
	// 展開数（budget）とは別に数え、併合が多くても、どこまで展開するかは変えない。
	merges int
}

// walkLimit は、1 つの処理（ツール 1 つの入力スキーマの組み立てなど）が作る schemaWalk の
// どれかが展開数の上限に達したかを記録する。上限は schemaWalk ごとに数えるが、運用者に知らせる
// のは処理の単位でよいので、記録先は共有する。
type walkLimit struct {
	reached bool
}

func (l *walkLimit) mark() {
	if l != nil {
		l.reached = true
	}
}

func newSchemaWalk[S comparable]() *schemaWalk[S] {
	return newSchemaWalkWithLimit[S](nil)
}

// newSchemaWalkWithLimit は、上限に達したことを limit に記録する schemaWalk を返す。
func newSchemaWalkWithLimit[S comparable](limit *walkLimit) *schemaWalk[S] {
	return &schemaWalk[S]{
		onPath: map[S]bool{},
		budget: maxSchemaWalkNodes,
		limit:  limit,
		merges: maxSchemaWalkNodes,
	}
}

// enter は s を展開してよいかを返す。s が経路上にある（循環参照）か、上限に達していれば false。
// true を返したら、呼び出し側は展開を終えたところで leave を呼ぶ。
func (w *schemaWalk[S]) enter(s S) bool {
	if w.onPath[s] {
		return false
	}
	if w.budget <= 0 {
		w.limit.mark()
		return false
	}
	w.budget--
	w.onPath[s] = true
	return true
}

// spend は、子を展開しない要素（フィールドの要約の葉など）の分を上限から引く。上限に達して
// いれば false。
func (w *schemaWalk[S]) spend() bool {
	if w.budget <= 0 {
		w.limit.mark()
		return false
	}
	w.budget--
	return true
}

// spendMerge は、formParameter の併合 1 回分を上限から引く。上限に達していれば false。
func (w *schemaWalk[S]) spendMerge() bool {
	if w.merges <= 0 {
		return false
	}
	w.merges--
	return true
}

// mergeExhausted は、併合の回数の上限に達したかどうかを返す。
func (w *schemaWalk[S]) mergeExhausted() bool {
	return w.merges <= 0
}

func (w *schemaWalk[S]) leave(s S) {
	delete(w.onPath, s)
}
