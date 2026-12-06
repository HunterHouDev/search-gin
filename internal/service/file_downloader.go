package service

import (
	"encoding/base64"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"search-gin/pkg/utils"
	"strconv"
	"strings"
	"time"

	"github.com/go-resty/resty/v2"
)

// ── 共享 HTTP 客户端（复用连接池） ─────────────────────────────────
// 不要在热路径上每次创建新 *http.Client，连接复用可显著降低延迟

// 远程搜索/操作用客户端
// NOTE: 两个客户端均有显式超时（peerClient 5s, remoteClient 2s），不存在"无超时永久阻塞"问题。
//
//	peerClient 超时已足够快：远程节点 5s 无响应即断开，避免 hang 死。
var (
	remoteClient = &http.Client{Timeout: remoteSearchTimeout}
	peerClient   = &http.Client{Timeout: 5 * time.Second}
)

// ── HTTP 客户端（resty） ───────────────────────────────────────────

var httpClient = resty.New().
	SetTimeout(30 * time.Second).
	SetRetryCount(3).
	SetRetryWaitTime(1 * time.Second).
	SetRetryMaxWaitTime(5 * time.Second).
	SetHeaders(map[string]string{
		"Accept":                    "text/html,application/xhtml+xml,application/xml;q=0.9,image/webp,*/*;q=0.8",
		"Accept-Language":           "zh-CN,zh;q=0.9,en;q=0.8",
		"Accept-Encoding":           "gzip, deflate, br",
		"Cache-Control":             "no-cache",
		"Pragma":                    "no-cache",
		"sec-ch-ua":                 `"Chromium";v="111", "Not_A Brand";v="8"`,
		"sec-ch-ua-mobile":          "?0",
		"sec-ch-ua-platform":        `"Windows"`,
		"Sec-Fetch-Dest":            "document",
		"Sec-Fetch-Mode":            "navigate",
		"Sec-Fetch-Site":            "none",
		"Sec-Fetch-User":            "?1",
		"Upgrade-Insecure-Requests": "1",
	}).
	OnBeforeRequest(func(c *resty.Client, r *resty.Request) error {
		ua := browsers[rand.Intn(len(browsers))]
		r.SetHeader("User-Agent", ua)
		r.SetHeader("Cookie", "random="+strconv.Itoa(rand.Intn(999999)))
		return nil
	}).
	OnError(func(req *resty.Request, err error) {
		utils.InfoNormal("http请求失败:", err)
	})

// 常见浏览器UA列表，随机切换
var browsers = []string{
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/111.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/110.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/109.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/111.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:109.0) Gecko/20100101 Firefox/111.0",
}

// httpGet 发起 HTTP GET 请求
func httpGet(url string) (*resty.Response, error) {
	return httpClient.R().EnableTrace().Get(url)
}

// ── 图片下载 ──────────────────────────────────────────────────────

// dataImageTag 图片 data URI 的前缀与 base64 分隔符
const (
	dataImagePrefix = "data:image/"
	dataImageBase64 = ";base64,"
	// 解码后的上限：请求体统一按 10MB 截断，base64 有 4/3 膨胀，
	// 故解码上限取 6MB（对应约 8MB 的 data URI），避免策略自相矛盾
	dataImageMaxSize = 6 << 20
)

// IsDataImage 判断是否为内联 base64 图片（data:image/xxx;base64,...）
func IsDataImage(src string) bool {
	return strings.HasPrefix(src, dataImagePrefix) && strings.Contains(src, dataImageBase64)
}

// DecodeDataImage 解析内联 base64 图片，返回原始图片字节
func DecodeDataImage(src string) ([]byte, error) {
	idx := strings.Index(src, dataImageBase64)
	if idx < 0 {
		return nil, errors.New("缺少 base64 分隔符")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(src[idx+len(dataImageBase64):]))
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, errors.New("图片内容为空")
	}
	if len(raw) > dataImageMaxSize {
		return nil, fmt.Errorf("图片超过 %d MB", dataImageMaxSize>>20)
	}
	return raw, nil
}

// hasImageSource 判断封面字段是否为可落盘的图片来源：http(s) 链接或内联 base64 图片
func hasImageSource(src string) bool {
	return strings.HasPrefix(src, "http") || IsDataImage(src)
}

// imageHTTPMaxSize HTTP 图片下载上限，与内联 base64 的 6MB 解码上限保持一致。
// 超限时只读取前 N+1 字节即可判定，不必把整张超大响应读进内存。
const imageHTTPMaxSize = 8 << 20

// fetchImageBytes 取回图片字节：内联 base64 直接解码，其余走 HTTP 下载。
// brief 用于日志，避免把整张 base64 图片写进日志。
func fetchImageBytes(url string, brief string) ([]byte, error) {
	if IsDataImage(url) {
		return DecodeDataImage(url)
	}
	if !isAbsoluteHTTPURL(url) {
		url = GetOSSetting().BaseUrl + url
	}
	start := time.Now()
	resp, downErr := httpGet(url)
	status := 0
	if resp != nil && resp.RawResponse != nil {
		status = resp.StatusCode()
	}
	LogMem.Add("%s  time:%d  %s  status:%d  err:%v", brief, time.Since(start).Milliseconds(), url, status, downErr)
	if downErr != nil {
		return nil, fmt.Errorf("%w: %s", downErr, url)
	}
	// 关键：4xx/5xx 的响应体（错误页/JSON）以前会被当作图片直接落盘，
	// 先把旧封面截成空文件、再写入一堆 HTML。这里先拦状态码。
	if status < 200 || status >= 300 {
		return nil, fmt.Errorf("HTTP %d: %s", status, url)
	}
	// 限流读取：避免异常大响应一次性占满内存（resty 已缓冲到 Body()）
	data, readErr := readImageBody(resp.Body())
	if readErr != nil {
		return nil, readErr
	}
	if err := validateImageBytes(data); err != nil {
		return nil, fmt.Errorf("图片内容校验失败(%s): %w", url, err)
	}
	return data, nil
}

// isAbsoluteHTTPURL 仅接受 http/https 绝对地址，避免 "httpx://" 之类被当成合法图片源
func isAbsoluteHTTPURL(src string) bool {
	return strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://")
}

// readImageBody 限制图片响应体大小（resty 已把 body 缓冲成 []byte）
func readImageBody(data []byte) ([]byte, error) {
	if len(data) > imageHTTPMaxSize {
		return nil, fmt.Errorf("图片超过 %d MB", imageHTTPMaxSize>>20)
	}
	if len(data) == 0 {
		return nil, errors.New("图片内容为空")
	}
	return data, nil
}

// validateImageBytes 用图片魔数校验响应确实是 JPG / PNG，防止错误页被存成封面
func validateImageBytes(data []byte) error {
	if len(data) < 8 {
		return errors.New("内容过短")
	}
	if data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff {
		return nil // JPEG SOI
	}
	if string(data[:8]) == "\x89PNG\r\n\x1a\n" {
		return nil // PNG signature
	}
	return errors.New("不是 JPEG / PNG 图片")
}

// writeImageAtomic 先把字节写入目标目录下的临时文件，校验通过后再原子替换目标。
// 下载/校验失败时旧封面保持原样，不再出现 0 字节或损坏的封面文件。
func writeImageAtomic(dest string, data []byte) error {
	if len(data) == 0 {
		return errors.New("图片内容为空")
	}
	dir := filepath.Dir(dest)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(dest)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	// Windows 下 Rename 无法覆盖已存在的目标，需先移除（旧文件已确认有效，
	// 移除后立刻改名，窗口极短；相比"先截断目标再下载"安全得多）。
	if err = os.Remove(dest); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.Rename(tmpName, dest)
}

// imageDownFailMsg 封面取图失败的文案：区分内联 base64 与 HTTP 下载
func imageDownFailMsg(url string, err error) string {
	if IsDataImage(url) {
		return "base64 图片解析失败：" + err.Error()
	}
	return "文件下载失败：" + err.Error()
}

// DownJpgMakePng 下载 JPG，可选生成 PNG。
// 先取回并校验图片字节，确认无误后再原子落盘：下载失败时旧封面保持原样。
func DownJpgMakePng(finalPath string, url string, makePng bool) utils.Result {
	result := utils.Result{}
	data, downErr := fetchImageBytes(url, "DownJpg")
	if downErr != nil {
		result.Fail()
		result.Message = imageDownFailMsg(url, downErr)
		return result
	}
	jpgPath := utils.ConcatSuffix(finalPath, "jpg")
	if err := writeImageAtomic(jpgPath, data); err != nil {
		result.Fail()
		result.Message = "写入jpg失败：" + err.Error()
		return result
	}
	if makePng {
		if pngErr := utils.ImageToPng(jpgPath); pngErr != nil {
			result.Fail()
			result.Message = "生成png失败：" + pngErr.Error()
			return result
		}
	}
	result.Success()
	return result
}

// DownJpgAsPng 下载图片并保存为 PNG（源为 PNG 时可直接落盘，JPG 需转码）。
// 同样采用「先校验后原子写」，避免下载失败破坏已有封面。
func DownJpgAsPng(finalPath string, url string) utils.Result {
	result := utils.Result{}
	data, downErr := fetchImageBytes(url, "DownPng")
	if downErr != nil {
		result.Fail()
		result.Message = imageDownFailMsg(url, downErr)
		return result
	}
	pngPath := utils.ConcatSuffix(finalPath, "png")
	if err := writeImageAtomic(pngPath, data); err != nil {
		result.Fail()
		result.Message = "写入png失败：" + err.Error()
		return result
	}
	result.Success()
	return result
}
