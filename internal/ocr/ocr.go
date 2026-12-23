// Package ocr 提供离线截图文字识别：借助 Windows 10/11 自带的 Windows.Media.Ocr 引擎识别图片中的文字。
// 识别在本机完成，不访问网络；Windows 以外的系统调用会返回明确的“不支持”错误。
package ocr

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
)

const (
	// DefaultTimeout 是单次 OCR 或语言探测的默认超时时间。
	DefaultTimeout = 30 * time.Second
	// MaxInputBytes 是允许传入的最大图片字节数（20 MiB）。
	MaxInputBytes = 20 << 20
	// MaxImageDimension 是 Windows OCR 引擎允许的最大边长（像素）；更大的图片会被等比缩小。
	MaxImageDimension = 10000
)

var (
	// ErrEmptyInput 表示图片字节为空。
	ErrEmptyInput = errors.New("图片内容为空")
	// ErrTooLarge 表示图片超过 20 MiB 上限。
	ErrTooLarge = errors.New("图片超过 20 MiB 上限")
	// ErrUnsupportedImage 表示图片不是受支持的格式或无法解码。
	ErrUnsupportedImage = errors.New("不支持的图片格式")
	// ErrImageRead 表示临时截图文件无法打开或读取（权限、安全软件或文件占用），并非图片损坏。
	ErrImageRead = errors.New("无法读取截图文件")
	// ErrOCRUnavailable 表示当前系统无法加载 Windows OCR 组件。
	ErrOCRUnavailable = errors.New("Windows OCR 不可用")
	// ErrNoOCRLanguage 表示系统没有安装任何 OCR 识别语言，或无法创建识别引擎。
	ErrNoOCRLanguage = errors.New("未安装 OCR 语言包")
	// ErrLanguageNotInstalled 表示调用方指定的 OCR 语言在本机不可用。
	ErrLanguageNotInstalled = errors.New("指定的 OCR 语言未安装")
	// ErrTimeout 表示识别在超时时间内未完成。
	ErrTimeout = errors.New("OCR 识别超时")
)

// Result 是一次 OCR 识别的结果。
type Result struct {
	Text     string `json:"text"`
	Language string `json:"language"`
	Warning  string `json:"warning"`
}

// Service 是 OCR 识别服务。零值不可直接使用，请通过 New 创建。
// Timeout 为零或负数时使用 DefaultTimeout。
type Service struct {
	Timeout time.Duration

	// tempDir 是测试钩子：指定每次调用创建临时目录的父目录，为空时使用系统临时目录。
	tempDir string
}

// New 创建一个使用默认 30 秒超时的 OCR 服务。
func New() *Service {
	return &Service{Timeout: DefaultTimeout}
}

func (s *Service) timeout() time.Duration {
	if s != nil && s.Timeout > 0 {
		return s.Timeout
	}
	return DefaultTimeout
}

func (s *Service) scratchBase() string {
	if s != nil {
		return s.tempDir
	}
	return ""
}

// psLine 是 PowerShell 助手返回的一行 OCR 结果。
type psLine struct {
	Text  string   `json:"text"`
	Words []string `json:"words"`
	// Windows OCR 不输出空行; Top/Bottom 是这一行词框的纵向范围, 用来区分
	// "截图宽度折断的换行"和"真正另起一段的段间距"。旧版脚本缺这两个字段时为 0。
	Top    float64 `json:"top"`
	Bottom float64 `json:"bottom"`
}

// psResult 是 PowerShell 助手输出的 JSON 结构。
type psResult struct {
	OK                bool     `json:"ok"`
	Code              string   `json:"code"`
	Error             string   `json:"error"`
	Language          string   `json:"language"`
	LanguageName      string   `json:"languageName"`
	RequestedLanguage string   `json:"requestedLanguage"`
	Languages         []string `json:"languages"`
	SrcWidth          int      `json:"srcWidth"`
	SrcHeight         int      `json:"srcHeight"`
	DstWidth          int      `json:"dstWidth"`
	DstHeight         int      `json:"dstHeight"`
	MaxDimension      int      `json:"maxDimension"`
	Scaled            bool     `json:"scaled"`
	Lines             []psLine `json:"lines"`
}

// validateImage 校验图片字节与格式，返回写入临时文件时使用的扩展名。
func validateImage(image []byte) (string, error) {
	n := len(image)
	if n == 0 {
		return "", fmt.Errorf("%w，请重新截图或选择图片", ErrEmptyInput)
	}
	if n > MaxInputBytes {
		return "", fmt.Errorf("%w（当前 %.2f MiB），请压缩或裁剪后重试", ErrTooLarge, float64(n)/(1<<20))
	}
	switch {
	case bytes.HasPrefix(image, []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}):
		return ".png", nil
	case bytes.HasPrefix(image, []byte{0xFF, 0xD8, 0xFF}):
		return ".jpg", nil
	case bytes.HasPrefix(image, []byte("GIF87a")), bytes.HasPrefix(image, []byte("GIF89a")):
		return ".gif", nil
	case bytes.HasPrefix(image, []byte("BM")):
		return ".bmp", nil
	case bytes.HasPrefix(image, []byte{'I', 'I', 0x2A, 0x00}), bytes.HasPrefix(image, []byte{'M', 'M', 0x00, 0x2A}):
		return ".tif", nil
	default:
		return "", fmt.Errorf("%w，仅支持 PNG、JPEG、BMP、GIF、TIFF 图片", ErrUnsupportedImage)
	}
}

// cleanLine 把 OCR 行文本整理成自然排版：去掉引擎在汉字之间、汉字与全角标点之间插入的多余空格，
// 保留英文单词之间、汉字与英文数字之间的正常空格。
func cleanLine(s string) string {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return ""
	}
	var b strings.Builder
	var prev rune
	first := true
	for _, f := range fields {
		rs := []rune(f)
		if len(rs) == 0 {
			continue
		}
		if !first && !dropSpaceBetween(prev, rs[0]) {
			b.WriteByte(' ')
		}
		for _, r := range rs {
			b.WriteRune(r)
		}
		prev = rs[len(rs)-1]
		first = false
	}
	return b.String()
}

func dropSpaceBetween(prev, next rune) bool {
	if isFullwidthPunct(next) || isASCIIClosingPunct(next) {
		return true
	}
	if isFullwidthPunct(prev) {
		// 中文全角标点后接英文不保留 OCR 插进的空格(如"第一行，Hello");
		// 全角百分号是数值单位, "100％ offline" 仍按原文保留一个空格。
		if prev == '％' {
			return !isASCIIAlnum(next)
		}
		return true
	}
	// 左括号后的 OCR 伪空格: "( English )" -> "(English)"。
	if strings.ContainsRune("([{", prev) {
		return true
	}
	// 被拆开的小数点: "3 . 14" -> "3.14"。
	if prev == '.' && next >= '0' && next <= '9' {
		return true
	}
	if isHan(prev) || isHan(next) {
		if isHan(prev) && isHan(next) {
			return true
		}
		other := prev
		if isHan(prev) {
			other = next
		}
		if isASCIIAlnum(other) {
			return false
		}
		return true
	}
	return false
}

func isHan(r rune) bool {
	return unicode.Is(unicode.Han, r)
}

func isASCIIAlnum(r rune) bool {
	return (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

func isASCIIClosingPunct(r rune) bool {
	return strings.ContainsRune(",.;:!?%)]}", r)
}

func isFullwidthPunct(r rune) bool {
	switch {
	case r >= 0x3000 && r <= 0x303F:
		return true
	case r >= 0xFF01 && r <= 0xFF0F:
		return true
	case r >= 0xFF1A && r <= 0xFF20:
		return true
	case r >= 0xFF3B && r <= 0xFF40:
		return true
	case r >= 0xFF5B && r <= 0xFF65:
		return true
	case r == 0x2014 || r == 0x2018 || r == 0x2019 || r == 0x201C || r == 0x201D || r == 0x2026 || r == 0x00B7:
		return true
	default:
		return false
	}
}

func isSimplifiedChinese(tag string) bool {
	t := strings.ToLower(strings.TrimSpace(tag))
	return t == "zh-hans" || strings.HasPrefix(t, "zh-hans-") || t == "zh-cn" || strings.HasPrefix(t, "zh-cn-") || t == "zh-chs" || strings.HasPrefix(t, "zh-chs-")
}

// sortLanguages 去重并按简中优先排序：简体中文第一，其他中文其次，其余语言保持系统返回顺序。
func sortLanguages(tags []string) []string {
	seen := make(map[string]struct{}, len(tags))
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		key := strings.ToLower(t)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, t)
	}
	rank := func(t string) int {
		lower := strings.ToLower(t)
		if isSimplifiedChinese(lower) {
			return 0
		}
		if lower == "zh" || strings.HasPrefix(lower, "zh-") {
			return 1
		}
		return 2
	}
	sort.SliceStable(out, func(i, j int) bool {
		return rank(out[i]) < rank(out[j])
	})
	return out
}

// buildResult 把助手输出转换为对调用方稳定的 Result；explicit 表示调用方明确指定了识别语言。
func buildResult(res *psResult, explicit bool) (Result, error) {
	if res == nil {
		return Result{}, errors.New("OCR 引擎没有返回结果")
	}
	if !res.OK {
		return Result{}, failureError(res)
	}
	type measuredLine struct {
		text        string
		top, bottom float64
	}
	rawLines := make([]measuredLine, 0, len(res.Lines))
	heights := make([]float64, 0, len(res.Lines))
	for _, l := range res.Lines {
		if cleaned := cleanLine(l.Text); cleaned != "" {
			rawLines = append(rawLines, measuredLine{text: cleaned, top: l.Top, bottom: l.Bottom})
			if l.Top >= 0 && l.Bottom > l.Top {
				heights = append(heights, l.Bottom-l.Top)
			}
		}
	}
	// 段落判据: 相邻两行的纵向间隙超过整图行高中位数的 0.8 倍, 就认为另起
	// 一段并在结果里补一个空行; 同一段内被宽度折断的行间距通常只有 0.2~0.5
	// 倍行高。Windows OCR 从不产出空行, 只看文本永远分不出段落。
	medianHeight := 0.0
	if len(heights) > 0 {
		sort.Float64s(heights)
		medianHeight = heights[len(heights)/2]
	}
	lines := make([]string, 0, len(rawLines))
	for i, l := range rawLines {
		if i > 0 && medianHeight > 0 {
			prev := rawLines[i-1]
			if prev.top >= 0 && l.top >= 0 && prev.bottom > prev.top && l.bottom > l.top &&
				l.top-prev.bottom > medianHeight*0.8 {
				lines = append(lines, "")
			}
		}
		lines = append(lines, l.text)
	}
	r := Result{Text: strings.Join(lines, "\n"), Language: res.Language}
	var warnings []string
	if res.Scaled || (res.SrcWidth > 0 && res.DstWidth > 0 && res.DstWidth < res.SrcWidth) || (res.SrcHeight > 0 && res.DstHeight > 0 && res.DstHeight < res.SrcHeight) {
		limit := res.MaxDimension
		if limit <= 0 {
			limit = MaxImageDimension
		}
		warnings = append(warnings, fmt.Sprintf("原图尺寸 %d×%d 超过 Windows OCR 最大边长 %d 像素，已等比缩放至 %d×%d 后识别，小字或密集文字可能识别不准，建议截取更小的区域。", res.SrcWidth, res.SrcHeight, limit, res.DstWidth, res.DstHeight))
	}
	if !explicit && res.Language != "" && !isSimplifiedChinese(res.Language) {
		name := res.LanguageName
		if name == "" {
			name = res.Language
		}
		warnings = append(warnings, fmt.Sprintf("未安装简体中文 OCR 语言包，当前改用 %s（%s）识别，中文识别效果可能较差；可在 Windows 设置中为简体中文安装「光学字符识别」可选功能后重试。", res.Language, name))
	}
	if len(lines) == 0 {
		warnings = append(warnings, "未识别到文字，请截取更清晰、文字更大的区域后重试。")
	}
	r.Warning = strings.Join(warnings, " ")
	return r, nil
}

func failureError(res *psResult) error {
	if res == nil {
		return errors.New("OCR 引擎没有返回结果")
	}
	available := sortLanguages(res.Languages)
	availText := "无"
	if len(available) > 0 {
		availText = strings.Join(available, "、")
	}
	switch res.Code {
	case "language_not_installed":
		return fmt.Errorf("%w：指定的 OCR 语言“%s”在本机不可用；本机可用语言：%s。请从可用语言中选择，或在 Windows 设置中为该语言安装「光学字符识别」可选功能。", ErrLanguageNotInstalled, res.RequestedLanguage, availText)
	case "no_language":
		if len(available) > 0 {
			return fmt.Errorf("%w：已检测到语言（%s），但当前系统无法创建 OCR 识别引擎。请检查 Windows 语言设置后重试。", ErrNoOCRLanguage, availText)
		}
		return fmt.Errorf("%w：当前 Windows 没有可用的 OCR 识别语言。请打开「设置 → 时间和语言 → 语言和区域」，在简体中文语言选项中安装「光学字符识别」可选功能，然后重新打开本程序。", ErrNoOCRLanguage)
	case "ocr_unavailable":
		return fmt.Errorf("%w：无法加载 Windows.Media.Ocr 组件（可能不是 Windows 10/11 或系统组件缺失）。请在「设置 → 时间和语言 → 语言和区域」中为简体中文安装「光学字符识别」可选功能。", ErrOCRUnavailable)
	case "bad_request":
		return fmt.Errorf("OCR 请求参数无效：%s", res.Error)
	case "invalid_image":
		detail := strings.TrimSpace(res.Error)
		if detail != "" {
			return fmt.Errorf("%w：图片无法解码，文件可能已损坏或不是受支持的图片（%s）", ErrUnsupportedImage, detail)
		}
		return fmt.Errorf("%w：图片无法解码，文件可能已损坏或不是受支持的图片", ErrUnsupportedImage)
	case "io_error":
		detail := strings.TrimSpace(res.Error)
		if detail != "" {
			return fmt.Errorf("%w：临时截图无法打开，可能被安全软件拦截或临时目录权限不足，请重试（%s）", ErrImageRead, detail)
		}
		return fmt.Errorf("%w：临时截图无法打开，可能被安全软件拦截或临时目录权限不足，请重试", ErrImageRead)
	default:
		detail := strings.TrimSpace(res.Error)
		if detail == "" {
			detail = "OCR 引擎返回了未说明的错误"
		}
		return fmt.Errorf("OCR 识别失败（%s）：%s", res.Code, detail)
	}
}
