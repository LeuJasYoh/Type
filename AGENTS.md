# AGENTS.md：工程约定

人类读者请先看 [README.md](README.md)；本文件是面向在此仓库工作的 AI 编码代理与开发者的精简作业规范。

## 四条铁律

1. **冻结文案逐字不改**：状态机文案、启动提示框与冻结按钮标签属于发布契约，清单见 [docs/behavior-contract.md](docs/behavior-contract.md)；允许新增，但新增必须同步登记进清单与契约测试。
2. **改前端必重跑构建并提交内嵌产物**：修改 `frontend/src` 或 `frontend/index.html` 后，必须运行 `scripts/build.ps1` 重新生成并提交 `internal/web/dist/index.html`（`go:embed` 本地不报旧产物，CI 漂移检查会直接失败）。
3. **版本号只改 `cmd/type/main.go` 一处**：`var version = "..."` 是唯一来源，`frontend/package.json`、`frontend/package-lock.json` 与 `.syso` 资源版本全部由 `scripts/build.ps1` 与构建链自动同步。
4. **发版必带发布说明同提交**：修改版本号必须同一次提交新增 `release-notes/v<版本>.md`（内含 `Type-<版本>-windows-` 下载表），推送后打 `v<版本>` 标签由 CI 完成构建、校验与发布。

## 文档地图

动手前按改动范围先读对应专题，源码注释中的 `见 docs/<文件>.md「<小节>」` 指针直接对应以下三份文档的二级标题：

| 改动领域 | 必读文档 |
|---|---|
| 跨端绑定签名 / 状态 JSON / 冻结文案 / 后端入参校验 | [docs/behavior-contract.md](docs/behavior-contract.md) |
| 并发任务槽 / 焦点锁定 / 文本直投 / 剪贴板快照 / 界面缩放与主题 / 单实例与零值边界 | [docs/invariants.md](docs/invariants.md) |
| 分层架构 / 单一来源 / 构建与发版 / 代码注释规范 | [docs/development.md](docs/development.md) |

## 常用命令

```powershell
# 权威一键构建（同步版本 → 前端打包 → mkres 生成资源 → go build → pecheck 读回校验）
powershell -ExecutionPolicy Bypass -File ./scripts/build.ps1

# ARM64 交叉编译（需先跑过 mkres 生成双架构 .syso）
$env:GOARCH = "arm64"; go build -trimpath -ldflags="-H windowsgui -s -w" -o Type-arm64.exe ./cmd/type

# Go 校验三件套（含 tools/repo-check 仓库治理闸门；-race 在 Windows 上需 MinGW gcc）
gofmt -l ./cmd ./internal ./tools
go vet ./...
go test -count=1 -race ./...

# 单独运行仓库治理闸门（注释预算、块注释禁令、README 结构树、文档指针与链接、发布说明）
go test -count=1 ./tools/repo-check

# 产物 PE 资源读回校验
go run ./tools/pecheck -exe Type.exe -version 2.0.2 -arch amd64

# 前端格式、类型与单测
cd frontend; npm run format:check; npm run typecheck; npm test

# 前端 HMR 开发模式（正式构建不含外部 URL 入口，必须加 -tags dev）
cd frontend; npm run dev
go build -tags dev -o Type-dev.exe ./cmd/type
```

## 提交前同步检查表

每次提交前逐项核对，文档与代码放在同一次提交：

| 变更内容 | 同步动作 |
|---|---|
| 新增或调整用户可见功能 / 已知限制 | 更新 [README.md](README.md) 对应章节 |
| 新增用户可见文案 | 登记到 [docs/behavior-contract.md](docs/behavior-contract.md) 并补齐契约测试字面量 |
| 增删源码文件或目录 | 更新 [README.md](README.md)「项目结构」目录树，确认 `.gitattributes` 语言统计规则覆盖新测试/工具目录 |
| 调整并发、注入、剪贴板或窗口机制 | 同步 [docs/invariants.md](docs/invariants.md) 对应小节，保持源码注释指针可解析 |
| 调整构建脚本、工具链、CI 或注释规则 | 同步 [docs/development.md](docs/development.md) 与本文件常用命令 |
| 升级版本号准备发版 | 只改 `cmd/type/main.go` 的 `version`，跑 `scripts/build.ps1`，新增 `release-notes/v<版本>.md` |
