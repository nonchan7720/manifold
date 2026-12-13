//go:build !unix

package mcpsrv

import (
	"os/exec"
	"time"
)

// unix 以外ではプロセスグループを使わない（SDK の停止処理だけになる）。
func setProcessGroup(*exec.Cmd) {}

func terminateProcessGroup(int, time.Duration) {}
