package main

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 数值令牌（字号派生的行高/缩进、Spacing 派生的间距、ScrollbarGutter）必须
// 随主题 SetTheme 与系统 Preferences.TextScale 原地更新，不重挂节点。
func TestTokensFollowThemeAndTextScaleInPlace(t *testing.T) {
	th := *ui.LightTheme()
	th.FontSize = 13
	th.Spacing = 4
	th.Radius = 6
	th.ScrollbarWidth = 6

	tt := newTester(t, func() {
		c := ui.Current()
		c.SetTheme(&th)
		tk := appTokens()
		ui.Column().Style(s.Gap(4)).Children(func() {
			ui.Box().Label("row-metric").Style(s.Height(tk.RowH), s.Width(tk.LetterW))
			ui.Box().Label("gutter-metric").Style(s.Height(10), s.AlignSelf(s.Start), s.Padding(func() s.Edges { return s.Pad(0, tk.ScrollbarGutter()) }))
			ui.Box().Label("space-metric").Style(s.Height(10), s.AlignSelf(s.Start), s.Gap(tk.Space(2)), s.Padding(func() s.Edges { return s.Pad(tk.Space(2)()) }))
			ui.Button("改主题").OnClick(func() {
				next := *ui.LightTheme()
				next.FontSize = 20
				next.Spacing = 6
				next.ScrollbarWidth = 10
				ui.Current().SetTheme(&next)
			})
			ui.Button("放大文本").OnClick(func() {
				next := *ui.LightTheme()
				next.FontSize = 20
				next.Spacing = 6
				next.ScrollbarWidth = 10
				ui.Current().SetTheme(next.WithPreferences(ui.Preferences{TextScale: 2}))
			})
		})
	}, 600, 300)
	tt.Frame()

	row0, ok := tt.Find("row-metric")
	if !ok {
		t.Fatal("row-metric missing")
	}
	gut0, _ := tt.Find("gutter-metric")
	sp0, _ := tt.Find("space-metric")
	if row0.H != 24 || row0.W != 14 {
		t.Fatalf("initial row metric = %v, want 24x14", row0)
	}
	if gut0.W != 24 { // 左右各 ScrollbarGutter(12)
		t.Fatalf("initial gutter width = %.1f, want 24", gut0.W)
	}
	if sp0.W != 16 { // 左右各 Space(2)=8
		t.Fatalf("initial space padding width = %.1f, want 16", sp0.W)
	}

	made0 := tt.Stats().Made
	if err := tt.Click("改主题"); err != nil {
		t.Fatalf("click change theme: %v", err)
	}
	tt.Frame()
	row1, _ := tt.Find("row-metric")
	gut1, _ := tt.Find("gutter-metric")
	sp1, _ := tt.Find("space-metric")
	// FontSize 20：scale = 20/13，RowH = 24*20/13，LetterW = 14*20/13；
	// ScrollbarGutter = 10+6 = 16 → gutter 盒宽 32；Space(2)=12 → 左右共 24。
	if wantH, wantW := float32(24*20/13.0), float32(14*20/13.0); row1.H != wantH || row1.W != wantW {
		t.Errorf("row metric after theme change = %v, want %vx%v", row1, wantH, wantW)
	}
	if gut1.W != 32 {
		t.Errorf("gutter width after theme change = %.1f, want 32", gut1.W)
	}
	if sp1.W != 24 {
		t.Errorf("space width after theme change = %.1f, want 24", sp1.W)
	}
	if got := tt.Stats().Made - made0; got != 0 {
		t.Errorf("theme token change remade %d nodes, want 0", got)
	}

	// TextScale（经 Theme.WithPreferences 应用到主题 FontSize）：行高度量原地翻倍。
	if err := tt.Click("放大文本"); err != nil {
		t.Fatalf("click scale text: %v", err)
	}
	tt.Frame()
	row2, _ := tt.Find("row-metric")
	if row2.H != row1.H*2 {
		t.Errorf("row height with TextScale 2 = %.2f, want %.2f", row2.H, row1.H*2)
	}
	if got := tt.Stats().Made - made0; got != 0 {
		t.Errorf("TextScale change remade %d nodes, want 0", got)
	}
}
