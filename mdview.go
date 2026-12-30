package main

import (
	"context"
	"encoding/base64"
	"errors"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"zhimareview/internal/applog"
	"zhimareview/internal/fsx"
)

// mdSession 是一次 Markdown 预览会话的传输快照与交互状态（本地 / SSH 共用
// 一套）：
//   - 图片与相对链接都按 resolveMDTarget 解析：相对路径以 Markdown 所在目录
//     为基准（支持 ../），远程用 POSIX 语义、本地用本机语义；远程目标再经
//     remote.EncodeRoot 还原成 ssh:// 模型路径交给应用内打开；
//   - LoadImage 由框架在独立 goroutine 调起，只能读本结构里的不可变快照
//     （fs/remote/baseDir/fileAbs）和加锁的 refs，不触碰 workspace 可变状态；
//   - OnLink 由点击回调在主线程调用，经 open 回调走应用内文件打开；
//   - Options 挂在会话上（fileView / diffPane），不跨文件共享，避免不同目录
//     的同名相对 URL 串图，也避免失败结果被整个 workspace 永久缓存。
type mdSession struct {
	opts    *markdown.Options
	fs      fsx.FS
	remote  *fsx.Remote // nil = 本地；快照副本，不随 workspace 切换变化
	gen     int         // 创建时的 transportGen：连接/根切换后需重建
	fileAbs string      // Markdown 文件的模型路径（校验/监听匹配用）
	baseDir string      // 相对路径基准：传输口径的目录路径（远程纯 POSIX）
	open    func(modelAbs, anchor string)
	// anchor 是本会话当前要定位的锚点（跨文件链接带过来的）：预览首帧
	// 布局后由 markdownPreview 消费并清空
	anchor string

	mu   sync.Mutex
	refs map[string]mdImageRef // url -> 最近一次加载解析出的路径与文件快照
}

type mdImageRef struct {
	path string
	stat mdFileStat
}

// mdFileStat 是判断图片文件是否变化的快照：存在性、大小与 mtime。
type mdFileStat struct {
	exists  bool
	size    int64
	modTime time.Time
}

// newMDSession 按当前传输快照创建一次预览会话的 Options。
func (ws *workspace) newMDSession(abs string) *mdSession {
	remote := ws.remote
	var snap *fsx.Remote
	if remote != nil {
		r := *remote
		snap = &r
	}
	pure := ws.fsPath(abs)
	p := &mdSession{
		fs:      ws.fs,
		remote:  snap,
		gen:     ws.transportGen,
		fileAbs: abs,
		baseDir: mdBaseDir(pure, snap != nil),
		refs:    map[string]mdImageRef{},
	}
	p.open = func(modelAbs, anchor string) {
		// 点击发生在主线程；连接已切换（会话作废）时不打开旧连接的目标
		if !p.validFor(ws, p.fileAbs) {
			return
		}
		ws.openLinkTarget(modelAbs, anchor)
	}
	p.opts = &markdown.Options{
		LoadImage: p.loadImage,
		OnLink:    p.handleLink,
	}
	return p
}

// validFor 判断会话是否仍匹配当前传输快照与文件（连接/根切换或换文件后失效）。
func (p *mdSession) validFor(ws *workspace, abs string) bool {
	return p != nil && p.gen == ws.transportGen && p.fileAbs == abs
}

// sessionFor 返回仍匹配当前传输快照与文件的会话，否则按 abs 新建。
func (ws *workspace) sessionFor(prev *mdSession, abs string) *mdSession {
	if prev.validFor(ws, abs) {
		return prev
	}
	return ws.newMDSession(abs)
}

// setAnchor 记录跨文件链接带来的锚点：预览首帧布局后由 markdownPreview
// 经 ViewElement.ScrollToAnchor 滚动到对应标题/HTML 锚点。
func (p *mdSession) setAnchor(name string) {
	p.anchor = name
}

// consumeAnchor 取出并清空待定位锚点（首帧布局后滚动一次）。
func (p *mdSession) consumeAnchor() string {
	a := p.anchor
	p.anchor = ""
	return a
}

// mdBaseDir 取 Markdown 文件所在目录：远程只支持 POSIX；本地先转本机路径
// 再取目录，保证 Windows 盘符根目录（C:/）也落对。
func mdBaseDir(pure string, remote bool) string {
	if remote {
		return path.Dir(pure)
	}
	return filepath.ToSlash(filepath.Dir(filepath.FromSlash(pure)))
}

// hasUnsupportedScheme 判断地址是否带不支持的 scheme（javascript: 等）；
// 单字母盘符（Windows 的 C:/…）不算 scheme，file: 由调用方先行剥离。
func hasUnsupportedScheme(u string, remote bool) bool {
	i := strings.IndexByte(u, ':')
	if i <= 0 {
		return false
	}
	scheme := u[:i]
	if strings.ContainsAny(scheme, "/\\") {
		return false
	}
	if len(scheme) == 1 && !remote {
		return false // Windows 盘符
	}
	for k, r := range scheme {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
		case k > 0 && (r >= '0' && r <= '9' || r == '+' || r == '-' || r == '.'):
		default:
			return false
		}
	}
	return true
}

// resolveMDTarget 把 Markdown 里的地址解析成传输路径与 fragment：
//   - 拒绝空地址、带 scheme 的远程地址与 data:（本地/远程一致，不做网络
//     抓取；data: 图片由 loadImage 先行在内存解码）；http/https/mailto 由
//     调用方按外部链接处理；
//   - 支持 file: 前缀、percent 解码、剥离 ?query，fragment（#锚点）单独返回；
//   - 相对路径以 baseDir 为基准（含 ../），远程按 POSIX、本地按本机语义。
func resolveMDTarget(baseDir, raw string, remote bool) (target, fragment string, ok bool) {
	if raw == "" || strings.Contains(raw, "://") || strings.HasPrefix(raw, "data:") {
		return "", "", false
	}
	if strings.HasPrefix(raw, "#") {
		return "", raw[1:], true
	}
	u := strings.TrimPrefix(raw, "file:")
	if hasUnsupportedScheme(u, remote) {
		return "", "", false
	}
	if i := strings.IndexByte(u, '#'); i >= 0 {
		fragment = u[i+1:]
		u = u[:i]
	}
	if i := strings.IndexByte(u, '?'); i >= 0 {
		u = u[:i]
	}
	if dec, err := url.PathUnescape(u); err == nil {
		u = dec
	}
	if u == "" {
		return "", fragment, fragment != ""
	}
	if remote {
		if path.IsAbs(u) {
			return path.Clean(u), fragment, true
		}
		return path.Clean(path.Join(baseDir, u)), fragment, true
	}
	if filepath.IsAbs(filepath.FromSlash(u)) {
		return filepath.ToSlash(filepath.Clean(filepath.FromSlash(u))), fragment, true
	}
	if isWindowsDriveAbs(u) {
		return path.Clean(strings.ReplaceAll(u, "\\", "/")), fragment, true
	}
	return filepath.ToSlash(filepath.Join(filepath.FromSlash(baseDir), filepath.FromSlash(u))), fragment, true
}

// isWindowsDriveAbs 判断 Windows 盘符绝对路径（C:/… 或 C:\…）：本地根可能
// 来自 Windows 共享会话，跨平台解析时 filepath.IsAbs 在非 Windows 上不认它。
func isWindowsDriveAbs(u string) bool {
	if len(u) < 3 || u[1] != ':' || (u[2] != '/' && u[2] != '\\') {
		return false
	}
	return u[0] >= 'A' && u[0] <= 'Z' || u[0] >= 'a' && u[0] <= 'z'
}

// resolveMDImagePath 把 Markdown 图片地址解析为传输路径（忽略 fragment）。
func resolveMDImagePath(baseDir, raw string, remote bool) (string, bool) {
	target, _, ok := resolveMDTarget(baseDir, raw, remote)
	if !ok || target == "" {
		return "", false
	}
	return target, true
}

// modelPath 把传输路径还原成应用内模型路径（远程带 ssh:// 前缀）。
func (p *mdSession) modelPath(target string) string {
	if p.remote != nil {
		return p.remote.EncodeRoot(target)
	}
	return target
}

// linkModifierHeld 报告点击链接时是否按住 Ctrl 或 Cmd：链接需修饰键点击才
// 跳转。只在 markdown.Options.OnLink 点击回调内调用（框架在窗口事件上下文中
// 调用 OnLink，ui.Current 有效）。
func linkModifierHeld() bool {
	return ui.Current().Modifiers()&(ui.Cmd|ui.Ctrl) != 0
}

// handleLink 实现 markdown.Options.OnLink：按住 Ctrl/Cmd 时相对/绝对文件
// 链接在应用内打开（远程经 EncodeRoot 还原成 ssh:// 模型路径），#锚点与
// http/https/mailto 交回框架默认行为（同文档滚动 / 浏览器打开）；未按住
// 修饰键时吞掉点击（留给文本选择，不跳转）；未知 scheme 忽略；指向当前
// 文件自身且无锚点的相对链接留在当前视图（不重开、不踢回源码）。
func (p *mdSession) handleLink(raw string) bool {
	if raw == "" {
		return false
	}
	if strings.HasPrefix(raw, "#") || ui.SafeToOpen(raw) {
		return !linkModifierHeld()
	}
	target, fragment, ok := resolveMDTarget(p.baseDir, raw, p.remote != nil)
	if !ok || target == "" {
		return false
	}
	if !linkModifierHeld() {
		return true
	}
	abs := p.modelPath(target)
	if abs == p.fileAbs && fragment == "" {
		return true
	}
	if p.open != nil {
		p.open(abs, fragment)
	}
	return true
}

// loadImage 实现 markdown.Options.LoadImage：经会话捕获的 fs 读取（本地 os、
// 远程 SFTP 同一条路），解码后回填框架；每次尝试都把解析路径与 stat 快照
// 记进 refs，刷新检查据此判断文件是否变化。data: 内嵌图片直接在内存解码，
// 不落 refs（没有文件可监听/stat）。
func (p *mdSession) loadImage(raw string) (ui.ImageSource, error) {
	if strings.HasPrefix(raw, "data:") {
		src, derr := decodeMDDataURL(raw)
		if derr != nil {
			noteFailure("markdown", "mdimg:"+applog.HashID(raw), "markdown.image.load_fail", errKind(derr), "host_id", hostID(p.remote))
			return nil, derr
		}
		return src, nil
	}
	rp, ok := resolveMDImagePath(p.baseDir, raw, p.remote != nil)
	if !ok {
		return nil, os.ErrNotExist
	}
	key := "mdimg:" + applog.HashID(rp)
	st, _ := mdStatFile(p.fs, rp)
	data, err := p.fs.ReadFile(rp)
	if err != nil {
		p.recordRef(raw, rp, st)
		noteFailure("markdown", key, "markdown.image.load_fail", errKind(err), "host_id", hostID(p.remote))
		return nil, err
	}
	if !st.exists {
		st = mdFileStat{exists: true, size: int64(len(data))}
	}
	src, derr := decodeMDImage(rp, data)
	p.recordRef(raw, rp, st)
	if derr != nil {
		noteFailure("markdown", key, "markdown.image.load_fail", errKind(derr), "host_id", hostID(p.remote))
		return nil, derr
	}
	recoverFailure("markdown", key, "markdown.image.recover")
	return src, nil
}

// decodeMDImage 解码 Markdown 图片：.svg 走矢量解析，其余按位图解码
// （PNG/JPEG/GIF/WebP/BMP 由包内 image 解码器注册覆盖）。
func decodeMDImage(rp string, data []byte) (ui.ImageSource, error) {
	if strings.EqualFold(path.Ext(rp), ".svg") {
		return ui.ParseSVG(data)
	}
	return ui.DecodeBitmap(data)
}

// decodeMDDataURL 解码 Markdown 内嵌的 data: 图片（base64 或 percent 编码），
// 格式按内容嗅探（位图或 SVG）。
func decodeMDDataURL(raw string) (ui.ImageSource, error) {
	rest, ok := strings.CutPrefix(raw, "data:")
	if !ok {
		return nil, errors.New("invalid data URL")
	}
	comma := strings.IndexByte(rest, ',')
	if comma < 0 {
		return nil, errors.New("invalid data URL: missing comma")
	}
	meta, payload := rest[:comma], rest[comma+1:]
	var data []byte
	var err error
	if strings.HasSuffix(strings.ToLower(meta), ";base64") {
		data, err = base64.StdEncoding.DecodeString(payload)
		if err != nil {
			data, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(payload, "="))
		}
	} else {
		var dec string
		dec, err = url.PathUnescape(payload)
		data = []byte(dec)
	}
	if err != nil {
		return nil, err
	}
	return ui.DecodeImage(data)
}

func (p *mdSession) recordRef(raw, rp string, st mdFileStat) {
	p.mu.Lock()
	p.refs[raw] = mdImageRef{path: rp, stat: st}
	p.mu.Unlock()
}

func (p *mdSession) ref(raw string) (mdImageRef, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	r, ok := p.refs[raw]
	return r, ok
}

func (p *mdSession) forget(raw string) {
	p.mu.Lock()
	delete(p.refs, raw)
	p.mu.Unlock()
}

func (p *mdSession) snapshotRefs() map[string]mdImageRef {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make(map[string]mdImageRef, len(p.refs))
	for k, v := range p.refs {
		out[k] = v
	}
	return out
}

func mdStatFile(fs fsx.FS, rp string) (mdFileStat, error) {
	fi, err := fs.Stat(rp)
	if err != nil {
		return mdFileStat{}, err
	}
	if fi.IsDir() {
		return mdFileStat{}, os.ErrNotExist
	}
	return mdFileStat{exists: true, size: fi.Size(), modTime: fi.ModTime()}, nil
}

// mdSameStat 判断文件快照是否未变：存在性不同即变化；双方都不存在视为
// 未变（缺图不重复触发重建）；大小或 mtime（可用时）不同即变化。
func mdSameStat(a, b mdFileStat) bool {
	if a.exists != b.exists {
		return false
	}
	if !a.exists {
		return true
	}
	if a.size != b.size {
		return false
	}
	if a.modTime.IsZero() || b.modTime.IsZero() {
		return true
	}
	return a.modTime.Equal(b.modTime)
}

// mdSessions 返回当前打开会话里的 Markdown 预览状态。
func (ws *workspace) mdSessions() []*mdSession {
	var out []*mdSession
	if f := ws.dirs.file; f != nil && f.md != nil {
		out = append(out, f.md)
	}
	if ws.diffv.md != nil {
		out = append(out, ws.diffv.md)
	}
	return out
}

func (ws *workspace) isCurrentMDSession(p *mdSession) bool {
	if f := ws.dirs.file; f != nil && f.md == p {
		return true
	}
	return ws.diffv.md == p
}

// resetMDSessions 在换根/重连落地后丢弃旧传输快照的预览 Options：新连接
// 重新加载所有图片（失败重试、断线期间变化也一起刷新）。调用方负责 bump
// 主区（resumeRemoteRoot 等）。
func (ws *workspace) resetMDSessions() {
	if f := ws.dirs.file; f != nil && f.md != nil {
		f.md = ws.sessionFor(f.md, f.abs)
	}
	if ws.diffv.open != nil && ws.diffv.md != nil {
		ws.diffv.md = ws.sessionFor(ws.diffv.md, changeAbs(*ws.diffv.open))
	}
}

type mdRefreshTask struct {
	p   *mdSession
	url string
	ref mdImageRef
}

type mdRefreshResult struct {
	task mdRefreshTask
	// err 是 Stat 的非 NotExist 失败（如 SFTP 断链）：不当作文件消失，
	// 带回主线程交给统一传输失败判定。
	err error
}

// refreshMDImages 检查当前 Markdown 预览已请求过的图片是否变化（本地 watch
// 提示按 hint 过滤；远程轮询/刷新传 nil 检查全部）。stat 在后台段执行，
// 落地时清掉框架 Options 的对应条目并重建主区，让新 View 重新 LoadImage。
func (ws *workspace) refreshMDImages(hints []string) {
	if ws.mode != "work" || ws.conn.down() {
		return
	}
	sessions := ws.mdSessions()
	if len(sessions) == 0 {
		return
	}
	var tasks []mdRefreshTask
	root := ws.root
	for _, p := range sessions {
		refs := p.snapshotRefs()
		if len(refs) == 0 {
			continue
		}
		if hints != nil {
			relevant := hintHitAny(root, hints, p.fileAbs, true)
			if !relevant {
				for _, ref := range refs {
					// 根目录外的图片收不到本根 watch 提示，由本地 15s 兜底
					// 扫描做全量 stat（与远程轮询同口径）
					if hintHitAny(root, hints, p.modelPath(ref.path), true) {
						relevant = true
						break
					}
				}
			}
			if !relevant {
				continue
			}
		}
		for u, ref := range refs {
			tasks = append(tasks, mdRefreshTask{p: p, url: u, ref: ref})
		}
	}
	if len(tasks) == 0 {
		return
	}
	gen := ws.transportGen
	loadAsyncView(ws, ws.rootTaskContext(), func(context.Context) []mdRefreshResult {
		var out []mdRefreshResult
		for _, t := range tasks {
			st, err := mdStatFile(t.p.fs, t.ref.path)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					st = mdFileStat{}
				} else {
					// 读失败不是「文件消失」：保留旧快照，连接失活交给主线程判定
					out = append(out, mdRefreshResult{task: t, err: err})
					continue
				}
			}
			if mdSameStat(t.ref.stat, st) {
				continue
			}
			out = append(out, mdRefreshResult{task: t})
		}
		return out
	}, func(results []mdRefreshResult) {
		if ws.transportGen != gen {
			return
		}
		changed := false
		for _, r := range results {
			if r.err != nil {
				ws.noteTransportFailure(r.err)
				continue
			}
			if !ws.isCurrentMDSession(r.task.p) {
				continue
			}
			cur, ok := r.task.p.ref(r.task.url)
			if !ok || cur.path != r.task.ref.path || !mdSameStat(cur.stat, r.task.ref.stat) {
				continue
			}
			r.task.p.forget(r.task.url)
			r.task.p.opts.SetImage(r.task.url, nil)
			changed = true
		}
		if changed {
			ws.bumpMain()
		}
	})
}
