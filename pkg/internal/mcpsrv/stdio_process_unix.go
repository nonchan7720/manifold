//go:build unix

package mcpsrv

import (
	"errors"
	"os/exec"
	"syscall"
	"time"
)

// setProcessGroup は cmd を新しいプロセスグループのリーダーとして起動させる。
// 子・孫はこのグループを引き継ぐので、停止時にまとめてシグナルを送れる。
func setProcessGroup(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

// terminateProcessGroup はプロセスグループ pgid に残ったプロセスに SIGTERM を
// 送り、grace の間に終わらなければ SIGKILL する。グループが空なら何もしない。
//
// 回収されないゾンビ（ゲートウェイが PID 1 で、init が無い場合）もグループに
// 残って見えるので、その場合は grace を待ってから SIGKILL（無害）して終える。
func terminateProcessGroup(pgid int, grace time.Duration) {
	if pgid <= 0 {
		return
	}
	if err := syscall.Kill(-pgid, syscall.SIGTERM); err != nil {
		// ESRCH: グループにもう誰もいない（通常のケース）
		return
	}
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		if err := syscall.Kill(-pgid, 0); errors.Is(err, syscall.ESRCH) {
			return
		}
	}
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
}
