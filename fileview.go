package main

import (
	"context"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	_ "golang.org/x/image/bmp"  // ui.DecodeBitmap 解码 BMP
	_ "golang.org/x/image/webp" // ui.DecodeBitmap 解码 WebP
	"zhimareview/internal/fsx"
)

// fileView 是主区打开的工作区文件（只读查看）。
type fileView struct {
	abs     string
	loading bool
	kind    string // text / image / unsupported
	// content 是最近一次应用的原始字节：watch 重读据此比对，相同则不动
	// 已建状态（文本的编辑器/预览、图片的解码结果）
	content string
	// line 是打开请求要跳到的行（1 起，0 = 不跳）：搜索内容命中的点击带
	// 行号；跳到即清零，之后的 watch 重载不再重复跳
	line int
	// anchor 是 Markdown 预览要定位到的锚点（链接带 #片段 打开时带）：
	// 首次预览落地滚动后清掉，watch 重载不再重复跳
	anchor string
	// img 是图片预览的解码结果（位图或 SVG）；unsupported 是 SVG 解析出的
	// 不支持特性列表，位图为空，空时不渲染底部提示行
	img imageSide
	// imgZoom 是图片预览的缩放/平移状态；内容变化时在 applyFile 归位
	imgZoom imageZoom
	// focusPending 标记这次打开还没落过焦点（watch 同内容重读不重复抢）；
	// 聚焦用的 Handle 归 dirPane 持久持有，见 fileZoomHandle/fileEdHandle
	focusPending bool
	// ed 是文本文件的官方编辑器状态（只读、按扩展名高亮），跨帧保持
	ed *editor.State
	// mdScroll 是 Markdown 预览的滚动位置，跨内容重载保留（v 本身按打开
	// 会话新建，换文件自然从顶部开始）
	mdScroll *ui.ScrollState
	// md 是本次预览会话的图片加载状态（Options 与传输快照），换文件/重连时重建
	md *mdSession
}

// fileMainView 是打开中的工作区文件：头部（路径居左，按钮全部靠右）+ 内容。
func (ws *workspace) fileMainView() {
	tk := appTokens()
	v := ws.dirs.file
	isMd := isMarkdownPath(v.abs)
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		// 行高与 diff 头一致（48，diffview.go）：两个视图切换时头部不跳变；
		// 路径 Grow 占剩余宽度且 ClipX 放弃 min-content 地板，宽度不够时
		// 路径中间截断让位，按钮组不收缩
		ui.Row().Style(s.Width(s.Fill), s.Height(48), s.Padding(0, 8, 0, 8), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(ws.relPath(v.abs)).Style(s.Font(monoFont()), s.FontSize(tk.FontMD), s.Grow(1), s.SingleLine(true), s.Overflow(s.ClipX)).TruncateMiddle().Tooltip(v.abs)
			// 源码/预览只属于 Markdown 文本：只读文件没有 diff，不显示统一/分栏；
			// 非 Markdown 不显示内容切换控件
			ws.fileContentModeSwitch(isMd)
		})
		ui.Divider()

		switch {
		case v.loading:
			// 断线态下首次加载失败的会话停在加载态：改显示断线提示与
			// 重连入口，重连落地后由重读接管
			if ws.conn.down() {
				remoteDisconnectState(ws)
			} else {
				loadingState()
			}
		case v.kind == "image" && v.img.src != nil:
			// 可缩放图片（滚轮/捏合缩放、拖拽平移、双击重置）。非 Clip/滚动
			// 的列不许收缩（min-content=图片自然高），高图会把列底撑出
			// pane；Grow 才是「头部之下的剩余高度」契约（坑 14）
			ui.Column().Style(s.Width(s.Fill), s.Grow(1)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Background(tk.Surface)).Children(func() {
					zoomImageView(v.img.src, &v.imgZoom, &ws.dirs.fileZoomHandle, "图片预览")
				})
				if len(v.img.unsupported) > 0 {
					svgUnsupportedFooter(tk, v.img.unsupported)
				}
			})
			if v.focusPending {
				v.focusPending = false
				if ws.dirs.fileZoomHandle.Valid() {
					ws.dirs.fileZoomHandle.AutoFocus()
				}
			}
		case v.kind == "unsupported":
			v.focusPending = false
			emptyState("不支持打开该文件", "二进制内容，无法作为文本或图片预览")
		case isMd && v.kind == "text" && ws.mdPreview:
			v.focusPending = false
			markdownPreview(v.content, v.md, v.mdScroll)
		default:
			// 官方编辑器自身可聚焦（build.go 的 Box.Focusable），但 State
			// 没有 Focus()；用 Handle 绑住它，打开请求即可把键盘送进来。
			// 首次显示聚焦用 AutoFocus（布局帧生效），不在构建期直接 Focus。
			ed := editor.View(v.ed).Style(s.Width(s.Fill), s.Grow(1)).Ref(&ws.dirs.fileEdHandle)
			if v.focusPending {
				v.focusPending = false
				ed.AutoFocus()
			}
		}
	})
}

func isMarkdownPath(path string) bool {
	return strings.HasSuffix(strings.ToLower(path), ".md") || strings.HasSuffix(strings.ToLower(path), ".markdown")
}

// 打开一个工作区文件：带改动时直接展示 diff（目录入口），否则只读查看
// 原内容（Markdown 默认源码，可在头部切到预览）；文件属于某仓库时同步
// 当前仓库。展开态/布局是全局偏好。
func (ws *workspace) openFile(abs string) {
	ws.openFileAt(abs, 0)
}

// fsExists 判断传输上的路径是否仍是可读取的普通文件：目录入口的 diff
// 改动消失后据此决定回落只读查看还是回到空态。路径是传输口径（远程为
// fsPath 剥过前缀的纯路径，fs 是发起时捕获的工作区连接）；远程下这是
// 网络 I/O，调用方必须在后台段调用，主线程不做 SFTP 往返。
func fsExists(fs fsx.FS, readPath string) bool {
	fi, err := fs.Stat(readPath)
	return err == nil && !fi.IsDir()
}

// reloadOpenFile 是 watch 命中后的当前文件重读：不走 openFileAt 重新打开
// ——重新打开会换全新的 fileView（loading 闪断、滚回顶部、预览状态丢失），
// 而这些状态属于已打开的会话；内容是否真的变化由 applyFile 判定，相同直接
// 丢弃。分流（带改动进 diff）只属于打开请求，重读不重路由。
// fs 在发起时捕获（连接可能已切换）。
func (ws *workspace) reloadOpenFile() {
	if ws.dirs.file == nil {
		return
	}
	abs := ws.dirs.file.abs
	fs := ws.fs
	gen := ws.transportGen
	readPath := ws.fsPath(abs)
	ctx := ws.contentSlot.next(ws.rootTaskContext())
	loadAsyncView(ws, ctx, func(ctx context.Context) fileResult {
		// SFTP ReadFile 本身无 ctx 接口，至少在读前短路已取消的排队任务，
		// 避免旧会话取消后才起跑又白跑一次远程下载。
		if err := ctx.Err(); err != nil {
			return fileResult{err: err}
		}
		content, err := fs.ReadFile(readPath)
		return fileResult{content: content, err: err}
	}, func(r fileResult) {
		if ws.transportGen != gen {
			return // 读取属于旧连接（期间换根/重连落地）：结果作废
		}
		ws.applyFile(abs, r.content, r.err)
	})
}

// openFileAt 是 openFile 的带跳转版本：打开后跳到 line 行（1 起，0 = 从头
// 显示），搜索结果的内容命中靠它定位。
func (ws *workspace) openFileAt(abs string, line int) {
	ws.openFileAs(abs, line, false, "")
}

// openFileAs 是打开请求的统一落点：preview 强制进入 Markdown 预览（链接
// 带锚点跳转时用），anchor 是预览要滚动到的锚点（跨文件链接带过来的；
// 同文件 #锚点由框架在预览内直接滚动）。
func (ws *workspace) openFileAs(abs string, line int, preview bool, anchor string) {
	if repo := ws.repoForAbs(abs); repo != "" {
		ws.switchActiveRepo(repo)
	}
	// 带改动的文件一律从 diff 进入（diff 布局与源码/预览控件都在 diff
	// 头部），只读文件查看留给无改动文件；带锚点的 Markdown 链接与只读
	// 文件同口径直接进预览并滚动定位
	if ch := ws.changeForAbs(abs); ch != nil {
		ws.openDiffFromDirAtAnchor(*ch, line, anchor)
		return
	}
	ws.closeDiff() // 主区以最后点击的为准：打开文件即让位出 diff（否则会一直显示旧 diff）
	// 打开文件默认源码；带锚点的 Markdown 链接直接进预览才能定位到标题
	if anchor != "" && isMarkdownPath(abs) {
		preview = true
	}
	ws.mdPreview = preview
	// 焦点随打开请求进内容区：落地后由 fileMainView 构建时条件 AutoFocus 消费
	// 旧内容区元素即将被替换：清掉焦点句柄，避免 apply 抢在旧元素上消费
	ws.dirs.fileZoomHandle = ui.Element{}
	ws.dirs.fileEdHandle = ui.Element{}
	ws.dirs.file = &fileView{abs: abs, loading: true, line: line, anchor: anchor, focusPending: true, mdScroll: ui.NewScrollState()}
	bumpSig(&ws.dirs.rev)
	ws.bumpMain()
	fs := ws.fs
	gen := ws.transportGen
	readPath := ws.fsPath(abs)
	ctx := ws.contentSlot.next(ws.rootTaskContext())
	loadAsyncView(ws, ctx, func(ctx context.Context) fileResult {
		// SFTP ReadFile 本身无 ctx 接口，至少在读前短路已取消的排队任务，
		// 避免旧会话取消后才起跑又白跑一次远程下载。
		if err := ctx.Err(); err != nil {
			return fileResult{err: err}
		}
		content, err := fs.ReadFile(readPath)
		return fileResult{content: content, err: err}
	}, func(r fileResult) {
		if ws.transportGen != gen {
			return // 读取属于旧连接（期间换根/重连落地）：结果作废
		}
		ws.applyFile(abs, r.content, r.err)
	})
}

// linkTargetState 是链接目标存在性检查的结果（远程 stat 在后台段执行）。
type linkTargetState struct {
	isDir bool
	err   error
}

// openLinkTarget 是 Markdown 链接的打开落点：指向当前文件的链接留在当前
// 视图（带锚点时切到预览并定位）；缺失/目录目标走通知浮层不弹模态；普通
// 文件走应用内打开，带 #锚点的 Markdown 目标直接进预览并滚动。
func (ws *workspace) openLinkTarget(abs, anchor string) {
	if ws.isCurrentTarget(abs) {
		if anchor != "" && isMarkdownPath(abs) {
			ws.openAnchorInPlace(anchor)
		}
		return
	}
	fs, readPath := ws.fs, ws.fsPath(abs)
	gen := ws.transportGen
	var c *ui.Context
	if ws.app != nil {
		c = ws.app.uiCtx
	}
	loadAsyncView(ws, ws.rootTaskContext(), func(ctx context.Context) linkTargetState {
		if err := ctx.Err(); err != nil {
			return linkTargetState{err: err}
		}
		fi, err := fs.Stat(readPath)
		if err != nil {
			return linkTargetState{err: err}
		}
		return linkTargetState{isDir: fi.IsDir()}
	}, func(st linkTargetState) {
		if ws.transportGen != gen {
			return
		}
		if st.err != nil {
			if ws.noteTransportFailure(st.err) {
				return
			}
			notifyWarning(c, "md-link", "链接目标不存在", ws.relPath(abs))
			return
		}
		if st.isDir {
			notifyWarning(c, "md-link", "链接目标是目录", ws.relPath(abs))
			return
		}
		a := ""
		if anchor != "" && isMarkdownPath(abs) {
			a = anchor
		}
		ws.openFileAs(abs, 0, a != "", a)
	})
}

// isCurrentTarget 判断 abs 是否就是主区当前打开的文件（只读查看或 diff）。
func (ws *workspace) isCurrentTarget(abs string) bool {
	if f := ws.dirs.file; f != nil && f.abs == abs {
		return true
	}
	return ws.diffv.open != nil && ws.diffv.target() == abs
}

// openAnchorInPlace 在当前 Markdown 会话内定位锚点：切到预览并把锚点交给
// 会话，首帧后由 markdownPreview 滚动。
func (ws *workspace) openAnchorInPlace(anchor string) {
	if v := ws.dirs.file; v != nil {
		v.md = ws.sessionFor(v.md, v.abs)
		v.md.setAnchor(anchor)
		ws.mdPreview = true
		ws.bumpMain()
		return
	}
	if ws.diffv.open != nil {
		if ws.diffv.sides != nil && ws.diffv.sides.binary {
			return
		}
		if ws.diffv.md != nil {
			ws.diffv.md.setAnchor(anchor)
		} else {
			ws.diffv.anchor = anchor
		}
		ws.mdPreview = true
		ws.bumpMain()
	}
}

// fileResult 是文件读取管线的加载结果。
type fileResult struct {
	content []byte
	err     error
}

// applyFile 应用文件读取结果；期间已关闭/换文件时作废。
func (ws *workspace) applyFile(abs string, content []byte, err error) {
	if ws.dirs.file == nil || ws.dirs.file.abs != abs {
		return // 期间已关闭/换文件
	}
	// watch 重载时内容没变就不动状态：每次投递都会 bump 视图，
	// 重复应用相同内容会让界面持续闪烁
	same := err == nil && !ws.dirs.file.loading && ws.dirs.file.kind != "" && ws.dirs.file.content == string(content)
	if same {
		// 内容没变（watch 重载）：仍按新请求跳到目标行
		ws.jumpToFileLine()
		return
	}
	firstLoad := ws.dirs.file.loading
	ws.dirs.file.loading = false
	if err != nil {
		ws.dirs.file.focusPending = false // 请求作废：没有可聚焦的内容
		// 连接失活（已断或 SFTP 终态丢失）：失败由断线态统一呈现，轮询
		// 重读不逐次弹窗；已有内容的会话保留上一版，首次加载保持加载态
		// 等重连后的重读接管（fileMainView 在断线态改显示断线提示）。
		if ws.noteTransportFailure(err) {
			if firstLoad {
				ws.dirs.file.loading = true
			}
			return
		}
		// 首次打开就失败：会话没有可展示的内容，关掉会话回空态并明确报错
		// ——留下 kind 为空、ed 为 nil 的会话，重挂主区时会撞上空编辑器状态。
		if firstLoad {
			ws.dirs.file = nil
			ws.bumpMain()
		}
		ws.setErr("读取文件失败", err.Error())
		return
	}
	// 原始字节全存（文本供 Markdown 预览，二进制供重读比对跳过重解码）
	prevKind := ws.dirs.file.kind
	ws.dirs.file.content = string(content)
	// 内容变化即归位图片缩放：缩放属于旧内容，新内容从适配态重新看
	ws.dirs.file.imgZoom.reset()
	if isImagePath(abs) {
		// 图片扩展名先分流：SVG 是文本形态（无 NUL）也必须走矢量预览，
		// 不能落进源码编辑器；解码失败与二进制图片同落 unsupported。
		ws.mdPreview = false
		ws.dirs.file.resetUnsupported()
		if side := decodeImageSide(abs, content); side.src != nil {
			ws.dirs.file.kind = "image"
			ws.dirs.file.img = side
		} else {
			ws.dirs.file.focusPending = false
		}
		ws.bumpMain()
		return
	}
	if isBinary(string(content)) {
		// 非图片二进制明确提示不支持，并清掉上一份图片/文本状态
		ws.mdPreview = false
		ws.dirs.file.resetUnsupported()
		ws.dirs.file.focusPending = false
		ws.bumpMain()
		return
	}
	if ws.dirs.file.mdScroll == nil {
		ws.dirs.file.mdScroll = ui.NewScrollState()
	}
	ws.dirs.file.kind = "text"
	ws.dirs.file.img = imageSide{}
	// 同一文件仍是文本：复用官方编辑器状态并 Reset 缓冲，保留滚动、光标
	// 与折叠按行映射到新内容；首次打开或从图片/不支持切回文本才新建状态。
	if prevKind == "text" && ws.dirs.file.ed != nil && ws.dirs.file.ed.Buffer != nil {
		ws.dirs.file.ed.Buffer.Reset(string(content))
		ws.dirs.file.ed.Buffer.SetLanguage(editor.LanguageFor(abs))
	} else {
		// 官方编辑器只读查看：按文件名选语言做语法高亮，未知扩展名为纯文本
		st := &editor.State{
			Buffer:          editor.NewBuffer(string(content)),
			ReadOnly:        true,
			LineNumbers:     editor.LineNumbersOn,
			NoScrollPastEnd: true,
		}
		st.Buffer.SetLanguage(editor.LanguageFor(abs))
		ws.dirs.file.ed = st
	}
	if isMarkdownPath(abs) {
		// 同会话内容重载复用 Options（已解码图片不重拉）；换文件/换连接才重建
		v := ws.dirs.file
		v.md = ws.sessionFor(v.md, abs)
		// 跨文件链接带来的锚点：交给预览 Options 在首帧后定位并消费
		if v.anchor != "" {
			v.md.setAnchor(v.anchor)
			v.anchor = ""
		}
	} else {
		ws.dirs.file.md = nil
	}
	// 文本同样由视图构建时条件 AutoFocus 把焦点送进编辑器
	ws.jumpToFileLine()
	ws.bumpMain()
}

// jumpToFileLine 把文件视图跳到打开请求指定的行（1 起），跳到即消费：
// 之后的 watch 重载不再把视图拽回原处。
func (ws *workspace) jumpToFileLine() {
	v := ws.dirs.file
	if v == nil || v.ed == nil || v.line <= 0 {
		return
	}
	v.ed.GoTo(editor.Pos{Line: v.line - 1})
	v.line = 0
}

// relPath 显示用：abs 去掉根前缀。剥前缀统一走 fsPath 口径（远程规格
// 剥 ssh:// 前缀——Windows 的 filepath 对 ssh: 前缀会按盘符误解析），
// 不在此处再拆一遍 ParseRoot。
func (ws *workspace) relPath(abs string) string {
	root := ws.fsPath(ws.root)
	abs = ws.fsPath(abs)
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return abs
	}
	return filepath.ToSlash(rel)
}

// resetUnsupported 清掉上一份图片/文本状态并归到不支持：解码失败与二进制
// 图片共用同一占位口径，不能沿用旧的 kind/编辑器。
func (v *fileView) resetUnsupported() {
	v.kind = "unsupported"
	v.img = imageSide{}
	v.ed = nil
}
