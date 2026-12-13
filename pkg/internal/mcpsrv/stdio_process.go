package mcpsrv

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// processGroupGrace は、stdio バックエンドの停止後に残ったプロセス（子・孫）へ
// SIGTERM を送ってから SIGKILL するまでの猶予。
const processGroupGrace = 3 * time.Second

// stdioProcessTransport は mcp.CommandTransport に、プロセスツリーの後始末を
// 足したもの。
//
// SDK の CommandTransport は、停止時に直接の子プロセスにしかシグナルを送らない。
// npx → node → ブラウザのように子・孫を起動するコマンドでは、孫が PID 1 に
// 付け替えられて動き続ける（アイドル回収のたびにプロセスが漏れる）。そこで
// プロセスグループを作って起動し、SDK の停止処理（stdin を閉じて終了を待つ）の
// 後に、グループに残ったプロセスを止める（unix のみ）。
//
// tmpDir が空でなければ、プロセスの停止後に削除する（プロセス専用の一時
// ディレクトリ）。
type stdioProcessTransport struct {
	transport *mcp.CommandTransport
	tmpDir    string
}

var _ mcp.Transport = (*stdioProcessTransport)(nil)

func newStdioProcessTransport(cmd *exec.Cmd, tmpDir string) *stdioProcessTransport {
	setProcessGroup(cmd)
	return &stdioProcessTransport{transport: &mcp.CommandTransport{Command: cmd}, tmpDir: tmpDir}
}

func (t *stdioProcessTransport) Connect(ctx context.Context) (mcp.Connection, error) {
	conn, err := t.transport.Connect(ctx)
	if err != nil {
		removeProcessTmpDir(ctx, t.tmpDir)
		return nil, err
	}
	return &stdioProcessConn{
		Connection: conn,
		pgid:       t.transport.Command.Process.Pid,
		tmpDir:     t.tmpDir,
	}, nil
}

// stdioProcessConn は Close でプロセスグループの残りを止め、一時ディレクトリを
// 消す。Close は SDK から複数回・並行に呼ばれうるので、後始末は 1 回だけ行う。
type stdioProcessConn struct {
	mcp.Connection

	pgid    int
	tmpDir  string
	cleanup sync.Once
}

func (c *stdioProcessConn) Close() error {
	err := c.Connection.Close()
	c.cleanup.Do(func() {
		terminateProcessGroup(c.pgid, processGroupGrace)
		removeProcessTmpDir(context.Background(), c.tmpDir)
	})
	return err
}

// newProcessTmpDir はプロセス専用の一時ディレクトリを作る。エージェントごとの
// プロセスが一時ファイルを共有しない（他のエージェントのファイルを読めない・
// 名前が衝突しない）ようにし、停止時にまとめて消してディスクを溜めないため。
func newProcessTmpDir() (string, error) {
	return os.MkdirTemp("", "manifold-stdio-*")
}

func removeProcessTmpDir(ctx context.Context, dir string) {
	if dir == "" {
		return
	}
	if err := os.RemoveAll(dir); err != nil {
		slog.WarnContext(ctx, "failed to remove stdio backend temp dir",
			slog.String("dir", dir), slog.String("error", err.Error()))
	}
}

// closeConcurrently は、セッションを閉じる関数を並行に呼び、すべて終わるまで
// 待つ。1 つの停止には SDK の待機（最大 3 × 5 秒）とプロセスグループの猶予が
// かかりうるので、順に呼ぶとシャットダウンが Pod の猶予時間を超えてしまう。
func closeConcurrently(closers []func()) {
	var wg sync.WaitGroup
	for _, closeFn := range closers {
		wg.Go(closeFn)
	}
	wg.Wait()
}
