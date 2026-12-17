package main

import (
	"path/filepath"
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
// 与渲染帧里的草稿回写（tabgroupdialog 的 draft 同款）。
type dirPicker struct {
	open    bool
	rev     *ui.Signal[int]
	fs      fsx.FS
	cur     string      // 当前位置；"" 是顶层（根列表）
	draft   string      // 路径输入框草稿，跨重建保留
	entries []fsx.Entry // cur 的可见子目录；顶层时是根路径
	err     string
	loading bool
	started bool // 首开起始位置已初始化（主目录），此后记忆上次位置
}

// dirPickLevel 打包一次目录读取：失败不落地 entries，位置退回 prev。
type dirPickLevel struct {
	dir     string
	entries []fsx.Entry
	err     string
}

// openDirPicker 打开选择器：首开起始在主目录（取不到落顶层根列表），
// 同一 tab 再次打开延续上次位置。置 open 后先 bump 挂载模态（加载中
// 状态先上屏），再发起读取，落地后经 rev bump 重绘列表。
func (ws *workspace) openDirPicker() {
	p := &ws.dirPick
	if p.fs == nil {
		p.fs = fsx.NewLocal()
	}
	if !p.started {
		p.started = true
		p.cur = p.fs.Home()
		p.draft = p.cur
	}
	p.open = true
	bumpSig(&p.rev)
	ws.dirPickLoad(p.cur)
}

// dirPickLoad 后台读一层目录。单飞：在途时忽略新导航（本地读取快，
// 远程实现进来后这也是防乱序落地的前提）。失败退回 prev——跳转打错
// 路径时位置不变，草稿保留在输入框里。
func (ws *workspace) dirPickLoad(dir string) {
	p := &ws.dirPick
	if p.loading {
		return
	}
	prev := p.cur
	p.loading = true
	p.err = ""
	p.entries = nil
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
	}, func(res dirPickLevel) {
		p := &ws.dirPick
		p.loading = false
		p.entries = res.entries
		p.err = res.err
		if res.err != "" {
			p.cur = prev
		} else {
			p.cur = res.dir
			p.draft = res.dir
		}
		bumpSig(&p.rev)
	})
}

// dirPickEnter 进入条目目录。
func (ws *workspace) dirPickEnter(name string) {
	ws.dirPickLoad(fsx.Join(ws.dirPick.cur, name))
}

// dirPickUp 回上一层；已在顶层（无上级）停留并重读根列表。
func (ws *workspace) dirPickUp() {
	parent, ok := ws.dirPick.fs.Parent(ws.dirPick.cur)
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

// dirPickConfirm 以当前位置为根进入工作态并关闭选择器；chooseDir 的
// 语义（扫描、最近列表、会话落盘）与系统对话框路径一致。
func (ws *workspace) dirPickConfirm() {
	p := &ws.dirPick
	if p.cur == "" || p.loading {
		return
	}
	dir := p.cur
	p.open = false
	bumpSig(&p.rev)
	ws.chooseDir(dir)
}

// normalizeDirPath 归一化手输路径：`/` 分隔、去空白、去多余的尾 `/`；
// 裸盘符 `D:` 指向驱动器当前目录而非根，补成 `D:/`。空串原样返回。
func normalizeDirPath(p string) string {
	p = strings.TrimSpace(filepath.ToSlash(p))
	if p == "" || p == "/" {
		return p
	}
	p = strings.TrimSuffix(p, "/")
	if len(p) == 2 && p[1] == ':' {
		return p + "/"
	}
	return p
}

// dirPickDialog 挂载选择器模态。开关归 dirPicker 状态：模态的 open
// signal 每次重挂时按 open 重建，Esc/点遮罩的关闭经 Watch 回写 open
// 并 bump 卸载（errdialog 同款）。挂在工作区视图旁，不套额外重建层。
func dirPickDialog(ws *workspace) {
	p := &ws.dirPick
	ui.DynamicOn(p.rev.Get, func(int) {
		if !p.open {
			return
		}
		open := ui.NewSignal(true)
		ui.Watch(open.Get, func(v, _ bool) {
			if !v {
				ws.dirPick.open = false
				bumpSig(&ws.dirPick.rev)
			}
		})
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
			ui.Column().Style(s.Width(s.Fill), s.Gap(tk.Space(2))).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(tk.Space(1.5)), s.Align(s.Center)).Children(func() {
					ui.Button("上级").OnClick(func() { ws.dirPickUp() })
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
		},
		actions: func() {
			ui.Button("取消").OnClick(func() { open.Set(false) })
			ui.PrimaryButton("选择此目录").OnClick(func() { ws.dirPickConfirm() })
		},
	})
}

// dirPickList 是当前层的目录列表：加载中、错误、空目录与行四种状态，
// 错误不遮住位置信息（顶层与空目录的空态文案区分）。
func dirPickList(ws *workspace, tk tokens) {
	p := &ws.dirPick
	dialogCard("dir-pick-list", 320, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
			switch {
			case p.loading && len(p.entries) == 0:
				ui.Text("加载中…").Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted))
			case p.err != "":
				ui.Text(p.err).Style(s.FontSize(tk.FontSM), s.TextColor(tk.Danger))
			case len(p.entries) == 0:
				ui.Text("（空目录）").Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted))
			default:
				for _, e := range p.entries {
					row := ui.Button("").Style(s.Width(s.Fill), s.Padding(8, 12), s.Radius(8), s.Background(tk.Background), s.BorderWidth(1), s.BorderColor(tk.Border))
					row.Children(func() {
						ui.Text(e.Name).Style(s.Font(monoFont()), s.FontSize(tk.FontMD), s.SingleLine(true), s.Overflow(s.ClipX), s.Grow(1))
					})
					row.OnClick(func() { ws.dirPickEnter(e.Name) })
				}
			}
		})
	})
}
