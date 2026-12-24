package client

import (
	"strconv"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

type fakeTokenSource struct {
	token *oauth2.Token
}

func (f *fakeTokenSource) Token() (*oauth2.Token, error) {
	return f.token, nil
}

func TestInMemoryRegistry_Get_Miss(t *testing.T) {
	r := &InMemoryBaseTokenRegister{}
	ts, ok := r.Get("missing")
	require.False(t, ok)
	require.Nil(t, ts)
}

func TestInMemoryRegistry_Get_Hit(t *testing.T) {
	r := &InMemoryBaseTokenRegister{}
	want := &fakeTokenSource{token: &oauth2.Token{AccessToken: "abc"}}
	require.NoError(t, r.Set("key", want))

	got, ok := r.Get("key")
	require.True(t, ok)
	require.Same(t, oauth2.TokenSource(want), got)
}

func TestInMemoryRegistry_GetOrCreate_CreatesOnMiss(t *testing.T) {
	r := &InMemoryBaseTokenRegister{}
	want := &fakeTokenSource{token: &oauth2.Token{AccessToken: "created"}}
	created := false

	got := r.GetOrCreate("key", func() oauth2.TokenSource {
		created = true
		return want
	})

	require.True(t, created)
	require.Same(t, oauth2.TokenSource(want), got)

	// 一度作成された後は同じインスタンスが再利用される
	got2 := r.GetOrCreate("key", func() oauth2.TokenSource {
		t.Fatal("create should not be called again for an existing key")
		return nil
	})
	require.Same(t, oauth2.TokenSource(want), got2)
}

// TestInMemoryRegistry_GetOrCreate_ConcurrentSameKey は、同一キーへの同時初回アクセスでも
// 最終的に全ての呼び出し元が同じ TokenSource インスタンスへ収束することを確認する
// （取得と格納を 1 つのロックで行う）。
func TestInMemoryRegistry_GetOrCreate_ConcurrentSameKey(t *testing.T) {
	r := &InMemoryBaseTokenRegister{}
	const goroutines = 50

	results := make([]oauth2.TokenSource, goroutines)
	var wg sync.WaitGroup
	var startWg sync.WaitGroup
	startWg.Add(1)

	for i := range goroutines {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			startWg.Wait()
			results[i] = r.GetOrCreate("shared-key", func() oauth2.TokenSource {
				return &fakeTokenSource{token: &oauth2.Token{AccessToken: "created"}}
			})
		}(i)
	}
	startWg.Done()
	wg.Wait()

	first := results[0]
	require.NotNil(t, first)
	for i, got := range results {
		require.Same(t, first, got, "goroutine %d should observe the same TokenSource instance", i)
	}
}

// 呼び出し元が送る API キーは検証されていないので、保持する数に上限がある。よく使われている
// キーは残る。
func TestInMemoryRegistry_EvictsLeastRecentlyUsed(t *testing.T) {
	r := &InMemoryBaseTokenRegister{}
	inUse := &fakeTokenSource{}
	require.NoError(t, r.Set("in-use", inUse))
	for i := range 2 * maxBaseTokenSources {
		r.GetOrCreate(strconv.Itoa(i), func() oauth2.TokenSource { return &fakeTokenSource{} })
		_, ok := r.Get("in-use")
		require.True(t, ok)
	}

	require.Len(t, r.entries, maxBaseTokenSources)
	require.Equal(t, maxBaseTokenSources, r.recent.Len())
	_, ok := r.Get("0")
	require.False(t, ok)
	got, ok := r.Get("in-use")
	require.True(t, ok)
	require.Same(t, oauth2.TokenSource(inUse), got)
}
