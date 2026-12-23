# 架构、构建与开发规范

本文件汇总仓库分层架构、单一事实来源、构建发版链路与代码注释治理规则。

## 架构与工具链

### 分层与包职责

Go 代码按单向依赖分为四包三层（装配层 → 业务层 + 平台层；平台层实现业务层接口，业务层零平台依赖）：

- **`internal/typing/`（业务层）**：定义 `TextInjector`、`Clipboard`、`Foreground` 消费方接口，实现 `TypingService` 状态机、并发任务槽、焦点漂移判定与冻结文案。不带 OS 构建约束，可在任意平台独立运行单测。
- **`internal/win32/`（平台层）**：带 `windows && (amd64 || arm64)` 构建约束，纯 Go 调用 Win32 DLL 实现 `SendInput` / `WM_CHAR` 注入、全格式剪贴板快照恢复、前台窗口与焦点子窗口探测及原生 `MessageBoxW` 启动提示；末尾以 `var _ typing.X = ...` 做编译期接口核对。
- **`internal/web/`（资源嵌入层）**：通过 `go:embed` 嵌入 `dist/index.html` 单文件前端产物。产物入库，无 Node 环境也可直接 `go build` 与 `go test`。
- **`cmd/type/`（装配层）**：直接依赖上游 `github.com/egoist/mygo`（纯 Go、无 cgo）托管 Win32 窗口、WebView2 宿主、DPI 适配、置顶与单实例锁；注册 `Type` 绑定服务并注入 `PreloadScript` 全局函数桥接；通过 `dev` 构建标签切换 `devserver_prod.go`（内嵌页面、禁 DevTools）与 `devserver_dev.go`（Vite 地址、开 DevTools）。

前端位于自包含的 `frontend/` 目录（Vue 3 + TypeScript + Vite + `vite-plugin-singlefile`）。`tsconfig.json` 仅覆盖 `src/`，`tsconfig.test.json` 独立覆盖 `test/`，防止 `@types/node` 的 `NodeJS.Timeout` 污染浏览器端 `window.setTimeout` 返回类型；单测直接使用 Node 内置 `node:test` 运行器配合假时钟执行。

### 仓库工具（`tools/`）

- **`tools/mkres`**：基于纯 Go `winres` 库，一次生成 `amd64` 与 `arm64` 两份 `cmd/type/version_<arch>.syso`，写入多尺寸图标、PE 版本资源与 `PerMonitorV2` DPI manifest，取代 C 工具链的 `windres`。
- **`tools/pecheck`**：构建后解析产物 PE 结构，读回核对目标架构、版本字段、图标资源与 DPI manifest 是否确实链入 `.exe`（`.syso` 缺失时 `go build` 不会报错，必须靠读回把关）。
- **`tools/repo-check`**：仅含测试的仓库治理闸门包（`go test ./...` 自动覆盖），核对注释规则、文档地图、源码文档指针、Markdown 本地链接、README 项目结构树、发布说明与构建脚本约束。
- **`tools/equivcheck`**：基于 `go/parser` 比对两个 Git 修订之间的函数体 token 序列，辅助验证纯结构重构零函数体行为变化。
- **`tools/wmcharprobe`**：配合 `testdata/completion-guard.html` 实测 `WM_CHAR` 文本直投与 `SendInput` 按键通道行为的独立探针。
- **`tools/gen-icon`**：自包含 `uv` + Pillow 项目（`uv run --directory tools/gen-icon gen_icon.py`），从 `assets/icon.jpg` 字节级可复现地生成圆角多尺寸 `assets/icon.ico`。
- **`tools/less-ai-tone`**：对外文档与发布说明的写作痕迹检查规则与辅助脚本。

产品构建全程为纯 Go，不引入任何 cgo 依赖；仅在 Windows 本地或 CI 执行 `go test -race` 时需要 MinGW `gcc` 支持竞态检测器。`.gitattributes` 通过 `-linguist-detectable` 将测试、脚本与工具目录排除出语言统计，使仓库语言条仅反映产品源码。

## 单一来源

仓库内跨文件共享的关键事实均遵循“一处定义、自动校验”原则：

| 事实 | 唯一定义处 | 同步与校验机制 |
|---|---|---|
| 产品版本号 | `cmd/type/main.go` 的 `var version` | 提取正则仅在 `scripts/version.ps1` 的 `Get-TypeVersion` 实现一处（`repo-check` 禁止第二份正则）；`scripts/build.ps1` 自动改写 `frontend/package.json` 与 `package-lock.json` 两处根版本，`verify.yml` 校验同步 |
| Node.js 主版本 | `.node-version`（当前为 `26`） | `verify.yml`、`ci.yml` 与 `scripts/build.ps1` 共同读取；`build.ps1` 在改写任何文件前先校验本机 Node 主版本一致。主版本不锁死在旧 LTS：需要跟进新主版本时同步更新 `.node-version`、README 与脚本注释，再用新版本重跑 `build.ps1` 提交重新生成的内嵌产物 |
| 内嵌前端单文件 | `frontend/src` → `internal/web/dist/index.html` | `verify.yml` 重新执行前端构建并用 `git hash-object --path=...`（自动归一 CRLF/LF）比对入库产物，漂移即红 |
| 发布构建参数 | `go build -trimpath -ldflags="-H windowsgui -s -w"` | `repo-check` 扫描 `scripts/build.ps1`、`ci.yml`、`release.yml` 真实代码行，强制一致且均带 `-trimpath` |
| PowerShell 脚本编码 | `scripts/build.ps1`、`scripts/version.ps1` 首三字节 UTF-8 BOM | Windows PowerShell 5.1 对无 BOM 脚本按系统 ANSI 解码会导致中文注释吞换行；`repo-check` 与 `verify.yml` 双重校验 `EF BB BF` |
| CI 校验集合 | `.github/workflows/verify.yml` | `ci.yml` 与 `release.yml` 通过 `workflow_call` 复用同一份工作流；Actions 第三方步骤统一锁定 commit SHA，由 `.github/dependabot.yml` 按周巡检 Go、npm 与 Actions 更新 |

## 构建与发版

### 本地构建

日常修改了前端源码或版本号后，统一在仓库根目录运行：

```powershell
powershell -ExecutionPolicy Bypass -File .\scripts\build.ps1
```

脚本依次执行：提取 `main.go` 版本号 → 校验本机 Node 主版本 → 同步 `package.json` 与 `package-lock.json` 根版本（含位置守卫与读回核对） → `npm run build` 生成单文件 `internal/web/dist/index.html` → 固定 `GOARCH=amd64` 与空 `GOFLAGS` 运行 `tools/mkres` 和 `go build` → 独立核对 `FileVersion` 并运行 `tools/pecheck` 读回校验。

### 发版流程

用户可见的新能力（新开关、新注入模式、界面交互变化）递增次版本号，内部重构、工具链维护与缺陷修复递增补丁号。发版顺序固定为：

1. 在 `cmd/type/main.go` 更新 `var version = "X.Y.Z"`。
2. 新建 `release-notes/vX.Y.Z.md`，包含 `Type-X.Y.Z-windows-amd64.zip` 与 `arm64.zip` 下载表及本次变化说明（若新增了随二进制分发的第三方依赖，同步更新 `THIRD_PARTY_NOTICES.md`）。
3. 运行 `scripts/build.ps1` 同步前端版本、重编内嵌产物并通过本地 `go test -count=1 -race ./...`。
4. 将代码、文档与发布说明一并提交推送到远端后，打标签 `git tag vX.Y.Z && git push origin vX.Y.Z`（或在 GitHub Actions 页面手动触发 `Release` 工作流并填入版本号）。

`release.yml` 先完整跑通 `verify.yml`（`gofmt`、`go vet`、`go test -race`、`govulncheck`、前端检查、产物漂移、版本同步），再核对标签与 `main.go` 版本及 `release-notes/vX.Y.Z.md` 包名一致，随后双架构构建 `amd64`/`arm64`、逐个通过 `tools/pecheck` 读回校验、打包单文件 `.zip` 并以 `release-notes/vX.Y.Z.md` 原文创建或更新 GitHub Release。

## 注释规范

代码注释只记录“单读代码与测试无法直接推出的结论”（实测边界、被否决方案及原因、跨函数时序或 ABI 约束），不复述函数签名与显而易见的语句逻辑。`internal/win32` 内紧贴代码的 Win32 怪癖说明保留在实现原地。

### 三种合法形态与预算

1. **局部说明（≤ 5 行）**：紧贴关键代码解释“为什么必须这样写”（如 `^uintptr(n)` 位取反、剪贴板锁边界、采样置于锁外）。
2. **跨文件指针（格式冻结）**：跨函数或跨文件的工程不变量统一写进 `docs/`，源码中只留指针、不再重复铺陈散文。指针格式必须严格为：
   `见 docs/<文件名>.md「<小节标题>」`
   `见` 后跟一个空格，路径指向真实存在的 `docs/*.md`，`「」` 内必须匹配目标文档中的真实标题（支持前缀匹配）。严禁写无 `「<小节>」` 的裸路径引用。
3. **文件头注释（≤ 5 行）**：简述包或文件职责与核心不变量索引，不写版本演进流水账。

### 硬性闸门（`tools/repo-check`）

- **单块连续注释 ≤ 10 行**：扫描 `cmd/`、`internal/`、`tools/` 与 `frontend/{src,test,tools}` 下全部 `.go`、`.ts`、`.vue`、`.mjs` 文件，任何连续整行 `//` 注释块（及前端行首 `/* ... */` 块）超过 10 行直接报错，超长说明必须拆块或上移至 `docs/`。
- **Go 源码禁止块注释（`/* ... */`）**：通过 `go/parser` 检查全部 `.go` 文件，一律使用整行 `//` 注释，确保构建契约等按行剥离注释的检查器不会把块注释误判为有效代码。
- **指针与链接可解析**：`TestDocSectionReferencesResolve` 核对所有 `见 docs/...` 指针文件与小节标题均真实存在且无裸引用；`TestMarkdownLinksResolve` 核对仓库内 Markdown 相对文件链接全部有效；`TestDocsMapCoversAllDocs` 核对 `docs/` 下所有 `.md` 均非空且已在 `AGENTS.md` 登记链接。
