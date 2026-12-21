package typing

import (
	"testing"
	"time"
)

// TestStatusReturnsValueCopy 外部改写 Status() 返回值不得污染服务内部状态。
func TestStatusReturnsValueCopy(t *testing.T) {
	svc := NewTypingService(newFakeInjector(), &fakeClipboard{}, fakeForeground{title: "记事本"})
	st := svc.Status()
	st.Phase = PhaseError
	st.Message = "tampered"
	st.Progress = 99

	again := svc.Status()
	if again.Phase != PhaseIdle || again.Message != "" || again.Progress != -1 {
		t.Fatalf("内部状态被外部改写污染: %+v", again)
	}
}

// TestShutdownCancelsAndWaitsForInflightTask 关闭时应取消在途任务并等到其退出。
func TestShutdownCancelsAndWaitsForInflightTask(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	svc := NewTypingService(newFakeInjector(), &fakeClipboard{}, fakeForeground{title: "记事本"})
	first := true
	svc.sleep = func(time.Duration) {
		if first {
			first = false
			close(started)
			<-release
		}
	}

	if _, err := svc.Start("abc", 1, true, false); err != nil {
		t.Fatalf("Start 失败: %v", err)
	}
	<-started

	done := make(chan struct{})
	go func() {
		svc.Shutdown(time.Second)
		close(done)
	}()

	// 等 Shutdown 真正置位取消标志并写入取消态后, 再放行在途任务(消除 goroutine 调度竞态)
	deadline := time.Now().Add(time.Second)
	for svc.Status().Phase != PhaseCancel {
		if time.Now().After(deadline) {
			close(release)
			t.Fatal("Shutdown 未能及时写入取消状态")
		}
		time.Sleep(time.Millisecond)
	}

	// 放行在途任务, Shutdown 应随即返回
	close(release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Shutdown 未能在任务结束后返回")
	}

	if st := svc.Status(); st.Phase != PhaseCancel || st.Message != msgCancelled {
		t.Errorf("Shutdown 后状态 = %+v, want PhaseCancel", st)
	}
}

// TestShutdownRespectsTimeout 在途任务卡死时 Shutdown 应在超时后返回, 不永久阻塞。
func TestShutdownRespectsTimeout(t *testing.T) {
	started := make(chan struct{})
	block := make(chan struct{})
	defer close(block)

	svc := NewTypingService(newFakeInjector(), &fakeClipboard{}, fakeForeground{title: "记事本"})
	first := true
	svc.sleep = func(time.Duration) {
		if first {
			first = false
			close(started)
			<-block
		}
	}

	if _, err := svc.Start("abc", 1, true, false); err != nil {
		t.Fatalf("Start 失败: %v", err)
	}
	<-started

	t0 := time.Now()
	svc.Shutdown(30 * time.Millisecond)
	if elapsed := time.Since(t0); elapsed > 500*time.Millisecond {
		t.Errorf("Shutdown 耗时 %v, 远超超时上限", elapsed)
	}
}
