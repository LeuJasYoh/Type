// ─── 输入任务业务层: 状态机 + 并发守卫 ─────────────────
// 仅依赖本文件定义的 TextInjector/Clipboard/Foreground 接口,
// 平台细节全部下沉到 internal/win32; 状态机时序与用户可见文案是稳定契约。

package typing

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// ─── 平台能力接口(消费方定义, Win32 实现见 internal/win32) ──

// TextInjector 字符注入能力。
// 五个方法一律返回"本次注入是否被系统接受": UIPI 拦截(目标权限更高)、工作站锁定
// 或切到安全桌面时 SendInput 整体失败且不产生按键, 不能把静默失败当成输入完成
type TextInjector interface {
	SendRune(r rune) bool // 按键层字符注入, 含全角标点 WM_CHAR 绕行
	SendText(r rune) bool // 文本层字符注入(WM_CHAR 直投), 见 docs/invariants.md「文本直投」
	SendEnter() bool
	SendEscape() bool // 关闭目标编辑器的补全弹窗
	SendPaste() bool  // Ctrl+V
}

// ClipboardFormat 剪贴板单一格式的原始字节快照
type ClipboardFormat struct {
	Fmt  uint32
	Data []byte
}

// ClipboardSnapshot 一次剪贴板快照。Formats 为 nil 表示剪贴板打开失败或根本
// 没读到任何格式(原状态未知, 无从恢复); 空切片表示剪贴板原本为空。
// Complete 是唯一判据; 残缺快照不许拿去恢复 —— 见 docs/invariants.md「剪贴板快照与恢复」
type ClipboardSnapshot struct {
	Formats  []ClipboardFormat
	Complete bool
}

// UnsafeToRestore 这份快照是否不能拿去覆盖剪贴板。
// 空剪贴板(nil 切片但 Complete)可以恢复, 那是"恢复成空"而不是"没恢复"
func (s ClipboardSnapshot) UnsafeToRestore() bool {
	return !s.Complete
}

// Clipboard 剪贴板能力
type Clipboard interface {
	// preserved 仅在写入失败时使用: 未改动或已回滚为 true, 回滚失败为 false。
	SetText(text string, snap []ClipboardFormat) (written bool, preserved bool)
	// Snapshot 取剪贴板全部格式。读不全时必须如实把 Complete 报成 false ——
	// 见 docs/invariants.md「剪贴板快照与恢复」
	Snapshot() ClipboardSnapshot
	// 检查与恢复不可分开; 用户已改动视为保住内容, 读不到或恢复失败为 false。
	RestoreSnapshot(snap []ClipboardFormat, injected string) bool
}

// TargetID 目标窗口的平台无关标识(不透明): 业务层只做相等比较, 不解释内容。
// Win32 侧就是顶层前台窗口句柄; 判定"还是不是同一个窗口"只看标识 ——
// 见 docs/invariants.md「焦点锁定与漂移防护」
type TargetID uintptr

// ForegroundSample 一次前台窗口采样的结果
type ForegroundSample struct {
	ID    TargetID // 顶层前台窗口标识; 无前台窗口时为 0
	Title string   // 该窗口标题(供预览与终态展示)
	Self  bool     // 是否为本程序自身窗口
}

// Foreground 前台窗口探测
type Foreground interface {
	// Sample 读取当前前台窗口。三要素必须取自同一次读取, 分多次读会在间隙
	// 切换时得到互相矛盾的组合 —— 见 docs/invariants.md「焦点锁定与漂移防护」
	Sample() ForegroundSample
}

// ─── 输入状态（前端轮询读取）───────────────────────────

type TypingPhase string

const (
	PhaseIdle      TypingPhase = "idle"
	PhaseCountdown TypingPhase = "countdown"
	PhaseTyping    TypingPhase = "typing"
	PhaseWaiting   TypingPhase = "waiting"
	PhaseSuccess   TypingPhase = "success"
	PhaseError     TypingPhase = "error"
	PhaseCancel    TypingPhase = "cancel"
)

type TypingStatus struct {
	Phase        TypingPhase `json:"phase"`
	Message      string      `json:"message"`
	Progress     int         `json:"progress"`     // 0-100，-1 表示隐藏
	SecondsLeft  int         `json:"secondsLeft"`  // 倒计时剩余
	TargetWindow string      `json:"targetWindow"` // 前台窗口标题, 倒计时期间逐秒刷新; 执行后为锁定的实际注入目标
	SegmentIndex int         `json:"segmentIndex"` // 多段任务当前(或刚完成)的段号, 1 起; 单段任务为 0
	SegmentCount int         `json:"segmentCount"` // 多段任务总段数; 单段任务为 0
	SegmentsDone int         `json:"segmentsDone"` // 已成功完成的段数
}

// ContinueHotkeyLabel 多段输入等待下一段时展示的全局快捷键。
// 主程序用同一个组合注册热键; 修改时同步 main.go 与前端展示文案。
const ContinueHotkeyLabel = "Ctrl+Alt+Enter"

// ─── 用户可见文案(新增) ───────────────────────────────
// 逐字冻结; 各条代表不同的落点事实, 不许合并 —— 字面量表在 contract_test.go,
// 清单与取舍见 docs/behavior-contract.md「行为契约（冻结，改动需双端同步）」

const (
	// msgPartialSendInput 注入中途被系统拒绝(绝大多数是 UIPI: 目标权限更高)
	msgPartialSendInput = "输入中断：目标窗口拒绝了模拟按键，可能其权限高于 Type"
	// msgPasteRejected 剪贴板写入成功但 Ctrl+V 未被接受
	msgPasteRejected = "粘贴未生效：目标窗口拒绝了模拟按键，可能其权限高于 Type"
	// msgClipboardFailed 剪贴板打开/写入本身失败, 尚未走到粘贴
	msgClipboardFailed = "剪贴板操作失败"
	// msgTargetSwitchedIdle 漂移中止, 且一个字都没送出去
	msgTargetSwitchedIdle = "输入中断：目标窗口已切换，未输入任何内容"
	// msgTargetSwitchedPasted 粘贴已发出而目标随即改变: 落点无法确认
	msgTargetSwitchedPasted = "输入中断：目标窗口已切换，粘贴结果无法确认"
	// msgClipboardNotRestored 已送达但剪贴板没换回原内容(两个都成立的事实)
	msgClipboardNotRestored = "输入完成，但剪贴板未恢复，原内容可能已丢失"
	// msgClipboardLostSuffix 注入失败且剪贴板恢复也失败时, 追加在具体原因后面。
	// 与 msgClipboardNotRestored 分开: 那句以"输入完成"开头, 失败路径用不得
	msgClipboardLostSuffix = "剪贴板未恢复，原内容可能已丢失"
)

// msgTargetSwitchedTyped 逐字符路径中途检测到目标窗口切换。已注入的部分
// 无法撤回, 报出已输入的字数, 让用户知道目标窗口里留下了多少内容
func msgTargetSwitchedTyped(n int) string {
	return fmt.Sprintf("输入中断：目标窗口已切换，已输入 %d 字", n)
}

// ─── 用户可见文案(冻结清单的其余部分) ─────────────────
// 逐字固定; 新增要登记 —— 见 docs/behavior-contract.md「行为契约（冻结，改动需双端同步）」。
// msgCountdownFormat 留在本包非测试文件里即可: cmd/type/contract_test.go 扫包目录核这个名字
const (
	// 倒计时: 逐拍刷新秒数, 也是用户盯得最久的一句
	msgCountdownFormat = "剩余 %d 秒 — 请聚焦目标窗口..."
	// 逐字符进度: 分母是实际注入次数(已剔除 \r)
	msgProgressFormat = "正在逐字符输入 %d / %d ..."
	// 剪贴板路径的开工提示
	msgClipboardStart = "检测到中文，正在操作剪贴板..."
	// msgClipboardStartNonCJK 走剪贴板的那段文本里没有中日韩字符时说的那句。
	// 触发这条路径的判据是"含非 ASCII"(见 runInjection), 而 emoji、西里尔字母、
	// 带音符的拉丁字母同样是非 ASCII, 对它们说"检测到中文"是句假话
	msgClipboardStartNonCJK = "检测到非英文字符，正在操作剪贴板..."
	// 终态
	msgDone              = "输入完成"
	msgNothingToType     = "无内容可输入"
	msgCancelled         = "已取消"
	msgGenericFailure    = "输入失败"
	msgAlreadyRunning    = "已有输入任务在运行中，请先取消或等待完成"
	msgPreviousTaskStuck = "启动失败：上一任务未能及时退出"
	// 焦点仍在 Type 自身: 与"漂移"不同, 这是一开始就没切过去
	msgFocusStayedOnSelf = "未切换到目标窗口：倒计时结束时焦点仍在 Type，请重新启动后聚焦目标窗口"
	// 倒计时结束时系统没有可用的前台窗口(GetForegroundWindow 返回 0): 不能把
	// 盲打发出去后还报"输入完成"; 与焦点在 Type 自身分开说, 事实不同
	msgNoForegroundTarget = "未找到可输入的目标窗口：倒计时结束时没有可用的前台窗口，请重新启动后聚焦目标窗口"
	// msgDelayOutOfRange 倒计时秒数不在 1~9 区间内: 与"无内容可输入"一样在
	// Start 里当场拒绝, 不写倒计时、不占任务槽
	msgDelayOutOfRange = "倒计时秒数需在 1~9 秒之间"
	// msgQueueEmptySegmentFormat 多段任务中某一段剔除 \r 后为空
	msgQueueEmptySegmentFormat = "第 %d 段无内容可输入"
	// msgQueueWaitingFormat 一段输入完成, 等待用户聚焦下一个输入框并按下继续快捷键
	msgQueueWaitingFormat = "第 %d 段输入完成，请点击下一个输入框后按 " + ContinueHotkeyLabel + " 继续"
	// msgQueueFocusSelf 收到继续指令时焦点仍在 Type 自身, 保持等待并提示先切换
	msgQueueFocusSelf = "焦点仍在 Type：请先点击下一个输入框，再按 " + ContinueHotkeyLabel + " 继续"
	// msgQueueNotWaiting 当前没有处于等待下一段状态的多段任务
	msgQueueNotWaiting = "当前没有等待继续的多段输入"
)

func countdownMessage(sec int) string { return fmt.Sprintf(msgCountdownFormat, sec) }

// clipboardStartMessage 剪贴板路径的开工提示: 按文本里有没有中日韩字符选一句。
// 走这条路径的判据是"含非 ASCII", 而"非 ASCII"与"中文"不是一回事 ——
// 判据见 containsCJK, 两句的分工见 docs/behavior-contract.md「行为契约」
func clipboardStartMessage(text string) string {
	if containsCJK(text) {
		return msgClipboardStart
	}
	return msgClipboardStartNonCJK
}

func progressMessage(done, total int) string { return fmt.Sprintf(msgProgressFormat, done, total) }

// ─── 输入任务时序(调参集中处) ─────────────────────────
// 状态机里所有等待与节拍只有这一处定义, 各处按名字取用。改动前先想清楚
// 对取消响应与字符间隔的影响(见 docs/invariants.md「焦点锁定与漂移防护」)。
// 同值不同义的不要合并: 100ms 在倒计时节拍与剪贴板稳定等待上各出现一次,
// 两处可以独立调整
const (
	// 倒计时秒数的取值区间, 由 Start 当场拒绝区间外的取值。
	// 前端滑块限制在同一个区间, 但界面能改、能被绕过, 判据必须在后端 ——
	// 与"无内容可输入"同一条理由, 见 docs/behavior-contract.md「行为契约」
	minCountdownSec = 1
	maxCountdownSec = 9

	// countdownTick 倒计时节拍(100ms 一拍): 取消与切窗的响应缩到一拍内 ——
	// 见 docs/invariants.md「焦点锁定与漂移防护」
	countdownTick        = 100 * time.Millisecond
	countdownTicksPerSec = int(time.Second / countdownTick)

	// lockSettleWait 倒计时结束到采样并锁定目标之间的稳定等待
	lockSettleWait = 150 * time.Millisecond

	// yieldDeadline 等上一任务让位的上限,
	// 超过则报"启动失败：上一任务未能及时退出"
	yieldDeadline = 2 * time.Second

	// progressEvery 逐字符路径每注入这么多个字刷新一次进度(末字必刷)
	progressEvery = 8

	// 逐字符输入的字符间隔三档: ASCII 最快, 中日韩文字居中, 标点最慢
	// (给输入法留出上屏时间)
	charDelayASCII = 8 * time.Millisecond
	charDelayCJK   = 12 * time.Millisecond
	charDelayPunct = 16 * time.Millisecond

	// escapeGap 文本直投换行前, Esc 与回车之间的间隔(补全弹窗需要时间关闭)
	escapeGap = 20 * time.Millisecond

	// clipboardSettleWait 写入剪贴板到发出粘贴之间的稳定等待
	clipboardSettleWait = 100 * time.Millisecond
	// pasteSettleWait 粘贴发出到恢复剪贴板之间的稳定等待
	pasteSettleWait = 200 * time.Millisecond
)

// ─── TypingService ────────────────────────────────────

// taskSlot 一次任务的收尾信号: 它的 done 关闭即表示该任务已停手 ——
// 必须用它而不是运行标志等上一任务, 见 docs/invariants.md「任务槽与并发启动」
// stop 用于唤醒正在等待"继续下一段"的多段任务; continueCh 最多缓存一次继续指令,
// waiting/continuePending/waitGen 由 TypingService.mu 保护, 防止重复快捷键或连点
// 按钮跨段泄漏。continueCh 的值是按钮期望激活的目标窗口(热键路径投递 0, 表示
// 接受重新采样到的任意非自身前台窗口); 按钮路径必须核对目标, 不能把下一段送进
// 150ms 等待期间抢占前台的第三个窗口。
type taskSlot struct {
	done            chan struct{}
	stop            chan struct{}
	continueCh      chan TargetID
	stopOnce        sync.Once
	waiting         bool
	continuePending bool
	// waitGen 每次进入等待态(含焦点仍在 Type 时重新等待)递增。按钮点击在
	// 激活目标并等待的 150ms 里可能跨过一整段, 只有代次仍相同才允许放行。
	waitGen uint64
	// targetID 等待态下最近一次锁定的目标窗口句柄。界面按钮会先把焦点带到
	// Type 自身, 按钮路径据此把焦点还给目标窗口, 再放行下一段。
	targetID TargetID
}

func (t *taskSlot) signalStop() {
	if t != nil {
		t.stopOnce.Do(func() { close(t.stop) })
	}
}

// TypingService 持有输入任务生命周期的全部可变状态
// (取消/运行互斥/任务代数/状态播报), 通过接口使用平台能力
type TypingService struct {
	injector   TextInjector
	clipboard  Clipboard
	foreground Foreground

	// mu 串行化任务槽的"判定 — 占领"与状态播报: 任务槽、代数、状态三者必须一起
	// 改 —— 见 docs/invariants.md「任务槽与并发启动」
	mu         sync.Mutex
	prevTask   *taskSlot // 在途任务; nil 表示空闲。它是"有没有任务在跑"的唯一权威
	cancelFlag atomic.Bool

	// taskGen 任务代数: 每次 start/cancel 都递增, 过代任务的状态写入作废
	taskGen atomic.Uint64

	typingStatus atomic.Value // 存 *TypingStatus

	// 倒计时/逐字符/粘贴的等待, 测试可注入假时钟;
	// 等上一任务让位走的是它自己的 taskSlot.done, 时钟保持真实
	sleep func(time.Duration)

	// yieldTimeout 等上一任务让位的上限; 零值用 yieldDeadline 常量。字段化只为让
	// 测试注入小值, 生产路径不设置
	yieldTimeout time.Duration
}

func NewTypingService(inj TextInjector, cb Clipboard, fg Foreground) *TypingService {
	s := &TypingService{
		injector:   inj,
		clipboard:  cb,
		foreground: fg,
		sleep:      time.Sleep,
	}
	s.typingStatus.Store(&TypingStatus{
		Phase: PhaseIdle,
		// 必须有: 零值 0 会被前端当成"进度 0%"画出空进度条 ——
		// 见 docs/invariants.md「零值陷阱与工具边界」
		Progress: -1,
	})
	return s
}

// Status 读取当前输入状态(前端轮询)。按值返回, 避免外部拿到内部指针后误改共享状态。
func (s *TypingService) Status() TypingStatus {
	return *s.typingStatus.Load().(*TypingStatus)
}

// storeStatus 播报状态, 但只认自己那一代: 迟到的写入一律作废, 免得旧任务收尾
// 时把新任务的状态盖回去 —— 见 docs/invariants.md「任务槽与并发启动」
func (s *TypingService) storeStatus(gen uint64, st *TypingStatus) {
	if gen == s.taskGen.Load() {
		s.typingStatus.Store(st)
	}
}

// Start 启动一次输入任务(倒计时 + 注入)。
// forceSendInput 绕过剪贴板降级强制逐字符; textDirect 为文本直投, 字符经
// WM_CHAR 文本层注入, 换行仍需真按键(先 Esc) —— 见 docs/invariants.md「文本直投」
//
// 判定与占领同在临界区, 返回 nil 即已拿到任务槽 ——
// 见 docs/invariants.md「任务槽与并发启动」; 等上一任务让位仍异步, 否则最长
// yieldDeadline 会把窗口冻住, 而用户此刻点得动取消按钮
//
// 无内容可输入的文本(剔除 \r 后为空)与区间外的秒数都当场拒绝, 不写倒计时、不占
// 任务槽: 判据必须在后端 —— 见 docs/behavior-contract.md「行为契约（冻结，改动需双端同步）」
func (s *TypingService) Start(text string, delay int, forceSendInput bool, textDirect bool) (string, error) {
	// 与逐字符路径剔除 \r 的口径保持一致(见 runTypingTask), 免得"\r"被当成有内容
	if strings.ReplaceAll(text, "\r", "") == "" {
		return "", fmt.Errorf(msgNothingToType)
	}
	return s.start(text, nil, delay, forceSendInput, textDirect)
}

// StartQueue 启动多段输入任务: 每段文本依次注入, 每段成功后暂停等待 ContinueQueue。
// 段内容为空或 delay 越界当场拒绝, 不占任务槽。单段 Start 的行为保持不变。
func (s *TypingService) StartQueue(segments []string, delay int, forceSendInput bool, textDirect bool) (string, error) {
	if len(segments) == 0 {
		return "", fmt.Errorf(msgNothingToType)
	}
	for i, seg := range segments {
		if strings.ReplaceAll(seg, "\r", "") == "" {
			return "", fmt.Errorf(msgQueueEmptySegmentFormat, i+1)
		}
	}
	copied := append([]string(nil), segments...)
	return s.start("", copied, delay, forceSendInput, textDirect)
}

// start 是 Start / StartQueue 的共同实现。segments 非空即多段任务。
func (s *TypingService) start(text string, segments []string, delay int, forceSendInput bool, textDirect bool) (string, error) {

	// 秒数的取值区间也在这里守住: 前端滑块限制在同一个区间, 但界面能改、能被绕过,
	// 而放行一个区间外的秒数会让界面上的倒计时与滑块显示的不是同一个数(0 秒等于
	// 不给聚焦的时间, 超大值等于一个取消键之外的退出口)。拒绝方式与上一处一致 ——
	// 不写倒计时、不占任务槽
	if delay < minCountdownSec || delay > maxCountdownSec {
		return "", fmt.Errorf(msgDelayOutOfRange)
	}

	// 采样要在锁外做: 它是 Win32 调用, 目标进程无响应时回不来, 抓着锁做会把
	// 用户的取消一起冻住 —— 见 docs/invariants.md「任务槽与并发启动」
	//
	// 采样前先读一眼取消标志, 用来区分两种取消: 分配给上一任务的(本次是"取消后
	// 立即重启", 不该被拦)与这次采样窗口里用户点的(必须认) ——
	// 见 docs/invariants.md「任务槽与并发启动」
	preCancel := s.cancelFlag.Load()
	baseline := s.foreground.Sample()

	s.mu.Lock()
	defer s.mu.Unlock()

	// 在途任务与取消标志都要在这里一次取全: 出了临界区再看, 看到的可能已经
	// 是另一个任务的现场
	prev := s.prevTask
	if prev != nil && !s.cancelFlag.Load() {
		// 有人在跑、又没人在取消: 这是重入, 当场拒绝
		return "", fmt.Errorf(msgAlreadyRunning)
	}
	// 标志一律不在这里清: 采样窗口里到达的取消还要靠它被任务认出来, 等本任务
	// 开工时自己清 —— 见 docs/invariants.md「任务槽与并发启动」
	cancelHonored := !preCancel && s.cancelFlag.Load()

	gen := s.taskGen.Add(1)
	segmentIndex, segmentCount := 0, 0
	if len(segments) > 0 {
		segmentIndex, segmentCount = 1, len(segments)
	}
	s.typingStatus.Store(&TypingStatus{
		Phase:        PhaseCountdown,
		Message:      countdownMessage(delay),
		SecondsLeft:  delay,
		Progress:     -1,
		TargetWindow: baseline.Title,
		SegmentIndex: segmentIndex,
		SegmentCount: segmentCount,
	})
	// 本任务的收尾信号: 挂到 prevTask 上, 下一个任务据此等本任务停手
	slot := &taskSlot{done: make(chan struct{}), stop: make(chan struct{}), continueCh: make(chan TargetID, 1)}
	s.prevTask = slot
	// 运行现场一次填好交给任务; outcome.clipboardKept 显式写 true —— 它的零值
	// 含义是"剪贴板没保住", 当前漏写不可观测(读它的分支还要求 touchedClipboard),
	// 但别依赖: 同类零值陷阱见 docs/invariants.md「零值陷阱与工具边界」
	go s.runTypingTask(&taskRun{
		gen:            gen,
		cancelHonored:  cancelHonored,
		text:           text,
		segments:       segments,
		segmentIndex:   segmentIndex,
		segmentCount:   segmentCount,
		delay:          delay,
		forceSendInput: forceSendInput,
		textDirect:     textDirect,
		baseline:       baseline,
		slot:           slot,
		prev:           prev,
		outcome:        runOutcome{clipboardKept: true},
	})
	return "started", nil
}

// ContinueQueue 放行多段任务当前等待的下一段。只有任务处于 waiting 时才有效;
// 一次等待最多接受一次指令, 避免连按快捷键把后续段自动放行。热键回调可忽略返回的错误。
func (s *TypingService) ContinueQueue() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	slot := s.prevTask
	if slot == nil || !slot.waiting {
		return "", fmt.Errorf(msgQueueNotWaiting)
	}
	if slot.continuePending {
		return "queued", nil
	}
	slot.continuePending = true
	select {
	case slot.continueCh <- 0:
	default:
	}
	return "queued", nil
}

// ContinueQueueFromButton 供界面「继续下一段」按钮调用。点击按钮会让 Type
// 自身成为前台窗口; 直接放行会被 waitForContinue 的焦点守卫拦下。这里先
// 在锁内认领本次等待并记下代次, 再激活等待前锁定的目标窗口(窗口内原输入框
// 随之恢复焦点), 最后仅当仍是同一次等待才投递指令。认领发生在激活之前, 所以
// 双击/连点/热键并发时的后来者不会再激活窗口或放行下一段; 已经离开等待态
// (完成、取消或已进入下一段)的迟到点击是无害空操作, 不返回错误。
func (s *TypingService) ContinueQueueFromButton(activate func(TargetID) bool) (string, error) {
	s.mu.Lock()
	slot := s.prevTask
	if slot == nil || !slot.waiting {
		s.mu.Unlock()
		return "ignored", nil
	}
	// Cancel 会立刻播报已取消并置取消标志, 但后台任务可能还在排空; 此时残留的
	// 继续按钮绝不能把目标窗口重新拉到前台, 更不能放行下一段。
	if s.cancelFlag.Load() || s.Status().Phase == PhaseCancel {
		s.mu.Unlock()
		return "ignored", nil
	}
	if slot.continuePending {
		s.mu.Unlock()
		return "queued", nil
	}
	slot.continuePending = true
	target, token := slot.targetID, slot.waitGen
	s.mu.Unlock()

	// 认领到真正激活之间仍有极短窗口; Cancel 可以在上面解锁后立刻发生。
	// 一旦已取消就绝不把目标窗口抢回前台, 也不投递这一下点击。
	if s.cancelFlag.Load() {
		s.mu.Lock()
		if s.prevTask == slot && slot.waitGen == token && slot.continuePending {
			slot.continuePending = false
		}
		s.mu.Unlock()
		return "ignored", nil
	}
	if target != 0 && activate != nil && activate(target) {
		s.sleep(150 * time.Millisecond)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	// 激活的 150ms 里任务可能已取消、结束或进入下一次等待; 认领失效就安静退出,
	// 绝不能把这一下点击算到下一段头上(第三段会被自动放行)。
	if s.cancelFlag.Load() || s.prevTask != slot || !slot.waiting || slot.waitGen != token || !slot.continuePending {
		return "ignored", nil
	}
	select {
	case slot.continueCh <- target:
	default:
	}
	return "queued", nil
}

// waitPreviousTask 等上一任务停手, 返回是否等到: 等的是它自己的收尾信号而不是
// 共享标志(那早被本任务改过, 拿它判断等于在等自己) ——
// 见 docs/invariants.md「任务槽与并发启动」; 上界是 yieldDeadline(测试可注入更小值)
func (s *TypingService) waitPreviousTask(prev *taskSlot) bool {
	timeout := s.yieldTimeout
	if timeout <= 0 {
		timeout = yieldDeadline
	}
	select {
	case <-prev.done:
		return true
	case <-time.After(timeout):
		return false
	}
}

// Cancel 取消在途任务(不等待其退出; 旧实现等最长 2 秒, 会把窗口冻住)。
// 先置取消标志再取 mu: 若先等锁, 恰好赶上 Start 在临界区时反而延长旧任务退出
//
// 任务已有结局(success/error)时不改写状态、不递增代数: 判据取状态而不是任务槽
// —— 见 docs/invariants.md「任务槽与并发启动」
func (s *TypingService) Cancel() (string, error) {
	s.cancelFlag.Store(true)

	s.mu.Lock()
	defer s.mu.Unlock()
	if phase := s.Status().Phase; phase == PhaseSuccess || phase == PhaseError {
		return "cancelled", nil
	}
	if s.prevTask != nil {
		// 取消即撤销当前等待: 不再接受继续按钮/热键认领。只靠按钮侧看取消标志
		// 会留下"认领后到激活前"的竞态; 这里清掉等待状态并递增代次, 让任何
		// 已认领但尚未投递的点击在最终复查时失效, 也保证取消后的点击不激活窗口。
		s.prevTask.waiting = false
		s.prevTask.continuePending = false
		s.prevTask.waitGen++
		s.prevTask.signalStop()
	}
	// 递增代数让在途任务的后续写入作废, 并立刻播报"已取消"(不等它退出)
	s.taskGen.Add(1)
	s.typingStatus.Store(cancelledStatus(s.Status()))
	return "cancelled", nil
}

// Shutdown 应用退出前取消在途任务并短等其收尾(避免剪贴板粘贴后未及恢复就退出)。
func (s *TypingService) Shutdown(timeout time.Duration) {
	s.cancelFlag.Store(true)

	s.mu.Lock()
	prev := s.prevTask
	if phase := s.Status().Phase; phase != PhaseSuccess && phase != PhaseError {
		s.taskGen.Add(1)
		s.typingStatus.Store(cancelledStatus(s.Status()))
	}
	if prev != nil {
		prev.signalStop()
	}
	s.mu.Unlock()

	if prev == nil || timeout <= 0 {
		return
	}
	select {
	case <-prev.done:
	case <-time.After(timeout):
	}
}

// cancelledStatus 取消态保留多段任务的段号, 单段任务仍保持全零的段字段。
func cancelledStatus(cur TypingStatus) *TypingStatus {
	st := &TypingStatus{Phase: PhaseCancel, Message: msgCancelled, Progress: -1}
	if cur.SegmentCount > 0 {
		st.SegmentIndex = cur.SegmentIndex
		st.SegmentCount = cur.SegmentCount
		st.SegmentsDone = cur.SegmentsDone
	}
	return st
}

// sendEscaped 先注入 Esc 关闭补全弹窗, 稍候再注入 key: 弹窗开着则被关掉、
// 没开则基本无操作 —— 状态无关设计, 见 docs/invariants.md「文本直投」
func (s *TypingService) sendEscaped(key func() bool) bool {
	if !s.injector.SendEscape() {
		return false
	}
	s.sleep(escapeGap)
	return key()
}

// typeTextViaClipboard 执行剪贴板粘贴输入(两种模式共用): 快照由调用方给且已确认
// 完整, 结束后原样恢复, 不销毁用户已有的图片/文件等非文本内容 ——
// 见 docs/invariants.md「剪贴板快照与恢复」
// 返回值: success 粘贴按键是否被接受; failMsg 失败时用户可见的具体原因(剪贴板故障、
// 目标拒收 Ctrl+V、目标切换三者分开报); clipboardOK 剪贴板是否保住(未改动、恢复成功或用户已接管)。
//
// cancelled 由调用方给出, 同时认三件事: 用户取消、本任务已被取代、开工前就被
// 取消过; 每个发送点都要问它一次, 免得过期的任务把内容送进目标窗口
func (s *TypingService) typeTextViaClipboard(text string, locked TargetID, cancelled func() bool, snap []ClipboardFormat) (success bool, failMsg string, clipboardOK bool) {
	// 粘贴前的漂移守卫: 目标已切走就一个字都不送, 也不碰剪贴板
	if !s.targetHeld(locked) {
		return false, msgTargetSwitchedIdle, true // 没碰过剪贴板, 原内容还在
	}
	if written, preserved := s.clipboard.SetText(text, snap); !written {
		return false, msgClipboardFailed, preserved
	}
	s.sleep(clipboardSettleWait)

	if cancelled() {
		return false, "", s.clipboard.RestoreSnapshot(snap, text)
	}
	// 写入剪贴板与粘贴之间还隔着 clipboardSettleWait 稳定等待, 期间目标可能被切走;
	// 此刻放弃粘贴, 但剪贴板已经写过, 快照恢复照旧执行
	if !s.targetHeld(locked) {
		return false, msgTargetSwitchedIdle, s.clipboard.RestoreSnapshot(snap, text)
	}
	// 发送前最后确认一次: 上面那次检查之后还隔着一次采样, 用户在这中间点取消,
	// 或者重启把本任务顶掉, 都不该再把内容送出去
	if cancelled() {
		return false, "", s.clipboard.RestoreSnapshot(snap, text)
	}
	pasted := s.injector.SendPaste()
	// 紧随其后的复检: SendPaste 返回后再漂移, 说明这次粘贴的落点已不是
	// 锁定目标, 内容是否送达无法确认。检查刻意紧贴 SendPaste 而不放在
	// pasteSettleWait 稳定等待之后 —— 用户在看到内容粘贴成功后才切窗口是正常操作,
	// 那时顶多是"没多等一会儿", 不该被误报成失败
	drifted := !s.targetHeld(locked)
	s.sleep(pasteSettleWait)

	restored := s.clipboard.RestoreSnapshot(snap, text)
	if drifted {
		return false, msgTargetSwitchedPasted, restored
	}
	if !pasted {
		return false, msgPasteRejected, restored
	}
	return true, "", restored
}

// targetHeld 当前顶层前台窗口是否仍是锁定的目标窗口(漂移守卫的判据): 按顶层
// 标识严格比对 —— 见 docs/invariants.md「焦点锁定与漂移防护」
func (s *TypingService) targetHeld(locked TargetID) bool {
	return s.foreground.Sample().ID == locked
}

// ─── 输入判断 ─────────────────────────────────────────

func containsNonASCII(s string) bool {
	for _, r := range s {
		if r > 0x7F {
			return true
		}
	}
	return false
}

// containsCJK 文本是否含中日韩字符: 汉字(基本区/扩展 A/兼容区)、日文假名、
// 韩文音节、中日韩标点、以及全角与半角形式。
//
// 它决定剪贴板路径的开工提示说哪一句。走剪贴板的判据是"含非 ASCII"(见
// runInjection), 而 emoji、西里尔字母、带音符的拉丁字母同样是非 ASCII:
// 对它们沿用"检测到中文"是句假话, 因此按这里另起一句, 旧串一字不改。
// 未收录的字: CJK 扩展 B 及更高平面的生僻字会落到"非英文字符"那句 ——
// 那是句宽泛但不假的话, 比反过来谎称"检测到中文"更可接受
func containsCJK(s string) bool {
	for _, r := range s {
		switch {
		case isCJKPunct(r):
			return true
		case r >= 0x3040 && r <= 0x30FF: // 平假名与片假名
			return true
		case r >= 0xAC00 && r <= 0xD7AF: // 韩文音节
			return true
		case r >= 0xFF00 && r <= 0xFFEF: // 全角/半角形式, 含全角标点与全角拉丁
			return true
		case r >= 0x3400 && r <= 0x4DBF, // CJK 扩展 A
			r >= 0x4E00 && r <= 0x9FFF, // CJK 基本区
			r >= 0xF900 && r <= 0xFAFF: // 兼容表意文字
			return true
		}
	}
	return false
}

// isCJKPunct 判断是否中日韩标点
func isCJKPunct(r rune) bool {
	return (r >= 0x3000 && r <= 0x303F) || // CJK 标点（、。！？：；等）
		(r >= 0xFF01 && r <= 0xFF0F) || // 全角标点 ！
		(r >= 0xFF1A && r <= 0xFF1F) || // ：；？
		(r >= 0x2018 && r <= 0x201D) // 中文引号 '' ""
}
