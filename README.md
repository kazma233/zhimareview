# zhimareview

基于 [MyGo](https://mygo.egoist.dev)（Go 原生 UI）的单窗口多 tab git 查看工具。一个窗口同时看多个项目，递归扫描其中的 git 仓库，专注改动、diff、历史与远程状态；暂存可做，提交交给外部工具。

## 功能

- **多项目工作区**：单窗口多 tab，每个 tab 独立选择根目录并递归扫描仓库；支持拖动排序、重命名、手动/规则配色与重启恢复；单实例运行。
- **改动与文件**：左栏头行「差异 / 目录」两档切换，右侧随视图给出图标开关——差异视图的列表图标在改动树与平铺列表间切换，文件视图的目录压缩图标（flat）默认把单目录链压缩成一行（松开逐级分行展开，整链展开/收起）；左栏按已暂存/未暂存展示改动或真实文件树，按状态着色；带改动的文件直接进 diff，支持暂存、取消暂存、整文件与逐 hunk 还原。
- **diff 与文件查看**：官方 DiffView，头部两组控件：diff 布局「统一/分栏」（全局偏好，按文件能力禁用）与 Markdown「源码/预览」（会话态，默认源码）；支持折叠上下文、查找、图片与 SVG 对比/缩放（SVG 底部展示不支持特性列表，为空时隐藏）、内容变化保持滚动位置；文件按语言高亮，无改动 Markdown 默认源码、可切预览；Markdown 预览中链接需按住 Ctrl/Cmd + 左键点击才跳转，按住 Ctrl/Cmd 悬停链接立即显示目标提示。
- **提交历史**：查看当前分支（HEAD 可达）的提交历史，支持 merge 筛选、详情 diff、按标题/作者/hash 搜索、复制 hash 与 revert。
- **全局搜索**：搜索当前工作区所有仓库的文件名与内容，结果高亮并可打开文件。
- **SSH 远程**：浏览远程目录与文件，使用远程 git；保存服务器配置，密钥服务器一键连接，密码服务器每次输入密码（不保存）；主机密钥按 known_hosts 校验，未知主机显式确认；Markdown 预览支持本地/远程图片与相对链接（含 `../`），文件变化自动刷新；重启恢复时密钥档案主动尝试一次、密码档案与运行中断线保持断线空状态（保留 tab 名称与会话），点重新连接或刷新后再认证/重连。
- **git fetch/pull**：项目卡按仓库提供 fetch 与 pull（默认快进），另有全部 fetch，展示进度和错误。
- **刷新**：本地文件监听，远程 15 秒轮询；窗口聚焦或切 tab 自动刷新。
- **设置与日志**：日志开关/级别与诊断包导出。

## 安装与运行

```bash
go tool mygo dev      # 开发（热重载）
go test ./...         # 测试
go tool mygo vet      # 框架侧检查
go tool mygo build    # 构建当前平台产物
task install          # 构建并安装到当前用户
```

## 边界

- 不提供提交功能，提交由外部工具完成。
- pull 默认只允许快进，需要变基时手动选择 `--rebase`。
- 远程主机仅支持 POSIX 路径。
- 不支持 heic 图片。

## 文档

- 架构与关键实现：[docs/architecture.md](docs/architecture.md)
- SSH 远程与服务器档案 BDD：[docs/context/bdd-ssh-remote.md](docs/context/bdd-ssh-remote.md)
- 技术决策记录：[docs/decisions/decisions.md](docs/decisions/decisions.md)
- 领域词汇表：[GLOSSARY.md](GLOSSARY.md)
- 日志与诊断 BDD：[docs/context/bdd-logging.md](docs/context/bdd-logging.md)
- 日志最佳实践调研：[docs/context/logging-best-practices.md](docs/context/logging-best-practices.md)

## License

MIT，见 [LICENSE](LICENSE)。
