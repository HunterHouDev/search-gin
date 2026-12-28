// appstart.exe 启动器：拉起 appQuasar.exe 业务进程，承担看门狗、关闭/重启协同与二进制升级。
// 通过本机回环 HTTP + 随机令牌与业务进程通信，令牌经环境变量下发，防止本机伪造控制请求。
package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"search-gin/pkg/appstart"
)

const (
	controlTimeout = 5 * time.Second
	stopGrace      = 3 * time.Second
	maxUpgradeSize = 700 << 20 // 700MB，业务二进制含前端/ffmpeg 嵌入资源
	checkInterval  = 2 * time.Second
)

// controlMsg 控制通道消息
type controlMsg struct {
	kind   string // close / restart / upgrade
	target string
	staged string // 升级暂存文件路径
	ack    chan error
}

// supervisor 管理业务进程生命周期与升级状态
type supervisor struct {
	dir        string
	selfExe    string
	token      string
	addr       string
	controlCh  chan controlMsg
	child      *exec.Cmd
	childExit  chan error
	exiting    bool
	restartReq bool
	// 连续意外退出计数（看门狗退避用，仅在主循环内读写）
	crashCount int
}

func main() {
	// 自升级辅助进程模式：等待旧 appstart 退出后替换二进制并重新拉起
	if len(os.Args) > 1 && strings.HasPrefix(os.Args[1], appstart.UpgradeFlag) {
		oldPID := strings.TrimPrefix(os.Args[1], appstart.UpgradeFlag)
		runSelfUpgradeHelper(oldPID)
		return
	}

	if err := runSupervisor(); err != nil {
		fmt.Fprintf(os.Stderr, "appstart 启动失败: %v\n", err)
		os.Exit(1)
	}
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func appPath(dir, name string) string {
	return filepath.Join(dir, name)
}

func runSupervisor() error {
	selfExe, err := os.Executable()
	if err != nil {
		return err
	}
	selfExe, err = filepath.Abs(selfExe)
	if err != nil {
		return err
	}
	dir := filepath.Dir(selfExe)
	// 兼容旧版平铺目录：把 appQuasar.exe、前端 dist、ffmpeg 等迁移到 current/
	if err := appstart.MigrateLegacyLayout(dir); err != nil {
		logf("迁移旧版目录布局失败: %v", err)
	}
	go cleanupUpgradeArtifacts(dir)
	token, err := randomToken()
	if err != nil {
		return err
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()

	s := &supervisor{
		dir:       dir,
		selfExe:   selfExe,
		token:     token,
		addr:      ln.Addr().String(),
		controlCh: make(chan controlMsg, 8),
	}

	srv := &http.Server{
		Handler:           s.controlHandler(),
		ReadHeaderTimeout: controlTimeout,
	}
	go srv.Serve(ln)
	defer srv.Close()

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigChan)

	logf("appstart 启动: %s, 业务目录: %s, 控制端口: %s", selfExe, dir, s.addr)

	if err := s.launchChild(); err != nil {
		return err
	}

	// 主循环：所有进程状态迁移集中在此，避免并发读写 child/childExit
	for {
		select {
		case <-s.childExit:
			s.child = nil
			if s.exiting {
				return nil
			}
			if s.restartReq {
				s.restartReq = false
				s.relaunch()
				continue
			}
			// 意外退出：看门狗自动拉起，带退避防止崩溃风暴
			s.crashCount++
			delay := checkInterval * time.Duration(min(s.crashCount, 4))
			logf("业务进程意外退出，%v 后自动拉起", delay)
			time.Sleep(delay)
			s.relaunch()

		case msg := <-s.controlCh:
			switch msg.kind {
			case "close":
				logf("收到业务进程主动关闭通知，appstart 一起退出")
				s.exiting = true
				s.stopChild()
				msg.ack <- nil
				return nil

			case "restart":
				logf("收到业务进程重启通知，由 appstart 重新拉起")
				s.restartReq = true
				s.stopChild()
				s.restartReq = false
				s.relaunch()
				msg.ack <- nil

			case "upgrade":
				// 先应答业务进程，让它把升级结果返回给前端，再停进程替换
				msg.ack <- nil
				if msg.target == appstart.TargetAppQuasar {
					s.stopChild()
					if err := s.applyQuasarUpgrade(msg.staged); err != nil {
						logf("替换 %s 失败: %v", appstart.AppQuasarExe, err)
					}
					s.relaunch()
				} else {
					if err := s.spawnSelfUpgrade(msg.staged); err != nil {
						logf("启动自升级辅助进程失败: %v", err)
					} else {
						s.exiting = true
						s.stopChild()
						return nil
					}
				}

			case "restore":
				// 先应答业务进程，再停进程用 last 恢复整套 current 并重新拉起
				msg.ack <- nil
				s.stopChild()
				if err := appstart.RestoreLast(s.dir); err != nil {
					logf("恢复上一版本失败: %v", err)
				} else {
					logf("已恢复上一版本: %s", appstart.CurrentDir(s.dir))
				}
				s.relaunch()

			default:
				msg.ack <- fmt.Errorf("未知控制指令: %s", msg.kind)
			}

		case <-sigChan:
			logf("appstart 收到退出信号")
			s.exiting = true
			s.stopChild()
			return nil
		}
	}
}

// launchChild 启动业务进程并注入 IPC 环境变量
func (s *supervisor) launchChild() error {
	bin := appstart.QuasarPath(s.dir)
	if _, err := os.Stat(bin); err != nil {
		return fmt.Errorf("业务进程不存在: %s (%w)", bin, err)
	}
	cmd := exec.Command(bin)
	cmd.Dir = s.dir
	cmd.Env = append(os.Environ(),
		appstart.EnvControlAddr+"="+s.addr,
		appstart.EnvToken+"="+s.token,
		appstart.EnvExePath+"="+s.selfExe,
	)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	setHiddenWindow(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动 %s 失败: %w", bin, err)
	}
	s.child = cmd
	s.childExit = make(chan error, 1)
	go func(exit chan<- error, c *exec.Cmd) {
		exit <- c.Wait()
	}(s.childExit, cmd)
	logf("已拉起业务进程 PID=%d", cmd.Process.Pid)
	return nil
}

func (s *supervisor) relaunch() {
	if err := s.launchChild(); err != nil {
		logf("重新拉起业务进程失败: %v", err)
		time.Sleep(checkInterval)
		s.crashCount++
	} else {
		s.crashCount = 0
	}
}

// stopChild 停止业务进程。业务进程通常已在优雅关闭流程中，等待其自行退出，超时再强制结束。
func (s *supervisor) stopChild() {
	if s.child == nil || s.child.Process == nil {
		return
	}
	exit := s.childExit
	select {
	case <-exit:
	case <-time.After(stopGrace):
		_ = killProcessTree(s.child)
		select {
		case <-exit:
		case <-time.After(2 * time.Second):
		}
	}
	s.child = nil
}

func (s *supervisor) controlHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(appstart.PathNotifyClose, s.handleSimple("close"))
	mux.HandleFunc(appstart.PathNotifyRestart, s.handleSimple("restart"))
	mux.HandleFunc(appstart.PathRestore, s.handleRestore)
	mux.HandleFunc(appstart.PathStatus, s.handleStatus)
	mux.HandleFunc(appstart.PathUpgrade, s.handleUpgradeHTTP)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(appstart.HeaderToken) != s.token {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (s *supervisor) send(kind, target, staged string) error {
	ack := make(chan error, 1)
	select {
	case s.controlCh <- controlMsg{kind: kind, target: target, staged: staged, ack: ack}:
	case <-time.After(controlTimeout):
		return fmt.Errorf("控制通道忙")
	}
	select {
	case err := <-ack:
		return err
	case <-time.After(controlTimeout * 3):
		return fmt.Errorf("控制指令超时")
	}
}

func (s *supervisor) handleSimple(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if err := s.send(kind, "", ""); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, map[string]any{"ok": true})
	}
}

func (s *supervisor) handleRestore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !appstart.HasPreviousVersion(s.dir) {
		http.Error(w, "没有可恢复的上一版本", http.StatusBadRequest)
		return
	}
	if err := s.send("restore", "", ""); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "message": "正在恢复上一版本，系统即将重启生效"})
}

func (s *supervisor) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{
		"ok":       true,
		"childPid": childPID(s.child),
		"addr":     s.addr,
	})
}

func (s *supervisor) handleUpgradeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUpgradeSize)
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		http.Error(w, "解析升级包失败: "+err.Error(), http.StatusBadRequest)
		return
	}
	target := r.FormValue("target")
	if target != appstart.TargetAppQuasar && target != appstart.TargetAppStart {
		http.Error(w, "无效的升级目标", http.StatusBadRequest)
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "缺少升级文件: "+err.Error(), http.StatusBadRequest)
		return
	}
	defer file.Close()

	staged, err := s.stageUpgrade(target, file, header.Size)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.send("upgrade", target, staged); err != nil {
		os.Remove(staged)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "target": target, "message": "升级包已接收，正在重启生效"})
}

// stageUpgrade 校验 PE 头并写入暂存文件
func (s *supervisor) stageUpgrade(target string, src io.Reader, size int64) (string, error) {
	if size <= 0 || size > maxUpgradeSize {
		return "", fmt.Errorf("升级包大小异常: %d", size)
	}
	buf := make([]byte, 2)
	if _, err := io.ReadFull(src, buf); err != nil {
		return "", fmt.Errorf("读取升级包失败: %w", err)
	}
	if buf[0] != 'M' || buf[1] != 'Z' {
		return "", fmt.Errorf("升级包不是有效的 Windows 可执行文件")
	}
	name := fmt.Sprintf(".upgrade-%s-%d.tmp", target, time.Now().UnixNano())
	path := appPath(s.dir, name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := f.Write(buf); err != nil {
		os.Remove(path)
		return "", err
	}
	if _, err := io.Copy(f, src); err != nil {
		os.Remove(path)
		return "", err
	}
	if err := f.Sync(); err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}

func (s *supervisor) applyQuasarUpgrade(staged string) error {
	if staged == "" {
		return fmt.Errorf("缺少升级暂存文件")
	}
	// 替换前先把当前整套版本备份到 last
	if err := appstart.BackupCurrent(s.dir); err != nil {
		return fmt.Errorf("备份当前版本失败: %w", err)
	}
	target := appstart.QuasarPath(s.dir)
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return err
	}
	backup := target + ".old"
	_ = os.Remove(backup)
	if err := os.Rename(target, backup); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(staged, target); err != nil {
		_ = os.Rename(backup, target)
		return err
	}
	go func() {
		time.Sleep(2 * time.Second)
		_ = os.Remove(backup)
	}()
	logf("已替换 %s", target)
	return nil
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func childPID(c *exec.Cmd) int {
	if c != nil && c.Process != nil {
		return c.Process.Pid
	}
	return 0
}

func logf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	fmt.Printf("[appstart %s] %s\n", time.Now().Format("2006-01-02 15:04:05"), msg)
}
