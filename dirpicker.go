package main

import (
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"zhimareview/internal/fsx"
)

// dirPicker 是应用内工作区根目录选择器：替代系统目录对话框，只经 fsx.FS
// 读目录（后续 SSH 远程浏览换实现不动这里）。单层浏览模型：cur 是当前
// 位置（"" 为顶层根列表），点行进入，「选择此目录」以 cur 落 chooseDir。
// 可见口径与目录树共用 visibleEntry（symlink 不解析、.git 不展示）。
// 字段唯一写点：openDirPicker/dirPickLoad/apply/dirPickConfirm/dirPickJump
// 与渲染帧里的草稿回写；sel 由 newWorkspace 构造、列表交互清写。
type dirPicker struct {
	open bool
	rev  *ui.Signal[int]
	// openRev 只在开合时 bump：模态外壳（标题/动作/挂载）跟它重建；
	// rev 是数据信号（导航开始/落地），只重建正文——外壳跟数据重建
	// 会让每次落地都整页闪一次（实测）
	openRev *ui.Signal[int]
	fs      fsx.FS
	remote  *fsx.Remote // nil = 本地浏览；远程连接成功后由连接模态设置
	roots   []string    // 顶层根集合：磁盘快跳行用（多于一个根才显示）
	cur     string      // 当前位置；"" 是顶层（根列表）
	draft   string      // 路径输入框草稿，跨重建保留
	entries []fsx.Entry // cur 的可见子目录；顶层时是根路径
	err     string
	loading bool
	started bool // 首开起始位置已初始化（主目录），此后记忆上次位置
	// seq 是载入世代：传输切换（swap）时 +1，在途读取落地按它作废——
	// 否则迟到的远程列表会落进本地传输（串台）
	seq int
	// pending 是加载期间最后一次导航请求：单飞丢弃在远程 RTT 下会让
	// 点行/跳转静默无响应，落地续跑保住「交互与本地不变」
	pending string
	// sel 是列表键盘选区（行名）：空串=无选中。Go 零值会让 List 首行凭空
	// 高亮并卡死滚轮（坑 11 家族），必须显式空串起步；点击/回车是瞬时
	// 动作，落地即清空（与侧栏 selList 同语义）
	sel *ui.Signal[string]
}

// dirPickLevel 打包一次目录读取：失败不落地 entries，位置退回 prev。
type dirPickLevel struct {
	dir     string
	entries []fsx.Entry
	err     string
}

// dirPickSwapTransport 给选择器换传输：连接成功换远程、browse 切回本地
// 共用同一份重置规则。被替换的连接显式关闭（workspace 已接管的除外，由
// closeTransport 负责），否则弃置连接会悬空在注册表之外。重置是强制的：
// 在途读取经 seq 作废、单飞解除——否则「选择目录…」在远程加载中被单飞
// 吞掉，迟到的远程列表落进本地传输（串台）。
func (ws *workspace) dirPickSwapTransport(fs fsx.FS, remote *fsx.Remote) {
	p := &ws.dirPick
	if p.fs != nil && p.fs != ws.fs {
		discardDialConn(p.fs)
	}
	p.fs, p.remote = fs, remote
	p.started = false
	p.seq++
	p.loading = false
	p.pending = ""
	p.cur, p.draft, p.entries, p.err = "", "", nil, ""
}

// openDirPicker 打开选择器：首开起始在主目录（取不到落顶层根列表），
// 同一 tab 再次打开延续上次位置。置 open 后先 bump 挂载模态（加载中
// 状态先上屏），再发起读取，落地后经 rev bump 重绘列表。
func (ws *workspace) openDirPicker() {
	p := &ws.dirPick
	if p.fs == nil {
		p.fs = fsx.NewLocal()
	}
	p.roots = p.fs.Roots()
	if !p.started {
		p.started = true
		p.cur = p.fs.Home()
		p.draft = p.cur
	}
	p.open = true
	ws.modals.push(modalDirPick)
	bumpSig(&p.openRev)
	ws.dirPickLoad(p.cur)
}

// closeDirPick 经模态栈关闭目录选择器；closeDirPickState 收尾状态并卸载。
func (ws *workspace) closeDirPick() {
	ws.modals.close(modalDirPick)
}

func (ws *workspace) closeDirPickState() {
	p := &ws.dirPick
	if !p.open {
		return
	}
	p.open = false
	bumpSig(&p.openRev)
}

// dirPickLoad 后台读一层目录。单飞：在途时只记住最后一次导航请求，落地
// 后续跑（本地毫秒级无感；远程 RTT 下点行/跳转不再静默丢失）。失败退回
// prev——跳转打错路径时位置不变，草稿保留在输入框里。
func (ws *workspace) dirPickLoad(dir string) {
	p := &ws.dirPick
	if p.loading {
		p.pending = dir
		return
	}
	prev := p.cur
	p.loading = true
	p.err = ""
	p.entries = nil
	p.seq++
	seq := p.seq
	bumpSig(&p.rev)
	fs := p.fs
	loadAsync(ws, func() dirPickLevel {
		if dir == "" {
			roots := fs.Roots()
			out := make([]fsx.Entry, 0, len(roots))
			for _, r := range roots {
				out = append(out, fsx.Entry{Name: r, IsDir: true})
			}
			return dirPickLevel{dir: dir, entries: out}
		}
		all, err := fs.ReadDir(dir)
		if err != nil {
			return dirPickLevel{dir: dir, err: err.Error()}
		}
		out := make([]fsx.Entry, 0, len(all))
		for _, e := range all {
			if e.IsDir && visibleEntry(e) {
				out = append(out, e)
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
		return dirPickLevel{dir: dir, entries: out}
	}, func(res dirPickLevel) { ws.dirPickLand(seq, prev, res) })
}

// dirPickLand 是载入管线的落地段：世代不符（传输已切换）整包作废，不碰
// loading——新世代的读取正持有它；落地后把加载期间的最后导航续跑。
func (ws *workspace) dirPickLand(seq int, prev string, res dirPickLevel) {
	p := &ws.dirPick
	if seq != p.seq {
		return
	}
	p.loading = false
	p.entries = res.entries
	p.err = res.err
	if res.err != "" {
		p.cur = prev
	} else {
		p.cur = res.dir
		p.draft = res.dir
	}
	pend := p.pending
	p.pending = ""
	bumpSig(&p.rev)
	if pend != "" && pend != p.cur {
		ws.dirPickLoad(pend)
	}
}

// dirPickEnter 进入条目目录。
func (ws *workspace) dirPickEnter(name string) {
	ws.dirPickLoad(fsx.Join(ws.dirPick.cur, name))
}

// dirPickUp 回上一层；已在顶层（无上级）停留并重读根列表。
func (ws *workspace) dirPickUp() {
	parent, ok := fsx.Parent(ws.dirPick.cur)
	if !ok {
		ws.dirPickLoad("")
		return
	}
	ws.dirPickLoad(parent)
}

// dirPickJump 跳到手输路径；空输入不动（避免误触直接落到顶层根列表）。
func (ws *workspace) dirPickJump(path string) {
	dir := normalizeDirPath(path)
	if dir == "" {
		return
	}
	ws.dirPickLoad(dir)
}

// driveRootOf 返回 cur 所在的顶层根（最长前缀匹配，根自带尾 `/` 即
// 边界）；不在任何根下（如顶层空路径）返回空串。
func driveRootOf(roots []string, cur string) string {
	best := ""
	for _, r := range roots {
		if (cur == r || strings.HasPrefix(cur, r)) && len(r) > len(best) {
			best = r
		}
	}
	return best
}

// dirPickConfirm 以当前位置为根进入工作态并关闭选择器。本地根走
// chooseDir（监听+扫描原语义）；远程根走 chooseDirConnected（复用浏览时
// 已建立的连接，不重建）。
func (ws *workspace) dirPickConfirm() {
	p := &ws.dirPick
	if p.cur == "" || p.loading {
		return
	}
	spec := encodeRootSpec(p.remote, p.cur)
	fs := p.fs
	remote := p.remote
	ws.closeDirPick()
	if remote == nil {
		ws.chooseDir(spec)
		return
	}
	ws.chooseDirConnected(spec, fs)
}

// normalizeDirPath 归一化手输路径：`/` 分隔、去空白、去多余的尾 `/`；
// 裸盘符 `D:` 指向驱动器当前目录而非根，补成 `D:/`。空串原样返回。
// 反斜杠按 Windows 分隔符统一转换，不依赖宿主平台的 filepath.Separator。
func normalizeDirPath(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), `\`, "/")
	if p == "" || p == "/" {
		return p
	}
	p = strings.TrimSuffix(p, "/")
	if len(p) == 2 && p[1] == ':' {
		return p + "/"
	}
	return p
}

// dirPickDialog 挂载选择器模态。挂载只跟 openRev（开合）；正文内的列表
// 区另跟 rev（导航开始/落地）增量重建，加载动画只落在列表区。模态的
// open signal 每次重挂时按 open 重建，Esc/点遮罩的关闭经 Watch 回写
// open 并 bump 卸载。挂在工作区视图旁，不套额外重建层。
func dirPickDialog(ws *workspace) {
	p := &ws.dirPick
	mountModal(p.openRev, func() bool { return p.open }, ws.closeDirPick, func(open *ui.Signal[bool]) {
		dirPickDialogBody(ws, open)
	})
}

func dirPickDialogBody(ws *workspace, open *ui.Signal[bool]) {
	p := &ws.dirPick
	tk := appTokens()
	showDialog(open, dialogOptions{
		title:    "选择工作区根目录",
		subtitle: "浏览并选择一个目录，扫描其中所有 git 仓库",
		width:    560,
		body: func() {
			// 正文整体跟数据信号增量重建（路径行的草稿与磁盘跟随要落地
			// 后刷新）；外壳标题/动作只在开合时挂载
			ui.DynamicOn(p.rev.Get, func(int) {
				ui.Column().Style(s.Width(s.Fill), s.Gap(tk.Space(2))).Children(func() {
					curRoot := driveRootOf(p.roots, p.cur)
					ui.Row().Style(s.Width(s.Fill), s.Gap(tk.Space(1.5)), s.Align(s.Center)).Children(func() {
						// 上级是图标按钮：路径行要给输入框留宽度，文字按钮太占
						// （Label 是无障碍名，点击匹配与外观无关）
						atTop := p.cur == ""
						iconButton(tk, "dir-pick-up", "上级", "返回上一层", atTop, toolbarIconInset, drawArrowUpIcon).OnClick(func() { ws.dirPickUp() })
						// 磁盘下拉：多根传输（Windows 盘符）才显示，当前盘跟随
						// 位置推导；顶层由根列表承担选择，不重复出现
						if curRoot != "" && len(p.roots) > 1 {
							drive := ui.NewSignal(curRoot)
							sel := ui.SelectBase(drive)
							sel.Trigger.Label("磁盘").
								Style(s.Height(28), s.Padding(0, 8), s.Radius(tk.RowRadius), s.NoShrink(true), s.Background(tk.Background), s.BorderWidth(1), s.BorderColor(tk.Border)).
								Children(func() {
									ui.Text(curRoot).Style(s.Font(monoFont()), s.FontSize(tk.FontSM), s.TextColor(tk.Text))
								})
							sel.Popup(func(panel ui.Element) {
								panel.Label("磁盘")
								// 弹层面板要自带不透明底：Modal 层不会替它垫色，
								// 透明会透出底下列表（实测）；样式取框架 menuStyle
								// 的等价令牌
								panel.Style(s.Padding(4), s.Radius(8), s.MinWidth(160), s.Overflow(s.Scroll),
									s.Background(tk.Background), s.BorderWidth(1), s.BorderColor(tk.Border),
									s.Shadow(s.BoxShadow{Y: 6, Blur: 20, Color: s.RGBA(0, 0, 0, 0.16)}))
								for _, root := range p.roots {
									sel.Item(root).Label(root).Style(s.Padding(4, 8), s.MinHeight(24), s.Radius(5), s.Focused(s.Background(tk.SurfaceHover))).Children(func() {
										ui.Text(root).Style(s.Font(monoFont()), s.FontSize(tk.FontSM))
									})
								}
							})
							ui.Watch(drive.Get, func(v, _ string) {
								// Watch 首次按当前值触发：与位置推导一致时是重建
								// 回放，不是用户选择
								if v != "" && driveRootOf(p.roots, p.cur) != v {
									ws.dirPickLoad(v)
								}
							})
						}
						draft := ui.NewSignal(p.draft)
						inp := ui.TextInputBase(draft).Placeholder("输入路径，如 D:/projects")
						inp.OnChange(func() { p.draft = draft.Peek() })
						inp.OnSubmit(func() { ws.dirPickJump(p.draft) })
						inp.Style(s.Height(28), s.Padding(0, 8), s.Radius(tk.RowRadius), s.FontSize(tk.FontSM), s.Background(tk.Background), s.BorderWidth(1), s.BorderColor(tk.Border), s.Grow(1)).
							Key("dir-pick-path").Label("路径")
						ui.Button("跳转").OnClick(func() { ws.dirPickJump(p.draft) })
					})
					dirPickList(ws, tk)
				})
			})
		},
		actions: func() {
			ui.Button("取消").OnClick(func() { open.Set(false) })
			ui.PrimaryButton("选择此目录").OnClick(func() { ws.dirPickConfirm() })
		},
	})
}

// 列表卡片高度的钳制边界与推导：窗口内容高的一半，矮窗保下限、
// 大窗封上限（默认态比原固定值 320 高）。
const (
	dirPickListMinH = float32(280)
	dirPickListMaxH = float32(560)
)

func dirPickListH(winH float32) float32 {
	h := winH * 0.5
	if h < dirPickListMinH {
		return dirPickListMinH
	}
	if h > dirPickListMaxH {
		return dirPickListMaxH
	}
	return h
}

// dirPickList 是当前层的目录列表：定高卡片内的加载中、错误、空目录与
// 行四种状态，错误不遮住位置信息（顶层与空目录的空态文案区分）。
// 列表是虚拟化 ui.List（2026-12-18 实测决策，过程记录见 decisions.md）：
// 原全量建行的落地/重建帧随子目录数线性上涨且每次导航都付（headless
// 下限 reload：2k=7ms、5k=60ms、10k=171ms、20k=275ms，真机加绘制更高），
// 同目录真实读取仅 3ms@5k、滚动为纯平移近零成本——瓶颈唯一归因建行，
// 虚拟化后每帧只建可见行（与侧栏目录树同口径：文件系统任意大）。
// 两个框架约束（beta.13 ui.List 文档）：List 不能放进 ScrollView，否则
// 退化成全量建行、上限 4096 行——卡片自身限高即激活虚拟化，List 本体用
// Grow 占卡片剩余高（框架文档口径）；行高固定（RowHeight）省逐行测量，
// 行文本保持单行截断。换目录靠 key 重挂回顶部。
func dirPickList(ws *workspace, tk tokens) {
	p := &ws.dirPick
	// 列表卡片高度按窗口内容高推导（50%，钳制 [280, 560]）：默认比固定
	// 值高、小窗不挤大窗不吃满；随窗口缩放响应式更新，导航期间窗口尺寸
	// 不变所以高度稳定。空态在卡片内垂直居中（滚动容器里的 Height(Fill)
	// 解析不出，空态不进滚动容器）。
	centered := func(build func()) {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(build)
	}
	// 卡片两侧视觉边距对称：左边距取滚动条轨道宽，List 右侧留出同宽轨道槽
	//（右侧内边距归零，由 List 内边距换出，不额外加宽卡片）
	ui.Column().Style(s.Width(s.Fill), s.Height(func() float32 {
		// 响应式读取：框架在跟踪上下文里求值，窗口缩放即跟随
		return dirPickListH(ui.Current().Size().Get().Height)
	}), s.Padding(tk.Space(3), 0, tk.Space(3), tk.ScrollbarGutter), s.Background(tk.Surface), s.Radius(tk.RowRadius), s.BorderWidth(1), s.BorderColor(tk.Border)).
		Label("目录列表").
		Children(func() {
			switch {
			case p.loading && len(p.entries) == 0:
				centered(func() {
					ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						ui.Spinner().Style(s.Width(14), s.Height(14))
						ui.Text("加载中…").Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted))
					})
				})
			case p.err != "":
				centered(func() {
					ui.Text(p.err).Style(s.FontSize(tk.FontSM), s.TextColor(tk.Danger))
				})
			case len(p.entries) == 0:
				centered(func() {
					ui.Text("（空目录）").Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted))
				})
			default:
				// 行内容自绘卡片外观：点击归 List 行元素，行内不嵌可点
				// 控件（坑 8 同源）；选中底色由行内 Dynamic 跟随 List 行
				// 选区（sideRowView 同法）——行底不透明，框架选区高亮会被
				// 盖住，必须自画
				lst := ui.List(func() []fsx.Entry { return p.entries },
					func(e fsx.Entry) string { return e.Name },
					func(e fsx.Entry, r ui.ListRow) {
						ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill),
							s.Padding(8, 12), s.Radius(8),
							s.Dynamic(func() s.Attr {
								if r.Selected() {
									return s.Background(tk.Selection)
								}
								return s.Background(tk.Background)
							}),
							s.BorderWidth(1), s.BorderColor(tk.Border)).Children(func() {
							ui.Text(e.Name).Style(s.Font(monoFont()), s.FontSize(tk.FontMD), s.SingleLine(true), s.Overflow(s.ClipX), s.Grow(1))
						})
						r.Element().OnClick(func() {
							ws.dirPickEnter(e.Name)
							// 点击是瞬时动作：进目录即让选区归空（坑 12 同源语义）
							p.sel.Set("")
						})
					})
				lst.Select(p.sel).RowLabel(func(e fsx.Entry) string { return e.Name })
				// 行高固定：免逐行测量（大目录主路径），行间无空隙、卡片
				// 边框相接（与旧 Gap(2) 的差异，真机冒烟确认观感）
				lst.RowHeight(36)
				// 滚动条画在 List 框右缘（框架 overlay 口径），盖在行上；
				// 右列整条让给滚动条：右内边距 = 主题滚动条轨道宽（默认 12 =
				// ThumbWidth+6），由卡片右侧内边距换出（右侧内边距归零），
				// 不额外加宽右边，条贴卡片右缘落在行外
				lst.Style(s.Width(s.Fill), s.Grow(1), s.Padding(0, tk.ScrollbarGutter, 0, 0))
				// 换目录 key 变化强制重挂：回顶部，不残留旧偏移
				lst.Key("dir-pick-list:" + p.cur)
				// 回车进入选中行。不挂 OnActivate：它同时听双击，会与行
				// 点击重复触发同一动作（侧栏 treeList 同规）
				lst.OnKey(func(ev ui.KeyEvent) bool {
					if ev.Key != ui.KeyEnter || ev.Mods != 0 {
						return false
					}
					name := p.sel.Peek()
					for _, e := range p.entries {
						if e.Name != name {
							continue
						}
						ws.dirPickEnter(e.Name)
						p.sel.Set("")
						return true
					}
					return false
				})
			}
		})
}
