package main

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"zhimareview/internal/applog"
	"zhimareview/internal/git"
)

// diffSides 是一个改动文件的两侧文本；binary 时文本为空（binOld/binNew
// 带两侧字节供图片对比，非图片二进制两侧为空）。
type diffSides struct {
	oldValue string
	newValue string
	binary   bool
	binOld   []byte
	binNew   []byte
}

// sidesContentEqual 判断两侧内容是否一致（含二进制的两侧字节）；任一
// 侧未加载视为不等——equality 只对「已应用 vs 重读」这一组有意义。
func sidesContentEqual(a, b *diffSides) bool {
	if a == nil || b == nil {
		return false
	}
	return a.binary == b.binary && a.oldValue == b.oldValue &&
		a.newValue == b.newValue && bytes.Equal(a.binOld, b.binOld) &&
		bytes.Equal(a.binNew, b.binNew)
}

// loadSides 读取一个改动的两侧文本：
// unstaged 用 index 对工作区，staged 用 HEAD 对 index，untracked 直接看工作区。
// 二进制图片时读取两侧字节（旧侧从 git 对象取，新侧取工作区），供并排对比。
// 读取/执行失败返回 error 而不是空内容：把失败当空旧侧会让 diff 变成整文件新增；
// 只有 found=false（对象确实不存在/文件已删除）才是合法的空侧。
func loadSides(v git.Change) (*diffSides, error) {
	return loadSidesContext(context.Background(), v)
}

// oldSidePath 是改动旧侧在 git 对象/解码时的路径：改名/复制的旧内容在
// OrigPath。porcelain v1 目前不在工作区侧报 R（拆成 D + untracked），
// unstaged 通常等于 Path；统一口径，口径变化时旧侧仍正确。
func oldSidePath(v git.Change) string {
	if v.OrigPath != "" {
		return v.OrigPath
	}
	return v.Path
}

func loadSidesContext(ctx context.Context, v git.Change) (*diffSides, error) {
	s := &diffSides{}
	oldPath := oldSidePath(v)
	// showObjectBytes 读对象字节：ShowObject 的 string 经 Run 的 bytes.Buffer
	// 原样保留二进制内容，转换无损，不为此加 git 包的 []byte 变体
	showObjectBytes := func(rev, path string) ([]byte, error) {
		out, found, err := git.ShowObjectContext(ctx, v.RepoPath, rev, path)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, nil
		}
		return []byte(out), nil
	}
	// fillBinary 只给图片扩展名带字节：非图片二进制维持「二进制文件」空态。
	// 两侧都按分区语义取——staged 是 HEAD 对 index（旧侧在 HEAD，新侧在
	// index 而非工作区），unstaged 是 index 对工作区（旧侧在 index，删除时
	// 工作区无文件新侧为空）。worktree 是工作区当前内容；worktreeRead=false
	// 表示不适用或文件已删除。
	fillBinary := func(worktree []byte, worktreeRead bool) error {
		s.binary = true
		if !isImagePath(v.Path) {
			return nil
		}
		switch v.Section {
		case "untracked":
			// 未跟踪文件在 index 没有旧侧，不查 :0
			if worktreeRead {
				s.binNew = worktree
			}
		case "staged":
			oldBytes, err := showObjectBytes("HEAD", oldPath)
			if err != nil {
				return err
			}
			newBytes, err := showObjectBytes(":0", v.Path)
			if err != nil {
				return err
			}
			s.binOld, s.binNew = oldBytes, newBytes
		default:
			oldBytes, err := showObjectBytes(":0", oldPath)
			if err != nil {
				return err
			}
			s.binOld = oldBytes
			if worktreeRead {
				s.binNew = worktree
			}
		}
		return nil
	}
	switch v.Section {
	case "untracked":
		content, found, err := git.ReadWorktreeFileContext(ctx, v.RepoPath, v.Path)
		if err != nil {
			return nil, err
		}
		if !found {
			return s, nil
		}
		// 未跟踪文件没有 diff 可问，直接看内容里有没有 NUL；图片扩展名（含
		// 文本形态的 SVG）一律走图片对比，不因没有 NUL 落成文本 diff。
		if isImagePath(v.Path) || isBinary(content) {
			if err := fillBinary([]byte(content), true); err != nil {
				return nil, err
			}
			return s, nil
		}
		s.newValue = content
		return s, nil
	case "staged":
		binary := isImagePath(v.Path)
		if !binary {
			var err error
			binary, err = git.IsBinaryDiffContext(ctx, v.RepoPath, v.Path, true)
			if err != nil {
				return nil, err
			}
		}
		s.binary = binary
		if s.binary {
			if err := fillBinary(nil, false); err != nil {
				return nil, err
			}
			return s, nil
		}
		// 新文件暂存后 HEAD 没有该对象，旧侧为空；改名/复制的旧内容在
		// 旧路径（HEAD:OrigPath），新侧按现路径取
		oldVal, _, err := git.ShowObjectContext(ctx, v.RepoPath, "HEAD", oldPath)
		if err != nil {
			return nil, err
		}
		newVal, _, err := git.ShowObjectContext(ctx, v.RepoPath, ":0", v.Path)
		if err != nil {
			return nil, err
		}
		s.oldValue, s.newValue = oldVal, newVal
		return s, nil
	default:
		// 图片扩展名（含文本 SVG）不走 git 二进制探测：SVG 在 git 眼里是
		// 文本，必须按图片两侧取字节才能做预览对比。
		binary := isImagePath(v.Path)
		if !binary {
			var err error
			binary, err = git.IsBinaryDiffContext(ctx, v.RepoPath, v.Path, false)
			if err != nil {
				return nil, err
			}
		}
		s.binary = binary
		if s.binary {
			// 新侧是工作区内容：走 ReadWorktreeFile（远程经注册连接），
			// os.ReadFile 对 ssh:// 规格必然失败且错误会被吞——远程二进制/
			// 图片对比的新侧会永远空白；已删除时 found=false，新侧留空
			content, found, rerr := git.ReadWorktreeFileContext(ctx, v.RepoPath, v.Path)
			if rerr != nil {
				return nil, rerr
			}
			if err := fillBinary([]byte(content), found); err != nil {
				return nil, err
			}
			return s, nil
		}
		oldVal, _, err := git.ShowObjectContext(ctx, v.RepoPath, ":0", oldPath)
		if err != nil {
			return nil, err
		}
		s.oldValue = oldVal
		content, found, err := git.ReadWorktreeFileContext(ctx, v.RepoPath, v.Path)
		if err != nil {
			return nil, err
		}
		if found {
			s.newValue = content
		}
		return s, nil
	}
}

// isBinary 前 8KB 出现 NUL 即按二进制处理，不强行当文本显示。
func isBinary(content string) bool {
	head := content
	if len(head) > 8192 {
		head = head[:8192]
	}
	return bytes.IndexByte([]byte(head), 0) >= 0
}

// diffPane 是主区 diff 视图的状态，也是「打开会话」的所有者：每次打开
// 递增 seq（世代），在途加载凭世代落地（最新打开者胜），flip/adopt 是
// 同一会话内的原地改写、世代不变。唯一写点：openDiffAs/applyDiffState
// 的打开与加载、toggleStageFile 的分区翻转、flip/adopt 的会话对齐、
// closeDiff/reloadDiff、渲染帧里的布局与展开开关。
type diffPane struct {
	open *git.Change // 当前打开的 diff（nil=未打开）
	// seq 是打开会话世代：openDiffAs 递增并捕获，applyDiffState 校验
	// 相等才落地。替代旧的结构体值相等判定——不依赖 git.Change 可比较
	//（加非比较字段即编译炸），且 Code/RepoRel 等展示字段不参与同一性
	seq     int
	loading bool
	sides   *diffSides
	// imgOld/imgNew 是图片两侧的解码结果（位图或 SVG；src=nil 表示该侧
	// 无字节或解码失败，渲染时按占位提示处理）
	imgOld imageSide
	imgNew imageSide
	// imgZoom 是图片对比两列共享的缩放/平移状态（两列传同一指针即联动）；
	// 内容变化时在 applyDiffState 归位
	imgZoom imageZoom
	// zoomHandle 绑定新版图片列（一个 Handle 只能绑一个控件，旧版列靠
	// 点击聚焦），打开请求借此把键盘焦点送进内容区；focusPending 标记
	// 这次打开还没落过焦点（watch 同内容重读不重复抢）
	zoomHandle   ui.Element
	focusPending bool
	// fromDir 标记是否目录列表入口打开：目录入口的 diff 在改动消失后
	// 可回落只读查看；diff 列表入口打开的 diff 直接关闭
	fromDir bool
	// jumpLine 是新侧要定位到的行（1 起，0 = 无）：搜索结果的内容命中
	// 打开 diff 时带上，布局量好后（下一帧）滚动一次并清零
	jumpLine int
	// ed 是官方 diff 视图的跨帧状态（缓冲、布局、展开的上下文与滚动位置），
	// 查找条与还原按钮也由它承载；布局偏好是全局配置（diffPrefs().Layout），
	// 渲染帧经 diffLayout 换算后写入 ed.Layout
	ed *editor.DiffState
	// mdScroll 是 Markdown 预览的滚动位置，跨内容重载保留；打开新会话时
	// 换新状态从顶部开始（见 openDiffAs）
	mdScroll *ui.ScrollState
	// md 是 Markdown 预览会话的图片加载状态（Options 与传输快照），换 diff/
	// 重连时重建
	md *mdSession
	// anchor 是跨文件链接带来的锚点：applyDiffState 建好会话后转入 mdSession，
	// 首帧后由 markdownPreview 滚动并清空
	anchor string
}

// target 返回当前打开 diff 的文件绝对路径；未打开返回空串（调用方必须
// 先判 open——空串在 hitHint 语义里是全命中）。
func (d *diffPane) target() string {
	if d.open == nil {
		return ""
	}
	return changeAbs(*d.open)
}

// flip 在当前会话内翻转打开 diff 的分区（暂存/取消暂存成功后）：原地
// 改写、世代不变，reloadDiff 按同一会话重读。
func (d *diffPane) flip() {
	if d.open == nil {
		return
	}
	if d.open.Section == "staged" {
		d.open.Section = "unstaged"
	} else {
		d.open.Section = "staged"
	}
}

// adopt 把会话对齐到模型里的当前条目（同一文件的分区被外部改变）：
// 原地改写、世代不变，重读由 reloadDiff 走加载管线判定内容。
func (d *diffPane) adopt(v git.Change) {
	if d.open == nil {
		return
	}
	*d.open = v
}

// openDiff 打开一个文件的 diff（diff 列表入口）：先置占位再后台加载两侧。
// 展开态取全局偏好（diffPrefs().Expand）。帧内调用时改状态即触发重建，
// 无需 Invalidate。
func (ws *workspace) openDiff(v git.Change) {
	ws.diffv.fromDir = false
	ws.openDiffAs(v, 0, "")
}

// openDiffFromDir 是目录列表入口：带改动的文件从文件列表打开时直接展示
// diff（fromDir），展开态与布局取全局偏好。
func (ws *workspace) openDiffFromDir(v git.Change) {
	ws.openDiffFromDirAt(v, 0)
}

// openDiffFromDirAt 是 openDiffFromDir 的带定位版本：打开后滚到新侧第
// line 行（1 起，0 = 从头），搜索结果的内容命中靠它定位。
func (ws *workspace) openDiffFromDirAt(v git.Change, line int) {
	ws.openDiffFromDirAtAnchor(v, line, "")
}

// openDiffFromDirAtAnchor 同 openDiffFromDirAt，并带上 Markdown 链接的
// 锚点（跨文件链接指向有改动的 Markdown 时直接进预览并定位）。
func (ws *workspace) openDiffFromDirAtAnchor(v git.Change, line int, anchor string) {
	ws.diffv.fromDir = true
	ws.openDiffAs(v, line, anchor)
}

func (ws *workspace) openDiffAs(v git.Change, line int, anchor string) {
	ws.dirs.file = nil // 主区以最后点击的为准：打开 diff 即让位出文件查看
	// 预览模式不记忆：每次打开都是差异视图（源码），用户手动切预览；
	// 带锚点的 Markdown 链接例外，直接进预览才能定位到标题
	ws.mdPreview = anchor != "" && isMarkdownPath(v.Path)
	ws.diffv.anchor = anchor
	ws.diffv.open = &v
	ws.diffv.seq++
	seq := ws.diffv.seq
	ws.diffv.mdScroll = ui.NewScrollState()
	ws.diffv.md = nil
	// 展开未修改是全局偏好：打开只读配置，不写盘
	ws.diffv.loading = true
	ws.diffv.sides = nil
	ws.diffv.jumpLine = line
	// 焦点随打开请求进内容区：落地后由 applyDiffState 消费（图片给图片
	// 列，文本给官方 diff 编辑器）
	ws.diffv.focusPending = true
	ws.diffv.zoomHandle = ui.Element{}
	// 主区立即切到新会话的加载态：头部与内容区先过去，加载动画居中，
	// 不再停留在上一个文件等落地（远程 RTT 下是秒级空窗）。主区只跟
	// mainRev 重建，这里的切换必须 bump 它
	ws.bumpMain()

	ctx := ws.contentSlot.next(ws.rootTaskContext())
	loadAsyncView(ws, ctx, func(ctx context.Context) diffLoad {
		sides, err := loadSidesContext(ctx, v)
		return diffLoad{sides: sides, err: err}
	}, func(r diffLoad) { ws.applyDiffLoad(seq, v, r) })
}

// diffLoad 是一次两侧加载的结果：err 非空表示读取失败（sides 无意义）。
type diffLoad struct {
	sides *diffSides
	err   error
}

// applyDiffLoad 落地一次两侧加载。读取失败绝不能落成「旧侧空内容」的 diff
// （会被渲染成整文件新增）：
//   - 首次打开失败：退出加载态并明确报错，不能卡在加载动画；
//   - 已打开会话的重读失败（轮询/暂存后重读）：保留上一版正确内容，
//     下一轮重试（SSH 瞬态失败不破坏当前视图）。
func (ws *workspace) applyDiffLoad(seq int, v git.Change, r diffLoad) {
	if ws.diffv.open == nil || ws.diffv.seq != seq {
		return
	}
	fileIDHash := applog.HashID(changeAbs(v) + "|" + v.Section)
	key := "diff:" + fileIDHash
	if r.err != nil {
		// 连接失活（已断或 SFTP 终态丢失）：失败由断线态统一呈现，保留
		// 上一版 diff 等恢复；首次打开保持 loading，主区显示断线提示。
		if ws.noteTransportFailure(r.err) {
			return
		}
		if ws.diffv.loading {
			ws.diffv.loading = false
			ws.diffv.sides = nil
			ws.diffv.focusPending = false
			ws.bumpMain()
			ws.setErr("读取 diff 失败", r.err.Error())
		} else {
			// 已打开会话的轮询/重读失败：保留上一版 diff，失败按冷却记录
			noteFailure("poll", key, "diff.reload.fail", errKind(r.err), "file_id", fileIDHash)
		}
		return
	}
	recoverFailure("poll", key, "diff.reload.recover", "file_id", fileIDHash)
	// 读取恢复后收掉先前由本路径弹出的错误
	if ws.err != nil && ws.err.title == "读取 diff 失败" {
		ws.clearErr()
	}
	ws.applyDiffState(seq, v, r.sides)
}

func (ws *workspace) applyDiffState(seq int, v git.Change, sides *diffSides) {
	// 只接受仍是当前打开会话的结果（最新打开者胜；翻转不改世代）
	if ws.diffv.open == nil || ws.diffv.seq != seq {
		return
	}
	// 分区决定写能力（staged 只读无还原），不能随内容比对跳过：暂存/取消
	// 暂存或外部改变分区后两侧文本可能碰巧相同（HEAD→工作区 与 HEAD→
	// index 同为一份内容），能力仍须跟着新分区走
	hunkActions := v.Section != "staged"
	// 两侧内容没变（watch 重读）：不动已建缓冲与解码结果——滚动、展开态
	// 与图片都属于已打开的会话，重复重建会让界面持续闪烁。只对同一会话
	// 的重读生效（身份用 fileID，含分区：同文件 staged/unstaged 并存时
	// 是两个会话）：新打开的会话即便内容恰好相同也必须落地，否则
	// loading 永不清、视图停在加载动画
	if ws.diffv.sides != nil && !ws.diffv.loading && fileID(*ws.diffv.open) == fileID(v) &&
		sidesContentEqual(ws.diffv.sides, sides) {
		// 修改已挂载 DiffState 的选项后必须 Refresh 才会重排动作条；分区翻转
		// 但两侧文本相同时仍要让只读/可还原能力生效
		if ws.diffv.ed != nil && ws.diffv.ed.HunkActions != hunkActions {
			ws.diffv.ed.HunkActions = hunkActions
			ws.diffv.ed.Refresh()
		}
		return
	}
	// 同一会话的文本 diff 内容变化：复用现有 DiffState 并 Reset 两侧缓冲，
	// 保留滚动、展开与选区按行映射到新内容；首次打开、换文件或从图片/
	// 二进制切回文本时仍新建状态（旧状态没有可复用的文本会话）。
	sameSession := ws.diffv.open != nil && fileID(*ws.diffv.open) == fileID(v)
	prevText := sameSession && ws.diffv.sides != nil && !ws.diffv.sides.binary
	reuseEd := prevText && !sides.binary && ws.diffv.ed != nil &&
		ws.diffv.ed.Old != nil && ws.diffv.ed.New != nil
	if reuseEd {
		ws.diffv.ed.HunkActions = hunkActions
	} else {
		ws.diffv.ed = &editor.DiffState{HunkActions: hunkActions, ExpandUnchanged: ws.diffPrefs().Expand}
	}
	ws.diffv.sides = sides
	ws.diffv.loading = false
	ws.diffv.imgOld = imageSide{}
	ws.diffv.imgNew = imageSide{}
	// 内容变化即归位图片缩放：缩放属于旧内容，新内容从适配态重新看
	ws.diffv.imgZoom.reset()
	// Markdown 预览的本地/远程图片按文件所在目录解析（会话内 Options 独立，
	// 不同文件/目录不共享图片缓存）
	if isMarkdownPath(v.Path) && !sides.binary {
		ws.diffv.md = ws.sessionFor(ws.diffv.md, changeAbs(v))
		if ws.diffv.anchor != "" {
			ws.diffv.md.setAnchor(ws.diffv.anchor)
			ws.diffv.anchor = ""
		}
	} else {
		ws.diffv.md = nil
		ws.diffv.anchor = ""
	}
	// 焦点随打开请求进内容区，落地时一次性消费（Focus 的 pending 语义
	// 覆盖控件还没 build 的时序）；watch 重读早退时不动它
	takeFocus := ws.diffv.focusPending
	ws.diffv.focusPending = false
	if sides.binary {
		// 二进制内容不支持 Markdown 预览，切回后才能从干净状态进入
		ws.mdPreview = false
		// 图片在状态应用时解码一次（帧内不做 IO/解码）；单侧解码失败不
		// 影响另一侧展示。旧侧按原路径扩展名解码（改名可能带扩展名变化），
		// 新侧按当前路径。
		if len(sides.binOld) > 0 {
			ws.diffv.imgOld = decodeImageSide(oldSidePath(v), sides.binOld)
		}
		if len(sides.binNew) > 0 {
			ws.diffv.imgNew = decodeImageSide(v.Path, sides.binNew)
		}
		// 只有真的渲染出图片才有可聚焦的内容：两侧都解码失败时请求作废，
		// 免得遗留的 pending 在之后别的会话上突然生效
		if takeFocus && (ws.diffv.imgOld.src != nil || ws.diffv.imgNew.src != nil) {
			ws.diffv.focusPending = true
		}
		// 主区只跟 mainRev 重建（diffv.rev 无订阅者）：二进制落地不 bump
		// 的话右侧停在上一个文件，点击看起来没反应（文本分支的 bump 在
		// 函数尾部，二进制提前 return 也要给）
		ws.bumpMain()
		return
	}
	// 文本 diff：官方 API 把键盘给活动侧编辑器（下次构建生效），方向键
	// 滚动、Cmd+F 查找打开即用
	if takeFocus {
		ws.diffv.focusPending = true
	}
	// 官方 diff 视图：统一/分栏、折叠上下文、内置查找；staged 只读无还原。
	// ExpandUnchanged 取打开时的全局偏好（diffPane.expand）
	// （布局在渲染帧按全局偏好 diffPrefs().Layout 写入，打开时不定）
	if reuseEd {
		ws.diffv.ed.Old.Reset(sides.oldValue)
		ws.diffv.ed.New.Reset(sides.newValue)
	} else {
		ws.diffv.ed.Old = editor.NewBuffer(sides.oldValue)
		ws.diffv.ed.New = editor.NewBuffer(sides.newValue)
	}
	lang := editor.LanguageFor(v.Path) // 未知扩展名返回 nil，按纯文本
	ws.diffv.ed.Old.SetLanguage(lang)
	ws.diffv.ed.New.SetLanguage(lang)
	ws.diffv.ed.RenderHunkActions = ws.renderHunkActions
	// 折叠分隔条走应用版渲染：官方默认的「N unmodified lines」按钮一次
	// 点击全展开整段折叠行，这里改为分步展开（见 renderSeparator）
	ws.diffv.ed.RenderSeparator = ws.renderSeparator
	if reuseEd {
		ws.diffv.ed.Refresh()
	}
	ws.bumpMain()
}

// diffLayout 把分段选择换算成官方布局：0=统一，1=分栏。
func diffLayout(seg layoutMode) editor.DiffLayout {
	if seg == layoutSplit {
		return editor.DiffSplit
	}
	return editor.DiffUnified
}

// renderSeparator 官方分隔条的分步展开版：官方 DefaultSeparator 的「N
// unmodified lines」按钮点击是 ExpandAll（整段折叠行一次全展开），这里改
// 为每次点击至多展开 ExpansionLines（默认 100）行，连续点击逐段推进；
// Shift+点击与两侧尖角按钮的行为不变，仍可全展开，diff 头部「展开未修改」
// 开关也不受影响。外观与结构沿用官方样式。hunk 头分支只在 SetPatch 构建
// diff 时出现，主 diff 视图用两侧缓冲构建不会触发；SetPatch 的历史视图
// 未挂本渲染器，仍走官方默认。
//
// 颜色刻意取 style.Palette（编辑器内部主题）而非 theme.go 的应用令牌：
// 本渲染器嵌在官方 DiffView 里，观感跟随编辑器内部口径（官方回调基线
// 代码同样直取 Palette），不走应用令牌层。
func (ws *workspace) renderSeparator(sep ui.Element, s *editor.DiffSeparator) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	ct := s.Theme()
	const pad = 4
	sep.Style(style.Padding(pad))
	sep.Children(func() {
		// 官方底色是内部 Lab 混色（背景 94% + 文本 6%），这里用文本色
		// 6% 透明度叠出同等观感
		bar := ui.Row().Style(style.Grow(1), style.AlignSelf(style.Stretch), style.Align(style.Center), style.Gap(t.Space(0.5)), style.Padding(0, t.Space(1.5)), style.Radius(6), style.Background(ct.Text.Alpha(0.06)))
		bar.Children(func() {
			if s.Lines == 0 {
				ui.Text(s.Header).Style(style.Font(s.Font().Family), style.FontSize(s.Font().Size-1), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Shrink(1))
				return
			}
			expand := func(fn func()) {
				if c.Modifiers()&ui.Shift != 0 {
					fn = s.ExpandAll
				}
				fn()
			}
			chevron := func(dir int, label string, fn func()) {
				b := ui.ButtonBase().Label(label).Style(style.Width(20), style.Height(20), style.Radius(4), style.Cursor(style.CursorPointer), style.Hover(style.Background(ct.Text.Alpha(0.08)))).Key(label).Tooltip(label)
				b.Draw(func(p *ui.Painter, r ui.Rect) {
					cx, cy, d := r.X+r.W/2, r.Y+r.H/2, float32(3.5)
					var path ui.Path
					switch dir {
					case 1:
						path.MoveTo(cx-d, cy-d/2).LineTo(cx, cy+d/2).LineTo(cx+d, cy-d/2)
					case -1:
						path.MoveTo(cx-d, cy+d/2).LineTo(cx, cy-d/2).LineTo(cx+d, cy+d/2)
					default:
						path.MoveTo(cx-d, cy-2).LineTo(cx, cy-2-d).LineTo(cx+d, cy-2)
						path.MoveTo(cx-d, cy+2).LineTo(cx, cy+2+d).LineTo(cx+d, cy+2)
					}
					p.StrokePath(&path, 1.5, style.Palette.TextMuted)
				})
				b.OnClick(func() {
					expand(fn)
				})
			}
			switch {
			case s.First:
				chevron(-1, "Expand up", s.ExpandUp)
			case s.Last:
				chevron(1, "Expand down", s.ExpandDown)
			case s.Lines <= s.Step:
				chevron(0, "Expand all", s.ExpandAll)
			default:
				chevron(1, "Expand down", s.ExpandDown)
				chevron(-1, "Expand up", s.ExpandUp)
			}
			label := fmt.Sprintf("%d unmodified lines", s.Lines)
			b := ui.ButtonBase().Key("expand-all").Style(style.Padding(t.Space(0.5), t.Space(1)), style.Radius(4), style.Cursor(style.CursorPointer)).Label("Expand " + label)
			b.Children(func() {
				ui.Text(label).Style(style.FontSize(max(t.FontSize-1, 11)), style.TextColor(style.Palette.TextMuted))
			})
			b.OnClick(func() {
				// 标签按钮的分步方向沿各段可用的展开方向：首段之上只有
				// 向上（朝第一处改动），其余段向下（与首个尖角一致）
				step := s.ExpandDown
				if s.First {
					step = s.ExpandUp
				}
				expand(step)
			})
		})
	})
}

// expandToggle 是 diff 头部的展开/收起图标开关：收起态画上下外扩双尖角
// （点击全展开），展开态上下尖角相向（点击收起全部），方向即语义，无
// 文字文案；悬停提示只保可发现性，不占版面。初始展开态取全局偏好，图标
// 与文案由 DiffState.Expanded() 绑定真实展开态（含分隔条分步展开）。
// disabled 用于 Markdown 预览态：保留槽位但禁用，切回源码不移位。
func (ws *workspace) expandToggle(expanded, disabled bool) {
	tk := appTokens()
	tip := "展开未修改"
	if expanded {
		tip = "收起未修改"
	}
	b := ui.ButtonBase().Label(tip).Disabled(disabled).Style(style.Width(24), style.Height(24), style.Radius(tk.RowRadius), style.NoShrink(true),
		style.Hover(style.Background(tk.SurfaceHover))).Key("expand-unchanged").Tooltip(tip)
	// 尖角画法沿用官方分隔条的 ExpandAll 图标（跨度 d=3.5、描边 1.5）：
	// 收起态尖点朝内停在与展开态开口相同的位置（cy∓2），开口端外移到
	// cy∓(d+2)，整体高度与展开态一致且不交叉
	b.Draw(func(p *ui.Painter, r ui.Rect) {
		c := tk.Muted
		if p.Hovered() {
			c = tk.Text
		}
		cx, cy, d := r.X+r.W/2, r.Y+r.H/2, float32(3.5)
		var path ui.Path
		if expanded {
			path.MoveTo(cx-d, cy-d-2).LineTo(cx, cy-2).LineTo(cx+d, cy-d-2)
			path.MoveTo(cx-d, cy+d+2).LineTo(cx, cy+2).LineTo(cx+d, cy+d+2)
		} else {
			path.MoveTo(cx-d, cy-2).LineTo(cx, cy-2-d).LineTo(cx+d, cy-2)
			path.MoveTo(cx-d, cy+2).LineTo(cx, cy+2+d).LineTo(cx+d, cy+2)
		}
		p.StrokePath(&path, 1.5, c)
	})
	b.OnClick(func() {
		if disabled {
			return
		}
		expanded := ws.diffv.ed.Expanded()
		// 展开未修改是全局偏好：显式切换即写内存并落盘
		ws.diffPrefs().Expand = !expanded
		ws.app.saveConfig()
		if !expanded {
			ws.diffv.ed.ExpandAll()
		} else {
			ws.diffv.ed.CollapseAll()
		}
	})
}

// closeDiff 返回主区。
func (ws *workspace) closeDiff() {
	ws.contentSlot.cancel()
	ws.diffv.loading = false
	ws.diffv.open = nil
	ws.diffv.sides = nil
	ws.diffv.jumpLine = 0
	ws.diffv.anchor = ""
	ws.bumpMain()
}

// reconcileOpenDiff 让打开中的 diff 跟随改动模型，写点在模型变更后的
// 统一收尾（applyChangedModel）：
//   - 文件仍在同一分区：不动会话——滚动、展开与缓冲属于已打开的内容；
//   - 分区被外部改变（暂存/取消暂存/提交）：对齐到模型里的当前条目并
//     重读，头部徽标、可写性与两侧内容都以该条目为准；
//   - 文件已不在改动列表（外部还原/提交/删除）：目录入口且文件还在
//     磁盘上时回落只读查看，否则关闭会话回到未选择文件的空态。
func (ws *workspace) reconcileOpenDiff() {
	open := ws.diffv.open
	if open == nil {
		return
	}
	for i := range ws.changes {
		if fileID(ws.changes[i]) == fileID(*open) {
			return
		}
	}
	for i := range ws.changes {
		if sameChange(ws.changes[i], *open) {
			ws.diffv.adopt(ws.changes[i])
			ws.reloadDiff()
			return
		}
	}
	// 目录入口的内容：文件仍在磁盘上就回落只读查看（用户从目录树来）；
	// 已被删除则没有可看的内容，回到未选择空态。存在性判断远程下是
	// 网络 I/O，进后台段；落地时条目已重新进改动模型（暂存/还原往返）
	// 或会话被关掉/换开时作废
	if ws.diffv.fromDir {
		abs := ws.diffv.target()
		open := ws.diffv.open
		fs, readPath := ws.fs, ws.fsPath(abs)
		loadAsyncView(ws, ws.rootTaskContext(), func(context.Context) bool { return fsExists(fs, readPath) }, func(exists bool) {
			if ws.diffv.open == nil || ws.diffv.open != open || ws.diffv.target() != abs {
				return
			}
			for i := range ws.changes {
				if fileID(ws.changes[i]) == fileID(*open) || sameChange(ws.changes[i], *open) {
					return
				}
			}
			if exists {
				ws.openFile(abs)
				return
			}
			ws.closeDiff()
		})
		return
	}
	ws.closeDiff()
}

// reloadDiff 重新加载当前打开的 diff（watch 命中或暂存切换后）；不走
// openDiffAs 整体重开——重开会清空 sides 走 loading（闪断）并重建缓冲
// （滚动、展开态丢失），而这些属于已打开的会话；两侧内容是否真的变化由
// applyDiffState 判定，相同直接丢弃。定位只属于打开请求，重载不重复定位。
func (ws *workspace) reloadDiff() {
	if ws.diffv.open == nil {
		return
	}
	v := *ws.diffv.open
	ws.diffv.seq++
	seq := ws.diffv.seq
	ctx := ws.contentSlot.next(ws.rootTaskContext())
	loadAsyncView(ws, ctx, func(ctx context.Context) diffLoad {
		sides, err := loadSidesContext(ctx, v)
		return diffLoad{sides: sides, err: err}
	}, func(r diffLoad) { ws.applyDiffLoad(seq, v, r) })
}

// runWrite 统一写操作的执行与收尾：经管线后台执行、主线程收尾；失败写
// setErr（由错误汇聚点记日志），成功清空并跑 after（触发方各自刷新关联
// 视图）并记一条 write.done（op 分类 + 耗时，不记路径/内容）。
func (ws *workspace) runWrite(op func() error, kind, label string, after func()) {
	start := time.Now()
	// 写操作不参与读刷新的取消：一旦发起必须跑完并收尾（解锁提示/刷新列表）
	loadAsync(ws, context.Background(), func(context.Context) error { return op() }, func(err error) {
		if err != nil {
			ws.setErr(label, err.Error())
			return
		}
		logInfo("write", "write.done", "写操作完成", "op", kind, "duration_ms", time.Since(start).Milliseconds())
		ws.clearErr()
		if after != nil {
			after()
		}
	})
}

// revertHunkText 把 hunk 的旧侧行放回新文本（其余行保持）。
// Split 结果的末尾空串代表原文以换行结尾，Join 后自动保持两侧的末行换行状态。
func revertHunkText(oldText, newText string, h editor.DiffHunk) string {
	oldLines := strings.Split(oldText, "\n")
	newLines := strings.Split(newText, "\n")
	out := make([]string, 0, len(newLines)-(h.NewEnd-h.NewStart)+(h.OldEnd-h.OldStart))
	out = append(out, newLines[:h.NewStart]...)
	out = append(out, oldLines[h.OldStart:h.OldEnd]...)
	out = append(out, newLines[h.NewEnd:]...)
	return strings.Join(out, "\n")
}

// askRevertDiffHunk 是「还原此块」的确认入口：逐块写盘覆盖文件片段，
// 不可撤销，先说明目标文件与后果（未跟踪文件整块还原可能等价删除）。
func (ws *workspace) askRevertDiffHunk(h editor.DiffHunk) {
	v := ws.diffv.open
	if v == nil || v.Section == "staged" || ws.diffv.sides == nil {
		return
	}
	abs := changeAbs(*v)
	detail := "将还原 " + abs + " 中的这一处改动块\n文件中对应片段会写回旧内容，未保存的修改将丢失且无法撤销。"
	if v.Section == sectionUntracked {
		detail = "将还原 " + abs + " 的改动块\n未跟踪文件无法逐块保留；整文件内容被清空时文件会被删除，且无法恢复。"
	}
	ws.askConfirm(confirmOptions{
		title:        "还原此块",
		subtitle:     "此操作不可撤销",
		detail:       detail,
		confirmLabel: "还原",
		danger:       true,
		onConfirm:    func() { ws.revertDiffHunk(h) },
	})
}

// revertDiffHunk 把一个改动块还原到磁盘（staged 只读不可还原）。
// untracked 还原为空内容即删除文件。
func (ws *workspace) revertDiffHunk(h editor.DiffHunk) {
	v := ws.diffv.open
	if v == nil || v.Section == "staged" || ws.diffv.sides == nil {
		return
	}
	content := revertHunkText(ws.diffv.sides.oldValue, ws.diffv.sides.newValue, h)
	ws.runWrite(func() error {
		if v.Section == "untracked" && content == "" {
			return git.RemoveWorktreeFile(v.RepoPath, v.Path)
		}
		return git.WriteWorktreeFile(v.RepoPath, v.Path, content)
	}, "revert_hunk", "还原失败", nil)
}

// renderHunkActions 是官方 diff 视图的改动块动作条：只提供落盘还原。
// 组件自带的 Keep 只改内存缓冲，会让视图与磁盘脱节，不提供。
// 样式对齐官方 DefaultHunkActions：动作条是绝对定位的 Row，没有高度上限，
// 主题 Button 的默认内边距会把它撑高盖住代码行——ButtonBase 紧凑条才贴得进
// 代码右侧的悬浮条；字号跟编辑器字体（max(11, FontSize-2)），不取应用令牌。
func (ws *workspace) renderHunkActions(bar ui.Element, a *editor.DiffHunkActions) {
	c := ui.Current()
	t := ui.Untrack(c.Theme)
	bar.Style(style.Direction(style.Horizontal), style.Gap(t.Space(1)))
	bar.Children(func() {
		btn := ui.ButtonBase().Style(style.Padding(0, t.Space(2)), style.Radius(t.Radius-2), style.Background(style.Palette.
			Surface), style.BorderWidth(1), style.BorderColor(style.Palette.
			Border)).Label("还原此块")
		btn.Children(func() {
			ui.Text("还原此块").Style(style.FontSize(max(11, t.FontSize-2)))
		})
		btn.OnClick(func() {
			ws.askRevertDiffHunk(a.Hunk)
		})
	})
}

// sameChange 判断两个改动是否指向同一文件（分区不参与：翻转前后分区会变）。
func sameChange(a, b git.Change) bool {
	return a.RepoPath == b.RepoPath && a.Path == b.Path
}

// toggleStageFile 暂存/取消暂存一个文件（列表行右键）。不要求存在打开
// 会话：完成后仅当打开中的正是该文件（世代未变）才翻转它。
func (ws *workspace) toggleStageFile(v git.Change) {
	seq := ws.diffv.seq
	kind := "stage_file"
	if v.Section == "staged" {
		kind = "unstage_file"
	}
	ws.runWrite(func() error {
		if v.Section == "staged" {
			return git.UnstageFiles(v.RepoPath, []string{v.Path})
		}
		return git.StageFiles(v.RepoPath, []string{v.Path})
	}, kind, "暂存操作失败", func() {
		// 打开中的 diff 跟着切到新分区（同一会话、同一文件），并刷新列表；
		// 期间换开别的 diff（世代已变）或打开的是别的文件时不动它
		if ws.diffv.open != nil && ws.diffv.seq == seq && sameChange(*ws.diffv.open, v) {
			ws.diffv.flip()
			ws.reloadDiff()
		}
		ws.rescan(ws.root)
	})
}

// revertFile 把文件整体回滚到 HEAD（index 与工作区一起）。未跟踪文件
// 没有可恢复的来源，回滚即删除；已暂存的新增文件在 index 里，且 unborn
// 仓库没有 HEAD 对象可供 restore，统一走 git rm。
func (ws *workspace) revertFile(v git.Change) {
	abs := changeAbs(v)
	ws.runWrite(func() error {
		switch {
		case v.Section == "untracked":
			return git.RemoveWorktreeFile(v.RepoPath, v.Path)
		case v.Section == "staged" && v.Code == "A":
			return git.RemoveAddedFile(v.RepoPath, v.Path)
		default:
			paths := []string{v.Path}
			if v.OrigPath != "" {
				paths = append(paths, v.OrigPath)
			}
			return git.RestoreFiles(v.RepoPath, paths)
		}
	}, "revert_file", "还原失败", func() {
		// 回滚删除后只读查看没有可重读的目标；watch 重读会落成读取失败
		// 弹窗，这里收掉会话。存在性判断远程下是网络 I/O，进后台段；
		// 期间换开别的文件（新会话实例）后不作废判定目标
		if f := ws.dirs.file; f != nil && f.abs == abs {
			fs, readPath := ws.fs, ws.fsPath(abs)
			loadAsyncView(ws, context.Background(), func(context.Context) bool { return fsExists(fs, readPath) }, func(exists bool) {
				if ws.dirs.file == f && !exists {
					// 删除打开中的文件：先切路由卸载编辑器
					ws.dirs.file = nil
					ws.bumpMain()
				}
			})
		}
		ws.rescan(ws.root)
	})
}

// stageDir 暂存一个目录下的全部改动。目录必须归属单一仓库（含仓库根）：
// 跨仓库的目录（仓库 rel 的虚拟父层、包含多个仓库的文件系统目录）没有
// 可表达的 git 路径，菜单不提供该动作。收集按 ws.changes 的仓库内前缀，
// 不用 git add <dir>——项目允许根仓库内嵌子仓库，目录 add 会把未登记的子
// 仓库当 gitlink 加进来。
func (ws *workspace) stageDir(abs string) {
	repo := ws.repoForAbs(abs)
	if repo == "" {
		return
	}
	prefix := abs + "/"
	seen := map[string]bool{}
	var paths []string
	for i := range ws.changes {
		c := &ws.changes[i]
		if c.RepoPath != repo {
			continue
		}
		ca := changeAbs(*c)
		if ca != abs && !strings.HasPrefix(ca, prefix) {
			continue
		}
		if seen[ca] {
			continue
		}
		seen[ca] = true
		paths = append(paths, c.Path)
	}
	if len(paths) == 0 {
		return
	}
	// 打开中的 diff 在本次范围内且原本不在 staged 区：暂存后它只留在
	// staged 区，会话内翻转并重读；不在范围内或已 staged 都不动它
	seq := ws.diffv.seq
	var open git.Change
	flipOpen := false
	if o := ws.diffv.open; o != nil && o.Section != "staged" {
		open = *o
		flipOpen = seen[changeAbs(open)]
	}
	ws.runWrite(func() error {
		return git.StageFiles(repo, paths)
	}, "stage_dir", "暂存操作失败", func() {
		if flipOpen && ws.diffv.seq == seq && ws.diffv.open != nil && sameChange(*ws.diffv.open, open) {
			ws.diffv.flip()
			ws.reloadDiff()
		}
		ws.rescan(ws.root)
	})
}

// diffView 是打开中的 diff：头部（左侧路径+状态两行，按钮组靠右）与内容。
func (ws *workspace) diffView() {
	tk := appTokens()
	v := ws.diffv.open
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		// 头部左两行右按钮：第一行路径、第二行状态（纯文本小字，元信息不与
		// 按钮抢视觉）；按钮组占满行高、垂直居中。路径 Grow 占剩余宽度且
		// ClipX 放弃 min-content 地板：宽度不够时路径中间截断让位，按钮组
		// 不收缩
		ui.Row().Style(style.Width(style.Fill), style.Height(48), style.Padding(0, 8, 0, 8), style.Gap(8), style.Align(style.Center)).Children(func() {
			isMD := isMarkdownPath(v.Path)
			repoName := ""
			if repo := repoAt(ws.repos, v.RepoPath); repo != nil {
				repoName = repoDisplayName(repo)
			} else if v.RepoPath != "" {
				repoName = filepath.Base(v.RepoPath)
			}
			ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Gap(2)).Children(func() {
				// 第一行是仓库内路径，完整绝对路径由 tooltip 补全；第二行给
				// 所属仓库名 + 分区——多仓库工作区里同名文件不会混淆。
				ui.Text(v.Path).Style(style.Font(monoFont()), style.FontSize(tk.FontMD), style.SingleLine(true), style.Overflow(style.ClipX)).TruncateMiddle().Tooltip(changeAbs(*v))
				ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
					if repoName != "" {
						ui.Text(repoName).Style(style.FontSize(tk.FontSM), style.TextColor(tk.Muted), style.SingleLine(true), style.Overflow(style.ClipX)).Tooltip(v.RepoPath)
					}
					ui.Text(sectionLabel(v.Section)).Style(style.FontSize(tk.FontSM), style.TextColor(tk.Muted))
				})
			})
			// 两组内容控件：统一/分栏（diff 布局，全局偏好）与 Markdown 的
			// 源码/预览（会话态）。展开未修改是文本 diff 的内容范围开关，
			// 紧邻内容组，不另加竖线分隔
			ws.diffContentModeSwitch(isMD)
			// 展开开关的槽位恒定占 24×24（加载中/二进制时留空）：文本 diff
			// 落地时内容控件与开关都不移位，布局不跳动；Markdown 预览态
			// 保留槽位但禁用。
			ui.Box().Style(style.Width(24), style.Height(24), style.NoShrink(true)).Children(func() {
				if ws.diffv.sides != nil && !ws.diffv.sides.binary {
					// 展开未修改的图标开关：收起态上下尖角外扩=点击全展开，
					// 展开态尖角相向=点击收起；打开时的初始态取全局偏好，
					// 切换即写回并落盘
					ui.DynamicOn(func() bool { return ws.diffv.ed.Expanded() }, func(expanded bool) {
						ws.expandToggle(expanded, isMD && ws.mdPreview)
					})
				}
			})
		})

		ui.Divider()

		switch {
		case ws.diffv.loading:
			// 断线态下首次加载失败停在加载态：改显示断线提示与重连入口
			if ws.conn.down() {
				remoteDisconnectState(ws)
			} else {
				loadingState()
			}
		case ws.diffv.sides != nil && ws.diffv.sides.binary:
			// 二进制：图片旧/新两侧并排对比（新增/删除单侧占满），非图片维持空态
			ws.binaryDiffView(tk)
		case ws.mdPreview && ws.diffv.sides != nil && !ws.diffv.sides.binary:
			// Markdown 预览：渲染工作区（新侧）内容
			markdownPreview(ws.diffv.sides.newValue, ws.diffv.md, ws.diffv.mdScroll)
		case ws.diffv.sides != nil && ws.diffv.sides.oldValue == ws.diffv.sides.newValue:
			emptyState("两侧内容一致", "")
		case ws.diffv.sides != nil:
			// 布局在渲染帧统一落值：切换偏好即帧内生效，也免去在切换
			// 控件处逐视图回写
			ws.diffv.ed.Layout = diffLayout(layoutMode(ws.diffPrefs().Layout))
			editor.DiffView(ws.diffv.ed).Style(style.Width(style.Fill), style.Grow(1))
			if ws.diffv.focusPending {
				// DiffView 返回的根 Box 不可聚焦，内部两侧编辑器元素也不暴露给
				// 应用，无法用 Element.AutoFocus 直达；用官方 DiffState.Focus 把
				// 焦点交给活动侧编辑器，排到本帧布局完成后（与 AutoFocus 同时机），
				// 避免构建期对尚未布局的元素调用 Element.Focus 失效。
				ui.AfterFrame(func() {
					if !ws.diffv.focusPending {
						return
					}
					ws.diffv.focusPending = false
					ws.diffv.ed.Focus()
				})
			}
			// 搜索结果定位排在 diff 构建之后：等这一帧量好视口与行高，
			// AfterFrame 里再按真实几何滚动一次
			if ws.diffv.jumpLine > 0 {
				ui.AfterFrame(func() {
					if line := ws.diffv.jumpLine; line > 0 {
						ws.jumpDiffLine(line)
					}
				})
			}
		}
	})
}

// binaryDiffView 是二进制 diff 的内容区：图片扩展名时旧/新两侧并排对比
// （新增/删除单侧时占满全宽），非图片二进制或两侧字节都读不到时维持文字
// 空态。每列是标签行（版本 + 尺寸·大小）+ Surface 图片区；字节在但解码
// 失败的一侧渲染占位文案，不挡住另一侧。
func (ws *workspace) binaryDiffView(tk tokens) {
	sides := ws.diffv.sides
	oldOk := ws.diffv.imgOld.src != nil || len(sides.binOld) > 0
	newOk := ws.diffv.imgNew.src != nil || len(sides.binNew) > 0
	if !oldOk && !newOk {
		emptyState("二进制文件", "无法以文本方式比较，可在侧栏列表右键暂存、取消暂存或还原文件")
		return
	}
	// 列占头部之下剩余高度用 Grow 不用 Fill（坑 14）；Row 交叉轴显式
	// Stretch：默认对齐会把 pane 列垂直居中，图片区高度塌成标签行高
	//（headless 探针实抓）
	ui.Row().Style(style.Width(style.Fill), style.Grow(1), style.Align(style.Stretch)).Children(func() {
		side := func(label string, img imageSide, data []byte, handle *ui.Element) {
			ui.Column().Style(style.Width(style.Fill), style.Grow(1)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Height(tk.Space(5)), style.Padding(func() style.Edges { return style.Pad(0, tk.Space(2)(), 0, tk.Space(2)()) }), style.Gap(tk.Space(2)), style.Align(style.Center)).Children(func() {
					ui.Text(label).Style(style.FontSize(tk.FontXS), style.TextColor(tk.Muted))
					if img.src != nil {
						w, h := imageSourceSize(img.src)
						ui.Textf("%s×%s · %s", formatImageDim(w), formatImageDim(h), formatBytes(len(data))).Style(style.FontSize(tk.FontXS), style.TextColor(tk.Muted))
					}
				})
				ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.Background(tk.Surface)).Children(func() {
					if img.src != nil {
						// 两列传同一状态指针：滚轮/拖拽作用任一列都联动。
						// handle 只绑实际渲染出图片的一列（一个 Handle 绑
						// 两个控件会 panic），由调用方择一传入
						zoomImageView(img.src, &ws.diffv.imgZoom, handle, label+"图片")
						return
					}
					ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						ui.Text("无法解码该图片").Style(style.TextColor(tk.Muted), style.FontSize(tk.FontSM))
					})
				})
				if len(img.unsupported) > 0 {
					svgUnsupportedFooter(tk, img.unsupported)
				}
			})
		}
		// 焦点 Handle 绑到真正渲染出图片的列：优先新版；删除图片只剩旧版
		// 时绑旧版，否则打开请求的聚焦永远悬空
		var oldHandle, newHandle *ui.Element
		switch {
		case ws.diffv.imgNew.src != nil:
			newHandle = &ws.diffv.zoomHandle
		case ws.diffv.imgOld.src != nil:
			oldHandle = &ws.diffv.zoomHandle
		}
		if oldOk {
			side("旧版", ws.diffv.imgOld, sides.binOld, oldHandle)
		}
		if oldOk && newOk {
			ui.Divider()
		}
		if newOk {
			side("新版", ws.diffv.imgNew, sides.binNew, newHandle)
		}
		// 打开请求把焦点落到实际渲染出的图片列；AutoFocus 在本帧布局后生效，
		// watch 同内容重读已早退、不会重新请求
		if ws.diffv.focusPending && ws.diffv.zoomHandle.Valid() {
			ws.diffv.focusPending = false
			ws.diffv.zoomHandle.AutoFocus()
		}
	})
}

// formatBytes 字节数的人类可读格式（B/KB/MB），供图片对比的标签行。
func formatBytes(n int) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	}
}

// jumpDiffLine 把 diff 滚到新侧第 line 行（1 起），让它在视口中间：内容
// 命中的行号是工作区文件的（新侧），统一/分栏都由 LineTop 换算到行顶。
func (ws *workspace) jumpDiffLine(line int) {
	d := ws.diffv.ed
	if n := d.New.LineCount(); n > 0 {
		line = min(max(line, 1), n)
	}
	d.SetScrollY(d.LineTop(editor.DiffNew, line-1) - d.ViewportHeight()/2)
	ws.diffv.jumpLine = 0
}
