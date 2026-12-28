package appstart

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// ── 整套版本目录布局 ──
//
// <root>/
//
//	appstart.exe          启动器（不在版本目录内）
//	setting.json / logs / 用户数据（不随版本回滚）
//	current/              当前生效版本
//	  appQuasar.exe
//	  ffmpeg.exe / ffplay.exe
//	  dist/               前端静态资源
//	last/                 上一整套版本备份
const (
	// CurrentDirName 当前版本目录名
	CurrentDirName = "current"
	// LastDirName 上一版本备份目录名
	LastDirName = "last"
	// FrontendSubdir 版本目录内的前端静态资源子目录名
	FrontendSubdir        = "dist"
	frontendBackupPrefix  = ".version-last-"
	frontendRestorePrefix = ".version-restore-"
)

// CurrentDir 返回当前版本目录 <root>/current
func CurrentDir(root string) string {
	return filepath.Join(root, CurrentDirName)
}

// LastDir 返回上一版本备份目录 <root>/last
func LastDir(root string) string {
	return filepath.Join(root, LastDirName)
}

// QuasarPath 返回当前版本业务进程路径 <root>/current/appQuasar.exe
func QuasarPath(root string) string {
	return filepath.Join(CurrentDir(root), AppQuasarExe)
}

// LastQuasarPath 返回上一版本业务进程路径 <root>/last/appQuasar.exe
func LastQuasarPath(root string) string {
	return filepath.Join(LastDir(root), AppQuasarExe)
}

// FrontendDir 返回当前版本前端静态资源目录 <root>/current/dist
func FrontendDir(root string) string {
	return filepath.Join(CurrentDir(root), FrontendSubdir)
}

// LastFrontendDir 返回上一版本前端静态资源目录 <root>/last/dist
func LastFrontendDir(root string) string {
	return filepath.Join(LastDir(root), FrontendSubdir)
}

// FileName 返回版本目录内的配套文件路径 <root>/current/<name>
func FileName(root, name string) string {
	return filepath.Join(CurrentDir(root), name)
}

// HasPreviousVersion 判断是否存在完整可恢复的上一版本（含入口页与业务进程）
func HasPreviousVersion(root string) bool {
	if _, err := os.Stat(filepath.Join(LastFrontendDir(root), "index.html")); err != nil {
		return false
	}
	if _, err := os.Stat(LastQuasarPath(root)); err != nil {
		return false
	}
	return true
}

// MigrateLegacyLayout 把旧版平铺布局迁移到 current/：
// 根目录 appQuasar.exe、ffmpeg.exe、ffplay.exe 移入 current/，
// 旧版前端 dist/（扁平或 dist/current）移入 current/dist，
// 旧版 dist/last 迁移为整套 last（补齐当前 exe/工具使其可启动）。
func MigrateLegacyLayout(root string) error {
	current := CurrentDir(root)
	if err := os.MkdirAll(current, 0755); err != nil {
		return err
	}
	// 1) 根目录可执行文件/工具 → current/
	for _, name := range []string{AppQuasarExe, "ffmpeg.exe", "ffplay.exe"} {
		tryMoveIfDstMissing(filepath.Join(root, name), filepath.Join(current, name))
	}
	// 2) 旧版前端目录 → current/dist
	curFront := FrontendDir(root)
	if !fileExists(filepath.Join(curFront, "index.html")) {
		legacyCurrent := filepath.Join(root, "dist", "current")
		legacyFlat := filepath.Join(root, "dist")
		if fileExists(filepath.Join(legacyCurrent, "index.html")) {
			if err := moveDirContents(legacyCurrent, curFront, nil); err != nil {
				return err
			}
		} else if fileExists(filepath.Join(legacyFlat, "index.html")) {
			skip := map[string]bool{"current": true, "last": true}
			if err := moveDirContents(legacyFlat, curFront, skip); err != nil {
				return err
			}
		}
	}
	// 3) 旧版前端 last → 整套 last（补齐 current 的 exe/工具便于整体回滚）
	oldLast := filepath.Join(root, "dist", "last")
	if fileExists(filepath.Join(oldLast, "index.html")) && !fileExists(filepath.Join(LastFrontendDir(root), "index.html")) {
		if err := moveDirContents(oldLast, LastFrontendDir(root), nil); err != nil {
			return err
		}
		for _, name := range []string{AppQuasarExe, "ffmpeg.exe", "ffplay.exe"} {
			src := filepath.Join(current, name)
			dst := filepath.Join(LastDir(root), name)
			if fileExists(src) && !fileExists(dst) {
				if err := copyFile(src, dst); err != nil {
					return err
				}
			}
		}
	}
	// 4) 旧版根 dist 已迁移完毕则清理
	if fileExists(filepath.Join(curFront, "index.html")) {
		_ = os.RemoveAll(filepath.Join(root, "dist"))
	}
	return nil
}

// BackupCurrent 把当前整套版本 current 复制到 last（覆盖旧备份）
func BackupCurrent(root string) error {
	current := CurrentDir(root)
	entries, err := os.ReadDir(current)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if len(entries) == 0 {
		return nil
	}
	tmp, err := os.MkdirTemp(root, frontendBackupPrefix)
	if err != nil {
		return fmt.Errorf("创建上一版本暂存目录失败: %w", err)
	}
	if err := copyDir(current, tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return fmt.Errorf("复制当前版本失败: %w", err)
	}
	if err := SwapDir(tmp, LastDir(root)); err != nil {
		_ = os.RemoveAll(tmp)
		return fmt.Errorf("更新上一版本备份失败: %w", err)
	}
	_ = os.RemoveAll(tmp)
	return nil
}

// RestoreLast 用 last 的备份还原整个 current（保留 last 不变）
func RestoreLast(root string) error {
	last := LastDir(root)
	if !fileExists(filepath.Join(LastFrontendDir(root), "index.html")) {
		return fmt.Errorf("没有可恢复的上一版本")
	}
	if !fileExists(filepath.Join(last, AppQuasarExe)) {
		return fmt.Errorf("上一版本备份不完整，缺少 %s", AppQuasarExe)
	}
	tmp, err := os.MkdirTemp(root, frontendRestorePrefix)
	if err != nil {
		return fmt.Errorf("创建恢复暂存目录失败: %w", err)
	}
	defer os.RemoveAll(tmp)
	if err := copyDir(last, tmp); err != nil {
		return fmt.Errorf("复制上一版本失败: %w", err)
	}
	if err := SwapDir(tmp, CurrentDir(root)); err != nil {
		return fmt.Errorf("恢复上一版本失败: %w", err)
	}
	return nil
}

// SwapDir 用暂存目录替换目标目录（Windows 上旧目录被占用时降级为就地覆盖）
func SwapDir(stageDir, targetDir string) error {
	if _, err := os.Stat(targetDir); os.IsNotExist(err) {
		return os.Rename(stageDir, targetDir)
	} else if err != nil {
		return err
	}
	backup := targetDir + ".old"
	_ = os.RemoveAll(backup)

	if err := os.Rename(targetDir, backup); err != nil {
		// 目录被占用：退化为就地覆盖（保留无法删除的旧文件）
		return overlayDir(stageDir, targetDir)
	}
	if err := os.Rename(stageDir, targetDir); err != nil {
		_ = os.Rename(backup, targetDir)
		return err
	}
	if err := os.RemoveAll(backup); err != nil {
		time.AfterFunc(2*time.Second, func() {
			_ = os.RemoveAll(backup)
		})
	}
	return nil
}

// copyDir 递归复制目录内容到目标目录
func copyDir(src, dst string) error {
	return filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		return copyFile(p, target)
	})
}

// copyFile 复制单个文件
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// overlayDir 就地覆盖目标目录（目录被占用时的降级方案），并尽力清理旧版本遗留文件
func overlayDir(src, dst string) error {
	if err := os.MkdirAll(dst, 0755); err != nil {
		return err
	}
	keep := make(map[string]bool)
	if err := filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		keep[rel] = true
		return copyFile(p, target)
	}); err != nil {
		return err
	}
	// 删除旧版本中已不存在的文件（Windows 上短暂占用需重试，失败可忽略不影响新版本生效）
	for attempt := 0; attempt < 3; attempt++ {
		remaining := false
		_ = filepath.Walk(dst, func(p string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() {
				return nil
			}
			rel, err := filepath.Rel(dst, p)
			if err == nil && !keep[rel] {
				if os.Remove(p) != nil {
					remaining = true
				}
			}
			return nil
		})
		if !remaining {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	return nil
}

// movePath 移动文件或目录，失败时降级复制+删除
func movePath(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if info.IsDir() {
		if err := copyDir(src, dst); err != nil {
			return err
		}
		return os.RemoveAll(src)
	}
	if err := copyFile(src, dst); err != nil {
		return err
	}
	return os.Remove(src)
}

// moveDirContents 将 src 下的条目移动到 dst（skip 中的顶层条目除外）
func moveDirContents(src, dst string, skip map[string]bool) error {
	entries, err := os.ReadDir(src)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(dst, 0755); err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if skip != nil && skip[name] {
			continue
		}
		srcPath := filepath.Join(src, name)
		dstPath := filepath.Join(dst, name)
		if fileExists(dstPath) {
			continue
		}
		if err := movePath(srcPath, dstPath); err != nil {
			return err
		}
	}
	return nil
}

func tryMoveIfDstMissing(src, dst string) {
	if !fileExists(src) || fileExists(dst) {
		return
	}
	_ = movePath(src, dst)
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

// RemoveUpgradeTempDirs 清理残留的版本暂存目录（appstart 启动时调用）
func RemoveUpgradeTempDirs(root string) {
	for _, pattern := range []string{".version-*", ".frontend-*"} {
		matches, _ := filepath.Glob(filepath.Join(root, pattern))
		for _, m := range matches {
			_ = os.RemoveAll(m)
		}
	}
}
