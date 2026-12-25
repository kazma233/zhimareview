package main

import (
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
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
	line   int
	bitmap *ui.Bitmap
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
			ui.Text(ws.relPath(v.abs)).Style(s.Font(monoFont()), s.FontSize(tk.FontMD), s.Grow(1), s.SingleLine(true), s.Overflow(s.ClipX)).TruncateMiddle()
			if isMd && v.kind == "text" {
				// 渲染模式切换用开关（Segmented），不用会改文案的按钮
				ws.mdPreviewSwitch("预览", "源码")
			}
			// 「查看 diff」只对带改动的文件有意义：无改动没有 diff 可看
			if ws.changeForAbs(v.abs) != nil {
				ws.dirShowDiffCheckbox()
			}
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
		case v.kind == "image" && v.bitmap != nil:
			// 可缩放图片（滚轮/捏合缩放、拖拽平移、双击重置）。非 Clip/滚动
			// 的列不许收缩（min-content=图片自然高），高图会把列底撑出
			// pane；Grow 才是「头部之下的剩余高度」契约（坑 14）
			ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Background(tk.Surface)).Children(func() {
				zoomImageView(v.bitmap, &v.imgZoom, &ws.dirs.fileZoomHandle, "图片预览")
			})
		case v.kind == "unsupported":
			ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(4)).Children(func() {
				ui.Text("不支持打开该文件").Style(s.FontSize(tk.FontLG), s.FontWeight(600))
				ui.Text("二进制内容，无法作为文本或图片预览").Style(s.TextColor(tk.Muted), s.FontSize(tk.FontSM))
			})
		case isMd && ws.mdPreview:
			markdownPreview(v.content, &ws.mdOpts, v.mdScroll)
		default:
			// 官方编辑器自身可聚焦（build.go 的 Box.Focusable），但 State
			// 没有 Focus()；用 Handle 绑住它，打开请求即可把键盘送进来
			editor.View(v.ed).Style(s.Width(s.Fill), s.Grow(1)).Ref(&ws.dirs.fileEdHandle)
		}
	})
	ws.consumeFileFocus()
}

func isMarkdownPath(path string) bool {
	return strings.HasSuffix(strings.ToLower(path), ".md") || strings.HasSuffix(strings.ToLower(path), ".markdown")
}

func dirOf(abs string) string {
	idx := strings.LastIndex(abs, "/")
	if idx <= 0 {
		return abs
	}
	return abs[:idx]
}

// openFile 打开一个工作区文件：「查看 diff」勾选且带改动时直接展示 diff，
// 否则只读查看原内容；文件属于某仓库时同步当前仓库。展开态/布局是全局偏好。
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
// ——重新打开会换全新的 fileView（loading 闪断、滚回顶部、Markdown 预览
// 被踢回源码），而这些状态属于已打开的会话；内容是否真的变化由 applyFile
// 判定，相同直接丢弃。路由（「查看 diff」）只属于打开请求，重读不重路由。
// fs 在发起时捕获（连接可能已切换）。
func (ws *workspace) reloadOpenFile() {
	if ws.dirs.file == nil {
		return
	}
	abs := ws.dirs.file.abs
	fs := ws.fs
	gen := ws.transportGen
	readPath := ws.fsPath(abs)
	loadAsyncView(ws, func() fileResult {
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
	if repo := ws.repoForAbs(abs); repo != "" {
		ws.switchActiveRepo(repo)
	}
	// 「查看 diff」是全局偏好：带改动且勾选时直接进 diff，否则只读查看
	if ws.diffPrefs().ShowDiff {
		if ch := ws.changeForAbs(abs); ch != nil {
			ws.openDiffFromDirAt(*ch, line)
			return
		}
	}
	ws.closeDiff() // 主区以最后点击的为准：打开文件即让位出 diff（否则会一直显示旧 diff）
	// 预览模式不记忆：每次打开文件都是源码，用户手动切预览（否则上一个
	// 文件的预览态会带到下一个文件）
	ws.mdPreview = false
	// 焦点随打开请求进内容区：落地后由 applyFile 经 consumeFileFocus 消费
	// 旧内容区元素即将被替换：清掉焦点句柄，避免 apply 抢在旧元素上消费
	ws.dirs.fileZoomHandle = ui.Element{}
	ws.dirs.fileEdHandle = ui.Element{}
	ws.dirs.file = &fileView{abs: abs, loading: true, line: line, focusPending: true, mdScroll: ui.NewScrollState()}
	bumpSig(&ws.dirs.rev)
	ws.bumpMain()
	fs := ws.fs
	gen := ws.transportGen
	readPath := ws.fsPath(abs)
	loadAsyncView(ws, func() fileResult {
		content, err := fs.ReadFile(readPath)
		return fileResult{content: content, err: err}
	}, func(r fileResult) {
		if ws.transportGen != gen {
			return // 读取属于旧连接（期间换根/重连落地）：结果作废
		}
		ws.applyFile(abs, r.content, r.err)
	})
}

// fileResult 是文件读取管线的加载结果。
type fileResult struct {
	content []byte
	err     error
}

// retargetOpened 把主区已打开的内容按「查看 diff」新开关切换：勾选时目录
// 列表打开的只读文件有改动就切到 diff；取消时目录入口打开的 diff 切回只读
// 查看。不属于开关管辖的内容（diff 列表入口的 diff、无改动文件）不动。
func (ws *workspace) retargetOpened() {
	switch {
	case ws.diffPrefs().ShowDiff:
		if ws.dirs.file != nil && ws.changeForAbs(ws.dirs.file.abs) != nil {
			ws.openFile(ws.dirs.file.abs)
		}
	case ws.diffv.open != nil && ws.diffv.fromDir:
		ws.openFile(ws.diffv.target())
	}
}

// applyFile 应用文件读取结果；期间已关闭/换文件时作废。
func (ws *workspace) applyFile(abs string, content []byte, err error) {
	if ws.dirs.file == nil || ws.dirs.file.abs != abs {
		return // 期间已关闭/换文件
	}
	// watch 重载时内容没变就不动状态：每次投递都会 bump 视图，
	// 重复应用相同内容会让界面持续闪烁
	head := content
	if len(head) > 8192 {
		head = head[:8192]
	}
	binary := isBinary(string(head))
	same := err == nil && !ws.dirs.file.loading && ws.dirs.file.kind != "" && ws.dirs.file.content == string(content)
	if same {
		// 内容没变（watch 重载）：仍按新请求跳到目标行
		ws.jumpToFileLine()
		return
	}
	firstLoad := ws.dirs.file.loading
	ws.dirs.file.loading = false
	if err != nil {
		ws.consumeFileFocus() // 请求作废：没有可聚焦的内容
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
	ws.dirs.file.content = string(content)
	// 内容变化即归位图片缩放：缩放属于旧内容，新内容从适配态重新看
	ws.dirs.file.imgZoom.reset()
	if binary {
		// 二进制：图片扩展名走预览，其余明确提示不支持。先归到不支持，
		// 解码成功才升级为 image——否则上一份内容解出的 kind 会被沿用
		ws.dirs.file.kind = "unsupported"
		ws.dirs.file.bitmap = nil
		if isImagePath(abs) {
			if bmp, derr := ui.DecodeBitmap(content); derr == nil {
				ws.dirs.file.kind = "image"
				ws.dirs.file.bitmap = bmp
			}
		}
		ws.consumeFileFocus()
		ws.bumpMain()
		return
	}
	if ws.dirs.file.mdScroll == nil {
		ws.dirs.file.mdScroll = ui.NewScrollState()
	}
	ws.dirs.file.kind = "text"
	ws.dirs.file.bitmap = nil
	// 官方编辑器只读查看：按文件名选语言做语法高亮，未知扩展名为纯文本
	st := &editor.State{
		Buffer:          editor.NewBuffer(string(content)),
		ReadOnly:        true,
		LineNumbers:     editor.LineNumbersOn,
		NoScrollPastEnd: true,
	}
	st.Buffer.SetLanguage(editor.LanguageFor(abs))
	ws.dirs.file.ed = st
	if isMarkdownPath(abs) {
		ws.mdOpts.LoadImage = markdown.FileImages(dirOf(abs))
	}
	// 文本同样把焦点送进内容区：edHandle 绑的是官方编辑器的可聚焦元素
	ws.consumeFileFocus()
	ws.jumpToFileLine()
	ws.bumpMain()
}

// consumeFileFocus 消费打开请求的聚焦标志：图片聚焦缩放控件，文本聚焦
// 编辑器元素（Handle 的绑定可在本次或下一帧建立，Focus 的 pending 语义
// 覆盖时序）。unsupported/读取失败也消费——没有可聚焦内容，请求就此作废，
// 免得很久之后 watch 重读恰好成功时突然抢焦点。watch 同内容重读不经过
// 这里，不抢用户的焦点。
func (ws *workspace) consumeFileFocus() {
	v := ws.dirs.file
	if v == nil || !v.focusPending {
		return
	}
	switch v.kind {
	case "":
		return // 还没读出来，等 applyFile 后再消费
	case "image":
		if !ws.dirs.fileZoomHandle.Valid() {
			return
		}
		ws.dirs.fileZoomHandle.Focus()
	case "text":
		if !ws.dirs.fileEdHandle.Valid() {
			return
		}
		ws.dirs.fileEdHandle.Focus()
	}
	v.focusPending = false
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

// imageExtensions 支持预览的图片扩展名（ui.DecodeBitmap 支持的格式）。
var imageExtensions = map[string]bool{
	"png": true, "jpg": true, "jpeg": true, "gif": true, "webp": true, "bmp": true,
}

// isImagePath 按扩展名判断是否可作图片预览。
func isImagePath(path string) bool {
	dot := strings.LastIndex(path, ".")
	if dot == -1 {
		return false
	}
	return imageExtensions[strings.ToLower(path[dot+1:])]
}
