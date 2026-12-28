//go:build windows

package main

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"

	"search-gin/pkg/appstart"
)

const (
	createNoWindow     = 0x08000000
	detachedProcess    = 0x00000008
	createNewProcGroup = 0x00000200
	synchronizeAccess  = 0x00100000
	waitObjectTimeout  = 0x00000102
)

// setHiddenWindow 隐藏子进程控制台窗口
func setHiddenWindow(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= createNoWindow
	cmd.SysProcAttr.HideWindow = true
}

// startDetached 以独立进程启动，父进程退出后仍继续运行
func startDetached(cmd *exec.Cmd) error {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= detachedProcess | createNewProcGroup | createNoWindow
	return cmd.Start()
}

// killProcessTree 结束进程及其子进程树
func killProcessTree(c *exec.Cmd) error {
	if c == nil || c.Process == nil {
		return nil
	}
	cmd := exec.Command("taskkill", "/F", "/T", "/PID", strconv.Itoa(c.Process.Pid))
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	return cmd.Run()
}

// waitPIDGone 等待指定 PID 退出（自升级时等旧 appstart 结束）
func waitPIDGone(pid int, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		h, err := syscall.OpenProcess(synchronizeAccess, false, uint32(pid))
		if err != nil {
			return // 进程已不存在
		}
		res, _ := syscall.WaitForSingleObject(h, 300)
		syscall.CloseHandle(h)
		if res != waitObjectTimeout {
			return
		}
	}
}

// selfUpgradeRename 在 Windows 上覆盖正在运行的 appstart.exe：
// 先将旧 exe 改名为 .old 释放文件占用，再把新 exe 就位。
func selfUpgradeRename(dir string) error {
	target := appPath(dir, appstart.AppStartExe)
	staged := target + ".new"
	backup := target + ".old"
	_ = os.Remove(backup)
	if err := os.Rename(target, backup); err != nil {
		return err
	}
	if err := os.Rename(staged, target); err != nil {
		_ = os.Rename(backup, target)
		return err
	}
	return nil
}
