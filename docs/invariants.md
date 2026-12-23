# 核心工程不变量

本文件记录单靠通读局部源码不易推出、改动时必须遵守的工程约束。源码注释通过 `见 docs/invariants.md「<小节标题>」` 指向本文件对应二级标题。

## 任务槽与并发启动

- **判定与占槽同处 `s.mu` 临界区**：`Start` 返回 `nil` 错误即代表已占领 `s.prevTask` 并写入 `PhaseCountdown`。不得拆成先无锁检查再异步认领，否则并发点击会让两个任务同时进入注入。
- **`s.prevTask` 是是否有任务在途的唯一权威**：新任务等待被取消的旧任务让位时，必须等待旧任务自身的 `prev.done`（`taskSlot.done` 关闭信号），超时上界为 `yieldDeadline`（2 秒），期间不得持有 `s.mu`。
- **锁外采样与取消归属判定**：`Foreground.Sample()` 为跨进程 Win32 调用，必须在 `s.mu` 锁外执行，防止无响应目标窗口阻塞 `Cancel()`。采样前先读 `preCancel := s.cancelFlag.Load()`，进锁后若 `!preCancel && s.cancelFlag.Load()` 为真，说明取消发生在本次采样窗口内，新任务入场后须自行带 `gen` 守卫写出 `PhaseCancel` 终态。`cancelFlag` 不在 `Start` 中清理，留到 `beginRun` 等完旧任务后再清。
- **状态写入受代数 `taskGen` 保护**：`Start` 与生效的 `Cancel` / `Shutdown` 均递增 `taskGen`；后台任务必须使用自身捕获的 `gen` 调用 `storeStatus(gen, st)`，严禁传入 `s.taskGen.Load()` 自比较，防止迟到旧任务覆盖新任务状态。
- **`Cancel` 不覆盖已落定的成功或错误终态**：当前 `Status().Phase` 已是 `PhaseSuccess` 或 `PhaseError` 时，`Cancel` 直接返回，不改写状态也不递增代数，避免用户误以为未送达而重复启动。
- **窗口关闭收尾（`Shutdown`）**：`cmd/type/main.go` 在 `win.OnClosed` 中调用 `svc.Shutdown(500 * time.Millisecond)`，置 `cancelFlag` 并等待在途任务的 `prev.done`，确保刚发出 `Ctrl+V` 的剪贴板任务有时间恢复用户原剪贴板后再退出进程。

## 多段输入队列

- **校验与占槽同处启动临界区之前**：`StartQueue` 在调用 `start` 前校验段列表非空、逐段非空与 `delay` 区间；任一段剔除 `\r` 后为空时按从 1 起的段号返回 `第 N 段无内容可输入`，不写状态、不占任务槽。段切片在启动时复制，调用方后续修改原切片不影响在途任务。
- **等待态是非终止态且轮询必须继续**：`PhaseWaiting` 仅表示某段已成功送达、正在等用户切到下一个输入框；前端轮询只在 `success` / `error` / `cancel` 停止，`waiting` 期间必须继续轮询，否则按下全局快捷键后界面不会更新。
- **`slot.waiting` 先于状态写入置位**：`enterWaiting` 必须先置 `waiting`、清 `continuePending` 并递增 `waitGen`，再写 `PhaseWaiting` 状态，防止用户在看到等待态之前就按快捷键导致指令丢失。
- **一次等待最多接受一次继续指令**：`ContinueQueue` 在 `s.mu` 内检查 `prevTask != nil && prevTask.waiting`，用 `continuePending` 合并重复按键，仅向容量 1 的 `continueCh` 非阻塞投递；跨段不保留继续令牌，禁止连按快捷键自动放行后续段。非等待态返回 `当前没有等待继续的多段输入`。
- **按钮认领必须绑定等待代次**：`ContinueQueueFromButton` 在激活目标窗口之前先在 `s.mu` 内检查并占用 `continuePending`，记下 `waitGen` 与 `targetID`，然后才激活目标、等待 150ms 并投递。双击、连点或热键并发时，后来者直接返回 `queued` 而不激活、不投递；150ms 内任务若已取消、结束或进入下一段等待，`waitGen` 不再匹配，这次点击必须作为无害空操作丢弃，绝不能自动放行第三段。已经不在等待态的迟到按钮点击返回 `ignored` 而非错误，避免界面把已成功/已取消的任务覆盖成失败。`Cancel` 在同一临界区内清 `waiting`/`continuePending`、递增 `waitGen` 并发出停止信号，因此取消后的按钮认领直接失败、不激活目标；已认领但尚未激活或尚未投递的点击在激活前与投递前都复查取消标志和代次，失效即丢弃。`waitForContinue` 重新进入等待前也在锁内复查 `cancelled`，已取消的任务不会被重新置回 `waiting`。
- **按钮路径核对目标，热键路径允许重新采样**：`continueCh` 携带按钮在等待时锁定的 `TargetID`（热键路径投递 0）。`waitForContinue` 被唤醒后清 `waiting`/`continuePending` 并重新采样前台；按钮路径若发现采样到的顶层窗口不是自己激活的那个（150ms 内被别的窗口抢走），必须恢复等待、递增 `waitGen` 并写回常规等待提示，不消费该段、不注入。热键路径（期望值为 0）仍接受用户切到的任意非自身窗口；若采样为 `Self` 或 `ID == 0`，恢复 `waiting`、写 `焦点仍在 Type：…` 提示并继续等待下一次指令。重新采样得到的目标窗口成为下一段的锁定目标，因此每段可输入到不同的输入框/窗口。
- **失败、取消与剪贴板未恢复即终止整个队列**：首段或后续任一段注入失败、焦点漂移、用户取消、应用关闭，或某段使用剪贴板路径后未能恢复原剪贴板（即使该段已送达），都立即结束整个队列，不进入下一段等待态；`segmentsDone` 只统计真正送达的段数，终态/取消态保留段号、段数与完成数供界面展示。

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

## 截图 OCR 与全局快捷键

- **本机离线识别边界**：`internal/ocr` 通过内嵌的 `ocr.ps1` 调用 Windows 10/11 自带的 `Windows.Media.Ocr`（WinRT），不联网、不引入第三方 OCR 依赖。默认单次超时 30 秒；图片上限 20 MiB，仅接受 PNG/JPEG/BMP/GIF/TIFF；超过 10000 像素边长时由脚本等比缩小并在 `warning` 中告知，可能影响小字识别。非 Windows 构建走 `ocr_other.go` 占位并返回明确的不支持错误。
- **每次识别使用独立临时文件并清理**：图片字节写入系统临时目录下的独立子目录后交给 PowerShell 读取，识别结束（无论成功、超时或错误）必须清理该子目录，避免截图残留在磁盘上。
- **OCR 结果字段与可选 warning**：`ocr.Result` 的 JSON 字段为 `text`、`language`、`warning`，均不可省略（`warning` 始终存在，可为空串）；前端镜像在 `frontend/src/types.ts`，由 `cmd/type/contract_test.go` 核对。
- **OCR 在独立 goroutine 中执行，不阻塞界面线程**：`mygo` 的 `handleCall` 为每次绑定调用另起 goroutine；`RecognizeImage` 可在其中同步等待 PowerShell 进程，但 `GetOcrLanguages`/`RecognizeImage` 仍不得在 `s.mu` 等状态锁内执行，避免影响状态轮询与取消。
- **截图读取与上传前校验双端一致**：前端 `ocrInput.ts` 将图片限制为 20 MiB 与五种 MIME 类型后才读成 data URL；后端再次按字节校验（不信任前端）。`decodeImageDataURL` 同时接受带 `data:...;base64,` 前缀与裸 base64，解码失败的错误文案属于契约。
- **全局快捷键使用专用消息线程**：`internal/win32/hotkey_windows.go` 的 `GlobalHotkey` 在独立 goroutine 中 `runtime.LockOSThread`，先 `PeekMessageW(..., PM_NOREMOVE)` 建立消息队列，再 `RegisterHotKey(0, 1, MOD_CONTROL|MOD_ALT|MOD_NOREPEAT, VK_RETURN)`，在同一线程 `GetMessageW` 循环接收 `WM_HOTKEY`，退出时同线程 `UnregisterHotKey`。严禁把热键窗口/消息循环挂到 MyGo 的 WebView2 主消息循环上。
- **热键事件容量 1、永不阻塞且不关闭**：`Events()` 返回容量 1 的 channel，消息线程用非阻塞发送合并重复触发；`Stop()` 通过 `PostThreadMessageW(WM_QUIT)` 唤醒线程并等待其反注册退出，返回后清空未读通知；`Start`/`Stop` 可重复调用并由互斥锁串行化。`Events` 通道不随 `Stop` 关闭，重启后复用。
- **热键注册失败不阻断启动**：`attach` 中 `Start()` 失败只记录 `hotkeyErr`，不阻止窗口创建；`GetHotkeyStatus` 将失败原因交给界面显示，用户仍可点击「继续下一段」。热键 goroutine 监听 `Events` 调用 `ContinueQueue` 并忽略“当前不在等待态”的错误；`shutdown` 时先关闭 stop 通道再 `Stop` 热键，避免退出后继续投递。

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
