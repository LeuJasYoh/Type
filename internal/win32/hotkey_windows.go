//go:build windows && (amd64 || arm64)

// ─── 全局快捷键 (专用消息线程) ─────────────────────────
// 在独立加锁的 OS 线程上注册并泵取 WM_HOTKEY, 不占用 mygo/WebView2 的消息循环。

package win32

import (
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// 修饰键与虚拟键常量, 供调用方按位组合后传给 NewGlobalHotkey。
// MOD_NOREPEAT 由调用方按需并入 mods; 无论是否并入, Events 都会合并重复通知。
const (
	MOD_ALT      = 0x0001
	MOD_CONTROL  = 0x0002
	MOD_SHIFT    = 0x0004
	MOD_WIN      = 0x0008
	MOD_NOREPEAT = 0x4000
	VK_RETURN    = 0x0D
)

const (
	hotkeyID             = 1
	hotkeyWMHotkey       = 0x0312
	hotkeyWMQuit         = 0x0012
	hotkeyPMNoRemove     = 0x0000
	hotkeyAllowedMods    = MOD_ALT | MOD_CONTROL | MOD_SHIFT | MOD_WIN | MOD_NOREPEAT
	hotkeyMaxVirtualKey  = 0xFE
	hotkeyErrInvalidArgs = syscall.Errno(87) // ERROR_INVALID_PARAMETER
)

var (
	procRegisterHotKey     = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey   = user32.NewProc("UnregisterHotKey")
	procGetMessageW        = user32.NewProc("GetMessageW")
	procPeekMessageHotkey  = user32.NewProc("PeekMessageW")
	procPostThreadMessageW = user32.NewProc("PostThreadMessageW")
	procGetCurrentThreadID = kernel32.NewProc("GetCurrentThreadId")
)

// hotkeyMSG 是 Win32 MSG 的 64 位布局(48 字节), 只读取 message/wParam。
// 与 win32_inject_readback_test.go 里的 injectMsg 同构, 这里独立声明供产品代码使用。
type hotkeyMSG struct {
	hwnd    uintptr
	message uint32
	_       uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      hotkeyPoint
}

type hotkeyPoint struct {
	x, y int32
}

// GlobalHotkey 是一个系统级全局热键; 必须用 NewGlobalHotkey 创建。
// Start 在专用消息线程注册并同步返回结果, Stop 反注册、退出线程并等待退出。
// Start/Stop 可被并发调用并可反复 Start→Stop→Start; Events 通道跨重启复用且不关闭。
type GlobalHotkey struct {
	mods   uint32
	vk     uint32
	events chan struct{}

	mu       sync.Mutex
	running  bool
	threadID uint32
	done     chan struct{}
}

// NewGlobalHotkey 构造热键(尚未注册); mods 为 MOD_* 按位或, vk 为虚拟键码。
// 例如默认组合 Ctrl+Alt+Enter: NewGlobalHotkey(MOD_CONTROL|MOD_ALT|MOD_NOREPEAT, VK_RETURN)。
func NewGlobalHotkey(mods uint32, vk uint32) *GlobalHotkey {
	return &GlobalHotkey{mods: mods, vk: vk, events: make(chan struct{}, 1)}
}

// Events 返回触发通知通道: 每次热键触发投递一个空 struct{}, 缓冲 1,
// 来不及消费的重复触发被合并(丢弃), 发送永不阻塞消息线程。通道不随 Stop 关闭。
func (h *GlobalHotkey) Events() <-chan struct{} { return h.events }

type hotkeyStarted struct {
	threadID uint32
	err      error
}

// Start 在专用消息线程上注册热键并等待注册结果; 已运行时直接返回 nil 且不重复注册。
// 注册失败返回包装了 Win32 错误码的 error, 可用 errors.Is 匹配 syscall.Errno。
// vk 为 0 或超出 1..254、或 mods 含未定义的修饰位时, 不进入 Win32 调用, 直接返回
// ERROR_INVALID_PARAMETER(87): 部分 Windows 版本对 vk=0 也会报注册成功, 必须自己挡住。
func (h *GlobalHotkey) Start() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.running {
		return nil
	}
	if h.vk == 0 || h.vk > hotkeyMaxVirtualKey {
		return hotkeyError(h.mods, h.vk, hotkeyErrInvalidArgs)
	}
	if h.mods & ^uint32(hotkeyAllowedMods) != 0 {
		return hotkeyError(h.mods, h.vk, hotkeyErrInvalidArgs)
	}

	ready := make(chan hotkeyStarted, 1)
	done := make(chan struct{})
	go h.run(ready, done)

	res := <-ready
	if res.err != nil {
		<-done // 等专用线程完全退出, 不留半成品
		return res.err
	}
	h.running = true
	h.threadID = res.threadID
	h.done = done
	return nil
}

// run 是专用消息线程的主体: LockOSThread 后注册热键, 再泵 GetMessageW。
// RegisterHotKey 与 UnregisterHotKey 都在这一条线程上执行, 满足 Win32 的同线程要求。
func (h *GlobalHotkey) run(ready chan<- hotkeyStarted, done chan<- struct{}) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(done)

	var msg hotkeyMSG
	// 先碰一次队列, 确保本线程消息队列已建立: WM_HOTKEY 与 WM_QUIT 都投到这里
	procPeekMessageHotkey.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, hotkeyPMNoRemove)
	tid, _, _ := procGetCurrentThreadID.Call()

	ret, _, lastErr := procRegisterHotKey.Call(0, uintptr(hotkeyID), uintptr(h.mods), uintptr(h.vk))
	if ret == 0 {
		ready <- hotkeyStarted{err: hotkeyRegisterError(h.mods, h.vk, lastErr)}
		return
	}
	defer procUnregisterHotKey.Call(0, uintptr(hotkeyID))
	ready <- hotkeyStarted{threadID: uint32(tid)}

	for {
		var m hotkeyMSG
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return // 0 = WM_QUIT(Stop 唤醒), -1 = GetMessageW 出错
		}
		if m.message == hotkeyWMHotkey && m.wParam == hotkeyID {
			select {
			case h.events <- struct{}{}:
			default: // 缓冲已满: 合并本次重复触发
			}
		}
	}
}

// Stop 反注册热键并等待专用线程退出; 未启动或已停止时为空操作。
// 返回前会清空通道里停止前残留的未读通知, 此后不会再有该实例的通知入队。
func (h *GlobalHotkey) Stop() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.running {
		return
	}

	done, tid := h.done, h.threadID
	// 用 WM_QUIT 唤醒阻塞在 GetMessageW 的线程; 队列暂时满等投递失败时短暂重试,
	// 若线程已自行退出则直接收尾, 不会卡在等待上。
	for {
		if ret, _, _ := procPostThreadMessageW.Call(uintptr(tid), hotkeyWMQuit, 0, 0); ret != 0 {
			break
		}
		select {
		case <-done:
			// 线程已经退出, 无需再投递
		default:
			time.Sleep(time.Millisecond)
			continue
		}
		break
	}
	<-done

	h.running = false
	h.threadID = 0
	h.done = nil
	// 丢弃停止前已入队但尚未被消费的残留通知, 保证 Stop 返回后读不到旧触发
	select {
	case <-h.events:
	default:
	}
}

// hotkeyRegisterError 把 RegisterHotKey 的失败整理成带错误码的 error, 并保留
// syscall.Errno 供 errors.Is 判断(例如 1409 = ERROR_HOTKEY_ALREADY_REGISTERED)。
func hotkeyRegisterError(mods, vk uint32, lastErr error) error {
	if errno, ok := lastErr.(syscall.Errno); ok {
		return hotkeyError(mods, vk, errno)
	}
	return hotkeyError(mods, vk, syscall.Errno(0))
}

// hotkeyError 统一错误文本: 调用方与日志都能看到是 RegisterHotKey、哪个组合、哪个错误码。
func hotkeyError(mods, vk uint32, code syscall.Errno) error {
	return fmt.Errorf("win32: RegisterHotKey(mods=0x%X, vk=0x%X) 失败: Win32 错误 %d: %w",
		mods, vk, uint32(code), code)
}
