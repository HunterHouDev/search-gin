package service

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"search-gin/internal/model"
	"search-gin/internal/sse"
	"search-gin/pkg/appstart"
	"search-gin/pkg/utils"
	"strings"
	"time"
)

// TransferFormatter 视频转码格式化
func TransferFormatter(task model.TransferTaskModel) utils.Result {
	switch task.VCode {
	case "h264":
		return transferWithEncoder(task, getH264Encoder(), "23")
	case "h265":
		return transferWithEncoder(task, getH265Encoder(), "28")
	default:
		return transferFormatWithCopy(task)
	}
}

// transferWithEncoder 通用转码函数（合并原来的 TransferFormatter264/265）
func transferWithEncoder(task model.TransferTaskModel, encoder, crf string) utils.Result {
	return transferWithEncoderRetry(task, encoder, crf, true)
}

// transferWithEncoderRetry transferWithEncoder 内部实现，allowFallback 控制是否允许硬件→软件回退
func transferWithEncoderRetry(task model.TransferTaskModel, encoder, crf string, allowFallback bool) utils.Result {
	from := task.Path
	suffix := utils.GetSuffix(task.Path)

	if suffix == task.To {
		if suffix == "mp4" {
			task.To = "mov"
		} else {
			task.To = "mp4"
		}
	}

	dest := replaceSuffix(task.Path, suffix, task.To)
	decodeParams := getHwDecodeParams()
	qualityParam := getHwQualityParam()

	args := make([]string, 0, 10)
	args = append(args, "-y")
	if decodeParams != "" {
		args = append(args, strings.Fields(decodeParams)...)
	}
	args = append(args, "-i", from, "-c:v", encoder, qualityParam, crf, dest)

	res := ffmpegExec(args, task.ID)

	// 硬件加速失败 → 自动回退到软件编码（首次失败时触发）
	if !res.IsSuccess() && allowFallback && isHardwareEncoder(encoder) {
		logPath := TaskLogPath(task.ID)
		if logData, err := os.ReadFile(logPath); err == nil && isHwAccelFailure(string(logData)) {
			utils.InfoFormat("硬件加速编码失败，回退到软件编码: encoder=%s, path=%s", encoder, task.Path)
			ForceHwAccelDetect() // 下次转码重新检测（可能硬件已恢复）

			softEncoder := "libx264"
			softCrf := crf
			if strings.Contains(encoder, "hevc") || strings.Contains(encoder, "h265") {
				softEncoder = "libx265"
			}
			// 清除失败的任务日志，避免与回退日志混淆
			os.Remove(TaskLogPath(task.ID))
			return transferWithEncoderRetry(task, softEncoder, softCrf, false)
		}
	}

	if res.IsSuccess() {
		cleanupSourceIfNeeded(task.Path)
	}

	return res
}

func replaceSuffix(path, oldSuffix, newSuffix string) string {
	// 只替换文件名的最后一个后缀（扩展名），不替换路径中间的重名字符串
	if extLen := len(oldSuffix); extLen > 0 && len(path) > extLen && path[len(path)-extLen-1] == '.' {
		return path[:len(path)-extLen-1] + "." + newSuffix
	}
	return path + "." + newSuffix
}
func cleanupSourceIfNeeded(path string) {
	if GetOSSetting().CutThenDelete {
		if err := os.Remove(path); err != nil {
			utils.InfoFormat("删除源文件失败: %s, 错误: %v", path, err)
		}
	}
}

// transferFormatWithCopy 以 copy 方式转码（不重新编码）
func transferFormatWithCopy(task model.TransferTaskModel) utils.Result {
	from := task.Path
	suffix := utils.GetSuffix(task.Path)

	if suffix == task.To {
		if suffix == "mp4" {
			task.To = "mov"
		} else {
			task.To = "mp4"
		}
	}

	dest := replaceSuffix(task.Path, suffix, task.To)
	args := []string{"-y", "-i", from, "-c", "copy", dest}
	res := ffmpegExec(args, task.ID)

	if res.IsSuccess() {
		cleanupSourceIfNeeded(task.Path)
	}

	return res
}

// MergeFiles 合并文件
func MergeFiles(task model.TransferTaskModel) utils.Result {
	args := []string{"-f", "concat", "-safe", "0", "-i", task.ConcatFile, "-c", "copy", task.Dest}
	res := ffmpegExec(args, task.ID)

	// 清理临时合并列表文件
	if task.ConcatFile != "" && utils.ExistsFiles(task.ConcatFile) {
		if err := os.Remove(task.ConcatFile); err != nil {
			utils.InfoFormat("删除合并临时文件失败: %s, 错误: %v", task.ConcatFile, err)
		}
	}

	if res.IsSuccess() && task.DeleteSource {
		cleanupSourceIfNeeded(task.Path)
	}

	return res
}

// CutFormatter 视频剪辑格式化
func CutFormatter(task model.TransferTaskModel) utils.Result {
	from := task.Path
	suffix := utils.GetSuffix(task.Path)

	toSuffix := task.To
	if toSuffix == "" {
		// 兜底：未指定 To 时按原逻辑
		toSuffix = "mkv"
		if suffix == "mkv" {
			toSuffix = "mp4"
		}
	}

	dest := replaceSuffix(task.Path, suffix, toSuffix)
	args := []string{"-i", from, "-ss", task.Start, "-to", task.End, "-c", "copy", dest}
	res := ffmpegExec(args, task.ID)

	if res.IsSuccess() && GetOSSetting().CutThenDelete {
		cleanupSourceIfNeeded(task.Path)
	}

	return res
}

// CutImage 视频截图
func CutImage(path string, typeImage string, start string) utils.Result {
	res := utils.NewSuccess()

	isSnapshot := false
	if !strings.EqualFold(typeImage, "Png") && !strings.EqualFold(typeImage, "Jpg") {
		isSnapshot = true
		typeImage = "Jpg"
	}

	dest := strings.TrimSuffix(path, filepath.Ext(path))
	if isSnapshot {
		dest += time.Now().Format("-20060102150405")
	}
	dest += "." + strings.ToLower(typeImage)

	args := []string{"-y", "-ss", start}

	decodeParams := getHwDecodeParams()
	if decodeParams != "" {
		args = append(args, strings.Fields(decodeParams)...)
	}

	args = append(args, "-i", path,
		"-f", "image2",
		"-vframes", "1",
		"-an",
		"-vcodec", "mjpeg",
		dest,
	)

	ffmpegPath := ffmpegBinPath()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpegPath, args...)
	if runtime.GOOS == "windows" {
		utils.FixOnWin(cmd)
	}

	out, cmdErr := cmd.CombinedOutput()
	if cmdErr != nil {
		utils.InfoFormat("视频截图失败，输出: %v, 错误: %v", string(out), cmdErr)
		return utils.NewFailByMsg("截图转换失败")
	}

	res.Data = utils.ImageToString(dest)
	return res
}

// ffmpegBinPath 获取 ffmpeg 二进制路径：优先版本目录 current/ffmpeg，兼容旧版根目录与 PATH
func ffmpegBinPath() string {
	name := "ffmpeg"
	if runtime.GOOS == "windows" {
		name = "ffmpeg.exe"
	}
	return toolBinPath(name)
}

// FfplayBinPath 获取 ffplay 二进制路径：优先版本目录 current/ffplay，兼容旧版根目录与 PATH
func FfplayBinPath() string {
	name := "ffplay"
	if runtime.GOOS == "windows" {
		name = "ffplay.exe"
	}
	return toolBinPath(name)
}

func toolBinPath(name string) string {
	if workDir := GetWorkDir(); workDir != "" {
		for _, cand := range []string{
			appstart.FileName(workDir, name),
			filepath.Join(workDir, name),
		} {
			if utils.ExistsFiles(cand) {
				return cand
			}
		}
	}
	return name
}

// isHardwareEncoder 判断编码器是否为硬件加速编码器
func isHardwareEncoder(encoder string) bool {
	return encoder != "libx264" && encoder != "libx265"
}

// isHwAccelFailure 检查 ffmpeg 错误输出中是否包含硬件设备相关失败信息
func isHwAccelFailure(log string) bool {
	keywords := []string{
		"Cannot load",
		"Could not dynamically load",
		"No device available",
		"Hardware device setup failed",
		"Device creation failed",
		"nvcuda.dll",
		"amfrt64.dll",
		"libmfxhw64",
	}
	for _, kw := range keywords {
		if strings.Contains(log, kw) {
			return true
		}
	}
	return false
}

// updateTaskStatus 集中管理任务状态变更；终态（完成/失败/取消）统一记录任务日志
func updateTaskStatus(key string, status string) {
	TransferTaskMutex.Lock()
	defer TransferTaskMutex.Unlock()
	t, ok := TransferTask[key]
	if !ok {
		return
	}
	t.Status = status
	t.FinishTime = time.Now()
	TransferTask[key] = t
	wakeTaskScheduler()

	// 终态统一记录日志（内存 + 磁盘），失败/取消时带上任务回写的错误信息
	switch status {
	case model.StatusCompleted:
		LogTaskEvent("完成", t, t.Log)
	case model.StatusFailed:
		LogTaskEvent("失败", t, t.Log)
	case model.StatusCancelled:
		LogTaskEvent("取消", t, t.Log)
	}
}

// taskLogDir 日志文件目录
func taskLogDir() string {
	return filepath.Join(GetWorkDir(), "task_logs")
}

func ensureTaskLogDir() error {
	return os.MkdirAll(taskLogDir(), 0755)
}

// TaskLogPath 返回任务日志文件路径
func TaskLogPath(taskKey string) string {
	return filepath.Join(taskLogDir(), taskKey+".log")
}

// ffmpegRunStream 流式执行 ffmpeg：写日志文件 + 轻量 SSE 通知（不含日志内容）
func ffmpegRunStream(ctx context.Context, args []string, taskKey string) error {
	ffmpegPath := ffmpegBinPath()
	cmd := exec.CommandContext(ctx, ffmpegPath, args...)
	if runtime.GOOS == "windows" {
		utils.FixOnWin(cmd)
	}

	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}

	if err := cmd.Start(); err != nil {
		return err
	}

	// 打开日志文件（追加模式）
	if err := ensureTaskLogDir(); err != nil {
		return fmt.Errorf("创建日志目录失败 (%s): %w", taskLogDir(), err)
	}
	logPath := TaskLogPath(taskKey)
	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		return fmt.Errorf("创建日志文件失败 (%s): %w", logPath, err)
	}
	defer f.Close()

	writer := bufio.NewWriter(f)
	lineCount := 0
	scanner := bufio.NewScanner(stderr)
	scanner.Buffer(make([]byte, 64*1024), 256*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if _, err := writer.WriteString(line); err != nil {
			return fmt.Errorf("写入日志行失败: %w", err)
		}
		if _, err := writer.WriteString("\n"); err != nil {
			return fmt.Errorf("写入日志换行失败: %w", err)
		}
		lineCount++

		// 每 10 行通知一次前端（防洪）
		if lineCount%2 == 1 {
			writer.Flush()
			sse.BroadcastEvent(model.SSETaskLog, map[string]interface{}{
				"taskKey": taskKey,
				"lines":   lineCount,
			})
		}
	}
	if err := scanner.Err(); err != nil {
		utils.ErrorFormat("读取 stderr 失败: %v", err)
	}
	writer.Flush()

	// 最终通知
	sse.BroadcastEvent(model.SSETaskLog, map[string]interface{}{
		"taskKey": taskKey,
		"lines":   lineCount,
	})

	waitErr := cmd.Wait()
	if waitErr != nil {
		return waitErr
	}
	return nil
}

// ffmpegExec 编排层：管理任务生命周期 + 执行 ffmpeg + 回写结果
func ffmpegExec(args []string, taskKey string) utils.Result {
	TransferTaskMutex.Lock()
	task, exists := TransferTask[taskKey]
	if !exists {
		TransferTaskMutex.Unlock()
		return utils.NewFailByMsg("任务不存在")
	}
	task.Status = model.StatusExecuting
	task.Command = ffmpegBinPath() + " " + strings.Join(args, " ")
	TransferTask[taskKey] = task
	TransferTaskMutex.Unlock()

	// 清空旧日志文件（如果存在）
	os.Remove(TaskLogPath(taskKey))

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	cmdErr := ffmpegRunStream(ctx, args, taskKey)

	if cmdErr != nil {
		updateTaskStatus(taskKey, model.StatusFailed)
		utils.InfoFormat("命令执行失败: %v, 参数: %v", cmdErr, args)

		// 捕获错误日志到任务内存
		if logData, err := os.ReadFile(TaskLogPath(taskKey)); err == nil {
			// 截取末尾用于展示，按 UTF-8 字符边界回退，避免日志中的中文路径被切断产生乱码
			content := utils.TailBytes(string(logData), 2000)
			TransferTaskMutex.Lock()
			if t, ok := TransferTask[taskKey]; ok {
				t.Log = content
				TransferTask[taskKey] = t
			}
			TransferTaskMutex.Unlock()
		}
		return utils.NewFailByMsg("转换失败")
	}

	updateTaskStatus(taskKey, model.StatusCompleted)
	return utils.NewSuccessByMsg("转换成功")
}
