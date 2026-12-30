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
	// LG 行标签与正文标题 / XL 入口大标题。数值令牌均为响应式函数：直接传给
	// s.FontSize 等 Style 接口（s.Padding 多边值须包成 func() s.Edges），
	// 主题 FontSize（含经 WithPreferences 叠加的 TextScale）/Spacing/Radius/滚动条设置变化时原地更新。
	FontXS func() float32
	FontSM func() float32
	FontMD func() float32
	FontLG func() float32
	FontXL func() float32

	// 行度量：列表行高、行圆角、徽标圆角、每层缩进步长、状态字母列宽
	RowH        func() float32
	RowRadius   func() float32
	BadgeRadius func() float32
	Indent      func() float32
	LetterW     func() float32
	// ScrollbarGutter 是框架覆盖式滚动条轨道宽（默认 thumb 6 + 6 = 12）。
	// MyGo 的 ScrollView / List 滚动条画在容器框边缘、不占布局；框架自己的
	// Table.barRoom / editor.trackWidth 都按轨道宽在内容末尾预留。应用统一把
	// 它作为滚动内容区的对称水平内边距：左右同宽，右侧同一段即滚动条槽，
	// 避免只在右侧让位造成视觉不对称。响应式函数，理由同字号阶梯。
	ScrollbarGutter func() float32
	// PopupShadow 是自绘弹出面板的提层阴影（与框架菜单同值），集中在此避免
	// 视图里散落硬编码 rgba。
	PopupShadow s.BoxShadow
	// theme 供 Space 等派生函数读取当前窗口主题（捕获自 appTokens 时的上下文）。
	theme func() *ui.Theme
}

// Space 是应用层间距刻度的响应式函数：n 个当前主题的间距单位（Theme.Space
// 已处理 Spacing<=0 的默认 4 DIP）。可整参传给 s.Gap 等单值 Style，或
// tk.Space(n)() 在 func() s.Edges 闭包里取值。
func (tk tokens) Space(n float32) func() float32 {
	return func() float32 { return tk.theme().Space(n) }
}

// appTokens 每次视图构建取一次令牌表；颜色走 s.Palette（框架样式引擎按当前
// 主题解析），数值返回闭包供 Style 绑定按需追踪 c.Theme()（含主题经
// WithPreferences 叠加的 TextScale），不在视图构建期固化数值。
func appTokens() tokens {
	// 数值闭包由 Style 的 BindEval 在追踪态调用，读 c.Theme() 会订阅 themeSig；
	// 非 Style 场景（如搜索行量宽）需在绑定内调用或显式调用数值。
	c := ui.Current()
	theme := func() *ui.Theme { return c.Theme() }
	base := func() float32 { return theme().Rem(1) }
	scale := func() float32 { return base() / 13 }
	radius := func() float32 {
		r := theme().Radius
		if r <= 0 {
			return 6
		}
		return r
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
		FontXS:       func() float32 { return base() * 10 / 13 },
		FontSM:       func() float32 { return base() * 11 / 13 },
		FontMD:       func() float32 { return base() * 12 / 13 },
		FontLG:       base,
		FontXL:       func() float32 { return base() * 24 / 13 },
		RowH:         func() float32 { return 24 * scale() },
		RowRadius:    radius,
		BadgeRadius:  func() float32 { return 4 * scale() },
		// 目录树原为 14、改动树为 12，两个值没有语义差异，收敛为一档
		Indent:          func() float32 { return 12 * scale() },
		LetterW:         func() float32 { return 14 * scale() },
		ScrollbarGutter: func() float32 { return ui.ScrollbarStyle{}.Resolve(theme()).TrackWidth },
		PopupShadow:     s.BoxShadow{Y: 6, Blur: 20, Color: s.RGBA(0, 0, 0, 0.16)},
		theme:           theme,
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
