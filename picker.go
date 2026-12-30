package main

import (
	"context"
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"zhimareview/internal/fsx"
	"zhimareview/internal/store"
)

// pickView 是入口选择态：选目录按钮 + 最近目录列表（有序、可搜索、超出高度滚动）。
func (ws *workspace) pickView() {
	// 页面骨架只构建一次；最近目录区块内部用 Show/For 跟随 rev/筛选信号，
	// 异步读盘落地不再重建搜索框（不丢焦点/选区）。
	ws.pickBody()
}

// recentRow 是最近目录列表的一行：序号沿用筛选后的位置，键是目录本身。
type recentRow struct {
	dir string
	n   int
}

func recentRows(recent []string, query string) []recentRow {
	matches := filterRecentDirs(recent, query)
	rows := make([]recentRow, len(matches))
	for i, dir := range matches {
		rows[i] = recentRow{dir: dir, n: i + 1}
	}
	return rows
}

func (ws *workspace) pickBody() {
	tk := appTokens()
	// 交叉轴居中让标题与按钮水平居中；主轴从顶开始，剩余高度让给列表区
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Gap(12), s.Padding(24)).Children(func() {
		ui.Text("zhimareview").Style(s.FontSize(tk.FontXL), s.FontWeight(s.Bold))
		ui.Text("选择一个目录，扫描其中所有 git 仓库").Style(s.TextColor(tk.Muted))
		// 两个入口并排：连接远程先建连再浏览，选择目录直接浏览本地
		ui.Row().Style(s.Gap(12), s.Align(s.Center)).Children(func() {
			ui.Button("连接远程…").OnClick(func() {
				ws.openServers()
			})
			ui.PrimaryButton("选择目录…").OnClick(func() {
				ws.browse()
			})
		})

		ui.Show(func() bool {
			ws.recentRev.Get()
			return len(ws.recent) > 0
		}, func() {
			// 列表区固定宽、Grow 占剩余高度：行数超出视口在 Scroll 里滚动，
			// 上限（50 条）由 store 层保证。标题、搜索框与滚动内容共用左右
			// 对称的 ScrollbarGutter 内边距：右侧同一段即覆盖式滚动条槽
			// （框架画在 ScrollView 框右缘、不占布局），左右视觉边距一致。
			ui.Column().Style(s.Width(640), s.Grow(1), s.Padding(12, 0, 12, 0), s.Gap(6)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Padding(func() s.Edges { return s.Pad(0, tk.ScrollbarGutter()) })).Children(func() {
					ui.Text("最近使用").Style(s.FontSize(tk.FontSM), s.FontWeight(600), s.TextColor(tk.Muted))
				})
				ui.Row().Style(s.Width(s.Fill), s.Padding(func() s.Edges { return s.Pad(0, tk.ScrollbarGutter()) })).Children(func() {
					query := ui.NewSignal(ws.recentQuery)
					inp := ui.SearchField(query).Placeholder("搜索最近目录（模糊匹配路径）").Label("搜索最近目录")
					inp.Style(s.Width(s.Fill), s.Height(32)).Key("recent-search")
					inp.OnChange(func() {
						ws.recentQuery = query.Peek()
						ws.recentFilterRev.Set(ws.recentFilterRev.Peek() + 1)
					})
				})
				ui.ScrollView().Key("recent-scroll").Style(s.Width(s.Fill), s.Grow(1), s.Padding(func() s.Edges { return s.Pad(0, tk.ScrollbarGutter()) })).Children(func() {
					ui.Show(func() bool {
						ws.recentRev.Get()
						ws.recentFilterRev.Get()
						return len(recentRows(ws.recent, ws.recentQuery)) == 0
					}, func() {
						ui.Column().Style(s.Width(s.Fill), s.Align(s.Center), s.Padding(12, 0)).Children(func() {
							ui.Text("没有匹配的最近目录").Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted))
						})
					}, func() {
						ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
							ui.For(func() []recentRow {
								ws.recentRev.Get()
								ws.recentFilterRev.Get()
								return recentRows(ws.recent, ws.recentQuery)
							}, func(r recentRow) string { return r.dir }, func(r recentRow) {
								dir := r.dir
								hovered := ui.NewSignal(false)
								row := ui.Row().Group().Style(
									s.Width(s.Fill), s.Padding(5, 12), s.Gap(6),
									s.Radius(tk.RowRadius), s.Background(tk.Surface), s.BorderWidth(1), s.BorderColor(tk.Border),
									s.Direction(s.Horizontal), s.Align(s.Center),
								)
								row.OnHover(hovered.Set)
								row.Children(func() {
									// 进入目录的主导可点区：与旧版整行按钮不同，移除按钮是
									// 兄弟节点（不嵌套可点控件），各自有独立无障碍名；路径
									// 换行完整展示。
									sel := ui.ButtonBase().Label("打开 "+dir).
										Style(s.Grow(1), s.Justify(s.Start), s.NoShrink(false), s.Gap(6), s.MinHeight(20))
									sel.Children(func() {
										// 固定宽序号组件、内容右对齐：两位数也对齐，文字贴向路径
										ui.Row().Style(s.Width(tk.LetterW), s.Justify(s.End), s.NoShrink(true)).Children(func() {
											ui.Textf("%d", r.n).Style(s.Font(monoFont()), s.FontSize(tk.FontSM), s.TextColor(tk.Muted))
										})
										// 远程项与本地同款目录行：路径是主体（换行完整展示，
										// 辅助 tooltip 给全路径），行尾徽标标连接目标
										if remote, path, perr := parseRootSpec(dir); perr == nil && remote != nil {
											ui.Text(path).Style(s.Font(monoFont()), s.FontSize(tk.FontMD), s.Grow(1)).Tooltip(dir)
											badge(remoteBadge(remote))
										} else {
											ui.Text(dir).Style(s.Font(monoFont()), s.FontSize(tk.FontMD), s.Grow(1)).Tooltip(dir)
										}
									})
									sel.OnClick(func() { ws.chooseDir(dir) })
									// 移除按钮只在行 hover 或键盘焦点仍在行内时显示并接收输入；
									// 静止时让点击穿透到行选择区（点右侧仍是进入目录）。
									rm := ui.ButtonBase().Label("移除 " + dir).Tooltip("从最近使用中移除")
									rm.Style(s.Width(20), s.Height(20), s.MarginLeft(6), s.NoShrink(true), s.Radius(tk.RowRadius),
										s.Opacity(0), s.GroupHover(s.Opacity(1)), s.GroupFocusWithin(s.Opacity(1)), s.Hover(s.Background(tk.SurfaceHover)))
									rm.IgnoreInput(func() bool { return !hovered.Get() && !row.FocusWithin() })
									rm.Draw(func(p *ui.Painter, r ui.Rect) {
										col := tk.Muted
										if p.Hovered() {
											col = tk.Text
										}
										const inset float32 = 3
										drawCloseIcon(p, ui.Rect{X: r.X + inset, Y: r.Y + inset, W: r.W - 2*inset, H: r.H - 2*inset}, col)
									})
									rm.OnClick(func() { ws.removeRecentDir(dir) })
								})
							})
						})
					})
				})
			})
		})

	})
}

// filterRecentDirs 按查询词筛选最近目录（保持原最近顺序）：模糊匹配即
// 不区分大小写的子序列匹配（如 "zhrv" 命中 ".../zhimareview"），路径里
// 的字符按顺序出现即算命中；空白查询返回全量。
func filterRecentDirs(recent []string, query string) []string {
	needle := []rune(strings.ToLower(strings.TrimSpace(query)))
	if len(needle) == 0 {
		return recent
	}
	out := make([]string, 0, len(recent))
	for _, dir := range recent {
		if fuzzyMatchPath(dir, needle) {
			out = append(out, dir)
		}
	}
	return out
}

func fuzzyMatchPath(path string, needle []rune) bool {
	if len(needle) == 0 {
		return true
	}
	i := 0
	for _, r := range path {
		if unicode.ToLower(r) != needle[i] {
			continue
		}
		i++
		if i == len(needle) {
			return true
		}
	}
	return false
}

// loadRecent 异步读取最近目录列表；读不到就保持空，入口页不显示该区块。
// headless（post 未绑定）不读：测试直接注入 ws.recent。
func (ws *workspace) loadRecent() {
	if ws.post == nil {
		return
	}
	loadAsync(ws, ws.rootTaskContext(), func(context.Context) []string {
		return store.LoadRecent(userDataDir())
	}, ws.applyRecent)
}

// removeRecentDir 手动移除一条最近目录：先更新内存并刷新列表，再异步
// 落盘（写盘由 store 的互斥保护，连续移除不会互相覆盖）。最后一条移走
// 后 bump recentRev 收起整个「最近使用」区块；否则只 bump 筛选信号保留
// 搜索框。headless（post 未绑定）不写盘，持久化由 store 层单测覆盖。
func (ws *workspace) removeRecentDir(dir string) {
	next := make([]string, 0, len(ws.recent))
	for _, item := range ws.recent {
		if item != dir {
			next = append(next, item)
		}
	}
	if len(next) == len(ws.recent) {
		return
	}
	ws.recent = next
	if len(next) == 0 {
		bumpSig(&ws.recentRev)
	} else {
		ws.recentFilterRev.Set(ws.recentFilterRev.Peek() + 1)
	}
	if ws.app == nil || ws.post == nil {
		return
	}
	base := userDataDir()
	if base == "" {
		return
	}
	go func() { store.ForgetRecent(base, dir) }()
}

// applyRecent 落地最近目录并通知入口页重画。
func (ws *workspace) applyRecent(recent []string) {
	if len(recent) > 0 {
		ws.recent = recent
	}
	bumpSig(&ws.recentRev)
}

// browse 打开本地目录选择器（读取与浏览经 fsx.FS）。选择器可能上一次
// 连的是远程：切回本地传输并重新起点（继承最近所在本地工作目录，没有则
// 主目录）。
func (ws *workspace) browse() {
	ws.dirPickSwapTransport(fsx.NewLocal(), nil)
	ws.openDirPicker()
}
