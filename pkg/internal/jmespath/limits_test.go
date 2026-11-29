package jmespath

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// allocatedDuring は fn が確保したメモリの量（バイト）を返す。
func allocatedDuring(fn func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// 作業量（手数）だけでは、評価が使うメモリを抑えられない。要素ごとにオブジェクトを作る
// 式を並べると、1 手ごとに値が残り、ドキュメントの何百倍ものメモリを使える。作る値の
// 大きさも数えて、ドキュメントの大きさの数倍で止める。
func TestSearch_BoundsMemory(t *testing.T) {
	t.Run("an object per element, many times over", func(t *testing.T) {
		const n = 1 << 19
		doc := "[" + strings.Repeat("0,", n-1) + "0]" // 1 MiB
		d, err := Decode([]byte(doc))
		require.NoError(t, err)
		// 構文フラグは要らない。結果は null だが、途中で要素数 × 12 個のオブジェクトを作る。
		parts := make([]string, 12)
		for i := range parts {
			parts[i] = "[*].{a:@}"
		}
		q, err := Compile("["+strings.Join(parts, ",")+"].a.b", Features{})
		require.NoError(t, err)

		var searchErr error
		allocated := allocatedDuring(func() { _, searchErr = q.Search(t.Context(), d) })
		require.ErrorIs(t, searchErr, ErrTooExpensive)
		// 上限が無いと 1 GiB を超える。上限は「ドキュメントのおおよその大きさ × 8 + 1 MiB」。
		limit := memoryFactor*(d.size+d.nodes*documentBytesPerNode) + baseMemory
		require.Less(t, allocated, uint64(2*limit), "allocated %d MiB", allocated>>20)
	})

	t.Run("objects wrapped again and again", func(t *testing.T) {
		var doc strings.Builder
		doc.WriteString(`{"items":[`)
		for i := range 50000 {
			if i > 0 {
				doc.WriteString(",")
			}
			fmt.Fprintf(&doc, `{"id":%d,"state":"open","labels":[{"name":"bug"}],"title":"t"}`, i)
		}
		doc.WriteString(`]}`)
		d, err := Decode([]byte(doc.String()))
		require.NoError(t, err)
		wraps := make([]string, 100)
		for i := range wraps {
			wraps[i] = "items[].{a:@}"
		}
		q, err := Compile("["+strings.Join(wraps, ",")+"]", Features{})
		require.NoError(t, err)

		var searchErr error
		allocated := allocatedDuring(func() { _, searchErr = q.Search(t.Context(), d) })
		require.ErrorIs(t, searchErr, ErrTooExpensive)
		limit := memoryFactor*(d.size+d.nodes*documentBytesPerNode) + baseMemory
		require.Less(t, allocated, uint64(2*limit), "allocated %d MiB", allocated>>20)
	})

	// フィールドを選ぶ普通の式は、同じドキュメントで通る。
	t.Run("selecting fields stays within the limit", func(t *testing.T) {
		var doc strings.Builder
		doc.WriteString(`{"items":[`)
		for i := range 50000 {
			if i > 0 {
				doc.WriteString(",")
			}
			fmt.Fprintf(&doc, `{"id":%d,"state":"open","labels":[{"name":"bug"}],"title":"t"}`, i)
		}
		doc.WriteString(`]}`)
		d, err := Decode([]byte(doc.String()))
		require.NoError(t, err)
		for _, expression := range []string{
			"items[].{id: id, state: state, title: title, labels: labels[].name}",
			"items[].[id, title]",
			"items[].labels[].name",
			"items[?state=='open'].{id: id, title: title} | [:10]",
			"items[*].id | [::2]",
		} {
			q, err := compileAll(expression)
			require.NoError(t, err)
			_, err = q.Search(t.Context(), d)
			require.NoError(t, err, expression)
		}
	})
}

// 作業量には、ドキュメントの大きさによらない上限もある。
func TestSearch_StepCeiling(t *testing.T) {
	it := &interp{limit: min(10_000_000*stepsPerNode+baseSteps, maxSteps)}
	require.Equal(t, maxSteps, it.limit)
	require.NoError(t, it.charge(maxSteps))
	require.ErrorIs(t, it.charge(1), ErrTooExpensive)
}

// 呼び出し元が取り消したら、評価を途中でやめる。
func TestSearch_StopsWhenCanceled(t *testing.T) {
	d, err := Decode([]byte("[" + strings.Repeat("0,", 1<<18) + "0]"))
	require.NoError(t, err)
	q, err := compileAll("[*] | [*] | [*]")
	require.NoError(t, err)

	// 取り消していなければ通る。
	_, err = q.Search(t.Context(), d)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	start := time.Now()
	_, err = q.Search(ctx, d)
	require.ErrorIs(t, err, context.Canceled)
	require.Less(t, time.Since(start), time.Second)

	ctx, cancel = context.WithTimeout(t.Context(), time.Nanosecond)
	defer cancel()
	time.Sleep(time.Millisecond)
	_, err = q.Search(ctx, d)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

// 読み込んだ値は JSON のテキストより大きいので、値の個数にも上限がある。
func TestDecode_TooManyValues(t *testing.T) {
	previous := maxDocumentValues
	maxDocumentValues = 1000
	t.Cleanup(func() { maxDocumentValues = previous })

	// ルートの配列も 1 つに数える。
	_, err := Decode([]byte("[" + strings.Repeat("0,", 998) + "0]"))
	require.NoError(t, err)
	_, err = Decode([]byte("[" + strings.Repeat("0,", 999) + "0]"))
	require.ErrorIs(t, err, ErrDocumentTooLarge)
	_, err = Decode([]byte(`{"a":` + strings.Repeat("[", 1000) + strings.Repeat("]", 1000) + `}`))
	require.ErrorIs(t, err, ErrDocumentTooLarge)
}

// 不正な UTF-8 のバイトは U+FFFD（3 バイト）に置き換わる。書き出すと元より長くなるが、
// 結果の大きさや比較の上限に掛からない。
func TestInvalidUTF8_DoesNotHitTheLimits(t *testing.T) {
	bad := strings.Repeat("\xff", 40000)
	doc := `{"k":"` + bad + `"}`
	d, err := Decode([]byte(doc))
	require.NoError(t, err)
	q, err := compileAll("@")
	require.NoError(t, err)
	out, err := q.Search(t.Context(), d)
	require.NoError(t, err)
	require.Equal(t, `{"k":"`+strings.Repeat("�", 40000)+`"}`, string(out))

	require.True(t, Equal([]byte(`["`+bad+`"]`), []byte(`[ "`+bad+`"]`)))
	require.False(t, Equal([]byte(`["`+bad+`"]`), []byte(`["`+bad+`x"]`)))
}

// 読み込んだドキュメントは書き換えないので、1 つのドキュメントを複数のゴルーチンから
// 同時に評価できる。
func TestQuery_ConcurrentSearchOnSharedDocument(t *testing.T) {
	d, err := Decode([]byte(`{"items":[{"id":1,"tags":["a","b"]},{"id":2,"tags":[]}]}`))
	require.NoError(t, err)
	q, err := compileAll("items[?id > `1` || tags[0] == 'a'].{id: id, n: tags[*] | [0]}")
	require.NoError(t, err)
	want, err := q.Search(t.Context(), d)
	require.NoError(t, err)

	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for range 200 {
				got, err := q.Search(context.Background(), d)
				if err != nil || string(got) != string(want) {
					t.Errorf("got %s, %v; want %s", got, err, want)
					return
				}
			}
		})
	}
	wg.Wait()
}

// ドキュメントはバックエンドの応答で、外から来る。どんなバイト列でも panic しない。
func FuzzDecode(f *testing.F) {
	for _, seed := range []string{
		`{"a":[1,2.50,-0,1e400,"x\ud800",null,true,{"b":{}}],"a":2}`,
		"{\"k\xfe\":\"\xff\",\"k\xfd\":[]}",
		`[[[[[[[[[[]]]]]]]]]]`, `"text"`, `1`, ``, `{`, `[1,]`,
	} {
		f.Add([]byte(seed))
	}
	identity, err := compileAll("@")
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, doc []byte) {
		d, err := Decode(doc)
		if err != nil {
			return
		}
		_ = d.Describe()
		out, err := identity.Search(t.Context(), d)
		if err != nil {
			t.Fatalf("identity failed on a document that decodes: %v", err)
		}
		// 書き出した結果は読み直せて、元と同じ値になる。
		if !Equal(out, out) {
			t.Fatalf("the output is not valid JSON: %q", out)
		}
		if !Equal(doc, out) {
			t.Fatalf("the output differs from the document: %q vs %q", doc, out)
		}
	})
}
