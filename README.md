# Type

**键盘模拟输入器**：在文本框中输入内容，倒计时结束后自动模拟键盘键入到目标窗口。单文件、零运行时依赖。

[![CI](https://github.com/LeuJasYoh/Type/actions/workflows/ci.yml/badge.svg)](https://github.com/LeuJasYoh/Type/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/LeuJasYoh/Type)](https://github.com/LeuJasYoh/Type/releases)
[![Downloads](https://img.shields.io/github/downloads/LeuJasYoh/Type/total)](https://github.com/LeuJasYoh/Type/releases)
[![License](https://img.shields.io/github/license/LeuJasYoh/Type)](LICENSE)
![Platform](https://img.shields.io/badge/platform-Windows%2010%2F11%20x64%20%7C%20ARM64-blue)

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/screenshot-dark.png">
    <source media="(prefers-color-scheme: light)" srcset="assets/screenshot-light.png">
    <img alt="Type 主界面：单段输入与多段输入切换、识别截图入口、文本输入框、绕过粘贴检测与文本直投开关、延迟滑块，以及正在逐字符输入中的目标窗口与进度状态" src="assets/screenshot-light.png">
  </picture>
</p>

---

## 功能

- **多行文本输入**：支持中英文、符号与换行，纯 ASCII 走 `SendInput` 逐字符快速注入，含非 ASCII 字符默认切换为剪贴板 `Ctrl+V` 粘贴。
- **截图识字**：按 `Ctrl+V` 粘贴一张截图，或点击「识别截图」选择 / 拖入图片，由本机 Windows OCR 离线识别为可编辑文本；可自动合并段内换行、保留段间距与编号/项目列表、清理中文间空格，再一键填入输入框。图片只在本机处理，不上传网络。
- **多段输入**：把一篇长文拆成多段，逐段注入到不同输入框。每段完成后任务暂停等待，点击「继续下一段」或按全局快捷键 `Ctrl+Alt+Enter` 放行下一段；点击下一个输入框后按快捷键即可，无需反复复制粘贴。
- **绕过粘贴检测**：开启后强制逐字符注入，适合拦截 `paste` 事件与 `Ctrl+V` 的页面。
- **文本直投**：面向带代码补全与括号自动配对的在线编辑器，普通字符与 Tab 经 `WM_CHAR` 文本层直接注入，不触发补全弹窗劫持与自动配对；换行自动先发 `Esc` 关闭弹窗再按回车。
- **目标窗口预览与焦点漂移防护**：倒计时期间实时跟随当前前台窗口标题，注入开始时锁定顶层窗口句柄；中途焦点切走（含切回 Type 自身或弹出新窗口）立即中止并报告已输入字数。
- **剪贴板快照与恢复**：粘贴前备份可按字节复制的全部剪贴板格式，结束后在同一把剪贴板锁内校验并恢复原内容；用户中途复制了新内容则跳过恢复，恢复失败在状态栏明确提示。
- **可控任务生命周期**：1~9 秒倒计时可调，运行中防重入，支持随时取消；关闭窗口时自动取消在途任务并等待剪贴板收尾恢复。
- **窗口自适应与置顶**：按显示器 DPI 与可用工作区自动适配设计尺寸并居中，标题栏支持一键置顶与明暗主题切换。

---

## 系统要求与下载

| 项目 | 说明 |
|---|---|
| 操作系统 | Windows 10 / 11（64 位 x64 或 ARM64） |
| WebView2 | Windows 11 预装；Windows 10 需安装 [WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/)（缺失时程序会弹窗引导下载） |
| 截图识字 | 使用系统自带的 `Windows.Media.Ocr`；若识别时报缺少 OCR 语言，请在「设置 → 时间和语言 → 语言和区域 → 中文(简体) → 语言选项」中安装「光学字符识别」可选功能（或对应的其他语言包） |

从 [Releases](https://github.com/LeuJasYoh/Type/releases) 下载对应架构压缩包，解压后直接运行 `Type.exe`：

| 压缩包 | 适用设备 |
|---|---|
| `Type-<版本>-windows-amd64.zip` | 常规 PC（Intel / AMD 处理器） |
| `Type-<版本>-windows-arm64.zip` | Windows on ARM（骁龙等 ARM 处理器） |

---

## 使用步骤

1. 运行 `Type.exe`，在文本框中填入待输入内容。
   - 需要从截图提取文字时：先在截图工具中完成截图（图片进入剪贴板），回到 Type 窗口按 `Ctrl+V`；或点击「识别截图」选择 / 拖入图片。在弹出的识别窗口里校对文字，按需选择「合并换行」「清理中文间空格」，再点击「添加到输入框」。
   - 需要分段输入时：切换到「多段输入」，为每个目标输入框准备一段内容；也可以把识别结果按空行拆成多段追加到列表。
2. 按需开启 **绕过粘贴检测**（强制逐字符）或 **文本直投**（防代码编辑器补全与配对干扰）。
3. 拖动滑块设定倒计时（1~9 秒），点击 **启动**。
4. 在倒计时结束前点击目标窗口输入框并保持其在前台，等待输入完成。
5. 多段输入时，每段输入完成后任务会停在等待态：点击下一个目标输入框，然后点击「继续下一段」或按 `Ctrl+Alt+Enter`。倒计时与焦点校验对每一段同样生效；取消会立即终止整个队列。

---

## 已知限制

- **提权窗口（UIPI）**：普通权限运行的 Type 无法向管理员窗口（如管理员终端）注入按键，程序会明确报错而不会静默显示完成。面向提权窗口时请以管理员身份运行 `Type.exe`。
- **剪贴板特殊格式与回退边界**：GDI 句柄型（`CF_BITMAP`、`CF_METAFILEPICT` 等）无法按字节复制，不纳入快照。剪贴板含延迟渲染等导致快照读不全时，程序不改动剪贴板，自动退回逐字符输入；一旦快照完整并开始写入剪贴板，后续失败会直接报告具体原因，不再重打逐字符以免重复输入。
- **文本直投边界**：仅作用于逐字符路径，含非 ASCII 文本需同时勾选「绕过粘贴检测」才会走文本层。换行前会无条件发送 `Esc`，请勿在浏览器全屏或 Vim 等 `Esc` 具副作用的场景开启；取不到目标子窗口焦点句柄时会自动退化为按键注入。
- **焦点漂移检测粒度**：锁定与比对都在顶层窗口句柄层级。顶层窗口切换或弹出模态框会立即中止，但同一窗口内部切换输入框或浏览器切换标签页无法感知；检查与注入之间存在毫秒级间隙，切换恰逢其间最多漏入一两个字符。
- **截图识别的边界**：识别效果取决于系统 OCR 语言包与截图清晰度，手写体、艺术字、严重倾斜或低分辨率图片可能识别错误，填入前请在识别窗口校对。段间距过小、单行文字或特殊版式可能仍被合并为一段，可关闭「合并换行」或手动调整。仅接受 PNG、JPEG、BMP、GIF、TIFF，单张不超过 20 MB；需要对应语言的 OCR 组件，否则会提示安装。识别过程不联网。
- **多段输入与快捷键**：每段输入后必须显式继续，不会自动切换到下一个输入框；若按继续时焦点仍在 Type 自身，会保持等待并提示先点击目标输入框。快捷键固定为 `Ctrl+Alt+Enter`；若被其他程序占用导致注册失败，界面会提示，此时仍可点击「继续下一段」按钮。连按快捷键只放行当前等待的一次，不会跳过后续暂停点。用快捷键继续后，界面轮询最多约 100 ms 后才隐藏旧的「继续下一段」按钮；这段极短窗口内请不要点击旧按钮，否则会把 Type 切回前台并中断当前段输入。快速双击「继续下一段」时，第二下可能把 Type 切回前台，界面会安全地退回等待而不会重复或跳段，再点一次即可继续。
- **单实例与固定窗口尺寸**：同时只运行一个实例，重复启动仅闪烁已有实例任务栏图标，不抢占前台焦点。窗口尺寸固定且在启动时按当前显示器计算一次，跨不同缩放比例的显示器拖动后不重新缩放，超出视口时退化为页面内滚动。
- **主题不跨启动保留**：内嵌页面以无源文档加载，浏览器禁用 `localStorage`，手动切换的明暗主题仅在当次运行有效，重启后恢复跟随系统深浅色。
- **低完整性目录排障**：若 `Type.exe` 所在目录被沙箱或安全软件标为 Low 完整性级别，WebView2 无法写入用户数据目录（`HRESULT 0x800700aa`），表现为窗口空白。在终端执行 `icacls "<目录路径>" /setintegritylevel (OI)(CI)Medium` 后重新编译或重新复制 `Type.exe`（或移至普通目录运行）即可恢复。另实测把 `Type.exe` 放在含中文/非 ASCII 字符的目录下直接运行时，WebView2 也可能初始化失败而只显示空白窗口（原版同样存在）；请安装或复制到纯英文路径（如默认安装目录）后再运行。
- **杀毒软件误报**：`SendInput` 与剪贴板操作容易触发启发式误报，遇到拦截请添加信任或自行编译。

---

## 开发与自行编译

### 环境要求

- Windows 10 / 11（64 位）
- Go `1.27.5+`（窗口框架 `mygo` 为纯 Go 实现，编译发布无需 C 工具链；跑 `go test -race` 需 MinGW `gcc`）
- Node.js `26`（与 `.node-version` 保持一致，避免前端单文件构建字节漂移；Node 主版本可以随官方 LTS 定期升级，升级后需重跑构建并提交内嵌产物）

### 常用构建与校验命令

```powershell
# 一键构建（同步版本 → 构建前端单文件 → 生成 PE 资源 → 编译 Type.exe → pecheck 读回校验）
powershell -ExecutionPolicy Bypass -File .\scripts\build.ps1

# 交叉编译 ARM64 发行版（先运行过 mkres 生成双架构 .syso）
$env:GOARCH = "arm64"; go build -trimpath -ldflags="-H windowsgui -s -w" -o Type-arm64.exe ./cmd/type

# 产物资源读回校验（核对 PE 架构、版本信息、图标与 PerMonitorV2 DPI manifest）
go run ./tools/pecheck -exe Type.exe -version <版本> -arch amd64

# Go 代码校验（含 tools/repo-check 仓库治理闸门）
gofmt -l ./cmd ./internal ./tools
go vet ./...
go test -count=1 -race ./...

# 前端格式、类型与单元测试
cd frontend
npm run format:check
npm run typecheck
npm test
```

### 前端 HMR 开发模式

正式构建不编译外部地址入口；联调前端需加 `dev` 构建标签，同时开启 DevTools 与右键菜单：

```powershell
cd frontend; npm run dev                        # 终端 1：启动 Vite (默认 http://localhost:5173)
go build -tags dev -o Type-dev.exe ./cmd/type   # 终端 2：编译开发版（可用 -dev 或 TYPE_DEV_URL 指定端口）
.\Type-dev.exe
```

### 项目结构

```
Type/
├── cmd/type/                ← 装配层：mygo 窗口配置、服务绑定与启动预检
│   ├── main.go              ← 入口装配、BindAs 注册与 PreloadScript 全局函数桥接
│   ├── devserver_prod.go    ← 正式构建：加载内嵌页面并禁用 DevTools
│   ├── devserver_dev.go     ← 开发构建（-tags dev）：连接 Vite 服务并开启 DevTools
│   ├── contract_test.go     ← 跨端绑定签名、JSON 字段与前端镜像契约测试
│   └── probe_contract_test.go ← 注入探针与产品直投分支一致性测试
├── internal/typing/         ← 业务层：输入状态机与并发控制（无平台构建约束）
│   ├── typing.go            ← TypingService、平台接口定义、冻结文案与时序常量
│   ├── taskrun.go           ← 单次任务生命周期执行（收尾/前置/倒计时/注入/终态）
│   ├── typing_test.go       ← 状态机与并发单元测试
│   ├── queue_test.go        ← 多段输入队列的等待/继续/取消/剪贴板失败测试
│   ├── contract_test.go     ← 冻结文案逐字表与状态 JSON 契约测试
│   ├── helpers_test.go      ← 字符分类与路径判定纯函数测试
│   └── shutdown_test.go     ← 退出收尾与剪贴板恢复等待测试
├── internal/ocr/            ← 本地 OCR：Windows.Media.Ocr 离线识别封装
│   ├── ocr.go               ← Result、Service、超时与输入校验
│   ├── ocr_windows.go       ← Windows 实现：PowerShell 调 Windows.Media.Ocr
│   ├── ocr_other.go         ← 非 Windows 构建占位实现
│   ├── ocr.ps1              ← 内嵌的 WinRT OCR 脚本
│   ├── ocr_test.go          ← OCR 输入校验与真实识别测试
│   ├── ocr_windows_test.go  ← Windows OCR 路径与错误映射测试
│   ├── testdata/sample_zh_en.png ← 中英文 OCR 测试截图
│   └── testdata/ocr_paragraphs.json ← 两段截图的真实 OCR 输出（含行框位置）
├── internal/win32/          ← 平台层：64 位 Windows 输入内核与原生提示框
│   ├── win32.go             ← Win32 DLL 过程加载与接口编译期断言
│   ├── win32_keyboard.go    ← SendInput 按键注入与 WM_CHAR 文本层直投
│   ├── win32_clipboard.go   ← 剪贴板全格式快照、原子比对与恢复
│   ├── win32_foreground.go  ← 前台顶层窗口采样与焦点子窗口探测
│   ├── win32_msgbox.go      ← 原生 MessageBoxW 封装
│   ├── win32_webview2.go    ← WebView2 不可用提示与官方下载页引导
│   ├── win32_test.go        ← 真实剪贴板与平台能力测试
│   ├── win32_inject_readback_test.go ← 进程内 EDIT 控件注入读回测试
│   ├── win32_webview2_test.go ← 启动提示弹窗行为单元测试
│   ├── hotkey_windows.go    ← 全局快捷键：专用消息线程注册/反注册与事件通知
│   └── hotkey_windows_test.go ← 真实热键触发、冲突与停止/重启测试
├── internal/web/            ← 前端单文件产物嵌入包
│   ├── web.go               ← go:embed 声明
│   └── dist/index.html      ← Vite 单文件打包产物（入库）
├── frontend/                ← Vue 3 + TypeScript 前端工程
│   ├── package.json         ← 前端依赖与脚本定义
│   ├── package-lock.json    ← 锁定依赖树
│   ├── vite.config.ts       ← Vite 单文件打包配置
│   ├── index.html           ← 页面入口（含首帧防闪白主题脚本）
│   ├── tsconfig.json        ← 产品源码 TypeScript 配置
│   ├── tsconfig.test.json   ← 单测 TypeScript 配置（隔离 Node 类型）
│   ├── .prettierrc.json     ← Prettier 格式规则
│   ├── .prettierignore      ← Prettier 忽略清单
│   ├── src/
│   │   ├── main.ts          ← Vue 应用挂载入口
│   │   ├── App.vue          ← 主界面组件
│   │   ├── style.css        ← 液态玻璃明暗双主题样式与低视口兜底
│   │   ├── ipc.ts           ← window.* 跨端绑定类型化封装
│   │   ├── types.ts         ← TypingStatus、TypingPhase 与 OcrResult 类型定义
│   │   ├── ocrInput.ts      ← 截图文件校验与 data URL 读取
│   │   ├── ocrText.ts       ← OCR 文本清理、中文空格处理与按空行分段
│   │   ├── composables/
│   │   │   ├── useTypingTask.ts ← 任务启停与自续轮询状态机
│   │   │   ├── useUiScale.ts    ← --ui-scale 观感缩放计算
│   │   │   └── useTheme.ts      ← 明暗主题切换
│   │   └── components/
│   │       ├── OcrDialog.vue    ← 截图选择/粘贴、识别、校对与填入弹窗
│   │       ├── StatusBar.vue    ← 状态栏与进度条组件
│   │       └── statusBarState.ts ← 状态栏类名与进度条显隐纯函数
│   ├── test/
│   │   ├── typingTask.test.ts      ← 轮询状态机单测
│   │   ├── ocrInput.test.ts        ← 截图输入校验单测
│   │   ├── ocrText.test.ts         ← OCR 文本清理与分段单测
│   │   ├── ocrDialogState.test.ts  ← OCR 弹窗换图/校验/卸载状态机单测
│   │   ├── statusBarState.test.ts  ← 状态栏纯函数与接线单测
│   │   ├── uiScale.test.ts         ← 观感缩放边界单测
│   │   ├── useTheme.test.ts        ← 主题切换与存储异常兜底单测
│   │   └── ts-resolve.mjs          ← Node 测试运行器 TS 解析钩子
│   └── tools/
│       └── layout-probe.mjs ← 无头 Edge 版式几何探针
├── assets/                  ← 图标源文件、编译用 ICO 与 README 明暗截图
│   ├── icon.ico             ← 多尺寸圆角应用图标
│   ├── icon.jpg             ← 图标源图
│   ├── screenshot-light.png ← 浅色界面截图
│   └── screenshot-dark.png  ← 深色界面截图
├── scripts/
│   ├── build.ps1            ← 本地权威一键构建脚本
│   └── version.ps1          ← 版本号提取单一实现（供脚本与 CI 共用）
├── tools/
│   ├── equivcheck/          ← Go 函数体 AST 重构等价性比对工具
│   ├── gen-icon/            ← 图标可复现生成管线（uv + Pillow）
│   ├── less-ai-tone/        ← 文档去 AI 味写作检查规则与脚本
│   ├── mkres/               ← 纯 Go 生成 Windows 图标/版本/DPI manifest 资源
│   ├── pecheck/             ← PE 架构与嵌入资源读回校验工具
│   ├── repo-check/          ← 仓库治理测试闸门（注释、结构树、链接、版本）
│   └── wmcharprobe/         ← WM_CHAR 与 SendInput 注入通道实测探针
├── testdata/                ← 防粘贴（paste-guard.html）与补全配对（completion-guard.html）测试页
├── docs/                    ← 核心工程契约、不变量与开发规范
├── release-notes/           ← 历次版本发布说明归档（v<版本>.md）
├── .github/
│   ├── dependabot.yml       ← Go / npm / GitHub Actions 依赖周更配置
│   └── workflows/           ← verify.yml（共用校验）、ci.yml 与 release.yml
├── go.mod / go.sum          ← Go 模块定义（直接引用上游 mygo v0.11.1）
├── .node-version            ← 前端构建锁定的 Node 主版本
├── .gitattributes           ← 行尾规则与 GitHub 语言统计范围
└── .gitignore               ← 忽略构建产物与本地缓存
```

---

## 许可

本项目采用 [MIT License](LICENSE) 开源发布。随二进制分发及构建期使用的第三方组件版权与许可声明见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。
