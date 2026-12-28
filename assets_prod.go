//go:build prod

package main

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"search-gin/pkg/appstart"
)

//go:embed dist ffmpeg.exe ffplay.exe setting.example.json
var staticFiles embed.FS

func ExtractAll(dest string) error {
	if err := ExtractDist(dest); err != nil {
		return err
	}
	if err := ExtractFfmpeg(dest); err != nil {
		return err
	}
	if err := ExtractFfplay(dest); err != nil {
		return err
	}
	return ExtractSetting(dest)
}

func ExtractDist(dest string) error {
	targetRoot := appstart.FrontendDir(dest)
	return fs.WalkDir(staticFiles, "dist", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == "dist" {
			return nil
		}
		rel := strings.TrimPrefix(path, "dist/")
		// 不嵌入上一版本备份
		if rel == "last" || strings.HasPrefix(rel, "last/") {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		// 兼容两种嵌入布局：dist/current/... 或扁平 dist/<文件>
		if rel == "current" {
			return nil
		}
		if strings.HasPrefix(rel, "current/") {
			rel = strings.TrimPrefix(rel, "current/")
		}
		if rel == "" {
			return nil
		}
		target := filepath.Join(targetRoot, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		content, err := staticFiles.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		return os.WriteFile(target, content, 0644)
	})
}

func ExtractFfmpeg(dest string) error {
	content, err := staticFiles.ReadFile("ffmpeg.exe")
	if err != nil {
		return err
	}
	filePath := appstart.FileName(dest, "ffmpeg.exe")
	if err := os.MkdirAll(filepath.Dir(filePath), 0755); err != nil {
		return err
	}
	return os.WriteFile(filePath, content, 0755)
}

func ExtractFfplay(dest string) error {
	content, err := staticFiles.ReadFile("ffplay.exe")
	if err != nil {
		return err
	}
	filePath := appstart.FileName(dest, "ffplay.exe")
	if err := os.MkdirAll(filepath.Dir(filePath), 0755); err != nil {
		return err
	}
	return os.WriteFile(filePath, content, 0755)
}

func ExtractSetting(dest string) error {
	content, err := staticFiles.ReadFile("setting.example.json")
	if err != nil {
		return err
	}
	filePath := filepath.Join(dest, "setting.example.json")
	return os.WriteFile(filePath, content, 0644)
}

func ReadFile(path string) ([]byte, error) {
	return staticFiles.ReadFile(path)
}

func Open(path string) (fs.File, error) {
	return staticFiles.Open(path)
}
