package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"search-gin/pkg/appstart"
	"search-gin/pkg/utils"
)

var (
	appStartAddr  string
	appStartToken string
	appStartExe   string
)

// InitAppStartClient 由 main.go 在启动时调用，读取 appstart 下发的 IPC 环境变量。
// 未通过 appstart 启动（如 go run . 开发模式）时全部为空，相关控制为 no-op。
func InitAppStartClient() {
	appStartAddr = strings.TrimSpace(os.Getenv(appstart.EnvControlAddr))
	appStartToken = strings.TrimSpace(os.Getenv(appstart.EnvToken))
	appStartExe = strings.TrimSpace(os.Getenv(appstart.EnvExePath))
}

// IsManagedByAppStart 当前业务进程是否由 appstart 启动器托管
func IsManagedByAppStart() bool {
	return appStartAddr != "" && appStartToken != ""
}

// AppStartExePath 返回 appstart.exe 路径（开自启用），未由 appstart 启动时按同目录/上级目录推断
func AppStartExePath() string {
	if appStartExe != "" {
		return appStartExe
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	dir := filepath.Dir(exe)
	cand := filepath.Join(dir, appstart.AppStartExe)
	if _, err := os.Stat(cand); err == nil {
		return cand
	}
	// 新版布局业务进程位于 <root>/current/appQuasar.exe，appstart.exe 在上级 <root>
	if filepath.Base(dir) == appstart.CurrentDirName {
		return filepath.Join(filepath.Dir(dir), appstart.AppStartExe)
	}
	return cand
}

// notifyAppStart 向 appstart 回环控制服务发送指令（fire-and-forget，失败只记日志）
func notifyAppStart(path string, payload io.Reader, contentType string) error {
	if appStartAddr == "" || appStartToken == "" {
		return nil
	}
	client := &http.Client{Timeout: 8 * time.Second}
	url := "http://" + appStartAddr + path
	req, err := http.NewRequest(http.MethodPost, url, payload)
	if err != nil {
		return err
	}
	req.Header.Set(appstart.HeaderToken, appStartToken)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("appstart 返回 %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

// NotifyAppStartClose 业务进程主动关闭时通知 appstart 一起退出
func NotifyAppStartClose() {
	if err := notifyAppStart(appstart.PathNotifyClose, nil, ""); err != nil {
		utils.ErrorFormat("通知 appstart 关闭失败: %v", err)
	}
}

// NotifyAppStartRestart 业务进程重启时通知 appstart 拉起新的业务进程
func NotifyAppStartRestart() {
	if err := notifyAppStart(appstart.PathNotifyRestart, nil, ""); err != nil {
		utils.ErrorFormat("通知 appstart 重启失败: %v", err)
	}
}

// ForwardUpgrade 将升级包转发给 appstart，由 appstart 完成二进制替换与重启
func ForwardUpgrade(target string, file io.Reader, fileName string) error {
	if appStartAddr == "" || appStartToken == "" {
		return fmt.Errorf("当前不是由 appstart 启动器运行，无法执行升级")
	}
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	if err := writer.WriteField("target", target); err != nil {
		return err
	}
	part, err := writer.CreateFormFile("file", fileName)
	if err != nil {
		return err
	}
	if _, err := io.Copy(part, file); err != nil {
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}
	return notifyAppStart(appstart.PathUpgrade, &buf, writer.FormDataContentType())
}

// ForwardRestore 通知 appstart 用 last 备份恢复整套 current 并重启业务进程
func ForwardRestore() error {
	if appStartAddr == "" || appStartToken == "" {
		return fmt.Errorf("当前不是由 appstart 启动器运行，无法由启动器恢复")
	}
	return notifyAppStart(appstart.PathRestore, nil, "")
}

// AppStartStatus 查询 appstart 状态（诊断用）
func AppStartStatus() (map[string]any, error) {
	if appStartAddr == "" || appStartToken == "" {
		return nil, fmt.Errorf("未连接 appstart 启动器")
	}
	client := &http.Client{Timeout: 5 * time.Second}
	req, err := http.NewRequest(http.MethodGet, "http://"+appStartAddr+appstart.PathStatus, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set(appstart.HeaderToken, appStartToken)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var result map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, err
	}
	return result, nil
}
