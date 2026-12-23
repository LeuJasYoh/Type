//go:build windows && (amd64 || arm64)

// 装配层: MyGo 接管窗口与页面, 平台能力注入业务层。
// 仅 64 位: INPUT 结构体的手工填充(40 字节)仅匹配 64 位 ABI, 386 下 SendInput
// 会静默注入乱码, 因此直接禁止 32 位编译。
package main

import (
	"encoding/base64"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/LeuJasYoh/type/internal/ocr"
	"github.com/LeuJasYoh/type/internal/typing"
	"github.com/LeuJasYoh/type/internal/web"
	"github.com/LeuJasYoh/type/internal/win32"

	"github.com/egoist/mygo"
)

var version = "2.0.2"

// 窗口的设计尺寸(DIP)。Width/Height 是客户区尺寸, Min/Max 给 FitContent 兜界。
// minWindowW 同时是前端 --ui-scale 的基准宽度, 由契约测试双端核对。
const (
	minWindowW = 540
	minWindowH = 480
	maxWindowW = 648
	maxWindowH = 540
)

// preloadShim 把 MyGo 的 Service.Method 调用映射回冻结的 window.* 全局函数。
// 注入发生在 document start、window.mygo 就绪之后, 前端产物因此一字节不改。
const preloadShim = `
window.startTyping = function(){ return window.mygo.call.apply(window.mygo, ["Type.StartTyping"].concat(Array.prototype.slice.call(arguments))); };
window.cancelTyping = function(){ return window.mygo.call("Type.CancelTyping"); };
window.toggleTopmost = function(){ return window.mygo.call("Type.ToggleTopmost"); };
window.getTopmost = function(){ return window.mygo.call("Type.GetTopmost"); };
window.getTypingStatus = function(){ return window.mygo.call("Type.GetTypingStatus"); };
window.startQueueTyping = function(){ return window.mygo.call.apply(window.mygo, ["Type.StartQueueTyping"].concat(Array.prototype.slice.call(arguments))); };
window.continueTyping = function(){ return window.mygo.call("Type.ContinueTyping"); };
window.getOcrLanguages = function(){ return window.mygo.call("Type.GetOcrLanguages"); };
window.recognizeImage = function(){ return window.mygo.call.apply(window.mygo, ["Type.RecognizeImage"].concat(Array.prototype.slice.call(arguments))); };
window.getHotkeyStatus = function(){ return window.mygo.call("Type.GetHotkeyStatus"); };
`

// typeService 是前端可调用的绑定服务。Bind 必须早于 App.Run, 而窗口到
// WhenReady 才存在, 所以依赖在 attach 里补齐, 方法先查就绪再转发。
type typeService struct {
	mu         sync.Mutex
	svc        *typing.TypingService
	win        *mygo.Window
	ocr        *ocr.Service
	hotkey     *win32.GlobalHotkey
	hotkeyStop chan struct{}
	hotkeyErr  string
}

func (s *typeService) attach(win *mygo.Window) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.win = win
	// 前台探测带自身窗口句柄, 用于"焦点仍在 Type 自身"的判定。
	s.svc = typing.NewTypingService(win32.Injector{}, win32.Clipboard{},
		win32.Foreground{HWND: win.NativeHandle()})
	s.ocr = ocr.New()

	// 全局热键是"继续下一段"的便捷入口, 不是唯一入口: 组合被其他程序占用时
	// 只记录状态供界面提示, 用户仍可点按钮继续, 应用照常启动。
	// 注册在独立消息线程上, 不占用 WebView2 主消息循环。
	h := win32.NewGlobalHotkey(win32.MOD_CONTROL|win32.MOD_ALT|win32.MOD_NOREPEAT, win32.VK_RETURN)
	if err := h.Start(); err != nil {
		s.hotkeyErr = err.Error()
	} else {
		s.hotkey = h
		stop := make(chan struct{})
		s.hotkeyStop = stop
		svc := s.svc
		go func() {
			for {
				select {
				case <-h.Events():
					// 只有 waiting 阶段接受继续; 其余阶段忽略, 连按也不会自动放行后续段。
					_, _ = svc.ContinueQueue()
				case <-stop:
					return
				}
			}
		}()
	}
}

func (s *typeService) service() (*typing.TypingService, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.svc == nil {
		return nil, fmt.Errorf("界面尚未就绪")
	}
	return s.svc, nil
}

func (s *typeService) window() (*mygo.Window, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.win == nil {
		return nil, fmt.Errorf("界面尚未就绪")
	}
	return s.win, nil
}

func (s *typeService) ocrService() (*ocr.Service, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ocr == nil {
		return nil, fmt.Errorf("界面尚未就绪")
	}
	return s.ocr, nil
}

// 以下方法对应冻结的跨端绑定名, 参数顺序与返回类型由 contract_test.go 钉住。

func (s *typeService) StartTyping(text string, delay int, forceRaw bool, textDirect bool) (string, error) {
	svc, err := s.service()
	if err != nil {
		return "", err
	}
	return svc.Start(text, delay, forceRaw, textDirect)
}

func (s *typeService) CancelTyping() (string, error) {
	svc, err := s.service()
	if err != nil {
		return "", err
	}
	return svc.Cancel()
}

func (s *typeService) GetTypingStatus() (typing.TypingStatus, error) {
	svc, err := s.service()
	if err != nil {
		return typing.TypingStatus{}, err
	}
	return svc.Status(), nil
}

// StartQueueTyping 启动多段输入; 参数顺序与单段 Start 保持一致, 首参换成段列表。
func (s *typeService) StartQueueTyping(segments []string, delay int, forceRaw bool, textDirect bool) (string, error) {
	svc, err := s.service()
	if err != nil {
		return "", err
	}
	return svc.StartQueue(segments, delay, forceRaw, textDirect)
}

// ContinueTyping 供界面按钮调用, 放行多段任务当前等待的下一段。
func (s *typeService) ContinueTyping() (string, error) {
	svc, err := s.service()
	if err != nil {
		return "", err
	}
	// 界面按钮会把 Type 自己带到前台; 先由后端把焦点还给目标窗口, 再放行。
	return svc.ContinueQueueFromButton(win32.ActivateWindow)
}

// GetOcrLanguages 返回本机可用的 OCR 语言标签; 没有语言时返回空数组而不是 null,
// 前端据此渲染下拉框, null 会让 .map 直接报错。
func (s *typeService) GetOcrLanguages() ([]string, error) {
	o, err := s.ocrService()
	if err != nil {
		return nil, err
	}
	langs, err := o.Languages()
	if err != nil {
		return nil, err
	}
	if langs == nil {
		langs = []string{}
	}
	return langs, nil
}

// RecognizeImage 识别一张截图。imageDataURL 可以是 data URL, 也可以是纯 base64;
// language 为空表示自动选择。识别需要启动系统 OCR, 耗时可能达数秒; MyGo 的每次
// 绑定调用都在独立 goroutine 上执行, 不会阻塞界面线程。
func (s *typeService) RecognizeImage(imageDataURL string, language string) (ocr.Result, error) {
	o, err := s.ocrService()
	if err != nil {
		return ocr.Result{}, err
	}
	data, err := decodeImageDataURL(imageDataURL)
	if err != nil {
		return ocr.Result{}, err
	}
	return o.RecognizeWithLanguage(data, language)
}

// GetHotkeyStatus 返回空串表示全局热键已就绪; 非空时界面应隐藏/改写快捷键提示,
// 并保留"继续下一段"按钮作为退路。
func (s *typeService) GetHotkeyStatus() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.svc == nil {
		return "", fmt.Errorf("界面尚未就绪")
	}
	return s.hotkeyErr, nil
}

// decodeImageDataURL 剥掉 data URL 前缀后按 base64 解码; 不做 MIME 白名单,
// 真正的图片格式由 OCR 层按文件头校验。
func decodeImageDataURL(raw string) ([]byte, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("请先选择要识别的截图")
	}
	if strings.HasPrefix(raw, "data:") {
		comma := strings.IndexByte(raw, ',')
		if comma < 0 {
			return nil, fmt.Errorf("图片数据格式不正确")
		}
		raw = raw[comma+1:]
	}
	data, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return nil, fmt.Errorf("图片数据无法读取, 请重新截图或选择图片")
	}
	return data, nil
}

func (s *typeService) shutdown() {
	s.mu.Lock()
	svc := s.svc
	h := s.hotkey
	stop := s.hotkeyStop
	s.hotkey = nil
	s.hotkeyStop = nil
	s.mu.Unlock()
	if stop != nil {
		close(stop)
	}
	if h != nil {
		h.Stop()
	}
	if svc != nil {
		svc.Shutdown(500 * time.Millisecond)
	}
}

func (s *typeService) ToggleTopmost() (bool, error) {
	win, err := s.window()
	if err != nil {
		return false, err
	}
	win.SetAlwaysOnTop(!win.IsAlwaysOnTop())
	return win.IsAlwaysOnTop(), nil
}

func (s *typeService) GetTopmost() (bool, error) {
	win, err := s.window()
	if err != nil {
		return false, err
	}
	return win.IsAlwaysOnTop(), nil
}

func main() {
	// 单实例: 第二个实例把参数交给这里之后自行退出, 避免两个实例争抢
	// 剪贴板与键盘焦点。回调只闪任务栏, 不抢前台窗口。
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}

	// GUI 子系统没有控制台, WebView2 起不来时先给用户一句能看懂的提示。
	if !webViewAvailable() {
		win32.PromptWebView2Unusable(win32.MsgWebView2Missing)
		os.Exit(1)
	}

	svc := &typeService{}
	bindService(svc)

	mygo.App.OnSecondInstance(func(args []string, workingDir string) {
		// Type 靠前台窗口锁定注入目标, 此刻把已有窗口顶到前台会触发
		// 漂移中止或"焦点仍在 Type"; 只闪一下任务栏即可。
		if win, err := svc.window(); err == nil {
			win.FlashFrame(true)
		}
	})

	mygo.App.WhenReady(func() {
		// 控制器异步创建失败时框架可能 panic; 接住后走原生提示框。
		defer func() {
			if recover() != nil {
				win32.PromptWebView2Unusable(win32.MsgWebView2InitFailed)
				os.Exit(1)
			}
		}()

		// 启动时把页面缩放复位到 100%: 用户数据目录可能残留 per-origin zoom,
		// 让首帧就不是设计尺寸。Ctrl+滚轮仍可用, 低视口兜底保证放大后不裁切。
		// 详见 docs/invariants.md「内容缩放与界面几何」。
		pageOpts := mygo.PageOptions{
			DevTools:             devTools(),
			BackgroundThrottling: mygo.ThrottlingOff,
			PreloadScript:        preloadShim,
			ZoomFactor:           1,
		}
		if u := devURL(); u != "" {
			pageOpts.TrustedOrigins = []string{u}
		}

		win := mygo.NewWindow(mygo.WindowOptions{
			Title:          "Type " + version,
			Width:          minWindowW,
			Height:         minWindowH,
			UseContentSize: true,
			MinWidth:       minWindowW,
			MinHeight:      minWindowH,
			MaxWidth:       maxWindowW,
			MaxHeight:      maxWindowH,
			FitContent:     true,
			DisableResize:  true,
			Page:           pageOpts,
			// 页面绘制前窗口显示的颜色: 不给的话是白色, 暗色主题下会先闪一段白。
			// 两值取自 style.css 的 --bg (oklch 96.5%/16.5%), 框架按系统深浅色选一个,
			// 与页面里 prefers-color-scheme 的判定同源
			BackgroundColor: "light-dark(#edf4fd, #0c0f12)",
		})
		svc.attach(win)
		win.OnClosed(func() {
			svc.shutdown()
			mygo.App.Quit()
		})

		page := win.Page()
		if u := devURL(); u != "" {
			_ = page.LoadURL(u)
		} else {
			page.LoadHTML(web.IndexHTML, "")
		}
	})

	if err := mygo.App.Run(); err != nil {
		win32.PromptWebView2Unusable(win32.MsgWebView2InitFailed)
		os.Exit(1)
	}
}

// webViewAvailable 包住框架预检: 后端初始化异常时不让 GUI 进程静默退出。
func webViewAvailable() (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	return mygo.WebViewAvailable()
}

// bindService 复用原来的"绑定失败也要有提示"语义。Bind 出错是 panic,
// 没有 error 可判, 只能 recover。
func bindService(s *typeService) {
	defer func() {
		if recover() != nil {
			win32.PromptWebView2Unusable(win32.MsgBindFailed)
			os.Exit(1)
		}
	}()
	mygo.BindAs("Type", s)
}
