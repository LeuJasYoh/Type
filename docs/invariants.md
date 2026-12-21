# 核心工程不变量

本文件记录单靠通读局部源码不易推出、改动时必须遵守的工程约束。源码注释通过 `见 docs/invariants.md「<小节标题>」` 指向本文件对应二级标题。

## 任务槽与并发启动

- **判定与占槽同处 `s.mu` 临界区**：`Start` 返回 `nil` 错误即代表已占领 `s.prevTask` 并写入 `PhaseCountdown`。不得拆成先无锁检查再异步认领，否则并发点击会让两个任务同时进入注入。
- **`s.prevTask` 是是否有任务在途的唯一权威**：新任务等待被取消的旧任务让位时，必须等待旧任务自身的 `prev.done`（`taskSlot.done` 关闭信号），超时上界为 `yieldDeadline`（2 秒），期间不得持有 `s.mu`。
- **锁外采样与取消归属判定**：`Foreground.Sample()` 为跨进程 Win32 调用，必须在 `s.mu` 锁外执行，防止无响应目标窗口阻塞 `Cancel()`。采样前先读 `preCancel := s.cancelFlag.Load()`，进锁后若 `!preCancel && s.cancelFlag.Load()` 为真，说明取消发生在本次采样窗口内，新任务入场后须自行带 `gen` 守卫写出 `PhaseCancel` 终态。`cancelFlag` 不在 `Start` 中清理，留到 `beginRun` 等完旧任务后再清。
- **状态写入受代数 `taskGen` 保护**：`Start` 与生效的 `Cancel` / `Shutdown` 均递增 `taskGen`；后台任务必须使用自身捕获的 `gen` 调用 `storeStatus(gen, st)`，严禁传入 `s.taskGen.Load()` 自比较，防止迟到旧任务覆盖新任务状态。
- **`Cancel` 不覆盖已落定的成功或错误终态**：当前 `Status().Phase` 已是 `PhaseSuccess` 或 `PhaseError` 时，`Cancel` 直接返回，不改写状态也不递增代数，避免用户误以为未送达而重复启动。
- **窗口关闭收尾（`Shutdown`）**：`cmd/type/main.go` 在 `win.OnClosed` 中调用 `svc.Shutdown(500 * time.Millisecond)`，置 `cancelFlag` 并等待在途任务的 `prev.done`，确保刚发出 `Ctrl+V` 的剪贴板任务有时间恢复用户原剪贴板后再退出进程。

## 焦点锁定与漂移防护

- **单次原子采样**：`Foreground.Sample()` 在一次调用内同时取出顶层窗口标识 `ID`、窗口标题 `Title` 与是否自身窗口 `Self`，避免分步调用在切窗间隙读出矛盾组合。
- **按顶层窗口句柄锁定，不按标题或子窗口比对**：窗口标题会重名或随文档状态动态变化，焦点子窗口会在输入框 `Tab` 跳格时改变；漂移守卫 `targetHeld` 只比对锁定的顶层 `TargetID`。代价是同一顶层窗口内部换输入框或浏览器换标签页不在检测范围内。
- **守卫检查点**：逐字符路径在每个字符发送前检查；剪贴板路径在写剪贴板前、发 `Ctrl+V` 前各检查一次，并在 `SendPaste()` 返回后**紧接着**复检（不放在 `pasteSettleWait` 200ms 等待之后，避免用户看到粘贴完成切走窗口被误判为漂移失败）。
- **倒计时 100ms 节拍与按需写状态**：倒计时使用可注入的 `s.sleep` 按 `100ms` 步进（不用 `time.Ticker`，便于单测假时钟驱动）；每拍采样前台窗口，仅在跨秒边界或预览标题变化时调用 `storeStatus`。

## 目标窗口与轮询

- **预览所见即所选**：倒计时期间如实展示当前前台窗口标题，不对 Type 自身做过滤隐藏；倒计时结束并经过 `lockSettleWait`（150ms）后若前台仍为 Type 自身（`Self == true`）或无前台窗口（`ID == 0`），报错并零注入退出。
- **前端轮询自续链条与代数令牌**：`frontend/src/composables/useTypingTask.ts` 中 `startPolling` 必须通过 `setTimeout(0)` 启动首拍，不可同步直调 `tick`；`stopPolling` 递增 `chain` 令牌，异步返回的旧拍若 `my !== chain` 立即丢弃，不更新状态也不续排定时器。页面恢复可见（`visibilitychange` 为 visible）或窗口重获焦点时自动唤醒轮询，兜底 WebView2 后台定时器节流。

## 文本直投

- **绕过按键层干扰**：带补全与自动配对的编辑器会劫持按键事件（空格/回车接受候选、括号自动补齐）。开启 `textDirect` 后，普通字符与 `\t` 走 `SendText`（`SendMessageTimeoutW` 同步发送 `WM_CHAR`），不产生 `WM_KEYDOWN`/`WM_KEYUP`。
- **换行固定走 `Esc` + 回车按键**：`\n` 与 `\r` 在 `WM_CHAR` 层会被控件过滤或跨控件行为不一，因此换行统一走 `sendEscaped(SendEnter)`（发送 `Esc` 按键 → 等待 `escapeGap` 20ms 关闭可能存在的补全弹窗 → 发送回车按键）。该设计保持无状态，不尝试从外部探测弹窗。
- **焦点子窗口缺失时退化为按键注入**：`WM_CHAR` 必须投递到实际持有键盘焦点的子窗口（经 `GetGUIThreadInfo` 获取 `hwndFocus`）；顶层容器窗口收到 `WM_CHAR` 会静默丢弃且仍返回成功。因此取不到焦点子窗口时自动退回 `SendInput` 按键注入。
- **进程内读回实测边界**：`internal/win32/win32_inject_readback_test.go` 在同进程创建真实 `EDIT` 控件做整串注入与 `WM_GETTEXT` 字节级比对。编写此类 Win32 测试夹具须遵守六项约束：建窗线程调用 `runtime.LockOSThread()`、顶层窗带 `WS_VISIBLE`、消息泵循环至读出目标长度而非定长等待、`WM_SETTEXT` 传有效宽字符串指针、从 `SendMessageTimeoutW` 的 `lpdwResult` 取控件返回值、每例使用独立窗口类名；前台焦点无法确认时跳过测试（CI 环境禁止跳过），绝不向未知前台窗口盲打。

## 剪贴板快照与恢复

- **准备前置与原位回滚**：`SetText(text, snap)` 必须在调用 `EmptyClipboard` 之前分配并填好 UTF-16 全局内存块；内存准备失败时不触碰剪贴板（返回 `written=false, preserved=true`）。清空后若 `SetClipboardData` 失败，必须在关闭剪贴板前当场用 `snap` 回滚，并根据回滚成败如实返回 `preserved`；发出 `Ctrl+V` 前必须已释放剪贴板锁。
- **同锁原子比对与恢复**：`RestoreSnapshot(snap, injected)` 在同一次 `OpenClipboard` 会话内读取当前 `CF_UNICODETEXT` 原始字节与 `injected` 比对（不用字符串比较，避免内嵌 NUL 截断误判）。内容仍是注入文本时清空并写回快照；已被用户复制新内容改写时跳过恢复并返回 `true`；打不开或读不到剪贴板时返回 `false`，由状态栏报告未恢复。
- **残缺快照严禁用于恢复**：`ClipboardSnapshot.Complete` 为 `false`（如遇延迟渲染或格式读取失败）时，恢复阶段先 `EmptyClipboard` 会永久销毁未读到的格式。此时整条剪贴板路径放弃，不写剪贴板，自动退回逐字符输入；剪贴板原本为空用非 nil 空切片加 `Complete: true` 表达，可安全恢复为空。
- **写入尝试后不再退回逐字符**：快照完整并进入剪贴板路径后，一旦尝试写入或粘贴失败，直接按具体错误终态结束，绝不再重走逐字符重打一遍。
- **跳过非纯内存块格式**：快照仅跳过 GDI/句柄类格式（`CF_BITMAP`、`CF_PALETTE`、`CF_ENHMETAFILE`、`CF_METAFILEPICT`、所有者显示格式与 `0x0300..0x03FF` GDI 对象族），其余可按 `GlobalLock` + `GlobalSize` 复制字节的格式（含 `CF_PRIVATEFIRST..LAST`）均原样保存。

## 内容缩放与界面几何

- **窗口几何由 `mygo` 托管**：`cmd/type/main.go` 声明客户区设计尺寸 `540×480` DIP、`MinWidth/Height` `540×480`、`MaxWidth/Height` `648×540`、`UseContentSize: true`、`FitContent: true` 与 `DisableResize: true`；DPI 感知由 `tools/mkres` 写入的 `PerMonitorV2` manifest 与框架共同保证。
- **启动复位 100% 页面缩放并保留低视口兜底**：`PageOptions.ZoomFactor: 1` 在每次启动时清除 WebView2 用户数据目录可能残留的页面缩放比，确保首帧视口等于设计尺寸；不禁用用户运行中 `Ctrl+滚轮` 缩放，视口跌破 `540×480` 时由 `frontend/src/style.css` 的低视口媒体查询收缩输入区下限并允许滚动，防止控件被裁切。
- **`--ui-scale` 基准宽度双端锚定**：前端 `useUiScale.ts` 的 `BASE_WIDTH`（540）必须等于 `cmd/type/main.go` 的 `minWindowW`，由契约测试核对。`--ui-scale` 仅缩放间距、内边距、圆角、控件高度与图标尺寸，不缩放 `font-size` 与 `border-width`。状态栏固定单行高度 `37.5px`，超长文案单行省略。

## 界面玻璃与主题

- **纯页面内液态玻璃**：毛玻璃卡片依靠 CSS `backdrop-filter` 叠加 `#app` 内置冷光与 SVG 等高线背景层实现；宿主窗口保持不透明，设置 `BackgroundColor: "light-dark(#edf4fd, #0c0f12)"` 与页面背景色同源，避免启动首帧闪白。环境层漂移动画在 `prefers-reduced-motion: reduce` 下自动静止。
- **首帧主题单一判定与无源存储兜底**：正式构建通过 `page.LoadHTML(web.IndexHTML, "")` 加载页面，文档源为 `about:blank`（null origin），访问 `localStorage` 会抛 `SecurityError`。首帧主题判定只允许写在 `frontend/index.html` 排在模块入口之前的内联防闪烁脚本中；`useTheme.ts` 启动时直接读取 `<html>` 上是否已有 `.dark` 类，切换时用 `try/catch` 安全包装写入同一个 `type-theme` 键名（不可用时退回当次会话内存态）。

## 启动与单实例

- **启动三道原生提示闸门**：① `mygo.WebViewAvailable()` 预检运行时缺失报 `MsgWebView2Missing`；② `WhenReady` 内建窗/控制器 panic 由 `recover` 接住报 `MsgWebView2InitFailed`；③ `mygo.BindAs` 绑定 panic 由 `recover` 接住报 `MsgBindFailed`。`win32.PromptWebView2Unusable` 只负责弹窗与按需调起浏览器，进程退出统一由装配层 `cmd/type/main.go` 调用 `os.Exit(1)`。
- **低完整性目录导致空白窗**：exe 位于 Low 完整性标签目录时，进程继承低完整性，WebView2 因无权写用户数据目录而创建控制器失败（`0x800700aa`）。须用 `icacls` 将目录恢复为 `Medium` 并重新编译或重新复制二进制文件。
- **单实例只闪任务栏不抢焦点**：`mygo.App.RequestSingleInstanceLock()` 拦截重复实例；首个实例在 `OnSecondInstance` 中只调用 `win.FlashFrame(true)`，严禁调用 `Focus` 抢夺前台窗口，否则会直接打断正在倒计时或注入的目标焦点。
- **仅限 64 位 Windows 编译**：`cmd/type` 与 `internal/win32` 均带 `//go:build windows && (amd64 || arm64)`，手工按 40 字节对齐的 Win32 `INPUT` 结构体仅匹配 64 位 ABI，禁止 `386` 编译避免静默注入乱码。

## 零值陷阱与工具边界

- **远离与合法状态重合的零值**：`TypingStatus.Progress` 的 Go 零值 `0` 会被前端 `progress >= 0` 解释为“显示 0% 空进度条”，因此构造空闲/倒计时/终态结构体时必须显式赋 `Progress: -1`；同理 `runOutcome.clipboardKept` 初始化显式赋 `true`。
- **`Status()` 按值返回与 `TextInjector` 布尔返回**：`TypingService.Status()` 返回值类型 `TypingStatus`，切断调用方修改内部原子指针所指结构体的途径。`TextInjector` 五个方法一律返回 `bool`，把 UIPI 拦截或消息超时显式暴露给状态机。
- **Win32 位取反常量与 `-trimpath`**：Win32 无符号掩码取反写成 `^uintptr(n)`，切勿误改为负号。所有发布构建命令必须带 `-trimpath`，防止把构建机本地路径编进二进制。
- **`tools/equivcheck` 与真窗口取证边界**：`equivcheck` 只比对函数体 AST token 序列，看不见函数签名、包级常量、结构体字段与 tag 变化，不能替代契约测试。对真实窗口截图或测距前必须先确认无已运行的 `Type.exe` 实例（否则单实例锁会让新进程退出，测到的是旧窗口），且宿主脚本需声明 DPI 感知并保留 UTF-8 BOM。
