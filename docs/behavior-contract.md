# 行为契约

本文件定义前后端 IPC 接口、状态 JSON 结构与用户可见冻结文案，由 `internal/typing/contract_test.go` 与 `cmd/type/contract_test.go` 以字面量断言自动守护。

## 行为契约（冻结，改动需双端同步）

### 跨端全局函数（10 个）

装配层 `cmd/type/main.go` 通过 `mygo.BindAs("Type", svc)` 注册后端服务，并由 `PageOptions.PreloadScript` 注入 shim，将 `window.mygo.call("Type.<Method>", ...)` 映射为以下 10 个冻结的 `window.*` 全局函数（前端类型镜像在 `frontend/src/ipc.ts`）：

| 前端 `window.*` 签名 | Go 绑定方法签名 | 说明 |
|---|---|---|
| `startTyping(text: string, delay: number, forceRaw: boolean, textDirect: boolean): Promise<string>` | `StartTyping(text string, delay int, forceRaw bool, textDirect bool) (string, error)` | 启动倒计时与注入；后两个 `bool` 参数按位置传递，顺序不可调换（`TypingService.Start` 同位第 3 参名为 `forceSendInput`） |
| `cancelTyping(): Promise<string>` | `CancelTyping() (string, error)` | 请求取消在途任务 |
| `toggleTopmost(): Promise<boolean>` | `ToggleTopmost() (bool, error)` | 切换窗口置顶并返回切换后的实际状态 |
| `getTopmost(): Promise<boolean>` | `GetTopmost() (bool, error)` | 读取窗口当前置顶状态（供页面挂载或重载后同步按钮） |
| `getTypingStatus(): Promise<TypingStatus>` | `GetTypingStatus() (typing.TypingStatus, error)` | 轮询当前任务状态（`TypingService.Status()` 按值返回 `TypingStatus`） |
| `startQueueTyping(segments: string[], delay: number, forceRaw: boolean, textDirect: boolean): Promise<string>` | `StartQueueTyping(segments []string, delay int, forceRaw bool, textDirect bool) (string, error)` | 启动多段输入；四个参数按位置传递，后两个 `bool` 顺序不可调换（同 `StartTyping`） |
| `continueTyping(): Promise<string>` | `ContinueTyping() (string, error)` | 放行多段任务当前等待的下一段；非 `waiting` 时返回 `当前没有等待继续的多段输入` |
| `getOcrLanguages(): Promise<string[]>` | `GetOcrLanguages() ([]string, error)` | 列出本机可用的 Windows OCR 语言标签（空结果返回空数组而非 `null`） |
| `recognizeImage(imageBase64: string, language: string): Promise<OcrResult>` | `RecognizeImage(imageDataURL string, language string) (ocr.Result, error)` | 识别截图；入参为 data URL 或裸 base64，`language` 为空串表示使用默认语言；图片上限 20 MiB |
| `getHotkeyStatus(): Promise<string>` | `GetHotkeyStatus() (string, error)` | 返回全局快捷键 `Ctrl+Alt+Enter` 注册失败的原因；空串表示可用，仅用于界面提示 |

### 状态 JSON 与 Phase 枚举

`TypingStatus` 序列化后固定包含以下 8 个字段（严禁使用 `omitempty`，前端镜像在 `frontend/src/types.ts`）：

| JSON 字段 | 类型 | 语义 |
|---|---|---|
| `phase` | `TypingPhase` (`string`) | 枚举值固定为 7 个：`idle`、`countdown`、`typing`、`waiting`、`success`、`error`、`cancel`（仅 `success` / `error` / `cancel` 为终止态，前端据此停止轮询；`waiting` 为多段任务等待继续的非终止态） |
| `message` | `string` | 状态栏展示文案；`idle` 初态为空字符串 `""` |
| `progress` | `number` | 注入进度 `0~100`；`-1` 为隐藏进度条的哨兵值 |
| `secondsLeft` | `number` | 倒计时剩余秒数 |
| `targetWindow` | `string` | 倒计时期间为实时前台窗口标题，进入注入后为锁定的目标窗口标题 |
| `segmentIndex` | `number` | 多段任务当前（或刚完成）的段号，从 1 起；单段任务固定为 `0` |
| `segmentCount` | `number` | 多段任务总段数；单段任务固定为 `0` |
| `segmentsDone` | `number` | 已成功完成的段数；单段任务固定为 `0` |

服务初始化时的标准 JSON 字面量为：
`{"phase":"idle","message":"","progress":-1,"secondsLeft":0,"targetWindow":"","segmentIndex":0,"segmentCount":0,"segmentsDone":0}`

### 后端入参校验

校验判据必须落在后端 `TypingService.Start`，拒绝时不写倒计时状态、不占任务槽：

- **空文本校验**：`strings.ReplaceAll(text, "\r", "") == ""` 时当场返回错误 `无内容可输入`。仅含空格、制表符 `\t` 或换行 `\n` 的文本属于合法输入，严禁用 `trim()` 拦截。前端在纯空串 `""` 时做即时拦截提示 `请输入要模拟键入的文本`。
- **倒计时区间校验**：`delay` 不在 `1~9` 闭区间内时当场返回错误 `倒计时秒数需在 1~9 秒之间`；前端滑块 `min="1" max="9"` 与后端常量 `minCountdownSec` / `maxCountdownSec` 双端镜像核对。
- **多段校验**：`StartQueue` 在 `segments` 为空时返回 `无内容可输入`；任一段剔除 `\r` 后为空时当场返回 `第 N 段无内容可输入`（`N` 从 1 起），不占任务槽。`delay` 校验与单段一致。前端在发 IPC 前按同样判据拦截空段，并指出段号。
- **OCR 入参校验**：空图片、超过 20 MiB、非 PNG/JPEG/BMP/GIF/TIFF 的图片均在 `internal/ocr` 拒绝；错误文案见下方「截图识字与多段输入文案」。语言为空串使用系统默认 OCR 语言；指定语言不可用时返回 `指定的 OCR 语言“<tag>”在本机不可用` 并列出可用语言。

### 冻结状态机文案清单

以下文案已逐字冻结，各错误文案对应不同落点事实，严禁改写或合并（新增文案须先登记至此并补入 `internal/typing/contract_test.go`）：

| 场景 | 冻结文案字面量 |
|---|---|
| 倒计时（前后端逐字一致） | `剩余 N 秒 — 请聚焦目标窗口...` |
| 逐字符进度 | `正在逐字符输入 N / M ...` |
| 剪贴板路径开工（含中日韩字符/全角标点，`containsCJK` 为真） | `检测到中文，正在操作剪贴板...` |
| 剪贴板路径开工（含非 ASCII 但无中日韩字符，如 emoji/西里尔字母） | `检测到非英文字符，正在操作剪贴板...` |
| 剪贴板打开或写入失败 | `剪贴板操作失败` |
| 正常完成 | `输入完成` |
| 完成但剪贴板未能恢复 | `输入完成，但剪贴板未恢复，原内容可能已丢失` |
| 失败且剪贴板亦未恢复时追加后缀（以 `；` 连接在具体原因后） | `剪贴板未恢复，原内容可能已丢失` |
| 用户取消（前后端逐字一致） | `已取消` |
| 兜底通用失败（仅在无具体原因可归类时使用） | `输入失败` |
| 空文本拒绝 | `无内容可输入` |
| 秒数越界拒绝 | `倒计时秒数需在 1~9 秒之间` |
| 运行中重入拒绝 | `已有输入任务在运行中，请先取消或等待完成` |
| 上一任务让位超时 | `启动失败：上一任务未能及时退出` |
| 倒计时结束焦点仍在 Type 窗口 | `未切换到目标窗口：倒计时结束时焦点仍在 Type，请重新启动后聚焦目标窗口` |
| 倒计时结束没有可用的前台窗口 | `未找到可输入的目标窗口：倒计时结束时没有可用的前台窗口，请重新启动后聚焦目标窗口` |
| 逐字符或按键被目标拒绝（UIPI 等） | `输入中断：目标窗口拒绝了模拟按键，可能其权限高于 Type` |
| 剪贴板已写入但 `Ctrl+V` 被目标拒绝 | `粘贴未生效：目标窗口拒绝了模拟按键，可能其权限高于 Type` |
| 焦点漂移中止（尚未注入任何字符） | `输入中断：目标窗口已切换，未输入任何内容` |
| 焦点漂移中止（逐字符路径已注入 `N` 字） | `输入中断：目标窗口已切换，已输入 N 字` |
| 焦点漂移中止（`Ctrl+V` 发出瞬间发生切换） | `输入中断：目标窗口已切换，粘贴结果无法确认` |
| 前端空闲态占位（`phase === 'idle'` 且 `message === ''` 时由 `StatusBar.vue` 显示，不写回 `TypingStatus`） | `就绪` |
| 前端纯空串即时校验提示 | `请输入要模拟键入的文本` |
| 多段任务空段拒绝（`N` 为从 1 起的段号） | `第 N 段无内容可输入` |
| 多段任务一段完成、等待继续 | `第 N 段输入完成，请点击下一个输入框后按 Ctrl+Alt+Enter 继续` |
| 等待继续时焦点仍在 Type | `焦点仍在 Type：请先点击下一个输入框，再按 Ctrl+Alt+Enter 继续` |
| 非等待态收到继续指令 | `当前没有等待继续的多段输入` |

### 截图识字、多段输入与快捷键文案

以下为新增用户可见文案；OCR 的完整错误链（如超时、缺少语言包、缩放提示）由 `internal/ocr/ocr_test.go` / `ocr_windows_test.go` 断言，队列与快捷键提示由 `internal/typing/queue_test.go`、`frontend/test/typingTask.test.ts` 与 `cmd/type/contract_test.go` 断言：

| 场景 | 文案字面量 |
|---|---|
| 前端继续快捷键不可用提示（`App.vue`，`waiting` 且注册失败时显示） | `全局快捷键暂不可用，请点击「继续下一段」。` |
| 继续按钮 `title`（热键可用） | `继续下一段（快捷键 Ctrl+Alt+Enter）` |
| 继续按钮 `title`（热键不可用） | `继续下一段` |
| 全局快捷键展示标签（Go `ContinueHotkeyLabel` 与前端一致） | `Ctrl+Alt+Enter` |
| OCR 空图片 | `图片内容为空` |
| OCR 超限 | `图片超过 20 MiB 上限` |
| OCR 不支持的格式 | `不支持的图片格式` |
| OCR 临时截图无法打开（`io_error`，与图片损坏区分） | `无法读取截图文件` |
| OCR 不可用 | `Windows OCR 不可用` |
| OCR 缺少语言包 | `未安装 OCR 语言包` |
| OCR 指定语言不可用 | `指定的 OCR 语言未安装` |
| OCR 超时 | `OCR 识别超时` |
| OCR 未识别到文字提示 | `未识别到文字，请截取更清晰、文字更大的区域后重试。` |
| 前端截图校验：格式不支持 | `不支持的图片格式，请使用 PNG、JPEG、BMP、GIF 或 TIFF 截图` |
| 前端截图校验：文件为空 | `图片内容为空` |
| 前端截图校验：超过 20 MB | `图片过大，上限为 20 MB` |
| 前端截图读取失败 | `读取图片失败` |
| 后端截图 data URL 解码：空串 | `请先选择要识别的截图` |
| 后端截图 data URL 解码：格式错误 | `图片数据格式不正确` |
| 后端截图 data URL 解码：解码失败 | `图片数据无法读取, 请重新截图或选择图片` |

### 启动原生提示框文案

WebView2 缺失、初始化异常或绑定 panic 时，由 `internal/win32/win32_webview2.go` 经 `MessageBoxW` 弹出原生提示框（标题固定为 `Type 无法启动`，点“是”打开微软官方 WebView2 下载页，由装配层调用 `os.Exit(1)` 退出）：

- **运行时缺失（`MsgWebView2Missing`）**：
  `缺少 Microsoft Edge WebView2 运行时，Type 的界面需要它才能显示。\n\n点"是"打开微软官方下载页；装好后重新运行 Type 即可，不必重启电脑。\n点"否"直接退出。`
- **控制器初始化失败（`MsgWebView2InitFailed`）**：
  `WebView2 初始化失败，Type 的界面无法创建。\n\n点"是"打开微软官方下载页；装好或修复后重新运行 Type 即可。\n点"否"直接退出。`
- **前后端绑定失败（`MsgBindFailed`）**：
  `界面初始化失败，Type 无法把界面与后台接起来。\n\n点"是"打开下载页重新安装；点"否"直接退出。`

### 冻结界面按钮标签

- 模式开关 pill 标签固定为 `绕过粘贴检测`、`文本直投`（悬停 `title` 属可调短句，不入冻结清单）。
- 标题栏置顶按钮标签固定为 `置顶` / `取消置顶`（`App.vue` 按 `pinned ? '取消置顶' : '置顶'` 切换）。
