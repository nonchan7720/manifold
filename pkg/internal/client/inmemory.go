package client

import (
	"container/list"
	"sync"

	"golang.org/x/oauth2"
)

// maxBaseTokenSources は InMemoryBaseTokenRegister が保持する TokenSource の最大数。
//
// キーは呼び出し元が送ってきた API キーで、ゲートウェイは検証していない。上限が無いと、
// でたらめなキーを送り続けるだけでメモリを使い切れる。
const maxBaseTokenSources = 10000

// InMemoryBaseTokenRegister は BaseTokenRegister のプロセス内メモリ実装。token exchange の
// apiKey ごとに、交換済みトークンをキャッシュする oauth2.TokenSource を保持する。
// maxBaseTokenSources を超えたら、最後に使われたのが最も古いものから捨てる。捨てた apiKey は、
// 次に使われたときにトークンを交換し直すだけで、呼び出しは失敗しない。
// ゼロ値のまま使える。
type InMemoryBaseTokenRegister struct {
	mu      sync.Mutex
	entries map[string]*list.Element
	recent  list.List // 先頭ほど最近使われた *baseTokenEntry
}

type baseTokenEntry struct {
	apiKey string
	source oauth2.TokenSource
}

var _ BaseTokenRegister = (*InMemoryBaseTokenRegister)(nil)

func (r *InMemoryBaseTokenRegister) Get(apiKey string) (oauth2.TokenSource, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.getLocked(apiKey)
}

func (r *InMemoryBaseTokenRegister) Set(apiKey string, ts oauth2.TokenSource) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.setLocked(apiKey, ts)
	return nil
}

// GetOrCreate は apiKey に対応する TokenSource を取得する。存在しない場合のみ create で
// 新規作成する。取得と格納を 1 つのロックで行うので、同一 apiKey に対して複数の goroutine が
// 同時に初回アクセスしても、create は 1 回だけ呼ばれ、全員が同じインスタンスを受け取る。
// create はロックを持ったまま呼ぶので、通信などの待ちを含めないこと。
func (r *InMemoryBaseTokenRegister) GetOrCreate(
	apiKey string,
	create func() oauth2.TokenSource,
) oauth2.TokenSource {
	r.mu.Lock()
	defer r.mu.Unlock()
	if ts, ok := r.getLocked(apiKey); ok {
		return ts
	}
	ts := create()
	r.setLocked(apiKey, ts)
	return ts
}

func (r *InMemoryBaseTokenRegister) getLocked(apiKey string) (oauth2.TokenSource, bool) {
	el, ok := r.entries[apiKey]
	if !ok {
		return nil, false
	}
	r.recent.MoveToFront(el)
	return el.Value.(*baseTokenEntry).source, true //nolint:forcetypeassert // この型しか入れない
}

func (r *InMemoryBaseTokenRegister) setLocked(apiKey string, ts oauth2.TokenSource) {
	entry := &baseTokenEntry{apiKey: apiKey, source: ts}
	if el, ok := r.entries[apiKey]; ok {
		el.Value = entry
		r.recent.MoveToFront(el)
		return
	}
	if r.entries == nil {
		r.entries = make(map[string]*list.Element)
	}
	r.entries[apiKey] = r.recent.PushFront(entry)
	if len(r.entries) <= maxBaseTokenSources {
		return
	}
	oldest := r.recent.Back()
	r.recent.Remove(oldest)
	delete(r.entries, oldest.Value.(*baseTokenEntry).apiKey) //nolint:forcetypeassert // 同上
}
