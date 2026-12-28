package service

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"search-gin/pkg/appstart"
	"search-gin/pkg/utils"
)

const (
	maxFrontendZipSize  = 200 << 20 // 200MB，前端构建产物通常几 MB
	maxFrontendExtract  = 500 << 20 // 解压后总大小上限，防 zip 炸弹
	maxFrontendEntries  = 5000
	frontendStagePrefix = ".frontend-upgrade-"
)

// CurrentVersionDir 当前整套版本目录（<workDir>/current）
func CurrentVersionDir() string {
	return appstart.CurrentDir(GetWorkDir())
}

// LastVersionDir 上一整套版本备份目录（<workDir>/last）
func LastVersionDir() string {
	return appstart.LastDir(GetWorkDir())
}

// FrontendCurrentDir 当前前端静态资源目录。优先使用新版布局 <workDir>/current/dist，
// 开发模式兼容旧版 <workDir>/dist/current 与扁平 <workDir>/dist。
func FrontendCurrentDir() string {
	root := GetWorkDir()
	current := appstart.FrontendDir(root)
	if utils.ExistsFiles(filepath.Join(current, "index.html")) {
		return current
	}
	legacyCurrent := filepath.Join(root, "dist", "current")
	if utils.ExistsFiles(filepath.Join(legacyCurrent, "index.html")) {
		return legacyCurrent
	}
	legacyFlat := filepath.Join(root, "dist")
	if utils.ExistsFiles(filepath.Join(legacyFlat, "index.html")) {
		return legacyFlat
	}
	return current
}

// FrontendLastDir 上一版本前端静态资源目录（<workDir>/last/dist）
func FrontendLastDir() string {
	return appstart.LastFrontendDir(GetWorkDir())
}

// HasPreviousVersion 判断是否存在完整可恢复的上一整套版本
func HasPreviousVersion() bool {
	return appstart.HasPreviousVersion(GetWorkDir())
}

// ApplyFrontendUpgrade 上传前端 zip 包并热更新 <workDir>/current/dist。
// 每次升级先把整套 current 复制到 last（上一版本备份），再把新前端解压替换到 current/dist。
// 兼容 zip 根即 dist 内容（index.html 在根）或外层多包一层 dist/spa 目录。
func ApplyFrontendUpgrade(src io.Reader, size int64) error {
	if size <= 0 || size > maxFrontendZipSize {
		return fmt.Errorf("前端升级包大小异常: %d 字节（上限 %d MB）", size, maxFrontendZipSize>>20)
	}
	workDir := GetWorkDir()
	if workDir == "" {
		return fmt.Errorf("无法确定工作目录")
	}

	tmpZip, err := os.CreateTemp(workDir, frontendStagePrefix+"*.zip")
	if err != nil {
		return fmt.Errorf("创建升级暂存文件失败: %w", err)
	}
	tmpZipPath := tmpZip.Name()
	defer os.Remove(tmpZipPath)

	written, err := io.Copy(tmpZip, io.LimitReader(src, maxFrontendZipSize+1))
	if err != nil {
		tmpZip.Close()
		return fmt.Errorf("读取前端升级包失败: %w", err)
	}
	if err := tmpZip.Close(); err != nil {
		return fmt.Errorf("保存前端升级包失败: %w", err)
	}
	if written != size || written > maxFrontendZipSize {
		return fmt.Errorf("前端升级包大小异常: %d 字节", written)
	}

	zipFile, err := os.Open(tmpZipPath)
	if err != nil {
		return fmt.Errorf("打开前端升级包失败: %w", err)
	}
	defer zipFile.Close()
	zr, err := zip.NewReader(zipFile, written)
	if err != nil {
		return fmt.Errorf("无效的前端 zip 包: %w", err)
	}
	if len(zr.File) == 0 || len(zr.File) > maxFrontendEntries {
		return fmt.Errorf("前端升级包文件数量异常: %d", len(zr.File))
	}

	prefix, err := detectFrontendRoot(zr.File)
	if err != nil {
		return err
	}

	stageDir, err := os.MkdirTemp(workDir, frontendStagePrefix)
	if err != nil {
		return fmt.Errorf("创建前端解压目录失败: %w", err)
	}
	defer os.RemoveAll(stageDir)

	var total int64
	for _, f := range zr.File {
		name := normalizeZipName(f.Name)
		if name == "" || name == "." || strings.HasPrefix(name, "__MACOSX/") || strings.HasSuffix(name, "/.DS_Store") || name == ".DS_Store" {
			continue
		}
		rel := name
		if prefix != "" {
			if !strings.HasPrefix(rel, prefix) {
				continue
			}
			rel = strings.TrimPrefix(rel, prefix)
		}
		// 显式拒绝路径穿越、绝对路径及 Windows 盘符，不能仅静默跳过
		if rel == "" || rel == "/" || strings.Contains(rel, "..") || path.IsAbs(rel) || strings.Contains(rel, ":") {
			return fmt.Errorf("前端升级包包含非法路径: %s", f.Name)
		}
		if f.FileInfo().IsDir() || f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		total += int64(f.UncompressedSize64)
		if total > maxFrontendExtract {
			return fmt.Errorf("前端升级包解压后过大（超过 %d MB）", maxFrontendExtract>>20)
		}

		dst := filepath.Join(stageDir, filepath.FromSlash(path.Clean(rel)))
		if !strings.HasPrefix(dst, stageDir+string(os.PathSeparator)) {
			return fmt.Errorf("前端升级包包含越界路径: %s", f.Name)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return fmt.Errorf("创建目录失败: %w", err)
		}
		if err := extractZipEntry(f, dst); err != nil {
			return fmt.Errorf("解压 %s 失败: %w", rel, err)
		}
	}

	if _, err := os.Stat(filepath.Join(stageDir, "index.html")); err != nil {
		return fmt.Errorf("前端升级包缺少 index.html")
	}

	// 1) 整套 current -> last 备份上一版本
	if err := appstart.BackupCurrent(workDir); err != nil {
		return fmt.Errorf("备份当前版本失败: %w", err)
	}
	// 2) 新前端替换到 current/dist
	if err := os.MkdirAll(appstart.CurrentDir(workDir), 0755); err != nil {
		return fmt.Errorf("创建当前版本目录失败: %w", err)
	}
	if err := appstart.SwapDir(stageDir, appstart.FrontendDir(workDir)); err != nil {
		return fmt.Errorf("替换当前前端版本失败: %w", err)
	}
	utils.InfoFormat("前端静态资源已更新（热生效，无需重启）: %s", appstart.FrontendDir(workDir))
	return nil
}

// RestoreLastVersion 系统恢复上一整套版本：用 last 备份还原 current（保留 last 不变）
func RestoreLastVersion() error {
	workDir := GetWorkDir()
	if workDir == "" {
		return fmt.Errorf("无法确定工作目录")
	}
	if err := appstart.RestoreLast(workDir); err != nil {
		return err
	}
	utils.InfoFormat("已恢复到上一整套版本: %s", appstart.CurrentDir(workDir))
	return nil
}

// extractZipEntry 将单个 zip 条目写入目标文件
func extractZipEntry(f *zip.File, dst string) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, io.LimitReader(rc, maxFrontendExtract)); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// normalizeZipName 统一 zip 条目路径分隔符并去掉开头的 ./
func normalizeZipName(name string) string {
	name = strings.ReplaceAll(name, `\`, "/")
	for strings.HasPrefix(name, "./") {
		name = strings.TrimPrefix(name, "./")
	}
	return path.Clean(name)
}

// detectFrontendRoot 推断 zip 中前端根目录前缀（"" / "dist/" / "dist/spa/" 等）
func detectFrontendRoot(files []*zip.File) (string, error) {
	hasRootIndex := false
	indexDirs := map[string]bool{}
	for _, f := range files {
		name := normalizeZipName(f.Name)
		if name == "index.html" {
			hasRootIndex = true
		}
		if strings.HasSuffix(name, "/index.html") {
			indexDirs[strings.TrimSuffix(name, "/index.html")+"/"] = true
		}
	}
	if hasRootIndex {
		return "", nil
	}
	// 仅允许唯一的一层前端目录，避免歧义
	if len(indexDirs) == 1 {
		for prefix := range indexDirs {
			return prefix, nil
		}
	}
	return "", fmt.Errorf("前端升级包根目录缺少 index.html")
}
