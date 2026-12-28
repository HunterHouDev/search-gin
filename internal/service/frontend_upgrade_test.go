package service

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"search-gin/pkg/appstart"

	"github.com/stretchr/testify/assert"
)

// makeFrontendZip 构造测试用前端 zip 包
func makeFrontendZip(t *testing.T, files map[string]string) *bytes.Reader {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		assert.NoError(t, err)
		_, err = w.Write([]byte(content))
		assert.NoError(t, err)
	}
	assert.NoError(t, zw.Close())
	return bytes.NewReader(buf.Bytes())
}

// setupVersionedWorkDir 准备整套版本目录 current（含后端 exe、前端 V1、ffmpeg 工具）
func setupVersionedWorkDir(t *testing.T) string {
	t.Helper()
	old := GetWorkDir()
	dir := t.TempDir()
	SetWorkDir(dir)
	t.Cleanup(func() { SetWorkDir(old) })

	assert.NoError(t, os.MkdirAll(filepath.Join(dir, "current", "dist", "assets"), 0755))
	assert.NoError(t, os.WriteFile(filepath.Join(dir, "current", appstart.AppQuasarExe), []byte("EXE1"), 0755))
	assert.NoError(t, os.WriteFile(filepath.Join(dir, "current", "ffmpeg.exe"), []byte("FF1"), 0755))
	assert.NoError(t, os.WriteFile(filepath.Join(dir, "current", "dist", "index.html"), []byte("<html>V1</html>"), 0644))
	assert.NoError(t, os.WriteFile(filepath.Join(dir, "current", "dist", "assets", "app-v1.js"), []byte("console.log('v1')"), 0644))
	return dir
}

func TestApplyFrontendUpgrade_RootAndPrefix(t *testing.T) {
	dir := setupVersionedWorkDir(t)
	assert.False(t, HasPreviousVersion(), "全新部署没有上一版本")

	// 首次升级：备份整套 current 到 last，新前端写入 current/dist
	z2 := makeFrontendZip(t, map[string]string{
		"dist/spa/index.html":       "<html>V2</html>",
		"dist/spa/assets/app-v2.js": "console.log('v2')",
	})
	assert.NoError(t, ApplyFrontendUpgrade(z2, int64(z2.Len())))
	content, err := os.ReadFile(filepath.Join(dir, "current", "dist", "index.html"))
	assert.NoError(t, err)
	assert.Equal(t, "<html>V2</html>", string(content))
	_, err = os.Stat(filepath.Join(dir, "current", "dist", "assets", "app-v1.js"))
	assert.True(t, os.IsNotExist(err), "旧前端资源应被清理")
	_, err = os.Stat(filepath.Join(dir, "current", "dist", "assets", "app-v2.js"))
	assert.NoError(t, err)
	// 后端 exe 与工具仍在 current 且未被改动
	exe, err := os.ReadFile(filepath.Join(dir, "current", appstart.AppQuasarExe))
	assert.NoError(t, err)
	assert.Equal(t, "EXE1", string(exe))
	tool, err := os.ReadFile(filepath.Join(dir, "current", "ffmpeg.exe"))
	assert.NoError(t, err)
	assert.Equal(t, "FF1", string(tool))

	// last 是升级前的整套版本（前端 V1 + exe + 工具）
	assert.True(t, HasPreviousVersion())
	lastContent, err := os.ReadFile(filepath.Join(FrontendLastDir(), "index.html"))
	assert.NoError(t, err)
	assert.Equal(t, "<html>V1</html>", string(lastContent))
	lastAsset, err := os.ReadFile(filepath.Join(FrontendLastDir(), "assets", "app-v1.js"))
	assert.NoError(t, err)
	assert.Equal(t, "console.log('v1')", string(lastAsset))
	lastExe, err := os.ReadFile(filepath.Join(appstart.LastDir(dir), appstart.AppQuasarExe))
	assert.NoError(t, err)
	assert.Equal(t, "EXE1", string(lastExe))
	lastTool, err := os.ReadFile(filepath.Join(appstart.LastDir(dir), "ffmpeg.exe"))
	assert.NoError(t, err)
	assert.Equal(t, "FF1", string(lastTool))

	// 根格式 zip 也能升级，并更新 last 为上一次的整套版本（V2）
	z3 := makeFrontendZip(t, map[string]string{
		"index.html":       "<html>V3</html>",
		"assets/app-v3.js": "console.log('v3')",
	})
	assert.NoError(t, ApplyFrontendUpgrade(z3, int64(z3.Len())))
	content, err = os.ReadFile(filepath.Join(FrontendCurrentDir(), "index.html"))
	assert.NoError(t, err)
	assert.Equal(t, "<html>V3</html>", string(content))
	lastContent, err = os.ReadFile(filepath.Join(FrontendLastDir(), "index.html"))
	assert.NoError(t, err)
	assert.Equal(t, "<html>V2</html>", string(lastContent))
}

func TestRestoreLastVersion(t *testing.T) {
	dir := setupVersionedWorkDir(t)

	// 没有上一版本时恢复失败
	err := RestoreLastVersion()
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "没有可恢复的上一版本")

	z2 := makeFrontendZip(t, map[string]string{
		"index.html":       "<html>V2</html>",
		"assets/app-v2.js": "console.log('v2')",
	})
	assert.NoError(t, ApplyFrontendUpgrade(z2, int64(z2.Len())))
	// 模拟后端也升级过（exe 变化），last 中应仍是旧 exe/旧前端
	assert.NoError(t, os.WriteFile(filepath.Join(dir, "current", appstart.AppQuasarExe), []byte("EXE2"), 0755))
	_, err = os.Stat(filepath.Join(dir, "current", appstart.AppQuasarExe))
	assert.NoError(t, err)

	// 恢复上一整套版本：current 回到 V1 + EXE1，不残留 V2 资源，last 保留
	assert.NoError(t, RestoreLastVersion())
	content, err := os.ReadFile(filepath.Join(FrontendCurrentDir(), "index.html"))
	assert.NoError(t, err)
	assert.Equal(t, "<html>V1</html>", string(content))
	_, err = os.Stat(filepath.Join(FrontendCurrentDir(), "assets", "app-v2.js"))
	assert.True(t, os.IsNotExist(err), "恢复后不应残留新版本资源")
	_, err = os.Stat(filepath.Join(FrontendCurrentDir(), "assets", "app-v1.js"))
	assert.NoError(t, err)
	exe, err := os.ReadFile(filepath.Join(dir, "current", appstart.AppQuasarExe))
	assert.NoError(t, err)
	assert.Equal(t, "EXE1", string(exe))
	assert.True(t, HasPreviousVersion(), "恢复后 last 备份保留")
}

func TestApplyFrontendUpgrade_RejectInvalid(t *testing.T) {
	old := GetWorkDir()
	dir := t.TempDir()
	SetWorkDir(dir)
	t.Cleanup(func() { SetWorkDir(old) })

	cases := []struct {
		name string
		zip  map[string]string
		want string
	}{
		{"缺少入口页", map[string]string{"assets/a.js": "x"}, "index.html"},
		{"路径穿越", map[string]string{"index.html": "ok", "../evil.txt": "bad"}, "非法路径"},
		{"非法大小", nil, "大小异常"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var r *bytes.Reader
			var size int64
			if tc.zip != nil {
				r = makeFrontendZip(t, tc.zip)
				size = int64(r.Len())
			} else {
				// 超过上限，应在读取内容前被大小校验拒绝
				r = bytes.NewReader(nil)
				size = maxFrontendZipSize + 1
			}
			err := ApplyFrontendUpgrade(r, size)
			assert.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
			_, statErr := os.Stat(filepath.Join(dir, "evil.txt"))
			assert.True(t, os.IsNotExist(statErr), "不得写出越界文件")
			assert.False(t, HasPreviousVersion(), "失败升级不应产生 last 备份")
		})
	}
}

func TestDetectFrontendRoot(t *testing.T) {
	files := []*zip.File{
		{FileHeader: zip.FileHeader{Name: "index.html"}},
	}
	prefix, err := detectFrontendRoot(files)
	assert.NoError(t, err)
	assert.Equal(t, "", prefix)

	files = []*zip.File{
		{FileHeader: zip.FileHeader{Name: "dist/spa/index.html"}},
		{FileHeader: zip.FileHeader{Name: "dist/spa/assets/a.js"}},
	}
	prefix, err = detectFrontendRoot(files)
	assert.NoError(t, err)
	assert.Equal(t, "dist/spa/", prefix)

	files = []*zip.File{
		{FileHeader: zip.FileHeader{Name: "a/index.html"}},
		{FileHeader: zip.FileHeader{Name: "b/index.html"}},
	}
	_, err = detectFrontendRoot(files)
	assert.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "index.html"))
}
