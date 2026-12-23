//go:build windows

package ocr

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
)

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read testdata %s: %v", name, err)
	}
	return data
}

func isOCRUnavailable(err error) bool {
	return errors.Is(err, ErrOCRUnavailable) || errors.Is(err, ErrNoOCRLanguage)
}

func TestResultJSONIncludesWarning(t *testing.T) {
	for _, res := range []Result{
		{Text: "a", Language: "zh-Hans-CN"},
		{Text: "a", Language: "zh-Hans-CN", Warning: "w"},
	} {
		raw, err := json.Marshal(res)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if _, ok := m["warning"]; !ok {
			t.Fatalf("warning field must always exist: %s", raw)
		}
		if _, ok := m["text"]; !ok {
			t.Fatalf("text field missing: %s", raw)
		}
		if _, ok := m["language"]; !ok {
			t.Fatalf("language field missing: %s", raw)
		}
	}
}

func TestEncodedScript(t *testing.T) {
	enc := encodedScript()
	if len(enc) >= maxCommandLen {
		t.Fatalf("encoded script length %d exceeds command-line budget %d", len(enc), maxCommandLen)
	}
	if len(enc) >= 32767 {
		t.Fatalf("encoded script length %d would exceed Windows command-line limit", len(enc))
	}
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil || len(raw)%2 != 0 {
		t.Fatalf("encoded script is not valid UTF-16LE base64: %v", err)
	}
	units := make([]uint16, len(raw)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(raw[i*2:])
	}
	if decoded := string(utf16.Decode(units)); decoded != ocrScript {
		t.Fatalf("decoded script differs from embedded ocr.ps1")
	}
	for _, r := range ocrScript {
		if r > 0x7F {
			t.Fatalf("ocr.ps1 must stay ASCII-only to avoid PowerShell 5.1 encoding issues, found %q", r)
		}
	}
}

func TestBuildEnvOverridesOCRVariables(t *testing.T) {
	t.Setenv("TYPE_OCR_LANG", "stale-lang")
	t.Setenv("TYPE_OCR_MODE", "languages")
	t.Setenv("TYPE_OCR_IMAGE", `C:\stale\image.png`)

	env := buildEnv("recognize", `C:\tmp\input.png`, "zh-Hans-CN")
	seen := map[string]string{}
	for _, kv := range env {
		i := strings.IndexByte(kv, '=')
		if i < 0 {
			continue
		}
		name := strings.ToUpper(kv[:i])
		if !strings.HasPrefix(name, "TYPE_OCR_") {
			continue
		}
		if _, dup := seen[name]; dup {
			t.Fatalf("duplicate env var %s in %v", name, env)
		}
		seen[name] = kv[i+1:]
	}
	if seen["TYPE_OCR_MODE"] != "recognize" || seen["TYPE_OCR_LANG"] != "zh-Hans-CN" || seen["TYPE_OCR_IMAGE"] != `C:\tmp\input.png` {
		t.Fatalf("unexpected OCR env: %v", seen)
	}

	env = buildEnv("languages", `C:\ignored.png`, "")
	seen = map[string]string{}
	for _, kv := range env {
		i := strings.IndexByte(kv, '=')
		if i < 0 {
			continue
		}
		name := strings.ToUpper(kv[:i])
		if strings.HasPrefix(name, "TYPE_OCR_") {
			seen[name] = kv[i+1:]
		}
	}
	if _, ok := seen["TYPE_OCR_IMAGE"]; ok {
		t.Fatalf("languages mode should not pass an image path: %v", seen)
	}
	if seen["TYPE_OCR_MODE"] != "languages" || seen["TYPE_OCR_LANG"] != "" {
		t.Fatalf("unexpected languages env: %v", seen)
	}
}

func TestParsePSOutput(t *testing.T) {
	raw := `{"ok":true,"language":"zh-Hans-CN","languageName":"简体中文(中国大陆)","languages":["zh-Hans-CN"],"lines":[{"text":"你好 😀","words":["你好","😀"]}]}`
	for name, data := range map[string][]byte{
		"plain":  []byte(raw),
		"bom":    append([]byte{0xEF, 0xBB, 0xBF}, []byte(raw)...),
		"noise":  []byte("WARNING: something\r\n" + raw + "\r\n"),
		"escape": []byte(`{"ok":true,"language":"zh-Hans-CN","lines":[{"text":"\u4f60\u597d \ud83d\ude00"}]}`),
	} {
		res, err := parsePSOutput(data)
		if err != nil {
			t.Fatalf("%s: parse failed: %v", name, err)
		}
		if !res.OK || len(res.Lines) != 1 {
			t.Fatalf("%s: unexpected result: %#v", name, res)
		}
		if res.Lines[0].Text != "你好 😀" {
			t.Fatalf("%s: decoded text = %q", name, res.Lines[0].Text)
		}
	}
	if _, err := parsePSOutput([]byte("not json")); err == nil {
		t.Fatal("expected error for invalid output")
	}
	if _, err := parsePSOutput(nil); err == nil {
		t.Fatal("expected error for empty output")
	}
}

func TestRealLanguages(t *testing.T) {
	t.Parallel()
	svc := New()
	langs, err := svc.Languages()
	if err != nil {
		if errors.Is(err, ErrOCRUnavailable) {
			t.Skipf("Windows OCR unavailable: %v", err)
		}
		t.Fatalf("Languages() error: %v", err)
	}
	t.Logf("Languages() = %v", langs)
	if len(langs) == 0 {
		t.Skip("no OCR recognizer language installed on this machine")
	}
	seen := map[string]bool{}
	hasSimplified := false
	for _, tag := range langs {
		if tag == "" || strings.TrimSpace(tag) != tag {
			t.Fatalf("invalid language tag %q", tag)
		}
		key := strings.ToLower(tag)
		if seen[key] {
			t.Fatalf("duplicate language tag %q in %v", tag, langs)
		}
		seen[key] = true
		if isSimplifiedChinese(tag) {
			hasSimplified = true
		}
	}
	if hasSimplified && !isSimplifiedChinese(langs[0]) {
		t.Fatalf("simplified Chinese should be first, got %v", langs)
	}
	// 再调用一次，确认结果稳定且不依赖进程内状态。
	again, err := svc.Languages()
	if err != nil {
		t.Fatalf("second Languages() error: %v", err)
	}
	if strings.Join(langs, ",") != strings.Join(again, ",") {
		t.Fatalf("Languages() not stable: %v vs %v", langs, again)
	}
}

func TestRealRecognizeSample(t *testing.T) {
	t.Parallel()
	svc := New()
	svc.tempDir = t.TempDir()

	// 本用例校验简体中文引擎对中英混排样例的识别质量，前提是本机装有简中 OCR 语言包。
	// GitHub 托管 runner 通常只有 en-US，此时 Recognize 会按设计降级并给出 Warning；
	// 降级行为由 buildResult 的纯单测覆盖，这里跳过而不是把缺少语言包当成识别失败。
	langs, err := svc.Languages()
	if err != nil {
		if isOCRUnavailable(err) {
			t.Skipf("Windows OCR unavailable: %v", err)
		}
		t.Fatalf("Languages() error: %v", err)
	}
	zhTag := ""
	for _, tag := range langs {
		if isSimplifiedChinese(tag) {
			zhTag = tag
			break
		}
	}
	if zhTag == "" {
		t.Skipf("requires a simplified Chinese OCR language pack, installed: %v", langs)
	}
	img := readTestdata(t, "sample_zh_en.png")

	start := time.Now()
	res, err := svc.Recognize(img)
	elapsed := time.Since(start)
	if err != nil {
		if isOCRUnavailable(err) {
			t.Skipf("Windows OCR unavailable: %v", err)
		}
		t.Fatalf("Recognize() error: %v", err)
	}
	t.Logf("Recognize: elapsed=%s language=%s warning=%q\n%s", elapsed, res.Language, res.Warning, res.Text)
	if res.Text == "" {
		t.Fatalf("expected recognized text, got empty (warning=%q)", res.Warning)
	}
	if !isSimplifiedChinese(res.Language) {
		t.Fatalf("expected simplified Chinese engine on this fixture, got %q (warning=%q)", res.Language, res.Warning)
	}
	// 段落空行由词框间距推断，不同 Windows 版本的行框高度略有差异；这里只数实际文本行，
	// 分段本身由 TestBuildResultRealParagraphFixture 的固定词框数据校验。
	lines := make([]string, 0, 3)
	for _, line := range strings.Split(res.Text, "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) != 3 {
		t.Fatalf("expected 3 recognized text lines, got %d: %q", len(lines), res.Text)
	}
	for _, want := range []string{"你好", "世界", "中文", "测试", "Type", "OCR", "simple", "offline", "第二行中文", "截图", "自动识别", "中英文", "混排"} {
		if !strings.Contains(res.Text, want) {
			t.Fatalf("recognized text missing %q: %q", want, res.Text)
		}
	}
	// Windows OCR 可能把半角 % 识别为全角 ％，两者都保留原样。
	if !strings.Contains(res.Text, "100%") && !strings.Contains(res.Text, "100％") {
		t.Fatalf("recognized text missing 100%% marker: %q", res.Text)
	}
	hanGap := regexp.MustCompile(`\p{Han} +\p{Han}`)
	if loc := hanGap.FindString(res.Text); loc != "" {
		t.Fatalf("Chinese characters should not keep OCR-inserted spaces, found %q in %q", loc, res.Text)
	}
	if strings.Contains(res.Text, "你 好") {
		t.Fatalf("spaces between Chinese characters were not cleaned: %q", res.Text)
	}
	if res.Warning != "" {
		t.Fatalf("unexpected warning on default zh-Hans engine: %q", res.Warning)
	}
	assertDirEmpty(t, svc.tempDir)

	// 明确传入识别引擎的语言标签时应得到同样的文本。
	tag := zhTag
	start = time.Now()
	explicit, err := svc.RecognizeWithLanguage(img, tag)
	explicitElapsed := time.Since(start)
	if err != nil {
		t.Fatalf("RecognizeWithLanguage(%q) error: %v", tag, err)
	}
	t.Logf("RecognizeWithLanguage(%q): elapsed=%s language=%s warning=%q", tag, explicitElapsed, explicit.Language, explicit.Warning)
	if explicit.Text != res.Text || !strings.EqualFold(explicit.Language, tag) || explicit.Warning != "" {
		t.Fatalf("explicit language result differs: %#v (want text %q, language %q)", explicit, res.Text, tag)
	}
	assertDirEmpty(t, svc.tempDir)

	// 同一语言的别名（zh-Hans）也可用，返回实际引擎语言标签。
	if strings.EqualFold(tag, "zh-Hans-CN") {
		alias, err := svc.RecognizeWithLanguage(img, "zh-Hans")
		if err != nil {
			t.Fatalf("RecognizeWithLanguage(zh-Hans) error: %v", err)
		}
		t.Logf("alias zh-Hans -> language=%s warning=%q", alias.Language, alias.Warning)
		if !strings.EqualFold(alias.Language, "zh-Hans-CN") || alias.Text != res.Text || alias.Warning != "" {
			t.Fatalf("alias result unexpected: %#v", alias)
		}
		assertDirEmpty(t, svc.tempDir)
	}
}

func TestRealRecognizeWithLanguageMissing(t *testing.T) {
	t.Parallel()
	img := readTestdata(t, "sample_zh_en.png")
	svc := New()
	svc.tempDir = t.TempDir()

	langs, err := svc.Languages()
	if err != nil {
		if errors.Is(err, ErrOCRUnavailable) {
			t.Skipf("Windows OCR unavailable: %v", err)
		}
		t.Fatalf("Languages() error: %v", err)
	}
	if len(langs) == 0 {
		t.Skip("no OCR recognizer language installed on this machine")
	}
	installed := map[string]bool{}
	for _, l := range langs {
		installed[strings.ToLower(l)] = true
	}
	missing := "en-US"
	if installed[strings.ToLower(missing)] {
		missing = "ja-JP"
	}
	if installed[strings.ToLower(missing)] {
		missing = "xx-ZZ"
	}

	res, err := svc.RecognizeWithLanguage(img, missing)
	if !errors.Is(err, ErrLanguageNotInstalled) {
		t.Fatalf("RecognizeWithLanguage(%q): want ErrLanguageNotInstalled, got result=%#v err=%v", missing, res, err)
	}
	if res.Text != "" || res.Language != "" || res.Warning != "" {
		t.Fatalf("failed recognition should return zero Result, got %#v", res)
	}
	t.Logf("missing language error: %v", err)
	for _, want := range []string{"“" + missing + "”", "本机可用语言", langs[0], "光学字符识别"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error message missing %q: %s", want, err.Error())
		}
	}
	assertDirEmpty(t, svc.tempDir)

	invalidTag := "definitely not a language tag!!"
	_, err = svc.RecognizeWithLanguage(img, invalidTag)
	if !errors.Is(err, ErrLanguageNotInstalled) {
		t.Fatalf("invalid tag %q: want ErrLanguageNotInstalled, got %v", invalidTag, err)
	}
	t.Logf("invalid tag error: %v", err)
	assertDirEmpty(t, svc.tempDir)

	// 显式传入其他已安装语言（非中文）时不应出现“缺少中文语言包”的自动回退警告。
	for _, l := range langs {
		if !isSimplifiedChinese(l) {
			other, err := svc.RecognizeWithLanguage(img, l)
			if err != nil {
				t.Fatalf("explicit installed language %q failed: %v", l, err)
			}
			t.Logf("explicit %s -> language=%s warning=%q text=%q", l, other.Language, other.Warning, other.Text)
			if other.Warning != "" {
				t.Fatalf("explicit language %q should not get fallback warning: %q", l, other.Warning)
			}
			assertDirEmpty(t, svc.tempDir)
			break
		}
	}
}

func TestRealInvalidImageBytes(t *testing.T) {
	t.Parallel()
	svc := New()
	svc.tempDir = t.TempDir()
	broken := append([]byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}, []byte("this is not really a png payload")...)
	_, err := svc.Recognize(broken)
	if errors.Is(err, ErrOCRUnavailable) || errors.Is(err, ErrNoOCRLanguage) {
		t.Skipf("Windows OCR unavailable: %v", err)
	}
	if !errors.Is(err, ErrUnsupportedImage) {
		t.Fatalf("want ErrUnsupportedImage for corrupt PNG, got %v", err)
	}
	t.Logf("corrupt image error: %v", err)
	assertDirEmpty(t, svc.tempDir)
}

func TestRealTimeoutCleansTempDir(t *testing.T) {
	t.Parallel()
	svc := &Service{Timeout: 25 * time.Millisecond, tempDir: t.TempDir()}
	img := readTestdata(t, "sample_zh_en.png")
	start := time.Now()
	res, err := svc.Recognize(img)
	elapsed := time.Since(start)
	if !errors.Is(err, ErrTimeout) {
		t.Fatalf("want ErrTimeout, got result=%#v err=%v after %s", res, err, elapsed)
	}
	t.Logf("timeout error: %v (after %s)", err, elapsed)
	if elapsed > 8*time.Second {
		t.Fatalf("timeout handling took too long: %s", elapsed)
	}
	assertDirEmpty(t, svc.tempDir)
}

func TestRealOversizedImageIsScaled(t *testing.T) {
	t.Parallel()
	// 10001×48 的白色 PNG：超过 10000 像素上限，压缩后很小，仅用于触发真实缩放分支。
	const w, h = 10001, 48
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{255, 255, 255, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode oversized fixture: %v", err)
	}
	svc := New()
	svc.tempDir = t.TempDir()
	start := time.Now()
	res, err := svc.Recognize(buf.Bytes())
	elapsed := time.Since(start)
	if err != nil {
		if isOCRUnavailable(err) {
			t.Skipf("Windows OCR unavailable: %v", err)
		}
		t.Fatalf("Recognize() error on oversized image: %v", err)
	}
	t.Logf("oversized image (%d bytes): elapsed=%s language=%s text=%q warning=%q", buf.Len(), elapsed, res.Language, res.Text, res.Warning)
	if !strings.Contains(res.Warning, "缩放") || !strings.Contains(res.Warning, "10000×47") || !strings.Contains(res.Warning, "10001×48") {
		t.Fatalf("warning should describe scaling from 10001×48 to 10000×47: %q", res.Warning)
	}
	assertDirEmpty(t, svc.tempDir)
}

func TestRealDefaultServiceIsUsableWithoutNew(t *testing.T) {
	t.Parallel()
	// &Service{} 的零值 Timeout 应回退到默认超时而不是立即超时。
	var svc Service
	if _, err := svc.Languages(); err != nil {
		if errors.Is(err, ErrOCRUnavailable) {
			t.Skipf("Windows OCR unavailable: %v", err)
		}
		t.Fatalf("zero-value Service.Languages() error: %v", err)
	}
}

func assertDirEmpty(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read temp dir %s: %v", dir, err)
	}
	if len(entries) != 0 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("OCR temp dir %s was not cleaned: %v", dir, names)
	}
}

func TestTempDirRemovedAfterFailureToWrite(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	missing := filepath.Join(base, "does-not-exist")
	svc := &Service{tempDir: missing}
	img := readTestdata(t, "sample_zh_en.png")
	if _, err := svc.Recognize(img); err == nil {
		t.Fatal("expected error when temp base directory does not exist")
	} else if !strings.Contains(err.Error(), "临时目录") {
		t.Fatalf("error should mention temp directory: %v", err)
	}
}
