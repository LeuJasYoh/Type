//go:build windows && (amd64 || arm64)

// ─── 全局快捷键测试 (真实 RegisterHotKey + SendInput) ───

package win32

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

const (
	hotkeyTestVKLCONTROL = 0xA2
	hotkeyTestVKLMENU    = 0xA4
	hotkeyTestVKLSHIFT   = 0xA0

	hotkeyErrAlreadyRegistered = 1409 // ERROR_HOTKEY_ALREADY_REGISTERED
)

// hotkeyTestCombos 是测试候选组合: 从 Ctrl+Alt+Shift+F11 起逐级退让, 都是罕见组合,
// 避免与用户或其他程序的全局热键撞车; 某个已被占用就换下一个。
var hotkeyTestCombos = []struct {
	mods uint32
	vk   uint32
}{
	{MOD_CONTROL | MOD_ALT | MOD_SHIFT | MOD_NOREPEAT, 0x7A}, // F11
	{MOD_CONTROL | MOD_ALT | MOD_SHIFT | MOD_NOREPEAT, 0x79}, // F10
	{MOD_CONTROL | MOD_ALT | MOD_SHIFT | MOD_NOREPEAT, 0x78}, // F9
	{MOD_CONTROL | MOD_ALT | MOD_SHIFT | MOD_NOREPEAT, 0x77}, // F8
	{MOD_CONTROL | MOD_ALT | MOD_SHIFT | MOD_NOREPEAT, 0x76}, // F7
	{MOD_CONTROL | MOD_ALT | MOD_SHIFT | MOD_NOREPEAT, 0x75}, // F6
}

// startHotkeyForTest 注册并启动一个测试热键, 返回时保证 Start 成功。
// 候选全被外部程序占用时跳过(只影响依赖真实注册的用例), 并以 Cleanup 兜底 Stop。
func startHotkeyForTest(t *testing.T) *GlobalHotkey {
	t.Helper()
	for _, c := range hotkeyTestCombos {
		h := NewGlobalHotkey(c.mods, c.vk)
		err := h.Start()
		if err == nil {
			t.Cleanup(h.Stop)
			return h
		}
		if !errors.Is(err, syscall.Errno(hotkeyErrAlreadyRegistered)) {
			t.Fatalf("Start(mods=0x%X, vk=0x%X) 意外失败: %v", c.mods, c.vk, err)
		}
	}
	t.Skip("候选测试热键组合均已被其他程序占用, 跳过依赖真实注册的用例")
	return nil
}

// hotkeyTestChord 用真实 SendInput 注入一次 mods+vk 的按下/抬起序列:
// 先按修饰键, 再按主键, 抬起主键, 最后逆序抬起修饰键。
// 返回 false 表示系统未接受注入(锁屏/非交互桌面/UIPI 拦截等), 由调用方按环境前提处理。
func hotkeyTestChord(mods, vk uint32) bool {
	downs := make([]input, 0, 4)
	ups := make([]input, 0, 4)
	for _, m := range []struct {
		mod uint32
		vk  uint16
	}{
		{MOD_CONTROL, hotkeyTestVKLCONTROL},
		{MOD_ALT, hotkeyTestVKLMENU},
		{MOD_SHIFT, hotkeyTestVKLSHIFT},
	} {
		if mods&m.mod == 0 {
			continue
		}
		downs = append(downs, input{_type: inputKeyboard, ki: keybdInput{wVk: m.vk}})
		// ups 逆序拼接: 后按下的修饰键先抬起
		ups = append([]input{{_type: inputKeyboard, ki: keybdInput{wVk: m.vk, dwFlags: keyeventfKeyUp}}}, ups...)
	}

	events := make([]input, 0, len(downs)+len(ups)+2)
	events = append(events, downs...)
	events = append(events, input{_type: inputKeyboard, ki: keybdInput{wVk: uint16(vk)}})
	events = append(events, input{_type: inputKeyboard, ki: keybdInput{wVk: uint16(vk), dwFlags: keyeventfKeyUp}})
	events = append(events, ups...)
	if sendInput(events) == uint32(len(events)) {
		return true
	}
	// 部分接受时把可能已按下的键全部抬起, 避免修饰键卡在按下状态
	cleanup := []input{{_type: inputKeyboard, ki: keybdInput{wVk: uint16(vk), dwFlags: keyeventfKeyUp}}}
	cleanup = append(cleanup, ups...)
	sendInput(cleanup)
	return false
}

// injectHotkeyChordForTest 注入一次测试组合键; SendInput 不可用时本机跳过、CI 必红。
func injectHotkeyChordForTest(t *testing.T, mods, vk uint32) {
	t.Helper()
	// SendInput 把按键排进前台线程的输入队列。前台是本会话权限更高的 harness
	// 窗口时, 注入会被系统静默丢弃: 返回值仍是 8/8, 但 GetAsyncKeyState 为 0
	// 且收不到 WM_HOTKEY(本机实测, 符合 UIPI 拦截特征)。所以这里像注入读回测试
	// 一样, 先把自己的可见窗口置前并确认焦点, 再注入并泵掉前台消息; 这是夹具的
	// 环境前提, 不是热键本身要求前台: 真实键盘输入在任意前台窗口下都会触发已注册热键。
	focusHotkeyTarget(t)
	if !hotkeyTestChord(mods, vk) {
		skipOrFailInCI(t, "SendInput 未能注入测试组合键(非交互桌面/锁屏/UIPI 拦截等)")
	}
	// 入队的前台按键要被取走, 系统才会匹配热键并把 WM_HOTKEY 投到注册线程。
	pumpInput(100 * time.Millisecond)
}

var hotkeyTargetSeq atomic.Uint64

// focusHotkeyTarget 建一个本进程的可见输入窗口并把前台与焦点都交给它。
// 每个窗口用唯一 tag: newTestWindow 的类名按 tag+pid 区分, 不能重名。
func focusHotkeyTarget(t *testing.T) {
	t.Helper()
	tag := fmt.Sprintf("hotkey-%d", hotkeyTargetSeq.Add(1))
	focusEdit(t, newEditControl(t, tag))
}

func waitHotkeyEvent(t *testing.T, h *GlobalHotkey, timeout time.Duration) {
	t.Helper()
	select {
	case <-h.Events():
	case <-time.After(timeout):
		t.Fatalf("等待热键通知超时(%v)", timeout)
	}
}

func expectNoHotkeyEvent(t *testing.T, h *GlobalHotkey, wait time.Duration) {
	t.Helper()
	select {
	case <-h.Events():
		t.Fatalf("不应收到热键通知, 但在 %v 内收到了", wait)
	case <-time.After(wait):
	}
}

func TestGlobalHotkeyConstantsAndMessageLayout(t *testing.T) {
	if MOD_ALT != 0x1 || MOD_CONTROL != 0x2 || MOD_SHIFT != 0x4 || MOD_NOREPEAT != 0x4000 || VK_RETURN != 0x0D {
		t.Fatalf("常量值不符: ALT=0x%X CONTROL=0x%X SHIFT=0x%X NOREPEAT=0x%X RETURN=0x%X",
			MOD_ALT, MOD_CONTROL, MOD_SHIFT, MOD_NOREPEAT, VK_RETURN)
	}
	if MOD_WIN != 0x8 {
		t.Fatalf("MOD_WIN = 0x%X, want 0x8", MOD_WIN)
	}
	h := NewGlobalHotkey(MOD_CONTROL|MOD_ALT|MOD_NOREPEAT, VK_RETURN)
	if cap(h.Events()) != 1 || len(h.Events()) != 0 {
		t.Fatalf("Events 应为容量 1、初始为空的通知通道, cap=%d len=%d", cap(h.Events()), len(h.Events()))
	}
	// GetMessageW 会按 Win32 布局写 MSG(64 位 48 字节), 字段偏移错了会读错消息号/wParam
	if got := unsafe.Sizeof(hotkeyMSG{}); got != 48 {
		t.Fatalf("hotkeyMSG 大小 = %d, want 48", got)
	}
	if got := unsafe.Offsetof(hotkeyMSG{}.message); got != 8 {
		t.Errorf("hotkeyMSG.message 偏移 = %d, want 8", got)
	}
	if got := unsafe.Offsetof(hotkeyMSG{}.wParam); got != 16 {
		t.Errorf("hotkeyMSG.wParam 偏移 = %d, want 16", got)
	}
	if got := unsafe.Offsetof(hotkeyMSG{}.lParam); got != 24 {
		t.Errorf("hotkeyMSG.lParam 偏移 = %d, want 24", got)
	}
}

func TestGlobalHotkeyUsesDedicatedMessageThread(t *testing.T) {
	runtime.LockOSThread()
	h := startHotkeyForTest(t)
	callerTID, _, _ := procGetCurrentThreadID.Call()
	h.mu.Lock()
	hotkeyTID := h.threadID
	running := h.running
	h.mu.Unlock()
	if !running || hotkeyTID == 0 {
		t.Fatalf("Start 返回后应处于运行态并记录专用线程号: running=%v threadID=%d", running, hotkeyTID)
	}
	if uint32(callerTID) == hotkeyTID {
		t.Fatalf("热键注册线程 %d 不应是调用方/测试线程 %d", hotkeyTID, callerTID)
	}
	// 触发路径跨线程: 前台测试窗口在本线程, 注册与 GetMessage 循环在专用线程
	injectHotkeyChordForTest(t, h.mods, h.vk)
	waitHotkeyEvent(t, h, 2*time.Second)
}

func TestGlobalHotkeySendInputTrigger(t *testing.T) {
	h := startHotkeyForTest(t)
	if n := len(h.Events()); n != 0 {
		t.Fatalf("刚启动时不应有残留通知, len=%d", n)
	}
	injectHotkeyChordForTest(t, h.mods, h.vk)
	waitHotkeyEvent(t, h, 2*time.Second)
	// 一次按键只产生一次通知: 抬起修饰键与主键不应再触发
	expectNoHotkeyEvent(t, h, 150*time.Millisecond)
}

func TestGlobalHotkeyConflictReportsWin32Error(t *testing.T) {
	first := startHotkeyForTest(t)
	second := NewGlobalHotkey(first.mods, first.vk)
	t.Cleanup(second.Stop)

	err := second.Start()
	if err == nil {
		t.Fatal("同一组合键已被占用, 第二个实例的 Start 应返回错误")
	}
	if !errors.Is(err, syscall.Errno(hotkeyErrAlreadyRegistered)) {
		t.Errorf("错误应能用 errors.Is 匹配 Win32 1409(ERROR_HOTKEY_ALREADY_REGISTERED), got: %v", err)
	}
	for _, want := range []string{"RegisterHotKey", "1409"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("错误文本缺少 %q: %v", want, err)
		}
	}
	// 冲突失败后原实例仍应正常工作
	injectHotkeyChordForTest(t, first.mods, first.vk)
	waitHotkeyEvent(t, first, 2*time.Second)

	// 释放后, 刚失败过的实例可重新 Start 成功
	first.Stop()
	if err := second.Start(); err != nil {
		t.Fatalf("释放冲突后 second.Start() = %v, want nil", err)
	}
	injectHotkeyChordForTest(t, second.mods, second.vk)
	waitHotkeyEvent(t, second, 2*time.Second)
}

func TestGlobalHotkeyStopIdempotentAndSilentAfterStop(t *testing.T) {
	// 未启动的实例 Stop 是空操作
	never := NewGlobalHotkey(MOD_CONTROL|MOD_ALT|MOD_NOREPEAT, VK_RETURN)
	never.Stop()

	h := startHotkeyForTest(t)
	h.Stop()
	h.Stop() // 重复 Stop 不阻塞、不 panic

	// 停止后再按同一组合键不应收到通知(已反注册)
	injectHotkeyChordForTest(t, h.mods, h.vk)
	expectNoHotkeyEvent(t, h, 300*time.Millisecond)

	// Stop 后同一实例可再次 Start 并重新触发
	if err := h.Start(); err != nil {
		t.Fatalf("Stop 后 Start: %v", err)
	}
	injectHotkeyChordForTest(t, h.mods, h.vk)
	waitHotkeyEvent(t, h, 2*time.Second)
	h.Stop()
}

func TestGlobalHotkeyStopDropsPendingNotification(t *testing.T) {
	h := startHotkeyForTest(t)
	injectHotkeyChordForTest(t, h.mods, h.vk)

	deadline := time.Now().Add(2 * time.Second)
	for len(h.Events()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("等待热键通知入队超时")
		}
		time.Sleep(5 * time.Millisecond)
	}
	// 通知已入队但还没被读走: Stop 应清掉它, 返回后读不到旧触发
	h.Stop()
	if n := len(h.Events()); n != 0 {
		t.Fatalf("Stop 返回后仍有 %d 条残留通知", n)
	}
	expectNoHotkeyEvent(t, h, 150*time.Millisecond)
}

func TestGlobalHotkeyCoalescesRapidTriggers(t *testing.T) {
	h := startHotkeyForTest(t)
	// 连续注入两次且期间不读通道: 两次通知应合并为一条
	injectHotkeyChordForTest(t, h.mods, h.vk)
	injectHotkeyChordForTest(t, h.mods, h.vk)

	deadline := time.Now().Add(2 * time.Second)
	for len(h.Events()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("等待第一次通知入队超时")
		}
		time.Sleep(5 * time.Millisecond)
	}
	// 留足时间让第二条 WM_HOTKEY 被消息线程处理(缓冲满, 被丢弃)
	time.Sleep(300 * time.Millisecond)
	select {
	case <-h.Events():
	default:
		t.Fatal("通道里应有一条合并后的通知")
	}
	expectNoHotkeyEvent(t, h, 250*time.Millisecond)
}

func TestGlobalHotkeyStartRejectsInvalidCombo(t *testing.T) {
	for _, c := range []struct {
		name     string
		mods, vk uint32
	}{
		{"vk=0", 0, 0},
		{"vk=0 带修饰键", MOD_CONTROL | MOD_ALT, 0},
		{"vk 超出取值范围", MOD_CONTROL, 0xFF},
		{"mods 含未知高位", MOD_CONTROL | 0x8000, VK_RETURN},
		{"mods 含未定义低位", 0x0010, VK_RETURN},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := NewGlobalHotkey(c.mods, c.vk)
			t.Cleanup(h.Stop)

			err := h.Start()
			if err == nil {
				t.Fatal("无效组合的 Start 应失败")
			}
			if !errors.Is(err, syscall.Errno(87)) {
				t.Errorf("无效组合应能用 errors.Is 匹配 Win32 87(ERROR_INVALID_PARAMETER), got: %v", err)
			}
			if !strings.Contains(err.Error(), "RegisterHotKey") || !strings.Contains(err.Error(), "Win32 错误 87") {
				t.Errorf("错误应说明 RegisterHotKey 失败并带 Win32 错误码 87: %v", err)
			}
			if h.running || len(h.Events()) != 0 {
				t.Errorf("参数校验失败后不应处于运行态或产生通知: running=%v len=%d", h.running, len(h.Events()))
			}
			// 失败后实例未处于运行态: 再次 Start 仍报错, Stop 无副作用
			if err2 := h.Start(); err2 == nil {
				t.Error("无效组合再次 Start 仍应失败")
			}
			h.Stop()
		})
	}
}

func TestGlobalHotkeyRestartCyclesNoGoroutineLeak(t *testing.T) {
	h := startHotkeyForTest(t)
	// 预热一次完整 Stop→Start, 排除 runtime 惰性 goroutine 与系统线程的干扰
	h.Stop()
	if err := h.Start(); err != nil {
		t.Fatalf("预热重启失败: %v", err)
	}
	time.Sleep(20 * time.Millisecond)
	runtime.GC()
	base := runtime.NumGoroutine()

	for i := 0; i < 10; i++ {
		injectHotkeyChordForTest(t, h.mods, h.vk)
		waitHotkeyEvent(t, h, 2*time.Second)
		h.Stop()
		if n := len(h.Events()); n != 0 {
			t.Fatalf("第 %d 轮 Stop 后残留 %d 条通知", i, n)
		}
		if err := h.Start(); err != nil {
			t.Fatalf("第 %d 轮重启失败: %v", i, err)
		}
	}
	h.Stop()

	deadline := time.Now().Add(2 * time.Second)
	for {
		runtime.GC()
		after := runtime.NumGoroutine()
		if after <= base+2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("10 轮 Start/Stop 后 goroutine 数 %d 未回落到基线 %d 附近, 疑似泄漏", after, base)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestGlobalHotkeyConcurrentStartStop(t *testing.T) {
	h := startHotkeyForTest(t)
	h.Stop()

	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				if err := h.Start(); err != nil {
					t.Errorf("并发 Start 失败: %v", err)
					return
				}
				h.Stop()
			}
		}()
	}
	wg.Wait()
	h.Stop()

	if err := h.Start(); err != nil {
		t.Fatalf("并发 Start/Stop 后重新 Start: %v", err)
	}
	injectHotkeyChordForTest(t, h.mods, h.vk)
	waitHotkeyEvent(t, h, 2*time.Second)
	h.Stop()
}
