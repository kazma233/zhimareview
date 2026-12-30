package main

import (
	"context"
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"zhimareview/internal/fsx"
)

// dirPicker 是应用内工作区根目录选择器：替代系统目录对话框，只经 fsx.FS
// 读目录（后续 SSH 远程浏览换实现不动这里）。
// 路径框既是当前位置也是筛选器：框里是绝对路径，`/` 结尾表示整段都是目录
// （列出它的全部子目录），否则最后一段是筛选词——`/home/u/al` 过滤 /home/u
// 下名字含 `al` 的子目录。打字只过滤内存里的 entries，只有目录段变化才读
// 一层。可见口径与目录树共用 visibleEntry（symlink 不解析、.git 不展示）。
// 字段唯一写点：openDirPicker/dirPickSwapTransport/dirPickLoad/dirPickLand/
// dirPickSetText/dirPickNavigate/dirPickConfirm 与渲染帧里的输入回写；sel
// 由 newWorkspace 构造、列表交互清写。
type dirPicker struct {
	open bool
	// 数据信号分四种粒度：openRev 只在开合时 bump（模态外壳与挂载）；
	// rev 只随传输重置整页换掉（输入框一起重建）；listRev 是高频增量
	// （逐键筛选、载入落地），只重建列表——重建输入框会丢焦点；navRev 只在
	// 目录段变化时 bump（上级可用性、磁盘下拉、确认按钮），避免每敲一个
	// 字符都重造这些控件。
	rev     *ui.Signal[int]
	openRev *ui.Signal[int]
	listRev *ui.Signal[int]
	navRev  *ui.Signal[int]
	fs      fsx.FS
	remote  *fsx.Remote // nil = 本地浏览；远程连接成功后由连接模态设置
	roots   []string    // 顶层根集合：磁盘快跳行用（多于一个根才显示）
	// text 是路径框文本；textSig 是输入框的双向值。输入时不重建输入框
	// （否则逐键丢焦点），导航后由 Go 侧改写。
	text    string
	textSig *ui.Signal[string]
	// cur 是文本解析出的当前目录（列表与「选择」按钮的基准，"" 为顶层
	// 根列表），filter 是最后一段的筛选词。
	cur     string
	filter  string
	entries []fsx.Entry // cur 的可见子目录；顶层时是根路径
	err     string
	loading bool
	// anchor 是相对写法的解析基准：清空路径框后只写 `a/b/c` 时，按它拼出
	// 绝对目录。导航（点行/上级/切盘）与外层打开时更新。
	anchor  string
	started bool // 起始位置已初始化（继承的工作目录/主目录），此后记忆上次位置
	// seq 是载入世代：传输切换（swap）时 +1，在途读取落地按它作废——
	// 否则迟到的远程列表会落进本地传输（串台）
	seq int
	// pending 是加载期间最后一次导航请求：单飞丢弃在远程 RTT 下会让
	// 点行/跨目录输入静默无响应，落地续跑保住「交互与本地不变」
	pending string
	// revert 是读取失败时要退回的目录（点行/上级/切盘这类导航）：失败不该
	// 把用户丢在一个读不了的目录里；文本输入不设它——用户正在描述目标，
	// 位置要留在他们写的那一层继续改。
	revert string
	// sel 是列表键盘选区（行名）：空串=无选中。Go 零值会让 List 首行凭空
	// 高亮并卡死滚轮（坑 11 家族），必须显式空串起步；点击/回车是瞬时
	// 动作，落地即清空（与侧栏 selList 同语义）
	sel *ui.Signal[string]
	// listEl 是列表元素句柄：路径框里移动选区时用它把选中行滚进视野
	//（列表本身不拿焦点，框架不会替我们跟随选区）。
	listEl *ui.ListElement[fsx.Entry, string]
	// focus 是一次性聚焦标记：打开时把焦点送进路径框，用户可以直接打字
	focus bool
	// initial 标记首读：继承来的起点不可读时回退主目录，而不是一开就停在
	// 错误态（用户此刻还没输入任何东西，没有「留在原位置」可谈）
	initial bool
}

// dirPickLevel 打包一次目录读取：失败只把错误带到列表区，位置与文本的
// 归属由落地段按发起方（导航 vs 输入）决定。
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
	p.revert = ""
	p.text, p.cur, p.filter, p.anchor = "", "", "", ""
	p.entries, p.err = nil, ""
	p.sel.Set("")
	if p.textSig != nil {
		p.textSig.Set("")
	}
	bumpSig(&p.rev)
	bumpSig(&p.navRev)
}

// openDirPicker 打开选择器：首次打开以「最近所在的本地工作目录」起步
// （新建 tab 继承上一个工作目录），没有可继承的就落主目录（取不到落顶层
// 根列表）；同一 tab 再次打开延续上次位置。置 open 后先 bump 挂载模态
// （加载中状态先上屏），再发起读取，落地后经 listRev 重绘列表。
func (ws *workspace) openDirPicker() {
	p := &ws.dirPick
	if p.fs == nil {
		p.fs = fsx.NewLocal()
	}
	p.roots = p.fs.Roots()
	if !p.started {
		p.started = true
		p.cur = ws.dirPickStartDir()
	}
	p.anchor = p.cur
	p.filter = ""
	p.revert = ""
	p.focus = true
	p.initial = true
	ws.setText(dirPickText(p.cur))
	p.open = true
	ws.modals.push(modalDirPick)
	bumpSig(&p.openRev)
	bumpSig(&p.navRev)
	ws.dirPickLoad(p.cur)
}

// dirPickStartDir 是选择器的起始位置：远程传输从远程主目录起步；本地首次
// 打开继承最近所在的本地工作目录（新建 tab 的选择器跟着上一个工作目录
// 走），没有可继承的目录才回主目录。
func (ws *workspace) dirPickStartDir() string {
	p := &ws.dirPick
	if p.remote == nil && ws.app != nil {
		if root := ws.app.lastLocalWorkRoot(); root != "" {
			return root
		}
	}
	return p.fs.Home()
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
// 后续跑（本地毫秒级无感；远程 RTT 下点行/跨目录输入不再静默丢失）。
// 失败只落在列表区（err），位置与文本按 revert 规则处理（见 dirPickLand）。
func (ws *workspace) dirPickLoad(dir string) {
	p := &ws.dirPick
	if p.loading {
		p.pending = dir
		return
	}
	p.loading = true
	p.err = ""
	p.entries = nil
	p.seq++
	seq := p.seq
	bumpSig(&p.listRev)
	fs := p.fs
	loadAsync(ws, ws.rootTaskContext(), func(context.Context) dirPickLevel {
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
	}, func(res dirPickLevel) { ws.dirPickLand(seq, res) })
}

// dirPickLand 是载入管线的落地段：世代不符（传输已切换）整包作废，不碰
// loading——新世代的读取正持有它；落地后把加载期间的最后导航续跑。
// 点行/上级/切盘的读取失败退回 revert（不留在一个读不了的目录里）；文本
// 输入发起的读取失败则保持用户写的那一层，只报错。
func (ws *workspace) dirPickLand(seq int, res dirPickLevel) {
	p := &ws.dirPick
	if seq != p.seq {
		return
	}
	p.loading = false
	p.entries = res.entries
	p.err = res.err
	pend := p.pending
	p.pending = ""
	// 首读失败（继承来的工作目录已被删除/不可读）：回退主目录、重读一次。
	// 用户此刻还没输入任何东西，停在错误态没有意义。
	if p.initial {
		p.initial = false
		if res.err != "" {
			if home := p.fs.Home(); home != "" && home != res.dir {
				ws.dirPickApplyDir(home)
				ws.dirPickLoad(home)
				return
			}
		}
	}
	// 失败且这次是导航（点行/上级/切盘）发起的：退回原目录，别把用户留在
	// 一个读不了的目录里；文本输入发起的失败保留用户写的那一层继续改。
	// 有后续导航排队时不退——位置由它决定。
	if res.err != "" && p.revert != "" && pend == "" {
		ws.dirPickApplyDir(p.revert)
	}
	p.revert = ""
	bumpSig(&p.listRev)
	// 续跑以落地目录为基准比较（发起侧已把 cur 前移到目标）
	if pend != "" && pend != res.dir {
		ws.dirPickLoad(pend)
	}
}

// dirPickApplyDir 把某目录落成当前位置：cur/filter/anchor/文本一起对齐（导航与
// 失败回退共用）。文本走 textSig，输入框内容跟随。
func (ws *workspace) dirPickApplyDir(dir string) {
	p := &ws.dirPick
	p.cur, p.filter, p.anchor = dir, "", dir
	ws.setText(dirPickText(dir))
	bumpSig(&p.navRev)
}

// setText 改写路径框文本：只在值真变时写信号，避免无谓替换输入框的编辑历史。
func (ws *workspace) setText(text string) {
	p := &ws.dirPick
	p.text = text
	if p.textSig != nil && p.textSig.Peek() != text {
		p.textSig.Set(text)
	}
}

// setCur 是当前目录的唯一写点：目录段变化时 bump navRev（上级/磁盘下拉/
// 确认按钮跟随），高频筛选只动 listRev。
func (ws *workspace) setCur(dir string) {
	p := &ws.dirPick
	if p.cur == dir {
		return
	}
	p.cur = dir
	bumpSig(&p.navRev)
}

// dirPickSetText 落一次输入：解析「当前目录 + 筛选词」，只有目录段变化才
// 发起读取（否则只筛选内存条目）；列表随 listRev 增量重建，输入框本身不动。
func (ws *workspace) dirPickSetText(text string) {
	p := &ws.dirPick
	p.text = text
	dir, filter := parseDirPickText(p.anchor, text)
	p.filter = filter
	// 写的是绝对路径就把相对基准前移到它：后续清空再写相对段时从最新的
	// 目录算起；相对写法保持原基准，否则「alpha/co」这类写法会边打边漂
	if isAbsDirPath(strings.ReplaceAll(strings.TrimSpace(text), `\`, "/")) {
		p.anchor = dir
	}
	if dir != p.cur {
		ws.setCur(dir)
		p.revert = ""
		p.sel.Set("")
		ws.dirPickLoad(dir)
		return
	}
	ws.clampDirPickSel()
	bumpSig(&p.listRev)
}

// dirPickNavigate 落到某个目录（点行/上级/切盘共用）：文本改写成该目录
// （带尾 /，表示列出全部子目录）、筛选清空、列表重读；读取失败退回原位。
func (ws *workspace) dirPickNavigate(dir string) {
	p := &ws.dirPick
	p.revert = p.cur
	p.sel.Set("")
	ws.dirPickApplyDir(dir)
	ws.dirPickLoad(dir)
}

// dirPickEnter 进入条目目录。
func (ws *workspace) dirPickEnter(name string) {
	ws.dirPickNavigate(fsx.Join(ws.dirPick.cur, name))
}

// dirPickMoveSel 按 delta 移动列表键盘选区（路径框里按 ↑↓ 时用）：从无选中
// 起步时 ↓ 选第一项、↑ 选最后一项；到边停住不绕回。
func (ws *workspace) dirPickMoveSel(delta int) {
	p := &ws.dirPick
	visible := filterDirEntries(p.entries, p.filter)
	if len(visible) == 0 {
		return
	}
	cur := p.sel.Peek()
	idx := -1
	for i, e := range visible {
		if e.Name == cur {
			idx = i
			break
		}
	}
	switch {
	case idx < 0 && delta > 0:
		idx = 0
	case idx < 0:
		idx = len(visible) - 1
	default:
		idx = min(max(idx+delta, 0), len(visible)-1)
	}
	p.sel.Set(visible[idx].Name)
	if p.listEl != nil {
		p.listEl.ScrollTo(idx, 0)
	}
}

// clampDirPickSel 让选区只在仍可见的候选里存活：筛选把选中行滤掉后不能还
// 挂着它（回车会进一个看不见的目录）。
func (ws *workspace) clampDirPickSel() {
	p := &ws.dirPick
	name := p.sel.Peek()
	if name == "" {
		return
	}
	for _, e := range filterDirEntries(p.entries, p.filter) {
		if e.Name == name {
			return
		}
	}
	p.sel.Set("")
}

// dirPickEnterSelected 是路径框里的回车：进入选中行（无选中时进入末段写出
// 全名的那个子目录）。都没有就不动——回车不是「重新加载当前目录」。
func (ws *workspace) dirPickEnterSelected() {
	p := &ws.dirPick
	visible := filterDirEntries(p.entries, p.filter)
	if name := p.sel.Peek(); name != "" {
		for _, e := range visible {
			if e.Name == name {
				ws.dirPickEnter(name)
				return
			}
		}
	}
	if name, ok := exactChild(visible, p.filter); ok {
		ws.dirPickEnter(name)
	}
}

// dirPickUp 回上一层：已在顶层（无上级）停留并重读根列表。
func (ws *workspace) dirPickUp() {
	parent, ok := fsx.Parent(ws.dirPick.cur)
	if !ok {
		ws.dirPickNavigate("")
		return
	}
	ws.dirPickNavigate(parent)
}

// dirPickTarget 解析「选择」按钮的落点，按优先级：列表键盘选中行 →
// 筛选词与某个子目录名全等（输入 /home/u/comp 时能直接选中 comp）→ 当前
// 目录本身。顶层（空目录）只有选中/写全某个根时才可选。
func (ws *workspace) dirPickTarget() string {
	p := &ws.dirPick
	visible := filterDirEntries(p.entries, p.filter)
	if name := p.sel.Peek(); name != "" {
		for _, e := range visible {
			if e.Name == name {
				// 顶层行的名字本身就是完整根路径，Join 对空目录原样返回
				return fsx.Join(p.cur, e.Name)
			}
		}
	}
	if name, ok := exactChild(visible, p.filter); ok {
		return fsx.Join(p.cur, name)
	}
	return p.cur
}

// exactChild 在候选里找与筛选词全等的子目录名（不区分大小写）：最后一段
// 写全了名字时，确认落点就是它，而不是停在上层目录。
func exactChild(entries []fsx.Entry, filter string) (string, bool) {
	f := strings.TrimSpace(filter)
	if f == "" {
		return "", false
	}
	for _, e := range entries {
		if strings.EqualFold(e.Name, f) {
			return e.Name, true
		}
	}
	return "", false
}

// dirPickCanConfirm 报告「选择」按钮的落点是否可用：载入中/读取失败/
// 没有任何落点（顶层且未选）时都不进工作态——落一个读不了的根只会在
// 工作区再报错一次。
func (ws *workspace) dirPickCanConfirm() bool {
	p := &ws.dirPick
	if p.loading || p.err != "" {
		return false
	}
	return ws.dirPickTarget() != ""
}

// dirPickConfirmDisabled 供动作按钮的 Disabled 绑定：可确认与否取决于
// plain 字段（loading/err/entries/cur/sel），必须显式读数据信号，按钮才会
// 随它们的每次 bump 重新求值（外壳只在开合时建一次）。
func (ws *workspace) dirPickConfirmDisabled() bool {
	p := &ws.dirPick
	_ = p.navRev.Get()
	_ = p.listRev.Get()
	_ = p.sel.Get()
	return !ws.dirPickCanConfirm()
}

// dirPickConfirm 以解析出的落点进入工作态并关闭选择器。本地根走
// chooseDir（监听+扫描原语义）；远程根走 chooseDirConnected（复用浏览时
// 已建立的连接，不重建）。
func (ws *workspace) dirPickConfirm() {
	p := &ws.dirPick
	if !ws.dirPickCanConfirm() {
		return
	}
	target := ws.dirPickTarget()
	spec := encodeRootSpec(p.remote, target)
	fs := p.fs
	remote := p.remote
	ws.closeDirPick()
	if remote == nil {
		ws.chooseDir(spec)
		return
	}
	ws.chooseDirConnected(spec, fs)
}

// dirPickText 生成某目录在路径框里的文本：目录一律带尾 `/`（表示「整段是
// 目录」，列出全部子目录），顶层是空串。
func dirPickText(dir string) string {
	if dir == "" || strings.HasSuffix(dir, "/") {
		return dir
	}
	return dir + "/"
}

// isAbsDirPath 判断路径是否以根/盘符开头（绝对路径），绝对路径不参与
// 相对基准的拼接。
func isAbsDirPath(p string) bool {
	if strings.HasPrefix(p, "/") {
		return true
	}
	return len(p) >= 2 && p[1] == ':'
}

// parseDirPickText 把路径框文本解析成「当前目录 + 筛选词」。文本以 `/`
// 结尾表示整段都是目录（筛选词为空），否则最后一段是筛选词——`/home/u/al`
// → 目录 /home/u、筛选 al；`/home/u/` → 目录 /home/u、不筛选。空文本是
// 顶层（根列表）。不以根/盘符开头的写法按 anchor 拼成绝对路径（清空路径框
// 后只写 `a/b/c` 也能用）。反斜杠按分隔符收（Windows 粘贴的路径可直接用），
// 裸盘符 `C:` 补成 `C:/`。
func parseDirPickText(anchor, text string) (dir, filter string) {
	t := strings.ReplaceAll(strings.TrimSpace(text), `\`, "/")
	if t == "" {
		return "", ""
	}
	if strings.HasSuffix(t, "/") {
		return resolvePickDir(anchor, t), ""
	}
	i := strings.LastIndexByte(t, '/')
	if i < 0 {
		// 没有分隔符：裸盘符是目录，其余是筛选词（相对 anchor）
		if len(t) == 2 && t[1] == ':' {
			return t + "/", ""
		}
		return anchor, t
	}
	if i == 0 {
		// `/name`：根下的筛选
		return "/", t[1:]
	}
	return resolvePickDir(anchor, t[:i]), t[i+1:]
}

// resolvePickDir 把一段目录写法落成绝对目录：绝对路径原样规整，相对写法
// 拼到 anchor 上（`.` 略过、`..` 退一层）。
func resolvePickDir(anchor, part string) string {
	if part == "" {
		return anchor
	}
	if !isAbsDirPath(part) {
		part = resolveDirSegments(anchor, part)
	}
	if part == "/" {
		return "/"
	}
	trimmed := strings.TrimRight(part, "/")
	if trimmed == "" {
		return "/"
	}
	if len(trimmed) == 2 && trimmed[1] == ':' {
		return trimmed + "/"
	}
	return trimmed
}

// resolveDirSegments 把相对段逐级拼到 base 上：`.` 略过、`..` 退回一层
// （兄弟目录不必逐级点行）、其余按名字下降。纯字符串推导，与传输无关。
func resolveDirSegments(base, part string) string {
	p := base
	for _, seg := range strings.Split(part, "/") {
		switch seg {
		case "", ".":
		case "..":
			if parent, ok := fsx.Parent(p); ok {
				p = parent
			}
		default:
			p = fsx.Join(p, seg)
		}
	}
	return p
}

// filterDirEntries 按名字子串筛选（不区分大小写；空词返回原列表）。
// 子串而非子序列：目录名通常很短、候选就一层，宽松匹配只会把无关目录
// 混进来（最近目录那种跨长路径搜索才适合子序列）。
func filterDirEntries(entries []fsx.Entry, filter string) []fsx.Entry {
	f := strings.ToLower(strings.TrimSpace(filter))
	if f == "" {
		return entries
	}
	out := make([]fsx.Entry, 0, len(entries))
	for _, e := range entries {
		if strings.Contains(strings.ToLower(e.Name), f) {
			out = append(out, e)
		}
	}
	return out
}

// driveRootOf 返回 dir 所在的顶层根（最长前缀匹配，根自带尾 `/` 即
// 边界）；不在任何根下（如顶层空路径）返回空串。
func driveRootOf(roots []string, dir string) string {
	best := ""
	for _, r := range roots {
		if (dir == r || strings.HasPrefix(dir, r)) && len(r) > len(best) {
			best = r
		}
	}
	return best
}

// dirPickDialog 挂载选择器模态。挂载只跟 openRev（开合）；正文内的列表
// 另跟 listRev（逐键筛选/载入落地）增量重建，输入框不随高频状态重建。
// 模态的 open signal 每次重挂时按 open 重建，Esc/点遮罩的关闭经 Watch
// 回写 open 并 bump 卸载。挂在工作区视图旁，不套额外重建层。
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
		subtitle: "路径框显示当前位置，继续输入最后一段即筛选子目录；以 / 结尾列出全部。扫描所选目录中所有 git 仓库",
		width:    560,
		body: func() {
			ui.DynamicOn(p.rev.Get, func(int) {
				ui.Column().Style(s.Width(s.Fill), s.Gap(tk.Space(2))).Children(func() {
					var pathEl ui.Element
					ui.Row().Style(s.Width(s.Fill), s.Gap(tk.Space(1.5)), s.Align(s.Center)).Children(func() {
						// 上级与磁盘下拉跟随当前目录变化：单独跟 navRev 重建，
						// 不与输入框共用一层（重建输入框会丢焦点）
						ui.DynamicOn(p.navRev.Get, func(int) {
							atTop := p.cur == ""
							iconButton(tk, "dir-pick-up", "上级", "返回上一层", atTop, toolbarIconInset, drawArrowUpIcon).OnClick(func() { ws.dirPickUp() })
							// 磁盘下拉：多根传输（Windows 盘符）才显示，当前盘跟随
							// 位置推导；顶层由根列表承担选择，不重复出现
							curRoot := driveRootOf(p.roots, p.cur)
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
									panel.Style(s.Padding(4), s.Radius(tk.RowRadius), s.MinWidth(160), s.Overflow(s.Scroll),
										s.Background(tk.Background), s.BorderWidth(1), s.BorderColor(tk.Border),
										s.Shadow(tk.PopupShadow))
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
										ws.dirPickNavigate(v)
									}
								})
							}
						})
						// 路径框：既是当前位置也是筛选器。文本以 / 结尾是整段
						// 目录，否则最后一段是筛选词；输入框只跟 rev 重建。
						// 用 TextInput 而不是 SearchField：后者的 Esc 是「清词」，
						// 而框里是当前位置，清空等于跳到顶层（再按才关模态）。
						inp := ui.TextInput(p.textSig)
						inp.Placeholder("路径，最后一段即筛选；以 / 结尾列出全部").Label("路径与筛选")
						inp.OnChange(func() { ws.dirPickSetText(p.textSig.Peek()) })
						// 焦点留在输入框也能走键盘：↑↓ 移动列表选区（输入框
						// 自己不消费这两个键），回车进入选中目录，Cmd/Ctrl+回车
						// 直接确认，Esc 关闭模态。吃掉这些键，输入框既插入不了
						// 内容也不会把回车交给内层的提交逻辑。Esc 必须在这里
						// 接管：框里是当前位置，框架原生是「先清词再关」，
						// 清空等于跳到顶层，不是用户按 Esc 想要的。
						inp.OnTextKey(func(k ui.TextKey) bool {
							switch {
							case k.Mods == 0 && k.Key == ui.KeyUp:
								ws.dirPickMoveSel(-1)
							case k.Mods == 0 && k.Key == ui.KeyDown:
								ws.dirPickMoveSel(1)
							case k.Mods == 0 && k.Key == ui.KeyEnter:
								ws.dirPickEnterSelected()
							case k.Mods == ui.Cmd && k.Key == ui.KeyEnter:
								ws.dirPickConfirm()
							case k.Mods == 0 && k.Key == ui.KeyEscape:
								open.Set(false)
							default:
								return false
							}
							return true
						})
						inp.Style(s.Height(28), s.Font(monoFont()), s.FontSize(tk.FontSM), s.Grow(1)).Key("dir-pick-path")
						pathEl = inp.Element
						// 选区清空时同步清除 ActiveDescendant，避免指向已取消选中的行。
						ui.Effect(func() {
							if p.sel.Get() == "" {
								inp.ActiveDescendant(ui.Element{})
							}
						})
						// 打开即聚焦：逐键筛选，不必先点输入框
						if p.focus {
							p.focus = false
							inp.Focus()
						}
					})
					ui.DynamicOn(p.listRev.Get, func(int) {
						dirPickList(ws, tk, pathEl)
					})
				})
			})
		},
		panelShortcuts: func(panel ui.Element) {
			// 模态打开时窗口级快捷键暂停：在对话框面板注册覆盖层快捷键，
			// 焦点不在路径框时也能 Cmd/Ctrl+Enter 直接确认。
			panel.OverlayShortcut(ui.Cmd, ui.KeyEnter, func() { ws.dirPickConfirm() })
		},
		actions: func() {
			ui.Button("取消").OnClick(func() { open.Set(false) })
			// 主按钮「选择」：落点不可用时禁用（顶层未选、载入中、当前目录
			// 不可读）。Cmd/Ctrl+回车在路径框里由 OnTextKey 接、其余焦点位置由
			// 弹窗面板 OverlayShortcut 接（两者互斥不重复触发）；按钮上画出来
			// 给用户看，KeyShortcuts 让无障碍也读得到
			ui.PrimaryButton("").Label("选择").Disabled(ws.dirPickConfirmDisabled).
				KeyShortcuts(ui.Cmd, ui.KeyEnter).
				OnClick(func() { ws.dirPickConfirm() }).
				Children(func() {
					ui.Text("选择").Style(s.NoWrap(true))
					shortcutHint(tk, ui.ShortcutText(ui.Cmd, ui.KeyEnter))
				})
		},
	})
}

// shortcutHint 在按钮标签后画一小段快捷键提示：降透明度、小字号，表示
// 「这个动作还有键盘入口」，不抢主标签的视觉权重；对无障碍隐藏，按钮名
// 由 Label 统一给出（否则提示会拼进名字里读出来）。
func shortcutHint(tk tokens, text string) {
	ui.Text(text).AccessHidden(true).Style(s.FontSize(tk.FontXS), s.TextColor(s.Palette.AccentText.Alpha(0.75)), s.NoShrink(true))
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

// dirPickList 是当前目录的（筛选后）子目录列表：定高卡片内的加载中、
// 错误、空目录与行四种状态，错误不遮住位置信息（顶层与空目录/无匹配的
// 空态文案区分）。
// 列表是虚拟化 ui.List（2026-12-18 实测决策，过程记录见 decisions.md）：
// 原全量建行的落地/重建帧随子目录数线性上涨且每次导航都付（headless
// 下限 reload：2k=7ms、5k=60ms、10k=171ms、20k=275ms，真机加绘制更高），
// 同目录真实读取仅 3ms@5k、滚动为纯平移近零成本——瓶颈唯一归因建行，
// 虚拟化后每帧只建可见行（与侧栏目录树同口径：文件系统任意大）。
// 两个框架约束（beta.13 ui.List 文档）：List 不能放进 ScrollView，否则
// 退化成全量建行、上限 4096 行——卡片自身限高即激活虚拟化，List 本体用
// Grow 占卡片剩余高（框架文档口径）；行高固定（RowHeight）省逐行测量，
// 行文本保持单行截断。换目录/重载经外层 listRev DynamicOn 重挂列表回顶部。
func dirPickList(ws *workspace, tk tokens, pathEl ui.Element) {
	p := &ws.dirPick
	// 列表句柄只属于「正在挂载的列表」：空态/错误态没有列表，清掉旧句柄
	// 免得键盘移动选区时对已卸载的元素调 ScrollTo
	p.listEl = nil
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
	}), s.Padding(func() s.Edges { return s.Pad(tk.Space(3)(), 0, tk.Space(3)(), tk.ScrollbarGutter()) }), s.Background(tk.Surface), s.Radius(tk.RowRadius), s.BorderWidth(1), s.BorderColor(tk.Border)).
		Label("目录列表卡片").
		Children(func() {
			visible := filterDirEntries(p.entries, p.filter)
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
			case len(visible) == 0 && strings.TrimSpace(p.filter) != "":
				centered(func() {
					ui.Text("没有匹配的子目录").Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted))
				})
			case len(visible) == 0:
				centered(func() {
					ui.Text("（空目录）").Style(s.FontSize(tk.FontSM), s.TextColor(tk.Muted))
				})
			default:
				// 行内容自绘卡片外观：点击归 List 行元素，行内不嵌可点
				// 控件（坑 8 同源）；选中底色由行内 Dynamic 跟随 List 行
				// 选区（sideRowView 同法）——行底不透明，框架选区高亮会被
				// 盖住，必须自画
				lst := ui.List(func() []fsx.Entry { return visible },
					func(e fsx.Entry) string { return e.Name },
					func(e fsx.Entry, r ui.ListRow) {
						ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill),
							s.Padding(8, 12), s.Radius(tk.RowRadius),
							s.Background(tk.Background),
							s.When(func() bool { return r.Selected() }, s.Background(tk.Selection)),
							s.BorderWidth(1), s.BorderColor(tk.Border)).Children(func() {
							ui.Text(e.Name).Style(s.Font(monoFont()), s.FontSize(tk.FontMD), s.SingleLine(true), s.Overflow(s.ClipX), s.Grow(1))
						})
						cancelTransientRowSelection(r.Element(), p.sel, e.Name)
						// 路径框保持焦点，选中行作为 ActiveDescendant 供辅助技术跟随。
						ui.Effect(func() {
							if r.Selected() {
								pathEl.ActiveDescendant(r.Element())
							}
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
				lst.Style(s.Width(s.Fill), s.Grow(1), s.Padding(func() s.Edges { return s.Pad(0, tk.ScrollbarGutter(), 0, 0) }))
				// Key 只作自动化稳定命名，不承担重挂；换目录回顶部由外层
				// listRev/DynamicOn 重建列表实现。
				lst.Key("dir-pick-list").Label("目录列表")
				// 键盘动线在路径框上（OnTextKey 驱动选区）：KeepFocus 让列表与行
				// 不抢焦点、不进 Tab 顺序，选中行仍按主色画。
				lst.KeepFocus()
				// 选区随 ↑↓ 移动时把行滚进视野：列表没有焦点，框架不替我们跟随
				p.listEl = lst
				lst.OnKey(func(ev ui.KeyEvent) bool {
					// 列表自己拿焦点时也支持：↑↓ 由 List 原生处理，回车进入
					if ev.Key != ui.KeyEnter || ev.Mods != 0 {
						return false
					}
					ws.dirPickEnterSelected()
					return true
				})
			}
		})
}
