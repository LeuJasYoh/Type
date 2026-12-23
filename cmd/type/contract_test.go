//go:build windows && (amd64 || arm64)

// 跨端契约: shim 提供的 window 全局函数名与签名, 以及前端 ipc.ts 的镜像。
// 这些名字与参数顺序是 Go 与 JS 之间唯一的事实来源, 两边各自的编译器都管不到对方。
// 见 docs/behavior-contract.md「行为契约（冻结，改动需双端同步）」

package main

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/LeuJasYoh/type/internal/ocr"
	"github.com/LeuJasYoh/type/internal/typing"
)

// contractBindNames 跨端绑定名, 前端 window 上必须是同名的这一组
var contractBindNames = []string{
	"startTyping", "cancelTyping", "toggleTopmost", "getTopmost", "getTypingStatus",
	"startQueueTyping", "continueTyping", "getOcrLanguages", "recognizeImage", "getHotkeyStatus",
}

var (
	shimDefRE   = regexp.MustCompile(`(?m)^window\.([A-Za-z]+)\s*=`)
	shimCallRE  = regexp.MustCompile(`"Type\.([A-Za-z]+)"`)
	ipcExportRE = regexp.MustCompile(`(?m)^export const ([A-Za-z]+) = \(([^)]*)\)`)
)

// mainSource 读装配层源码: 绑定名与前端镜像都要对着它核
func mainSource(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatalf("读取 main.go 失败: %v", err)
	}
	return string(data)
}

// shim 定义的 window 全局函数必须正好是约定的五个: 少一个前端会拿到
// undefined, 多一个说明后端加了能力而前端镜像与文档都没跟上
func TestBindNamesMatchContract(t *testing.T) {
	src := mainSource(t)
	matches := shimDefRE.FindAllStringSubmatch(src, -1)
	got := make([]string, 0, len(matches))
	for _, m := range matches {
		got = append(got, m[1])
	}
	if !reflect.DeepEqual(got, contractBindNames) {
		t.Fatalf("shim 的 window 函数 = %v, want %v", got, contractBindNames)
	}
}

// 每个 shim 函数都要指向真实存在的服务方法: 名字写错时两边都编译通过,
// 只有用户点按钮才会发现 Promise 永远 reject
func TestShimTargetsExist(t *testing.T) {
	src := mainSource(t)
	if !strings.Contains(src, `mygo.BindAs("Type", s)`) {
		t.Error("装配层没有 BindAs(\"Type\", s): shim 的调用名将全部落空")
	}
	want := map[string]bool{
		"StartTyping": true, "CancelTyping": true, "ToggleTopmost": true,
		"GetTopmost": true, "GetTypingStatus": true,
		"StartQueueTyping": true, "ContinueTyping": true, "GetOcrLanguages": true,
		"RecognizeImage": true, "GetHotkeyStatus": true,
	}
	got := map[string]bool{}
	for _, m := range shimCallRE.FindAllStringSubmatch(src, -1) {
		got[m[1]] = true
	}
	for name := range want {
		if !got[name] {
			t.Errorf("shim 没有调用 Type.%s", name)
		}
	}
	for name := range got {
		if !want[name] {
			t.Errorf("shim 调用了未约定的 Type.%s", name)
		}
	}
}

// startTyping 的四个参数按位置传递: text/delay/forceSendInput/textDirect。
// 后两个同为 bool, 只数个数不够 —— 互换位置时个数照样是 4, 界面却把"绕过粘贴检测"
// 当成"文本直投"。参数表见 docs/behavior-contract.md「行为契约（冻结，改动需双端同步）」
func TestStartSignatureFrozen(t *testing.T) {
	mt := reflect.TypeOf((*typing.TypingService)(nil).Start)
	want := []reflect.Type{
		reflect.TypeOf(""),
		reflect.TypeOf(int(0)),
		reflect.TypeOf(false),
		reflect.TypeOf(false),
	}
	if mt.NumIn() != len(want) {
		t.Fatalf("Start 参数个数 = %d, want %d", mt.NumIn(), len(want))
	}
	for i, w := range want {
		if mt.In(i) != w {
			t.Errorf("Start 第 %d 个参数类型 = %v, want %v", i+1, mt.In(i), w)
		}
	}
	if mt.NumOut() != 2 || mt.Out(0).Kind() != reflect.String || mt.Out(1) != reflect.TypeOf((*error)(nil)).Elem() {
		t.Errorf("Start 返回值 = %v, want (string, error)", mt)
	}

	// 后两个参数同为 bool, 光看类型分不出谁是谁, 所以把顺序写进注释并由
	// 前端那侧的位置一起核对(见下一个用例)
	t.Log("startTyping(text string, delay int, forceSendInput bool, textDirect bool)")
}

// Cancel / Status 的签名用反射钉。toggleTopmost / getTopmost 是 main.go 里的匿名闭包,
// 反射够不着, 由 TestToggleTopmostSignaturesFrozen 用源码正则钉住 (bool, error) 的返回。
func TestOtherSignaturesFrozen(t *testing.T) {
	typeOf := reflect.TypeOf(typing.NewTypingService(nil, nil, nil))

	var cancel, status *reflect.Method
	for i := 0; i < typeOf.NumMethod(); i++ {
		m := typeOf.Method(i)
		switch m.Name {
		case "Cancel":
			cancel = &m
		case "Status":
			status = &m
		}
	}
	if cancel == nil {
		t.Fatal("TypingService 缺少 Cancel 方法")
	}
	if cancel.Type.NumIn() != 1 || cancel.Type.NumOut() != 2 {
		t.Errorf("Cancel 签名 = %v, want () (string, error)", cancel.Type)
	}
	if status == nil {
		t.Fatal("TypingService 缺少 Status 方法")
	}
	if status.Type.NumIn() != 1 || status.Type.NumOut() != 1 {
		t.Fatalf("Status 签名 = %v, want () TypingStatus", status.Type)
	}
	if got := status.Type.Out(0); got != reflect.TypeOf(typing.TypingStatus{}) {
		t.Errorf("Status 返回 %v, want TypingStatus (前端按字段名取值)", got)
	}
}

// TestToggleTopmostSignaturesFrozen 置顶两个方法的返回签名必须冻结。
// 把返回类型改成 string 时 Go 编译、vue-tsc、契约测试全绿, 而 App.vue 的
// 置顶按钮会拿到非布尔值、状态静默错乱。
func TestToggleTopmostSignaturesFrozen(t *testing.T) {
	typ := reflect.TypeOf(&typeService{})
	for _, name := range []string{"ToggleTopmost", "GetTopmost"} {
		m, ok := typ.MethodByName(name)
		if !ok {
			t.Errorf("typeService 缺少 %s 方法", name)
			continue
		}
		if m.Type.NumIn() != 1 || m.Type.NumOut() != 2 ||
			m.Type.Out(0).Kind() != reflect.Bool ||
			m.Type.Out(1) != reflect.TypeOf((*error)(nil)).Elem() {
			t.Errorf("%s 签名 = %v, want () (bool, error)", name, m.Type)
		}
	}
}

// 前端镜像: ipc.ts 里声明并导出的五个函数名必须与绑定名一一对应。
// 前端重构改了 window 接口或导出名时, 这里会先红
func TestFrontendMirrorsBindNames(t *testing.T) {
	path := filepath.Join("..", "..", "frontend", "src", "ipc.ts")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s 失败: %v (前端目录被移动了?)", path, err)
	}
	src := string(data)

	declared := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^\s{4}([A-Za-z]+)\(`).FindAllStringSubmatch(src, -1) {
		declared[m[1]] = true
	}
	for _, name := range contractBindNames {
		if !declared[name] {
			t.Errorf("frontend/src/ipc.ts 的 window 接口里找不到 %q", name)
		}
	}

	exported := map[string]string{} // 名字 -> 参数列表
	for _, m := range ipcExportRE.FindAllStringSubmatch(src, -1) {
		exported[m[1]] = strings.TrimSpace(m[2])
	}
	for _, name := range contractBindNames {
		if _, ok := exported[name]; !ok {
			t.Errorf("frontend/src/ipc.ts 未导出 %q", name)
		}
	}
	// startTyping 是唯一带参数的: 四个, 且**顺序**也要与 Go 侧一致 —— 只数个数不够,
	// 两个 bool 互换位置时个数照样是 4, 界面却把"绕过粘贴检测"当成"文本直投"。
	// 所以这里逐字钉参数表、转发调用与窗口接口声明。
	// 见 docs/behavior-contract.md「行为契约（冻结，改动需双端同步）」
	const wantStartArgs = "text: string, delay: number, forceRaw: boolean, textDirect: boolean"
	if args, ok := exported["startTyping"]; ok && args != wantStartArgs {
		t.Errorf("ipc.ts 的 startTyping 参数 = %q, want %q", args, wantStartArgs)
	}
	if want := "window.startTyping(text, delay, forceRaw, textDirect)"; !strings.Contains(src, want) {
		t.Errorf("ipc.ts 没有按 %q 原样转发: 参数顺序错位会静默交换两个开关", want)
	}
	if want := "startTyping(text: string, delay: number, forceRaw: boolean, textDirect: boolean): Promise<string>;"; !strings.Contains(src, want) {
		t.Errorf("ipc.ts 的 window 接口里 startTyping 的声明与约定不符, want %q", want)
	}
	for _, name := range []string{
		"cancelTyping", "toggleTopmost", "getTopmost", "getTypingStatus",
		"continueTyping", "getOcrLanguages", "getHotkeyStatus",
	} {
		if args, ok := exported[name]; ok && strings.TrimSpace(args) != "" {
			t.Errorf("ipc.ts 的 %s 应当无参, 实际 (%s)", name, args)
		}
	}

	// 多段输入与 OCR 的参数同样是按位置传递的, 顺序不能互换。
	const wantQueueArgs = "segments: string[], delay: number, forceRaw: boolean, textDirect: boolean"
	if args, ok := exported["startQueueTyping"]; ok && args != wantQueueArgs {
		t.Errorf("ipc.ts 的 startQueueTyping 参数 = %q, want %q", args, wantQueueArgs)
	}
	if want := "window.startQueueTyping(segments, delay, forceRaw, textDirect)"; !strings.Contains(src, want) {
		t.Errorf("ipc.ts 没有按 %q 原样转发多段输入参数", want)
	}
	if want := "startQueueTyping(segments: string[], delay: number, forceRaw: boolean, textDirect: boolean): Promise<string>;"; !strings.Contains(src, want) {
		t.Errorf("ipc.ts 的 window 接口里 startQueueTyping 的声明与约定不符, want %q", want)
	}
	const wantOcrArgs = "imageBase64: string, language: string"
	if args, ok := exported["recognizeImage"]; ok && args != wantOcrArgs {
		t.Errorf("ipc.ts 的 recognizeImage 参数 = %q, want %q", args, wantOcrArgs)
	}
	if want := "window.recognizeImage(imageBase64, language)"; !strings.Contains(src, want) {
		t.Errorf("ipc.ts 没有按 %q 原样转发图片识别参数", want)
	}
	if want := "recognizeImage(imageBase64: string, language: string): Promise<OcrResult>;"; !strings.Contains(src, want) {
		t.Errorf("ipc.ts 的 window 接口里 recognizeImage 的声明与约定不符, want %q", want)
	}
	if want := "getHotkeyStatus(): Promise<string>;"; !strings.Contains(src, want) {
		t.Errorf("ipc.ts 的 window 接口里缺少 getHotkeyStatus 声明, want %q", want)
	}
}

// 多段输入、OCR 与快捷键状态的绑定签名冻结。前端按位置传参、按字段读结果,
// 任一顺序或类型漂移都不会被两侧编译器发现。
func TestQueueOcrAndHotkeySignaturesFrozen(t *testing.T) {
	typ := reflect.TypeOf(&typeService{})
	errType := reflect.TypeOf((*error)(nil)).Elem()
	cases := []struct {
		name string
		in   []reflect.Type
		out  []reflect.Type
	}{
		{
			name: "StartQueueTyping",
			in:   []reflect.Type{reflect.TypeOf([]string(nil)), reflect.TypeOf(int(0)), reflect.TypeOf(false), reflect.TypeOf(false)},
			out:  []reflect.Type{reflect.TypeOf(""), errType},
		},
		{name: "ContinueTyping", out: []reflect.Type{reflect.TypeOf(""), errType}},
		{name: "GetOcrLanguages", out: []reflect.Type{reflect.TypeOf([]string(nil)), errType}},
		{
			name: "RecognizeImage",
			in:   []reflect.Type{reflect.TypeOf(""), reflect.TypeOf("")},
			out:  []reflect.Type{reflect.TypeOf(ocr.Result{}), errType},
		},
		{name: "GetHotkeyStatus", out: []reflect.Type{reflect.TypeOf(""), errType}},
	}
	for _, c := range cases {
		m, ok := typ.MethodByName(c.name)
		if !ok {
			t.Errorf("typeService 缺少 %s 方法", c.name)
			continue
		}
		// 方法表达式的第 0 个入参是接收者, 跳过它再比较。
		if m.Type.NumIn() != len(c.in)+1 || m.Type.NumOut() != len(c.out) {
			t.Errorf("%s 签名 = %v, 参数/返回个数不符", c.name, m.Type)
			continue
		}
		for i, want := range c.in {
			if got := m.Type.In(i + 1); got != want {
				t.Errorf("%s 第 %d 个参数 = %v, want %v", c.name, i+1, got, want)
			}
		}
		for i, want := range c.out {
			if got := m.Type.Out(i); got != want {
				t.Errorf("%s 第 %d 个返回值 = %v, want %v", c.name, i+1, got, want)
			}
		}
	}
}

// ─── 前端镜像: types.ts / 倒计时文案 / 主题防闪烁脚本 ─────

// repoFile 读仓库内的文本文件(路径相对 cmd/type)
func repoFile(t *testing.T, parts ...string) string {
	t.Helper()
	path := filepath.Join(append([]string{"..", ".."}, parts...)...)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s 失败: %v (文件被移动了?)", path, err)
	}
	return string(data)
}

// packageGoSource 拼接一个包目录下全部非 _test.go 的 .go 文件文本: 契约钉的是"符号在
// 包里", 不是"符号在某个文件里", 文件拆分搬家不该撞红。必须排除 _test.go —— 契约正则的
// 模式串自己就写在测试里, 扫进去会"自己吃掉自己", 断言变成永真
func packageGoSource(t *testing.T, dir ...string) string {
	t.Helper()
	path := filepath.Join(append([]string{"..", ".."}, dir...)...)
	entries, err := os.ReadDir(path)
	if err != nil {
		t.Fatalf("读取包目录 %s 失败: %v (目录被移动了?)", path, err)
	}
	var b strings.Builder
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(path, name))
		if err != nil {
			t.Fatalf("读取 %s 失败: %v", filepath.Join(path, name), err)
		}
		b.Write(data)
		b.WriteByte('\n')
	}
	return b.String()
}

var (
	tsStatusBodyRE = regexp.MustCompile(`(?s)export interface TypingStatus \{(.*?)\n\}`)
	tsOcrBodyRE    = regexp.MustCompile(`(?s)export interface OcrResult \{(.*?)\n\}`)
	tsFieldRE      = regexp.MustCompile(`(?m)^\s*([A-Za-z_][A-Za-z0-9_]*)\??\s*:`)
	tsPhaseBodyRE  = regexp.MustCompile(`(?s)export type TypingPhase =(.*?);`)
	tsPhaseLitRE   = regexp.MustCompile(`'([a-z]+)'`)
	goPhaseDeclRE  = regexp.MustCompile(`(?m)Phase[A-Za-z]+\s+TypingPhase\s*=\s*"([a-z]+)"`)
	// 倒计时文案: 后端是 msgCountdownFormat 的字面量, 前端为了不等第一次轮询
	// 自己拼了一份反引号模板串。把 ${...} 归一成 %d 之后, 两者必须逐字相同
	goCountdownFormatRE = regexp.MustCompile(`(?m)^\s*msgCountdownFormat\s*=\s*"([^"]*)"`)
	tsCountdownLitRE    = regexp.MustCompile("`([^`]*剩余[^`]*)`")
	tsInterpRE          = regexp.MustCompile(`\$\{[^}]*\}`)
)

// TypingStatus 的 JSON 键以 Go 结构体的 tag 为准。前端少一个键, 运行时读到
// undefined(倒计时变成 NaN); 多一个键说明后端删了字段而镜像没跟上
func TestFrontendTypesStatusFields(t *testing.T) {
	body := tsStatusBodyRE.FindStringSubmatch(repoFile(t, "frontend", "src", "types.ts"))
	if body == nil {
		t.Fatal("frontend/src/types.ts 里找不到 export interface TypingStatus")
	}
	got := map[string]bool{}
	for _, f := range tsFieldRE.FindAllStringSubmatch(body[1], -1) {
		got[f[1]] = true
	}

	rt := reflect.TypeOf(typing.TypingStatus{})
	want := map[string]bool{}
	for i := 0; i < rt.NumField(); i++ {
		tag := rt.Field(i).Tag.Get("json")
		name, opts, hasOpts := strings.Cut(tag, ",")
		if name == "" || name == "-" {
			t.Fatalf("TypingStatus.%s 缺少 json tag", rt.Field(i).Name)
		}
		if hasOpts && opts != "" {
			t.Errorf("TypingStatus.%s 的 json tag = %q 带了选项: 前端假定字段恒存在(无 omitempty)", rt.Field(i).Name, tag)
		}
		want[name] = true
	}
	for name := range want {
		if !got[name] {
			t.Errorf("types.ts 的 TypingStatus 缺少字段 %q (Go 端有这个 JSON 键)", name)
		}
	}
	for name := range got {
		if !want[name] {
			t.Errorf("types.ts 的 TypingStatus 多出字段 %q (Go 端没有这个 JSON 键)", name)
		}
	}

	// 字段的**类型**也要钉: 只钉键名的话 `progress: string` 一样能通过, 而前端拿它
	// 做 `progress >= 0` 比较, 进度条永远不显示(vue-tsc 只管前端那份, 后端仍发数字)
	wantTypes := map[string]string{
		"phase":        "TypingPhase",
		"message":      "string",
		"progress":     "number",
		"secondsLeft":  "number",
		"targetWindow": "string",
	}
	for name, ty := range wantTypes {
		re := regexp.MustCompile(`(?m)^\s*` + name + `\??\s*:\s*([^;\n]+?)\s*;`)
		m := re.FindStringSubmatch(body[1])
		if m == nil {
			t.Errorf("types.ts 的 TypingStatus 里读不出字段 %q 的类型", name)
			continue
		}
		if fieldType := strings.TrimSpace(m[1]); fieldType != ty {
			t.Errorf("types.ts 的 %s 类型 = %q, want %q", name, fieldType, ty)
		}
	}
}

// OcrResult 的 JSON 键以 ocr.Result 的 tag 为准: 前端靠 text/language/warning 三个键
// 展示结果。Go 端带 omitempty 的键在前端必须声明为可选, 否则类型检查说"必有"而运行时
// 读到 undefined。见 docs/behavior-contract.md「行为契约（冻结，改动需双端同步）」
func TestFrontendTypesOcrResultFields(t *testing.T) {
	body := tsOcrBodyRE.FindStringSubmatch(repoFile(t, "frontend", "src", "types.ts"))
	if body == nil {
		t.Fatal("frontend/src/types.ts 里找不到 export interface OcrResult")
	}
	got := map[string]bool{} // 键 -> 是否可选
	for _, m := range regexp.MustCompile(`(?m)^\s*([A-Za-z_][A-Za-z0-9_]*)(\?)?\s*:`).FindAllStringSubmatch(body[1], -1) {
		got[m[1]] = m[2] == "?"
	}
	rt := reflect.TypeOf(ocr.Result{})
	want := map[string]bool{}
	for i := 0; i < rt.NumField(); i++ {
		tag := rt.Field(i).Tag.Get("json")
		name, opts, _ := strings.Cut(tag, ",")
		if name == "" || name == "-" {
			t.Fatalf("ocr.Result.%s 缺少 json tag", rt.Field(i).Name)
		}
		want[name] = strings.Contains(opts, "omitempty")
	}
	for name, optional := range want {
		gotOptional, ok := got[name]
		if !ok {
			t.Errorf("types.ts 的 OcrResult 缺少字段 %q (Go 端有这个 JSON 键)", name)
		} else if gotOptional != optional {
			t.Errorf("types.ts 的 OcrResult.%s 可选性 = %v, Go 端 omitempty = %v", name, gotOptional, optional)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("types.ts 的 OcrResult 多出字段 %q (Go 端没有这个 JSON 键)", name)
		}
	}
}

// phase 取值对着 internal/typing 的常量声明核。前端多一个取值, 界面会进入
// 一个后端永不产生的分支; 少一个取值, 该 phase 的样式与终止判断全部失效
func TestFrontendTypesPhaseValues(t *testing.T) {
	body := tsPhaseBodyRE.FindStringSubmatch(repoFile(t, "frontend", "src", "types.ts"))
	if body == nil {
		t.Fatal("frontend/src/types.ts 里找不到 export type TypingPhase")
	}
	got := map[string]bool{}
	for _, p := range tsPhaseLitRE.FindAllStringSubmatch(body[1], -1) {
		got[p[1]] = true
	}

	want := map[string]bool{}
	for _, p := range goPhaseDeclRE.FindAllStringSubmatch(packageGoSource(t, "internal", "typing"), -1) {
		want[p[1]] = true
	}
	if len(want) == 0 {
		t.Fatal("internal/typing 包里找不到 TypingPhase 常量声明")
	}
	for p := range want {
		if !got[p] {
			t.Errorf("types.ts 的 TypingPhase 缺少取值 %q (Go 端有这个 phase)", p)
		}
	}
	for p := range got {
		if !want[p] {
			t.Errorf("types.ts 的 TypingPhase 多出取值 %q (Go 端没有这个 phase)", p)
		}
	}
}

// 倒计时那句在仓库里有三份(后端 msgCountdownFormat、typing/contract_test.go 的字面量、
// 前端为了不等第一次轮询自己拼的这份); 前端这份此前只有弱断言, 长破折号换成短横线
// 或删掉"秒"后的空格照样绿。现在插值归一成 %d 后与后端格式串逐字比较, 差一个字符就红。
// 见 docs/behavior-contract.md「行为契约（冻结，改动需双端同步）」
func TestFrontendCountdownMessageMirrorsGo(t *testing.T) {
	src := repoFile(t, "frontend", "src", "composables", "useTypingTask.ts")
	lit := tsCountdownLitRE.FindStringSubmatch(src)
	if lit == nil {
		t.Fatal("useTypingTask.ts 里找不到含倒计时文案的反引号模板串")
	}
	wants := goCountdownFormatRE.FindAllStringSubmatch(packageGoSource(t, "internal", "typing"), -1)
	if len(wants) != 1 {
		t.Fatalf("internal/typing 包里 msgCountdownFormat 的字面量应恰好 1 处, 实际 %d 处: 取到的值不可信", len(wants))
	}
	want := wants[0]
	if got := tsInterpRE.ReplaceAllString(lit[1], "%d"); got != want[1] {
		t.Errorf("前端倒计时文案与后端不一致:\n  前端(插值归一后): %q\n  后端: %q", got, want[1])
	}
}

// 倒计时秒数的取值区间两端各存一份: 后端 Start 当场拒绝区间外的值, 前端滑块把区间
// 限制成同一个。只改一端时两边的编译与测试都不会失败, 界面却会递上一个后端拒收的
// 秒数(白等一个倒计时再看到报错)。见 docs/behavior-contract.md「行为契约（冻结，改动需双端同步）」
func TestCountdownRangeMirrorsGo(t *testing.T) {
	tag := regexp.MustCompile(`<input[^>]*type="range"[^>]*>`).FindString(repoFile(t, "frontend", "src", "App.vue"))
	if tag == "" {
		t.Fatal("App.vue 里找不到延迟滑块(type=\"range\")")
	}
	min := regexp.MustCompile(`\bmin="(\d+)"`).FindStringSubmatch(tag)
	max := regexp.MustCompile(`\bmax="(\d+)"`).FindStringSubmatch(tag)
	if min == nil || max == nil {
		t.Fatalf("延迟滑块缺 min/max: %s", tag)
	}
	src := packageGoSource(t, "internal", "typing")
	// 两侧都要求"恰好一处": 出现两处时取到的值不可信, 宁可红也不猜
	goMin := regexp.MustCompile(`(?m)^\s*minCountdownSec\s*=\s*(\d+)`).FindAllStringSubmatch(src, -1)
	goMax := regexp.MustCompile(`(?m)^\s*maxCountdownSec\s*=\s*(\d+)`).FindAllStringSubmatch(src, -1)
	if len(goMin) != 1 || len(goMax) != 1 {
		t.Fatalf("internal/typing 里 min/maxCountdownSec 应各恰好 1 处, 实际 %d/%d 处", len(goMin), len(goMax))
	}
	if min[1] != goMin[0][1] || max[1] != goMax[0][1] {
		t.Errorf("前端滑块区间 = %s~%s, 后端拒绝区间 = %s~%s: 两者必须一致",
			min[1], max[1], goMin[0][1], goMax[0][1])
	}
}

// "已取消"前端也有一份(取消时先给即时反馈), 后端 msgCancelled 才是权威。两份走散时
// 界面上一处说"已取消"、回读到的终态又是别的字, 而这种漂移没有任何编译器拦得住。
// 见 docs/behavior-contract.md「行为契约（冻结，改动需双端同步）」
func TestFrontendCancelMessageMirrorsGo(t *testing.T) {
	src := repoFile(t, "frontend", "src", "composables", "useTypingTask.ts")
	m := regexp.MustCompile(`phase: 'cancel', message: '([^']*)'`).FindStringSubmatch(src)
	if m == nil {
		t.Fatal("useTypingTask.ts 里找不到 cancel 那句的文案")
	}
	wants := regexp.MustCompile(`(?m)^\s*msgCancelled\s*=\s*"([^"]*)"`).
		FindAllStringSubmatch(packageGoSource(t, "internal", "typing"), -1)
	if len(wants) != 1 {
		t.Fatalf("internal/typing 里 msgCancelled 的字面量应恰好 1 处, 实际 %d 处: 取到的值不可信", len(wants))
	}
	if m[1] != wants[0][1] {
		t.Errorf("前端取消文案 = %q, 后端 msgCancelled = %q: 两者必须一致", m[1], wants[0][1])
	}
}

// 标题栏置顶按钮的标签同属冻结文案, 而它只在前端出现 —— 没有后端常量可比对, 所以
// 这里用字面量钉住, 理由与 internal/typing 那份冻结文案逐字表相同。
// 见 docs/behavior-contract.md「行为契约（冻结，改动需双端同步）」
func TestFrontendPinLabelsFrozen(t *testing.T) {
	want := "pinned ? '取消置顶' : '置顶'"
	if vue := repoFile(t, "frontend", "src", "App.vue"); !strings.Contains(vue, want) {
		t.Errorf("App.vue 的置顶标签已漂移, 冻结写法是 %q", want)
	}
}

// 主题的存储键写在两处(首帧内联脚本读、useTheme 写), 走散症状是"切换过主题、重启又
// 变回系统主题"; 内联脚本还必须排在入口脚本之前, 挪进 Vue 就等于首帧闪白。判定只许
// 有一处: useTheme 再算一遍(读存储 + 跟随系统)就多出一份会走散的逻辑。
// 见 docs/invariants.md「启动与单实例」
func TestThemeBootScriptKeepsKeyAndOrder(t *testing.T) {
	ts := repoFile(t, "frontend", "src", "composables", "useTheme.ts")
	m := regexp.MustCompile(`THEME_KEY = '([^']+)'`).FindStringSubmatch(ts)
	if m == nil {
		t.Fatal("useTheme.ts 里找不到 THEME_KEY 字面量")
	}
	if strings.Contains(ts, "localStorage.getItem") || strings.Contains(ts, "matchMedia") {
		t.Error("useTheme.ts 又自己判了一遍主题: 判定只许留在 index.html 的内联脚本里")
	}

	html := repoFile(t, "frontend", "index.html")
	boot := strings.Index(html, "localStorage.getItem('"+m[1]+"')")
	if boot < 0 {
		t.Fatalf("index.html 的防闪烁脚本没有读存储键 %q (与 useTheme.ts 不一致?)", m[1])
	}
	if !strings.Contains(html[boot:], "classList.add('dark')") {
		t.Error("index.html 的防闪烁脚本没有把 .dark 挂到 <html> 上")
	}
	entry := strings.Index(html, `<script type="module"`)
	if entry < 0 {
		t.Fatal("index.html 里找不到入口 module script")
	}
	if boot > entry {
		t.Error("防闪烁脚本必须排在入口 module script 之前, 否则首帧会闪一下")
	}
}

// ─── 前端镜像: --ui-scale 的基准宽度 ───────────────────

// 前端 --ui-scale 的基准宽度必须等于 MyGo 窗口的宽度下限: 装配层把
// WindowOptions.MinWidth 定在 540, 前端说到 540 为止不缩放。
// 见 docs/invariants.md「内容缩放与界面几何」
func TestUiScaleBaseMatchesWindowFloor(t *testing.T) {
	ts := repoFile(t, "frontend", "src", "composables", "useUiScale.ts")
	m := regexp.MustCompile(`BASE_WIDTH\s*=\s*(\d+)`).FindStringSubmatch(ts)
	if m == nil {
		t.Fatal("useUiScale.ts 里找不到 BASE_WIDTH 的字面量")
	}
	gs := regexp.MustCompile(`(?m)^\s*minWindowW\s*=\s*(\d+)`).FindAllStringSubmatch(mainSource(t), -1)
	if len(gs) != 1 {
		t.Fatalf("main.go 里 minWindowW 的字面量应恰好 1 处, 实际 %d 处: 取到的值不可信", len(gs))
	}
	if m[1] != gs[0][1] {
		t.Errorf("前端缩放基准 BASE_WIDTH = %s, MyGo 窗口宽度下限 minWindowW = %s: 两者必须一致",
			m[1], gs[0][1])
	}
}

// 截图识字、多段输入与全局快捷键的新增用户文案同属发布契约: 它们分布在 Go 包、
// 装配层与 Vue/TS 前端, 任何一处被改写都会让界面提示与行为契约文档脱节。
// 见 docs/behavior-contract.md「截图识字、多段输入与快捷键文案」
func TestQueueOcrAndHotkeyLiteralsFrozen(t *testing.T) {
	typingSrc := packageGoSource(t, "internal", "typing")
	for _, want := range []string{
		`ContinueHotkeyLabel = "Ctrl+Alt+Enter"`,
		`"第 %d 段无内容可输入"`,
		`"第 %d 段输入完成，请点击下一个输入框后按 "`,
		`"焦点仍在 Type：请先点击下一个输入框，再按 "`,
		`"当前没有等待继续的多段输入"`,
	} {
		if !strings.Contains(typingSrc, want) {
			t.Errorf("internal/typing 缺少冻结文案片段 %q", want)
		}
	}

	ocrSrc := packageGoSource(t, "internal", "ocr")
	for _, want := range []string{
		`"图片内容为空"`,
		`"图片超过 20 MiB 上限"`,
		`"不支持的图片格式"`,
		`"Windows OCR 不可用"`,
		`"未安装 OCR 语言包"`,
		`"指定的 OCR 语言未安装"`,
		`"OCR 识别超时"`,
		`"未识别到文字，请截取更清晰、文字更大的区域后重试。"`,
	} {
		if !strings.Contains(ocrSrc, want) {
			t.Errorf("internal/ocr 缺少冻结文案 %q", want)
		}
	}

	mainSrc := mainSource(t)
	for _, want := range []string{
		`"请先选择要识别的截图"`,
		`"图片数据格式不正确"`,
		`"图片数据无法读取, 请重新截图或选择图片"`,
	} {
		if !strings.Contains(mainSrc, want) {
			t.Errorf("cmd/type/main.go 缺少冻结文案 %q", want)
		}
	}

	appVue := repoFile(t, "frontend", "src", "App.vue")
	for _, want := range []string{
		`继续下一段（快捷键 Ctrl+Alt+Enter）`,
		`全局快捷键暂不可用，请点击「继续下一段」。`,
	} {
		if !strings.Contains(appVue, want) {
			t.Errorf("frontend/src/App.vue 缺少冻结文案 %q", want)
		}
	}

	inputTs := repoFile(t, "frontend", "src", "ocrInput.ts")
	for _, want := range []string{
		`不支持的图片格式，请使用 PNG、JPEG、BMP、GIF 或 TIFF 截图`,
		`图片内容为空`,
		`图片过大，上限为 20 MB`,
		`读取图片失败`,
	} {
		if !strings.Contains(inputTs, want) {
			t.Errorf("frontend/src/ocrInput.ts 缺少冻结文案 %q", want)
		}
	}
}
