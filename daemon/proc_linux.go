//go:build linux

package main

import (
	"os/exec"
	"syscall"
)

// setProcAttr 让命令自成进程组；超时取消时整组杀掉，避免 su 拉起的子进程
// （dumpsys / nc 等）变成孤儿继续持有 system_server 的锁。
func setProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		return nil
	}
}
