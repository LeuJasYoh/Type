//go:build windows

package ocr

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
)

// ocr.ps1 通过 Windows PowerShell 5.1 调用系统自带的 Windows.Media.Ocr，不依赖第三方程序。
//
//go:embed ocr.ps1
var ocrScript string

const (
	powershellExe  = "powershell.exe"
	createNoWindow = 0x08000000
	maxCommandLen  = 32000
)

var (
	encodedOnce   sync.Once
	encodedResult string
)

// encodedScript 把脚本编码为 -EncodedCommand 需要的 UTF-16LE + Base64，避免中文与引号经过命令行转义。
func encodedScript() string {
	encodedOnce.Do(func() {
		units := utf16.Encode([]rune(ocrScript))
		raw := make([]byte, 0, len(units)*2)
		for _, u := range units {
			raw = append(raw, byte(u), byte(u>>8))
		}
		encodedResult = base64.StdEncoding.EncodeToString(raw)
	})
	return encodedResult
}

type psRequest struct {
	mode     string
	image    []byte
	ext      string
	language string
	timeout  time.Duration
	tempBase string
}

// Recognize 使用系统默认策略识别图片：优先简体中文，没有中文语言包时自动回退并在 Warning 中说明。
func (s *Service) Recognize(image []byte) (Result, error) {
	return s.RecognizeWithLanguage(image, "")
}

// RecognizeWithLanguage 使用指定语言标签识别图片；language 为空时等同于 Recognize 的自动选择逻辑。
// 指定的语言不在本机可用 OCR 语言中时返回包装 ErrLanguageNotInstalled 的错误。
func (s *Service) RecognizeWithLanguage(image []byte, language string) (Result, error) {
	ext, err := validateImage(image)
	if err != nil {
		return Result{}, err
	}
	lang := strings.TrimSpace(language)
	res, err := s.runPowerShell(psRequest{
		mode:     "recognize",
		image:    image,
		ext:      ext,
		language: lang,
		timeout:  s.timeout(),
		tempBase: s.scratchBase(),
	})
	if err != nil {
		return Result{}, err
	}
	return buildResult(res, lang != "")
}

// Languages 返回本机 Windows OCR 可用语言标签（如 zh-Hans-CN、en-US），简体中文排在前面。
// 系统未安装任何 OCR 语言时返回空切片和 nil 错误；无法加载 OCR 组件时返回包装 ErrOCRUnavailable 的错误。
func (s *Service) Languages() ([]string, error) {
	res, err := s.runPowerShell(psRequest{
		mode:     "languages",
		timeout:  s.timeout(),
		tempBase: s.scratchBase(),
	})
	if err != nil {
		return nil, err
	}
	if res == nil || !res.OK {
		if res != nil && res.Code == "no_language" {
			return []string{}, nil
		}
		return nil, failureError(res)
	}
	return sortLanguages(res.Languages), nil
}

// runPowerShell 启动无窗口 PowerShell 子进程完成一次 OCR 或语言探测，并在返回前清理临时目录。
func (s *Service) runPowerShell(req psRequest) (*psResult, error) {
	timeout := req.timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	mode := req.mode
	if mode == "" {
		mode = "recognize"
	}

	var tempDir, imagePath string
	if mode == "recognize" {
		base := req.tempBase
		if base == "" {
			base = os.TempDir()
		}
		dir, err := os.MkdirTemp(base, "type-ocr-*")
		if err != nil {
			return nil, fmt.Errorf("创建 OCR 临时目录失败：%w", err)
		}
		tempDir = dir
		defer func() {
			_ = os.RemoveAll(tempDir)
		}()
		ext := req.ext
		if ext == "" {
			ext = ".img"
		}
		imagePath = filepath.Join(dir, "input"+ext)
		if err := os.WriteFile(imagePath, req.image, 0o600); err != nil {
			return nil, fmt.Errorf("写入 OCR 临时图片失败：%w", err)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, powershellExe,
		"-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
		"-EncodedCommand", encodedScript())
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow}
	cmd.WaitDelay = 3 * time.Second
	cmd.Env = buildEnv(mode, imagePath, req.language)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	runErr := cmd.Run()

	if runErr != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return nil, fmt.Errorf("%w：识别超过 %s 未完成，请缩小截图区域或稍后重试", ErrTimeout, timeout)
		}
		if res, perr := parsePSOutput(stdout.Bytes()); perr == nil && (res.OK || res.Code != "") {
			return res, nil
		}
		if errors.Is(runErr, exec.ErrNotFound) {
			return nil, fmt.Errorf("%w：找不到 powershell.exe，无法启动 Windows OCR 引擎", ErrOCRUnavailable)
		}
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = runErr.Error()
		}
		return nil, fmt.Errorf("OCR 引擎进程异常退出：%s", truncateText(detail, 1500))
	}
	res, err := parsePSOutput(stdout.Bytes())
	if err != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = truncateText(strings.TrimSpace(stdout.String()), 500)
		}
		if detail == "" {
			detail = "标准输出为空"
		}
		return nil, fmt.Errorf("OCR 引擎返回了无法解析的结果：%s", detail)
	}
	return res, nil
}

// buildEnv 在继承父进程环境的基础上覆盖 TYPE_OCR_* 变量，避免旧值干扰本次调用。
func buildEnv(mode, imagePath, language string) []string {
	parent := os.Environ()
	env := make([]string, 0, len(parent)+3)
	for _, kv := range parent {
		name := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			name = kv[:i]
		}
		if strings.EqualFold(name, "TYPE_OCR_MODE") || strings.EqualFold(name, "TYPE_OCR_IMAGE") || strings.EqualFold(name, "TYPE_OCR_LANG") {
			continue
		}
		env = append(env, kv)
	}
	env = append(env, "TYPE_OCR_MODE="+mode, "TYPE_OCR_LANG="+language)
	if mode == "recognize" {
		env = append(env, "TYPE_OCR_IMAGE="+imagePath)
	}
	return env
}

// parsePSOutput 解析助手输出的 JSON；兼容 UTF-8 BOM 以及输出前后夹带其他文本的情况。
func parsePSOutput(out []byte) (*psResult, error) {
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(out, []byte{0xEF, 0xBB, 0xBF}))
	if len(trimmed) == 0 {
		return nil, errors.New("OCR 引擎没有输出")
	}
	var res psResult
	if err := json.Unmarshal(trimmed, &res); err == nil {
		return &res, nil
	}
	start := bytes.IndexByte(trimmed, '{')
	end := bytes.LastIndexByte(trimmed, '}')
	if start >= 0 && end > start {
		if err := json.Unmarshal(trimmed[start:end+1], &res); err == nil {
			return &res, nil
		}
	}
	return nil, errors.New("OCR 引擎输出不是有效的 JSON")
}

func truncateText(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}
