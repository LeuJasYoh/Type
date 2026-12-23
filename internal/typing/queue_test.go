package typing

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func waitPhase(t *testing.T, svc *TypingService, want TypingPhase) TypingStatus {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st := svc.Status()
		if st.Phase == want {
			return st
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("等待 phase=%s 超时, 当前状态=%+v", want, svc.Status())
	return TypingStatus{}
}

func waitSlotFree(t *testing.T, svc *TypingService) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		svc.mu.Lock()
		free := svc.prevTask == nil
		svc.mu.Unlock()
		if free {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("任务槽未及时释放")
}

func waitQueueWaitingAt(t *testing.T, svc *TypingService, segment int) TypingStatus {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st := svc.Status()
		if st.Phase == PhaseWaiting && st.SegmentIndex == segment && st.Message != msgQueueFocusSelf {
			return st
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("等待第 %d 段 waiting 超时, 当前状态=%+v", segment, svc.Status())
	return TypingStatus{}
}

func TestStartQueueValidation(t *testing.T) {
	inj := newFakeInjector()
	svc := newTestService(inj, &fakeClipboard{}, noSleep)

	if _, err := svc.StartQueue(nil, 2, false, false); err == nil || err.Error() != msgNothingToType {
		t.Fatalf("空任务应报无内容, got %v", err)
	}
	if _, err := svc.StartQueue([]string{"第一段", "\r"}, 2, false, false); err == nil || err.Error() != "第 2 段无内容可输入" {
		t.Fatalf("空段应指明段号, got %v", err)
	}
	if _, err := svc.StartQueue([]string{"a"}, 0, false, false); err == nil || err.Error() != msgDelayOutOfRange {
		t.Fatalf("越界秒数应被拒绝, got %v", err)
	}
	if svc.Status().Phase != PhaseIdle {
		t.Fatalf("校验失败不应改变状态: %+v", svc.Status())
	}
	svc.mu.Lock()
	occupied := svc.prevTask != nil
	svc.mu.Unlock()
	if occupied {
		t.Fatal("校验失败不应占任务槽")
	}
}

func TestContinueQueueFromButtonReactivatesTarget(t *testing.T) {
	inj := newFakeInjector()
	fg := &switchableForeground{id: 1, title: "记事本"}
	svc := NewTypingService(inj, &fakeClipboard{}, fg)
	svc.sleep = noSleep

	if _, err := svc.StartQueue([]string{"ab", "cd"}, 1, false, false); err != nil {
		t.Fatalf("StartQueue: %v", err)
	}
	waitQueueWaitingAt(t, svc, 1)

	// 模拟用户点击 Type 窗口里的「继续下一段」: 前台变成 Type 自身。
	fg.set(99, "Type", true)
	var activated TargetID
	if _, err := svc.ContinueQueueFromButton(func(id TargetID) bool {
		activated = id
		fg.set(1, "记事本", false)
		return true
	}); err != nil {
		t.Fatalf("ContinueQueueFromButton: %v", err)
	}
	if activated != 1 {
		t.Fatalf("按钮应激活等待前锁定的目标窗口 1, got %d", activated)
	}
	final := waitPhase(t, svc, PhaseSuccess)
	if final.SegmentsDone != 2 {
		t.Fatalf("按钮继续后应完成两段: %+v", final)
	}
	if got, want := inj.calls(), []string{"r:a", "r:b", "r:c", "r:d"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("按钮继续后的输入不对: got %v want %v", got, want)
	}
}

func TestQueueRunsSegmentsInOrderAndWaits(t *testing.T) {
	inj := newFakeInjector()
	fg := &switchableForeground{id: 1, title: "记事本"}
	svc := NewTypingService(inj, &fakeClipboard{}, fg)
	svc.sleep = noSleep

	if _, err := svc.StartQueue([]string{"ab", "cd", "ef"}, 1, false, false); err != nil {
		t.Fatalf("StartQueue: %v", err)
	}
	st := waitQueueWaitingAt(t, svc, 1)
	if st.SegmentIndex != 1 || st.SegmentCount != 3 || st.SegmentsDone != 1 || st.Progress != -1 {
		t.Fatalf("第一段等待态字段不对: %+v", st)
	}
	if st.Message != "第 1 段输入完成，请点击下一个输入框后按 Ctrl+Alt+Enter 继续" {
		t.Fatalf("等待文案不对: %q", st.Message)
	}
	if got, want := inj.calls(), []string{"r:a", "r:b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("第一段应只输入 ab: got %v", got)
	}
	// 等待期间不能重入
	if _, err := svc.Start("x", 1, false, false); err == nil || err.Error() != msgAlreadyRunning {
		t.Fatalf("等待期间 Start 应被拒绝: %v", err)
	}
	if _, err := svc.StartQueue([]string{"x"}, 1, false, false); err == nil || err.Error() != msgAlreadyRunning {
		t.Fatalf("等待期间 StartQueue 应被拒绝: %v", err)
	}

	if _, err := svc.ContinueQueue(); err != nil {
		t.Fatalf("第一次 ContinueQueue: %v", err)
	}
	st = waitQueueWaitingAt(t, svc, 2)
	if st.SegmentIndex != 2 || st.SegmentsDone != 2 {
		t.Fatalf("第二段等待态字段不对: %+v", st)
	}
	if got, want := inj.calls(), []string{"r:a", "r:b", "r:c", "r:d"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("第二段应只输入 cd: got %v", got)
	}
	if _, err := svc.ContinueQueue(); err != nil {
		t.Fatalf("第二次 ContinueQueue: %v", err)
	}
	final := waitPhase(t, svc, PhaseSuccess)
	if final.SegmentIndex != 3 || final.SegmentCount != 3 || final.SegmentsDone != 3 || final.Message != msgDone {
		t.Fatalf("终态字段不对: %+v", final)
	}
	if got, want := inj.calls(), []string{"r:a", "r:b", "r:c", "r:d", "r:e", "r:f"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("三段合计输入不对: got %v", got)
	}
	waitSlotFree(t, svc)
	if _, err := svc.ContinueQueue(); err == nil || err.Error() != msgQueueNotWaiting {
		t.Fatalf("完成后 ContinueQueue 应报错: %v", err)
	}
}

func TestContinueFocusOnSelfKeepsWaiting(t *testing.T) {
	inj := newFakeInjector()
	fg := &switchableForeground{id: 1, title: "记事本"}
	svc := NewTypingService(inj, &fakeClipboard{}, fg)
	svc.sleep = noSleep

	if _, err := svc.StartQueue([]string{"a", "b"}, 1, false, false); err != nil {
		t.Fatalf("StartQueue: %v", err)
	}
	waitPhase(t, svc, PhaseWaiting)

	fg.set(9, "Type", true)
	if _, err := svc.ContinueQueue(); err != nil {
		t.Fatalf("ContinueQueue: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if svc.Status().Message == msgQueueFocusSelf {
			break
		}
		time.Sleep(time.Millisecond)
	}
	st := svc.Status()
	if st.Phase != PhaseWaiting || st.Message != msgQueueFocusSelf {
		t.Fatalf("焦点仍在自身时应保持等待并提示: %+v", st)
	}
	if st.SegmentIndex != 1 || st.SegmentsDone != 1 {
		t.Fatalf("焦点提示仍应展示已完成段: %+v", st)
	}
	if got, want := inj.calls(), []string{"r:a"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("焦点仍在 Type 时不应输入第二段: got %v", got)
	}

	fg.set(2, "Word", false)
	if _, err := svc.ContinueQueue(); err != nil {
		t.Fatalf("第二次 ContinueQueue: %v", err)
	}
	final := waitPhase(t, svc, PhaseSuccess)
	if final.TargetWindow != "Word" || final.SegmentsDone != 2 {
		t.Fatalf("第二段应锁定新的目标窗口: %+v", final)
	}
	if got, want := inj.calls(), []string{"r:a", "r:b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("切换目标后应输入第二段: got %v", got)
	}
}

func TestQueueCancelWhileWaitingWakesTask(t *testing.T) {
	inj := newFakeInjector()
	svc := newTestService(inj, &fakeClipboard{}, noSleep)
	if _, err := svc.StartQueue([]string{"a", "b", "c"}, 1, false, false); err != nil {
		t.Fatalf("StartQueue: %v", err)
	}
	waitPhase(t, svc, PhaseWaiting)
	if _, err := svc.Cancel(); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	st := svc.Status()
	if st.Phase != PhaseCancel || st.Message != msgCancelled || st.SegmentIndex != 1 || st.SegmentCount != 3 || st.SegmentsDone != 1 {
		t.Fatalf("等待态取消应保留段信息: %+v", st)
	}
	waitSlotFree(t, svc)
	if got, want := inj.calls(), []string{"r:a"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("取消后不应继续输入: got %v", got)
	}
	if _, err := svc.ContinueQueue(); err == nil {
		t.Fatal("取消后 ContinueQueue 应报错")
	}
}

func TestQueueStopsOnInjectionFailure(t *testing.T) {
	inj := newFakeInjector()
	inj.failAfter = 1
	svc := newTestService(inj, &fakeClipboard{}, noSleep)
	if _, err := svc.StartQueue([]string{"ab", "cd"}, 1, false, false); err != nil {
		t.Fatalf("StartQueue: %v", err)
	}
	st := waitPhase(t, svc, PhaseError)
	if st.Message != msgPartialSendInput || st.SegmentsDone != 0 || st.SegmentIndex != 1 || st.SegmentCount != 2 {
		t.Fatalf("失败终态字段不对: %+v", st)
	}
	if got, want := inj.calls(), []string{"r:a"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("失败后不应继续: got %v", got)
	}
	waitSlotFree(t, svc)
}

func TestQueueStopsWhenClipboardNotRestored(t *testing.T) {
	inj := newFakeInjector()
	cb := &fakeClipboard{restoreFail: true}
	svc := newTestService(inj, cb, noSleep)
	if _, err := svc.StartQueue([]string{"中文", "第二段"}, 1, false, false); err != nil {
		t.Fatalf("StartQueue: %v", err)
	}
	st := waitPhase(t, svc, PhaseSuccess)
	if st.Message != msgClipboardNotRestored || st.SegmentsDone != 1 || st.SegmentIndex != 1 || st.SegmentCount != 2 {
		t.Fatalf("剪贴板未恢复终态字段不对: %+v", st)
	}
	if got, want := inj.calls(), []string{"V"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("剪贴板未恢复后不应继续下一段: got %v", got)
	}
	waitSlotFree(t, svc)
}

func TestContinuePendingDoesNotLeakIntoNextWait(t *testing.T) {
	inj := newFakeInjector()
	svc := newTestService(inj, &fakeClipboard{}, noSleep)
	if _, err := svc.StartQueue([]string{"a", "b", "c"}, 1, false, false); err != nil {
		t.Fatalf("StartQueue: %v", err)
	}
	waitPhase(t, svc, PhaseWaiting)
	// 连按两次: 第一次放行第二段, 第二次必须被合并, 不能把第三段也自动放行
	if _, err := svc.ContinueQueue(); err != nil {
		t.Fatalf("ContinueQueue 1: %v", err)
	}
	_, _ = svc.ContinueQueue()
	st := waitQueueWaitingAt(t, svc, 2)
	if st.SegmentIndex != 2 || st.SegmentsDone != 2 {
		t.Fatalf("应停在第二段等待态: %+v", st)
	}
	time.Sleep(50 * time.Millisecond)
	if got := svc.Status().Phase; got != PhaseWaiting {
		t.Fatalf("重复继续指令不应跨段泄漏, 当前 phase=%s", got)
	}
	if got := strings.Join(inj.calls(), ","); got != "r:a,r:b" {
		t.Fatalf("第三段不应被自动放行: %s", got)
	}
}

// 双击「继续下一段」时第二下必须在认领阶段就被挡住: 它既不能再激活一次目标,
// 也不能在第一下送达第二段后把第三段也自动放行。旧实现两下都睡 150ms 再调
// ContinueQueue, 第二下会落进第二段的等待窗口, 把整篇作文偷偷送进同一个输入框。
func TestContinueQueueFromButtonDoubleClickDoesNotAdvanceNextSegment(t *testing.T) {
	inj := newFakeInjector()
	fg := &switchableForeground{id: 1, title: "记事本"}
	svc := NewTypingService(inj, &fakeClipboard{}, fg)
	svc.sleep = time.Sleep

	if _, err := svc.StartQueue([]string{"ab", "c", "de"}, 1, false, false); err != nil {
		t.Fatalf("StartQueue: %v", err)
	}
	waitQueueWaitingAt(t, svc, 1)

	fg.set(99, "Type", true)
	activated := make(chan TargetID, 4)
	firstDone := make(chan error, 1)
	go func() {
		_, err := svc.ContinueQueueFromButton(func(id TargetID) bool {
			activated <- id
			fg.set(1, "记事本", false)
			return true
		})
		firstDone <- err
	}()
	select {
	case id := <-activated:
		if id != 1 {
			t.Fatalf("第一次点击应激活目标 1, got %d", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("第一次点击没有调用激活")
	}
	time.Sleep(30 * time.Millisecond)

	// 第二次点击发生在第一次的 150ms 激活等待之内, 必须直接合并返回。
	if res, err := svc.ContinueQueueFromButton(func(id TargetID) bool {
		activated <- id
		return true
	}); err != nil || res != "queued" {
		t.Fatalf("双击第二下应是合并的 queued, got res=%q err=%v", res, err)
	}
	if len(activated) != 0 {
		t.Fatalf("双击第二下不应再次激活目标窗口: %d", len(activated))
	}
	if err := <-firstDone; err != nil {
		t.Fatalf("第一次点击: %v", err)
	}

	st := waitQueueWaitingAt(t, svc, 2)
	if st.SegmentsDone != 2 || st.SegmentCount != 3 {
		t.Fatalf("双击后应只完成前两段并停在第二段等待: %+v", st)
	}
	time.Sleep(50 * time.Millisecond)
	if got, want := inj.calls(), []string{"r:a", "r:b", "r:c"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("第三段被双击自动放行: got %v want %v", got, want)
	}

	// 第三段仍需用户明确的一次继续指令才能送达。
	if _, err := svc.ContinueQueue(); err != nil {
		t.Fatalf("第三段 ContinueQueue: %v", err)
	}
	final := waitPhase(t, svc, PhaseSuccess)
	if final.SegmentsDone != 3 {
		t.Fatalf("第三段应最终送达: %+v", final)
	}
	if got, want := inj.calls(), []string{"r:a", "r:b", "r:c", "r:d", "r:e"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("全部输入不对: got %v want %v", got, want)
	}
	waitSlotFree(t, svc)
}

// 两段任务里双击最后一段的继续按钮: 第一下已让任务成功, 第二下在旧实现里会
// 收到「当前没有等待继续的多段输入」并被前端当成致命错误, 把成功覆盖成失败。
// 按钮路径对迟到/重复点击必须幂等成功(queued), 任务本身仍是 success。
func TestContinueQueueFromButtonDoubleClickOnLastSegmentStaysSuccess(t *testing.T) {
	inj := newFakeInjector()
	fg := &switchableForeground{id: 1, title: "记事本"}
	svc := NewTypingService(inj, &fakeClipboard{}, fg)
	svc.sleep = time.Sleep

	if _, err := svc.StartQueue([]string{"ab", "c"}, 1, false, false); err != nil {
		t.Fatalf("StartQueue: %v", err)
	}
	waitQueueWaitingAt(t, svc, 1)

	fg.set(99, "Type", true)
	activated := make(chan TargetID, 4)
	firstDone := make(chan error, 1)
	go func() {
		_, err := svc.ContinueQueueFromButton(func(id TargetID) bool {
			activated <- id
			fg.set(1, "记事本", false)
			return true
		})
		firstDone <- err
	}()
	<-activated
	time.Sleep(30 * time.Millisecond)

	if res, err := svc.ContinueQueueFromButton(func(id TargetID) bool {
		activated <- id
		return true
	}); err != nil || res != "queued" {
		t.Fatalf("最后一段双击第二下应幂等合并, got res=%q err=%v", res, err)
	}
	if err := <-firstDone; err != nil {
		t.Fatalf("第一次点击: %v", err)
	}
	if len(activated) != 0 {
		t.Fatalf("最后一段双击第二下不应再激活目标窗口")
	}

	final := waitPhase(t, svc, PhaseSuccess)
	if final.SegmentsDone != 2 || final.Message != msgDone {
		t.Fatalf("任务应成功送达两段: %+v", final)
	}
	if got, want := inj.calls(), []string{"r:a", "r:b", "r:c"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("最后一段输入不对: got %v want %v", got, want)
	}
	waitSlotFree(t, svc)
}

// 点击继续后, 按钮会先激活等待时锁定的目标窗口并等 150ms 让焦点稳定。若这
// 150ms 内用户 Alt-Tab 或被弹窗抢走前台, 旧实现会重新采样到第三个窗口并把
// 下一段直接打进去。按钮路径必须核对"自己激活的那个窗口", 不匹配就重新等待。
func TestContinueQueueFromButtonAbortsWhenTargetTakenDuringSettle(t *testing.T) {
	inj := newFakeInjector()
	fg := &switchableForeground{id: 1, title: "记事本"}
	svc := NewTypingService(inj, &fakeClipboard{}, fg)
	svc.sleep = time.Sleep

	if _, err := svc.StartQueue([]string{"ab", "c"}, 1, false, false); err != nil {
		t.Fatalf("StartQueue: %v", err)
	}
	waitQueueWaitingAt(t, svc, 1)
	svc.mu.Lock()
	genBefore := svc.prevTask.waitGen
	svc.mu.Unlock()

	fg.set(99, "Type", true)
	activated := make(chan TargetID, 2)
	firstDone := make(chan error, 1)
	go func() {
		_, err := svc.ContinueQueueFromButton(func(id TargetID) bool {
			activated <- id
			fg.set(1, "记事本", false)
			return true
		})
		firstDone <- err
	}()
	<-activated
	// 模拟按钮激活后 30ms 用户切到别的窗口。
	time.Sleep(30 * time.Millisecond)
	fg.set(2, "别的窗口", false)
	if err := <-firstDone; err != nil {
		t.Fatalf("按钮点击本身不应报错: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		svc.mu.Lock()
		rearmed := svc.prevTask != nil && svc.prevTask.waitGen > genBefore && svc.prevTask.waiting
		svc.mu.Unlock()
		if rearmed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("目标被抢走后应重新进入等待, 当前状态=%+v calls=%v", svc.Status(), inj.calls())
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(30 * time.Millisecond)
	st := svc.Status()
	if st.Phase != PhaseWaiting || st.SegmentIndex != 1 || st.SegmentsDone != 1 {
		t.Fatalf("目标被抢走后应保持第一段等待态: %+v", st)
	}
	if got, want := inj.calls(), []string{"r:a", "r:b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("第二段不应输入被抢走的窗口: got %v want %v", got, want)
	}

	// 用户重新点回原来的目标窗口并再按一次继续, 第二段才送达。
	fg.set(1, "记事本", false)
	if _, err := svc.ContinueQueueFromButton(func(id TargetID) bool {
		if id != 1 {
			t.Errorf("重试应激活原目标 1, got %d", id)
		}
		fg.set(1, "记事本", false)
		return true
	}); err != nil {
		t.Fatalf("重试 ContinueQueueFromButton: %v", err)
	}
	final := waitPhase(t, svc, PhaseSuccess)
	if final.SegmentsDone != 2 {
		t.Fatalf("重试后应送达两段: %+v", final)
	}
	if got, want := inj.calls(), []string{"r:a", "r:b", "r:c"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("重试后输入不对: got %v want %v", got, want)
	}
	waitSlotFree(t, svc)
}

// 倒计时结束时没有任何前台窗口(ID==0), 不允许"盲打发出去再报输入完成"。
func TestStartRejectsNoForegroundTarget(t *testing.T) {
	inj := newFakeInjector()
	fg := &switchableForeground{id: 0, title: "", self: false}
	svc := NewTypingService(inj, &fakeClipboard{}, fg)
	svc.sleep = noSleep
	if _, err := svc.Start("ab", 1, false, false); err != nil {
		t.Fatalf("Start: %v", err)
	}
	st := waitPhase(t, svc, PhaseError)
	if st.Message != msgNoForegroundTarget {
		t.Fatalf("无前台窗口应报专用错误, got %q", st.Message)
	}
	if got := inj.calls(); len(got) != 0 {
		t.Fatalf("无前台窗口必须零注入, got %v", got)
	}
	waitSlotFree(t, svc)
}

// 已取消/已完成之后才到达的按钮点击是良性迟到, 返回 nil 让前端保持原终态,
// 而不是把「已取消」覆盖成红色失败。
func TestContinueQueueFromButtonAfterCancelIsHarmless(t *testing.T) {
	inj := newFakeInjector()
	fg := &switchableForeground{id: 1, title: "记事本"}
	svc := NewTypingService(inj, &fakeClipboard{}, fg)
	svc.sleep = noSleep

	if _, err := svc.StartQueue([]string{"a", "b"}, 1, false, false); err != nil {
		t.Fatalf("StartQueue: %v", err)
	}
	waitQueueWaitingAt(t, svc, 1)
	if _, err := svc.Cancel(); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	if _, err := svc.ContinueQueueFromButton(func(TargetID) bool {
		t.Error("已取消后不应再激活目标窗口")
		return true
	}); err != nil {
		t.Fatalf("已取消后的迟到点击不应报错: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	if st := svc.Status(); st.Phase != PhaseCancel {
		t.Fatalf("迟到点击不应覆盖已取消终态: %+v", st)
	}
	if got, want := inj.calls(), []string{"r:a"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("取消后不应再输入: got %v want %v", got, want)
	}
	waitSlotFree(t, svc)
}
