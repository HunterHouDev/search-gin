package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"search-gin/pkg/appstart"
)

const helperExe = "appstart-helper.exe"

// spawnSelfUpgrade 为升级 appstart.exe 自身做准备：
// 新二进制先落到 appstart.exe.new，再复制一份作为独立辅助进程 appstart-helper.exe。
// 辅助进程不受旧 appstart.exe 文件占用影响，等旧进程退出后完成替换并重新拉起。
func (s *supervisor) spawnSelfUpgrade(staged string) error {
	src, err := os.Open(staged)
	if err != nil {
		return err
	}
	defer src.Close()

	newBin := appPath(s.dir, appstart.AppStartExe) + ".new"
	helperBin := appPath(s.dir, helperExe)
	if err := copyFile(newBin, src); err != nil {
		return err
	}
	if _, err := src.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := copyFile(helperBin, src); err != nil {
		src.Close()
		os.Remove(newBin)
		return err
	}
	// Windows 上必须先关闭句柄才能删除暂存文件
	_ = src.Close()
	_ = os.Remove(staged)

	cmd := exec.Command(helperBin, appstart.UpgradeFlag+strconv.Itoa(os.Getpid()))
	cmd.Dir = s.dir
	if err := startDetached(cmd); err != nil {
		os.Remove(newBin)
		os.Remove(helperBin)
		return err
	}
	logf("已启动自升级辅助进程: %s (等待 PID=%d 退出)", helperBin, os.Getpid())
	return nil
}

// runSelfUpgradeHelper 在独立辅助进程中执行：等旧 appstart 退出 → 替换二进制 → 重新拉起
func runSelfUpgradeHelper(oldPID string) {
	selfExe, err := os.Executable()
	if err != nil {
		return
	}
	dir := filepath.Dir(selfExe)
	pid, _ := strconv.Atoi(oldPID)
	if pid > 0 {
		waitPIDGone(pid, 30*time.Second)
	}
	if err := selfUpgradeRename(dir); err != nil {
		fmt.Fprintf(os.Stderr, "appstart 自升级替换失败: %v\n", err)
		return
	}
	start := exec.Command(appPath(dir, appstart.AppStartExe))
	start.Dir = dir
	if err := startDetached(start); err != nil {
		fmt.Fprintf(os.Stderr, "appstart 自升级后启动失败: %v\n", err)
		return
	}
	// 旧 appstart 已退出，.old 可直接删除；辅助进程自身由新启动的 appstart 延迟清理
	_ = os.Remove(appPath(dir, appstart.AppStartExe) + ".old")
}

func copyFile(dst string, src io.Reader) error {
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := io.Copy(f, src); err != nil {
		return err
	}
	return f.Sync()
}

// cleanupUpgradeArtifacts 清理上次升级遗留的临时文件（含已退出的辅助进程 exe）
func cleanupUpgradeArtifacts(dir string) {
	helper := appPath(dir, helperExe)
	backup := appPath(dir, appstart.AppStartExe) + ".old"
	appstart.RemoveUpgradeTempDirs(dir)
	for i := 0; i < 20; i++ {
		_ = os.Remove(helper)
		_ = os.Remove(backup)
		_ = os.RemoveAll(appstart.CurrentDir(dir) + ".old")
		_ = os.RemoveAll(appstart.LastDir(dir) + ".old")
		matches, _ := filepath.Glob(appPath(dir, ".upgrade-*"))
		for _, m := range matches {
			_ = os.Remove(m)
		}
		if _, err := os.Stat(helper); err != nil {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
}
