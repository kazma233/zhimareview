package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	// tokens 是应用的设计令牌：色调三层（主色 / 状态色 / 中性色）+ 字号阶梯 + 行度量。
	// 视图只引用令牌、不直接取 MyGo 主题字段，调整观感或换肤只动这个文件。
	//
	// 每次视图构建经 appTokens 从 MyGo 主题派生：颜色用 style.Palette 令牌跟随系统深浅色。
	// MyGo 的 Theme 本身就是官方 token 源（见 go doc ui.Theme），本结构只做应用层
	// 命名与收敛，不复制框架的取值规则（hover/pressed 等仍由框架按 Accent 派生）。
)

type tokens struct {
	// 主色：强调、选中、主按钮（历史页短哈希也用它）。
	// 现沿用框架默认 Accent，观感不变；要换成应用专属色，在 view 根部加
	// c.SetTheme(c.Theme().WithAccent(主色)) 一行即可全局生效（含原生控件）。
	Accent s.Color
	// AccentText 是主色底上的文本色（下拉高亮项、选中徽标）。
	AccentText s.Color
	// AccentHover 是主色的深/亮调（列表选中行里的强调色文字用，保证在
	// 选中 tint 上仍达到 4.5:1）。
	AccentHover s.Color

	// 次要色：文件/目录状态色（M 明黄 / D 红 / R·C 天蓝 / A·U 绿），沿用
	// 各 IDE 习惯的固定中调，深浅主题下保持同一识别色。
	StatusMod s.Color
	StatusDel s.Color
	StatusRen s.Color
	StatusAdd s.Color

	// 次次要色与中性色（透传 MyGo 语义字段）
	Background   s.Color
	Surface      s.Color
	SurfaceHover s.Color
	Text         s.Color
	Muted        s.Color // MyGo 的 TextMuted：次级文本、占位符
	Border       s.Color
	Danger       s.Color
	Selection    s.Color

	// 字号阶梯：XS 徽标与元信息 / SM 次级文本与行内控件 / MD mono 路径与条目主文本 /
	// LG 行标签与正文标题 / XL 入口大标题
	FontXS float32
	FontSM float32
	FontMD float32
	FontLG float32
	FontXL float32

	// 行度量与间距：列表行高、行圆角、徽标圆角、每层缩进步长、状态字母列宽、
	// 间距单位（Space(n) 按它缩放）
	RowH        float32
	RowRadius   float32
	BadgeRadius float32
	Indent      float32
	LetterW     float32
	SpaceUnit   float32
	// ScrollbarGutter 是框架覆盖式滚动条轨道宽（默认 thumb 6 + 6 = 12）。
	// MyGo 的 ScrollView / List 滚动条画在容器框边缘、不占布局；框架自己的
	// Table.barRoom / editor.trackWidth 都按轨道宽在内容末尾预留。应用统一把
	// 它作为滚动内容区的对称水平内边距：左右同宽，右侧同一段即滚动条槽，
	// 避免只在右侧让位造成视觉不对称。
	ScrollbarGutter float32
	// PopupShadow 是自绘弹出面板的提层阴影（与框架菜单同值），集中在此避免
	// 视图里散落硬编码 rgba。
	PopupShadow s.BoxShadow
}

// Space 是应用层间距刻度：n 个主题间距单位（appTokens 归一为至少 4 DIP）。
func (tk tokens) Space(n float32) float32 {
	return n * tk.SpaceUnit
}

// appTokens 每次视图构建派生一次令牌；视图开头 tk := appTokens()。
func appTokens() tokens {
	c := ui.Current()
	// 主题是应用启动时的静态值，不随绑定重算；Untrack 避免开发期把它报成
	// 「在绑定外读取窗口值」。
	t := ui.Untrack(c.Theme)
	space := t.Spacing
	if space <= 0 {
		space = 4
	}
	// 字号与行度量随主题 FontSize（含桌面 TextScale）等比派生：以 13 为设计
	// 基准，macOS 默认主题下与既有 10/11/12/13/24 完全一致；放大文本时固定行高
	// 与图标列宽同步放大，避免文字被裁切。
	base := t.Rem(1)
	scale := base / 13
	radius := t.Radius
	if radius <= 0 {
		radius = 6
	}
	return tokens{
		Accent:       s.Palette.Accent,
		AccentText:   s.Palette.AccentText,
		AccentHover:  s.Palette.AccentHover,
		StatusMod:    s.Hex("#f59e0b"),
		StatusDel:    s.Hex("#ef4444"),
		StatusRen:    s.Hex("#0ea5e9"),
		StatusAdd:    s.Hex("#10b981"),
		Background:   s.Palette.Background,
		Surface:      s.Palette.Surface,
		SurfaceHover: s.Palette.SurfaceHover,
		Text:         s.Palette.Text,
		Muted:        s.Palette.TextMuted,
		Border:       s.Palette.Border,
		Danger:       s.Palette.Danger,
		Selection:    s.Palette.Selection,
		FontXS:       base * 10 / 13,
		FontSM:       base * 11 / 13,
		FontMD:       base * 12 / 13,
		FontLG:       base,
		FontXL:       base * 24 / 13,
		RowH:         24 * scale,
		RowRadius:    radius,
		BadgeRadius:  4 * scale,
		// 目录树原为 14、改动树为 12，两个值没有语义差异，收敛为一档
		Indent:          12 * scale,
		LetterW:         14 * scale,
		SpaceUnit:       space,
		ScrollbarGutter: ui.ScrollbarStyle{}.Resolve(t).TrackWidth,
		PopupShadow:     s.BoxShadow{Y: 6, Blur: 20, Color: s.RGBA(0, 0, 0, 0.16)},
	}
}

// tab 色条的预设键：会话里存键而不是 hex，渲染时经 tokens.tabColor 取色，
// 深浅主题切换不需要迁移数据；固定中调与状态色同源，两套主题下都可读。
const (
	tabColorRed    = "red"
	tabColorOrange = "orange"
	tabColorGreen  = "green"
	tabColorBlue   = "blue"
	tabColorPurple = "purple"
	tabColorPink   = "pink"
	tabColorGray   = "gray"
	// tabColorNone 是显式不上色：覆盖自动配色规则，区别于空键「自动」。
	tabColorNone = "none"
)

// 紫/粉没有语义调色板令牌，用 LightDark 成对自适应色；作为包变量只定义
// 一次（docs styling.md 的自适应颜色对口径，框架最多追踪 224 对）。
var (
	tabColorPurpleColor = s.LightDark(s.Hex("#7e22ce"), s.Hex("#c084fc"))
	tabColorPinkColor   = s.LightDark(s.Hex("#be185d"), s.Hex("#f472b6"))
)

// tabColorValid 判断 key 是否是规则可用的包预设色；none/空键不是规则颜色。
func tabColorValid(key string) bool {
	switch key {
	case tabColorRed, tabColorOrange, tabColorGreen, tabColorBlue,
		tabColorPurple, tabColorPink, tabColorGray:
		return true
	default:
		return false
	}
}

// tabColor 把持久化的颜色键映射为令牌色；空键（自动）、none（显式不上色）
// 与未知键返回 false（不画色条），旧会话里的无效值因此自然退化为默认外观。
func (tk tokens) tabColor(key string) (s.Color, bool) {
	switch key {
	case tabColorRed:
		return tk.StatusDel, true
	case tabColorOrange:
		return tk.StatusMod, true
	case tabColorGreen:
		return tk.StatusAdd, true
	case tabColorBlue:
		return tk.StatusRen, true
	case tabColorPurple:
		return tabColorPurpleColor, true
	case tabColorPink:
		return tabColorPinkColor, true
	case tabColorGray:
		return tk.Muted, true
	default:
		return s.Color{}, false
	}
}

// rankColor 把状态等级映射为令牌色；无状态与其他（rankNone/rankOther）
// 用弱化文本色。颜色归主题层：等级常量由 sidebar.go 单点定义（U 与 A
// 同为 2，共享绿色）。
func (tk tokens) rankColor(rank int) s.Color {
	switch rank {
	case rankMod:
		return tk.StatusMod
	case rankDel:
		return tk.StatusDel
	case rankRename: // rankCopy 与之同值（3），同色
		return tk.StatusRen
	case rankAdd:
		return tk.StatusAdd
	default:
		return tk.Muted
	}
}

// monoFont 是路径等无编辑器场景的等宽字体语义锚点。
// MyGo 对等宽字体缺中文字形时有系统回退（已真机验证），无需手动列字体族。
func monoFont() string {
	return "monospace"
}
