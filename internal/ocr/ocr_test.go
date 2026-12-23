package ocr

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestValidateImage(t *testing.T) {
	pngMagic := []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}

	t.Run("empty", func(t *testing.T) {
		if _, err := validateImage(nil); !errors.Is(err, ErrEmptyInput) {
			t.Fatalf("want ErrEmptyInput, got %v", err)
		}
		if _, err := validateImage([]byte{}); !errors.Is(err, ErrEmptyInput) {
			t.Fatalf("want ErrEmptyInput for empty slice, got %v", err)
		}
	})
	t.Run("too large", func(t *testing.T) {
		huge := make([]byte, MaxInputBytes+1)
		copy(huge, pngMagic)
		_, err := validateImage(huge)
		if !errors.Is(err, ErrTooLarge) {
			t.Fatalf("want ErrTooLarge, got %v", err)
		}
		if !strings.Contains(err.Error(), "20 MiB") {
			t.Fatalf("message should mention 20 MiB, got %q", err.Error())
		}
	})
	t.Run("boundary accepted", func(t *testing.T) {
		limit := make([]byte, MaxInputBytes)
		copy(limit, pngMagic)
		ext, err := validateImage(limit)
		if err != nil || ext != ".png" {
			t.Fatalf("want .png and nil error, got %q, %v", ext, err)
		}
	})
	t.Run("not an image", func(t *testing.T) {
		_, err := validateImage([]byte("hello, this is plain text"))
		if !errors.Is(err, ErrUnsupportedImage) {
			t.Fatalf("want ErrUnsupportedImage, got %v", err)
		}
		if !strings.Contains(err.Error(), "PNG") || !strings.Contains(err.Error(), "JPEG") {
			t.Fatalf("message should list supported formats, got %q", err.Error())
		}
	})
	t.Run("magic numbers", func(t *testing.T) {
		cases := []struct {
			name string
			data []byte
			want string
		}{
			{"png", pngMagic, ".png"},
			{"jpeg", []byte{0xFF, 0xD8, 0xFF, 0xE0}, ".jpg"},
			{"gif87", []byte("GIF87a...."), ".gif"},
			{"gif89", []byte("GIF89a...."), ".gif"},
			{"bmp", []byte("BM...."), ".bmp"},
			{"tiff-le", []byte{'I', 'I', 0x2A, 0x00, 0x01}, ".tif"},
			{"tiff-be", []byte{'M', 'M', 0x00, 0x2A, 0x01}, ".tif"},
		}
		for _, tc := range cases {
			ext, err := validateImage(tc.data)
			if err != nil || ext != tc.want {
				t.Fatalf("%s: want %q nil, got %q %v", tc.name, tc.want, ext, err)
			}
		}
	})
}

func TestCleanLine(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"chinese chars spaced", "你 好 ， 世 界 ！ 这 是 一 段 中 文 识 别 测 试 。", "你好，世界！这是一段中文识别测试。"},
		{"english with fullwidth percent", "He110, Type OCR! Keep it simple and 100 ％ offline.", "He110, Type OCR! Keep it simple and 100％ offline."},
		{"colon comma", "第 二 行 中 文 ： 截 图 放 入 后 自 动 识 别 ， 支 持 中 英 文 混 排 。", "第二行中文：截图放入后自动识别，支持中英文混排。"},
		{"digits and latin", "数 字 2026 ， 英 文 字 母 ABC, 标 点 符 号", "数字 2026，英文字母 ABC,标点符号"},
		{"english punctuation", "Hello , world !", "Hello, world!"},
		{"collapse spaces", "  Hello   world  ", "Hello world"},
		{"parentheses", "中文 (English) 测试", "中文(English)测试"},
		{"mixed spacing", "Type 支持的 100% 离线识别", "Type 支持的 100%离线识别"},
		{"fullwidth brackets", "（ 测 试 ）", "（测试）"},
		{"digits and unit", "成 绩 100 分 ！", "成绩 100 分！"},
		{"emoji", "你 好 😀 ！", "你好😀！"},
		{"blank", " \t　 ", ""},
		{"latin letters", "A B C", "A B C"},
		{"chinese comma + latin", "第一行，Hello world!", "第一行，Hello world!"},
		{"real ocr fullwidth comma + latin", "第 一 行 ， HeIIo world!", "第一行，HeIIo world!"},
		{"decimal split by ocr", "pi is 3 . 14 and e is 2 . 71", "pi is 3.14 and e is 2.71"},
		{"ascii open bracket spaced", "( English ) test", "(English) test"},
		{"english word then chinese", "Hello 你好", "Hello 你好"},
		{"opening bracket keep space", "test (ok)", "test (ok)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cleanLine(tc.in); got != tc.want {
				t.Fatalf("cleanLine(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestSortLanguages(t *testing.T) {
	got := sortLanguages([]string{"en-US", "zh-Hant-TW", "zh-Hans-CN", "ja-JP", "zh-cn", "ZH-HANS-CN", "  ", "", " en-GB "})
	want := []string{"zh-Hans-CN", "zh-cn", "zh-Hant-TW", "en-US", "ja-JP", "en-GB"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sortLanguages = %v, want %v", got, want)
	}
	if got := sortLanguages(nil); len(got) != 0 || got == nil {
		t.Fatalf("sortLanguages(nil) should be non-nil empty slice, got %#v", got)
	}
}

func TestBuildResult(t *testing.T) {
	t.Run("joins cleaned lines", func(t *testing.T) {
		res := &psResult{
			OK:       true,
			Language: "zh-Hans-CN",
			Lines: []psLine{
				{Text: "你 好 ， 世 界 ！"},
				{Text: "   "},
				{Text: "Hello , world !"},
			},
		}
		got, err := buildResult(res, false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.Text != "你好，世界！\nHello, world!" {
			t.Fatalf("unexpected text: %q", got.Text)
		}
		if got.Language != "zh-Hans-CN" || got.Warning != "" {
			t.Fatalf("unexpected language/warning: %#v", got)
		}
	})
	t.Run("empty recognition", func(t *testing.T) {
		got, err := buildResult(&psResult{OK: true, Language: "zh-Hans-CN"}, false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.Text != "" || got.Language != "zh-Hans-CN" {
			t.Fatalf("unexpected result: %#v", got)
		}
		if !strings.Contains(got.Warning, "未识别到文字") {
			t.Fatalf("warning should explain empty recognition: %q", got.Warning)
		}
	})
	t.Run("visual paragraph gap inserts blank line", func(t *testing.T) {
		// Windows OCR 本身不返回空行; 这里用真实两段截图测得的词框 top/bottom:
		// 段内行距 18px, 段间空隙 93px, 行高中位数约 43px。
		res := &psResult{
			OK:       true,
			Language: "zh-Hans-CN",
			Lines: []psLine{
				{Text: "第 一 段 的 第 一 行", Top: 33, Bottom: 76},
				{Text: "第 一 段 的 第 二 行", Top: 94, Bottom: 136},
				{Text: "第 二 段 的 第 一 行", Top: 229, Bottom: 271},
				{Text: "第 二 段 的 第 二 行", Top: 289, Bottom: 331},
			},
		}
		got, err := buildResult(res, false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := "第一段的第一行\n第一段的第二行\n\n第二段的第一行\n第二段的第二行"
		if got.Text != want {
			t.Fatalf("unexpected text: %q, want %q", got.Text, want)
		}
	})
	t.Run("wrapped lines keep single newline", func(t *testing.T) {
		res := &psResult{
			OK:       true,
			Language: "zh-Hans-CN",
			Lines: []psLine{
				{Text: "First line", Top: 20, Bottom: 60},
				{Text: "second line", Top: 80, Bottom: 120},
				{Text: "third line", Top: 140, Bottom: 180},
			},
		}
		got, err := buildResult(res, false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if want := "First line\nsecond line\nthird line"; got.Text != want {
			t.Fatalf("unexpected text: %q, want %q", got.Text, want)
		}
	})
	t.Run("missing line bounds keeps legacy single newlines", func(t *testing.T) {
		// 旧版助手脚本不返回 top/bottom 时不能凭空造分段。
		res := &psResult{
			OK:       true,
			Language: "zh-Hans-CN",
			Lines:    []psLine{{Text: "Alpha"}, {Text: "Beta"}},
		}
		got, err := buildResult(res, false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.Text != "Alpha\nBeta" {
			t.Fatalf("unexpected text: %q", got.Text)
		}
	})
	t.Run("auto fallback language", func(t *testing.T) {
		res := &psResult{
			OK:           true,
			Language:     "en-US",
			LanguageName: "English (United States)",
			Lines:        []psLine{{Text: "Hello"}},
		}
		got, err := buildResult(res, false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		for _, want := range []string{"未安装简体中文 OCR 语言包", "en-US", "English (United States)", "光学字符识别"} {
			if !strings.Contains(got.Warning, want) {
				t.Fatalf("warning missing %q: %q", want, got.Warning)
			}
		}
		if got.Text != "Hello" {
			t.Fatalf("text changed: %q", got.Text)
		}
	})
	t.Run("explicit language has no fallback warning", func(t *testing.T) {
		res := &psResult{
			OK:           true,
			Language:     "en-US",
			LanguageName: "English (United States)",
			Lines:        []psLine{{Text: "Hello"}},
		}
		got, err := buildResult(res, true)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.Warning != "" {
			t.Fatalf("explicit language should not warn, got %q", got.Warning)
		}
	})
	t.Run("scaled image warning", func(t *testing.T) {
		res := &psResult{
			OK:           true,
			Language:     "zh-Hans-CN",
			SrcWidth:     12000,
			SrcHeight:    400,
			DstWidth:     10000,
			DstHeight:    333,
			MaxDimension: 10000,
			Scaled:       true,
			Lines:        []psLine{{Text: "测 试"}},
		}
		got, err := buildResult(res, false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.Text != "测试" {
			t.Fatalf("unexpected text: %q", got.Text)
		}
		for _, want := range []string{"12000×400", "10000×333", "10000", "缩放"} {
			if !strings.Contains(got.Warning, want) {
				t.Fatalf("warning missing %q: %q", want, got.Warning)
			}
		}
	})
	t.Run("scaled and empty", func(t *testing.T) {
		res := &psResult{
			OK:           true,
			Language:     "zh-Hans-CN",
			SrcWidth:     10001,
			SrcHeight:    48,
			DstWidth:     10000,
			DstHeight:    47,
			MaxDimension: 10000,
			Scaled:       true,
		}
		got, err := buildResult(res, false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(got.Warning, "缩放") || !strings.Contains(got.Warning, "未识别到文字") {
			t.Fatalf("warning should mention scaling and empty text: %q", got.Warning)
		}
	})
	t.Run("fallback and scaled combined", func(t *testing.T) {
		res := &psResult{
			OK:           true,
			Language:     "en-US",
			LanguageName: "English",
			SrcWidth:     10001,
			SrcHeight:    48,
			DstWidth:     10000,
			DstHeight:    47,
			MaxDimension: 10000,
			Scaled:       true,
			Lines:        []psLine{{Text: "Hi"}},
		}
		got, err := buildResult(res, false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(got.Warning, "缩放") || !strings.Contains(got.Warning, "未安装简体中文 OCR 语言包") {
			t.Fatalf("warning should mention both problems: %q", got.Warning)
		}
	})
}

func TestBuildResultRealParagraphFixture(t *testing.T) {
	// testdata/ocr_paragraphs.json 是 Windows.Media.Ocr 对一张两段截图的真实输出:
	// 助手脚本带有 top/bottom 词框位置, OCR 本身没有输出空行。
	data, err := os.ReadFile("testdata/ocr_paragraphs.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var res psResult
	if err := json.Unmarshal(data, &res); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	got, err := buildResult(&res, false)
	if err != nil {
		t.Fatalf("buildResult: %v", err)
	}
	parts := strings.Split(got.Text, "\n\n")
	if len(parts) != 2 {
		t.Fatalf("want 2 paragraphs, got %d: %q", len(parts), got.Text)
	}
	if !strings.Contains(parts[0], "第一段") || strings.Contains(parts[0], "第二段") {
		t.Fatalf("first paragraph mixed: %q", parts[0])
	}
	if !strings.Contains(parts[1], "第二段") || strings.Contains(parts[1], "第一段") {
		t.Fatalf("second paragraph mixed: %q", parts[1])
	}
	if strings.Count(parts[0], "\n") != 1 || strings.Count(parts[1], "\n") != 1 {
		t.Fatalf("each paragraph should keep its two wrapped lines: %q", got.Text)
	}
}

func TestFailureError(t *testing.T) {
	t.Run("language not installed", func(t *testing.T) {
		_, err := buildResult(&psResult{
			OK:                false,
			Code:              "language_not_installed",
			RequestedLanguage: "en-US",
			Languages:         []string{"zh-Hans-CN"},
		}, true)
		if !errors.Is(err, ErrLanguageNotInstalled) {
			t.Fatalf("want ErrLanguageNotInstalled, got %v", err)
		}
		for _, want := range []string{"“en-US”", "zh-Hans-CN", "光学字符识别", "可用语言"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error message missing %q: %s", want, err.Error())
			}
		}
	})
	t.Run("no language", func(t *testing.T) {
		_, err := buildResult(&psResult{OK: false, Code: "no_language"}, false)
		if !errors.Is(err, ErrNoOCRLanguage) {
			t.Fatalf("want ErrNoOCRLanguage, got %v", err)
		}
		for _, want := range []string{"光学字符识别", "语言和区域"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error message missing %q: %s", want, err.Error())
			}
		}
	})
	t.Run("no language but listed", func(t *testing.T) {
		_, err := buildResult(&psResult{OK: false, Code: "no_language", Languages: []string{"zh-Hans-CN"}}, false)
		if !errors.Is(err, ErrNoOCRLanguage) {
			t.Fatalf("want ErrNoOCRLanguage, got %v", err)
		}
		if !strings.Contains(err.Error(), "zh-Hans-CN") {
			t.Fatalf("error should list detected language: %s", err.Error())
		}
	})
	t.Run("ocr unavailable", func(t *testing.T) {
		_, err := buildResult(&psResult{OK: false, Code: "ocr_unavailable", Error: "boom"}, false)
		if !errors.Is(err, ErrOCRUnavailable) {
			t.Fatalf("want ErrOCRUnavailable, got %v", err)
		}
		if !strings.Contains(err.Error(), "光学字符识别") {
			t.Fatalf("error should contain installation hint: %s", err.Error())
		}
	})
	t.Run("invalid image from decoder", func(t *testing.T) {
		_, err := buildResult(&psResult{OK: false, Code: "invalid_image", Error: "The component cannot be found. (HRESULT 0x88982F50)"}, false)
		if !errors.Is(err, ErrUnsupportedImage) {
			t.Fatalf("want ErrUnsupportedImage, got %v", err)
		}
		if !strings.Contains(err.Error(), "无法解码") {
			t.Fatalf("error should explain decoding failure: %s", err.Error())
		}
	})
	t.Run("io error is not reported as corrupt image", func(t *testing.T) {
		_, err := buildResult(&psResult{OK: false, Code: "io_error", Error: "拒绝访问。(HRESULT 0x80070005)"}, false)
		if !errors.Is(err, ErrImageRead) {
			t.Fatalf("want ErrImageRead, got %v", err)
		}
		if errors.Is(err, ErrUnsupportedImage) {
			t.Fatalf("access denial must not be classified as a corrupt image: %v", err)
		}
		for _, want := range []string{"无法读取截图文件", "无法打开", "安全软件", "权限"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error message missing %q: %s", want, err.Error())
			}
		}
	})
	t.Run("generic recognition failure", func(t *testing.T) {
		_, err := buildResult(&psResult{OK: false, Code: "recognize_failed", Error: "engine exploded"}, false)
		if err == nil || !strings.Contains(err.Error(), "OCR 识别失败") || !strings.Contains(err.Error(), "engine exploded") {
			t.Fatalf("unexpected error: %v", err)
		}
	})
	t.Run("bad request", func(t *testing.T) {
		_, err := buildResult(&psResult{OK: false, Code: "bad_request", Error: "missing image"}, false)
		if err == nil || !strings.Contains(err.Error(), "参数无效") {
			t.Fatalf("unexpected error: %v", err)
		}
	})
	t.Run("nil result", func(t *testing.T) {
		if _, err := buildResult(nil, false); err == nil {
			t.Fatal("want error for nil result")
		}
		if err := failureError(nil); err == nil {
			t.Fatal("want error for nil result")
		}
	})
}

func TestIsSimplifiedChinese(t *testing.T) {
	for _, tag := range []string{"zh-Hans-CN", "zh-Hans", "zh-CN", "ZH-CN", "zh-chs", "zh-Hans-SG"} {
		if !isSimplifiedChinese(tag) {
			t.Fatalf("%q should be simplified Chinese", tag)
		}
	}
	for _, tag := range []string{"zh-Hant-TW", "zh-TW", "en-US", "zh", ""} {
		if isSimplifiedChinese(tag) {
			t.Fatalf("%q should not be simplified Chinese", tag)
		}
	}
}

func TestServiceDefaults(t *testing.T) {
	svc := New()
	if svc.Timeout != DefaultTimeout {
		t.Fatalf("New().Timeout = %v, want %v", svc.Timeout, DefaultTimeout)
	}
	var nilSvc *Service
	if nilSvc.timeout() != DefaultTimeout {
		t.Fatalf("nil service timeout = %v", nilSvc.timeout())
	}
	zero := &Service{Timeout: 0}
	if zero.timeout() != DefaultTimeout {
		t.Fatalf("zero timeout fallback = %v", zero.timeout())
	}
	if (&Service{Timeout: 123}).timeout() != 123 {
		t.Fatal("explicit timeout not honored")
	}
}
