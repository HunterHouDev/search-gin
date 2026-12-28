//go:build !windows

package main

import (
	"os"
	"os/exec"
	"syscall"
	"time"

	"search-gin/pkg/appstart"
)

// setHiddenWindow 非 Windows 无需隐藏窗口
func setHiddenWindow(_ *exec.Cmd) {}

// startDetached 以独立会话启动
func startDetached(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}

// killProcessTree 结束进程
func killProcessTree(c *exec.Cmd) error {
	if c == nil || c.Process == nil {
		return nil
	}
	return c.Process.Kill()
}

// waitPIDGone 等待指定 PID 退出
func waitPIDGone(pid int, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		p, err := os.FindProcess(pid)
		if err != nil {
			return
		}
		if err := p.Signal(syscall.Signal(0)); err != nil {
			return
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// selfUpgradeRename 非 Windows 直接覆盖
func selfUpgradeRename(dir string) error {
	target := appPath(dir, appstart.AppStartExe)
	staged := target + ".new"
	return os.Rename(staged, target)
}
