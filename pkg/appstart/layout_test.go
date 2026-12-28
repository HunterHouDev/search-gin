package appstart

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	assert.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
	assert.NoError(t, os.WriteFile(path, []byte(content), 0644))
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	assert.NoError(t, err)
	return string(data)
}

func TestMigrateLegacyLayout_Flat(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, AppQuasarExe), "EXE")
	writeTestFile(t, filepath.Join(root, "ffmpeg.exe"), "FFMPEG")
	writeTestFile(t, filepath.Join(root, "ffplay.exe"), "FFPLAY")
	writeTestFile(t, filepath.Join(root, "setting.json"), "{}")
	writeTestFile(t, filepath.Join(root, "dist", "index.html"), "<html>V2</html>")
	writeTestFile(t, filepath.Join(root, "dist", "assets", "app.js"), "v2")
	writeTestFile(t, filepath.Join(root, "dist", "last", "index.html"), "<html>V1</html>")
	writeTestFile(t, filepath.Join(root, "dist", "last", "assets", "old.js"), "v1")

	assert.NoError(t, MigrateLegacyLayout(root))

	assert.Equal(t, "EXE", readTestFile(t, filepath.Join(root, CurrentDirName, AppQuasarExe)))
	assert.Equal(t, "FFMPEG", readTestFile(t, filepath.Join(root, CurrentDirName, "ffmpeg.exe")))
	assert.Equal(t, "FFPLAY", readTestFile(t, filepath.Join(root, CurrentDirName, "ffplay.exe")))
	assert.Equal(t, "<html>V2</html>", readTestFile(t, filepath.Join(root, CurrentDirName, FrontendSubdir, "index.html")))
	assert.Equal(t, "v2", readTestFile(t, filepath.Join(root, CurrentDirName, FrontendSubdir, "assets", "app.js")))
	// 旧版前端 last 迁移为整套 last，并补齐 exe/工具
	assert.Equal(t, "<html>V1</html>", readTestFile(t, filepath.Join(root, LastDirName, FrontendSubdir, "index.html")))
	assert.Equal(t, "v1", readTestFile(t, filepath.Join(root, LastDirName, FrontendSubdir, "assets", "old.js")))
	assert.Equal(t, "EXE", readTestFile(t, filepath.Join(root, LastDirName, AppQuasarExe)))
	assert.True(t, HasPreviousVersion(root))
	// 用户数据保留在根目录
	assert.Equal(t, "{}", readTestFile(t, filepath.Join(root, "setting.json")))
	// 旧 dist 已清理
	_, err := os.Stat(filepath.Join(root, "dist"))
	assert.True(t, os.IsNotExist(err))
}

func TestMigrateLegacyLayout_DistCurrent(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, AppQuasarExe), "EXE")
	writeTestFile(t, filepath.Join(root, "dist", "current", "index.html"), "<html>V1</html>")
	writeTestFile(t, filepath.Join(root, "dist", "current", "assets", "a.js"), "a")

	assert.NoError(t, MigrateLegacyLayout(root))
	assert.Equal(t, "<html>V1</html>", readTestFile(t, filepath.Join(root, CurrentDirName, FrontendSubdir, "index.html")))
	assert.Equal(t, "a", readTestFile(t, filepath.Join(root, CurrentDirName, FrontendSubdir, "assets", "a.js")))
	_, err := os.Stat(filepath.Join(root, "dist"))
	assert.True(t, os.IsNotExist(err))
}

func TestMigrateLegacyLayout_AlreadyNew(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, CurrentDirName, AppQuasarExe), "NEWEXE")
	writeTestFile(t, filepath.Join(root, CurrentDirName, FrontendSubdir, "index.html"), "<html>NEW</html>")

	assert.NoError(t, MigrateLegacyLayout(root))
	assert.Equal(t, "NEWEXE", readTestFile(t, filepath.Join(root, CurrentDirName, AppQuasarExe)))
	assert.Equal(t, "<html>NEW</html>", readTestFile(t, filepath.Join(root, CurrentDirName, FrontendSubdir, "index.html")))
}

func TestBackupCurrentAndRestoreLast(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, CurrentDirName, AppQuasarExe), "EXE1")
	writeTestFile(t, filepath.Join(root, CurrentDirName, "ffmpeg.exe"), "FF1")
	writeTestFile(t, filepath.Join(root, CurrentDirName, FrontendSubdir, "index.html"), "<html>V1</html>")
	assert.False(t, HasPreviousVersion(root))
	assert.Error(t, RestoreLast(root))

	assert.NoError(t, BackupCurrent(root))
	assert.True(t, HasPreviousVersion(root))
	assert.Equal(t, "EXE1", readTestFile(t, filepath.Join(root, LastDirName, AppQuasarExe)))
	assert.Equal(t, "FF1", readTestFile(t, filepath.Join(root, LastDirName, "ffmpeg.exe")))
	assert.Equal(t, "<html>V1</html>", readTestFile(t, filepath.Join(root, LastDirName, FrontendSubdir, "index.html")))

	// 当前版本变化后恢复：整套（exe + 前端）回到上一版本，last 保留
	writeTestFile(t, filepath.Join(root, CurrentDirName, AppQuasarExe), "EXE2")
	writeTestFile(t, filepath.Join(root, CurrentDirName, FrontendSubdir, "index.html"), "<html>V2</html>")
	writeTestFile(t, filepath.Join(root, CurrentDirName, FrontendSubdir, "assets", "v2.js"), "v2")
	assert.NoError(t, RestoreLast(root))
	assert.Equal(t, "EXE1", readTestFile(t, filepath.Join(root, CurrentDirName, AppQuasarExe)))
	assert.Equal(t, "<html>V1</html>", readTestFile(t, filepath.Join(root, CurrentDirName, FrontendSubdir, "index.html")))
	_, err := os.Stat(filepath.Join(root, CurrentDirName, FrontendSubdir, "assets", "v2.js"))
	assert.True(t, os.IsNotExist(err), "恢复后不应残留新版本文件")
	assert.True(t, HasPreviousVersion(root), "恢复后 last 保留")
}
