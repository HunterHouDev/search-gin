package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"search-gin/internal/service"
	"search-gin/pkg/appstart"
	"search-gin/pkg/utils"

	"github.com/gin-gonic/gin"
)

// extractAssets 解压 setting.json（同步）及前端静态文件和二进制工具（异步）
func extractAssets(workDir string) chan struct{} {
	assetsExtracted := make(chan struct{})

	extractIfNotExist := func(path, label string, fn func(string) error) {
		if _, err := os.Stat(filepath.Join(workDir, path)); os.IsNotExist(err) {
			utils.InfoFormat("开始解压 %s...", label)
			if err := fn(workDir); err != nil {
				utils.InfoFormat("解压 %s 失败: %v", label, err)
				os.Exit(1)
			}
			utils.InfoFormat("%s 解压完成", label)
		} else {
			utils.InfoFormat("%s 已存在，跳过解压", label)
		}
	}

	extractIfNotExist("setting.example.json", "setting.example.json", ExtractSetting)

	go func() {
		defer utils.RecoverPanic()
		defer close(assetsExtracted)

		for _, a := range []struct {
			path  string
			label string
			fn    func(string) error
		}{
			{filepath.Join(appstart.CurrentDirName, appstart.FrontendSubdir, "index.html"), "前端静态文件", ExtractDist},
			{filepath.Join(appstart.CurrentDirName, "ffmpeg.exe"), "ffmpeg.exe", ExtractFfmpeg},
			{filepath.Join(appstart.CurrentDirName, "ffplay.exe"), "ffplay.exe", ExtractFfplay},
		} {
			extractIfNotExist(a.path, a.label, a.fn)
		}
	}()

	return assetsExtracted
}

// loadStaticFiles 加载前端静态文件（延迟执行，等待解压完成）。
// 所有静态资源每次请求按 service.FrontendCurrentDir() 解析，前端升级/版本恢复热切换后无需重启即可生效。
func loadStaticFiles(app *gin.Engine, workDir string, extracted <-chan struct{}) {
	<-extracted

	indexHtml := filepath.Join(service.FrontendCurrentDir(), "index.html")
	if !utils.ExistsFiles(indexHtml) {
		utils.InfoFormat("static not exists:%s", indexHtml)
		return
	}
	utils.InfoFormat("static exists:%s", indexHtml)
	app.LoadHTMLFiles(indexHtml)

	for _, prefix := range []string{"/css", "/js", "/assets", "/icons"} {
		p := prefix
		app.GET(p+"/*filepath", func(c *gin.Context) {
			rel := strings.TrimPrefix(c.Param("filepath"), "/")
			if rel == "" || strings.Contains(rel, "..") {
				c.Status(http.StatusNotFound)
				return
			}
			full := filepath.Join(service.FrontendCurrentDir(), strings.TrimPrefix(p, "/"), filepath.FromSlash(rel))
			c.File(full)
		})
		utils.InfoFormat("static exists:%s", prefix)
	}
	// favicon/logo 每次从当前版本目录读取
	for _, name := range []string{"favicon.ico", "logo.png"} {
		n := name
		app.GET("/"+n, func(c *gin.Context) {
			c.File(filepath.Join(service.FrontendCurrentDir(), n))
		})
	}
}
