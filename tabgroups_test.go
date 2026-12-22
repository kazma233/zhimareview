package main

import (
	"os"
	"strings"
	"testing"

	"zhimareview/internal/store"
)

// 自动配色规则的路径规整、glob 匹配与优先级；颜色解析的覆盖顺序。
// 规则是纯字符串语义，测试不依赖真实目录存在。

func TestNormalizeTabGroupPattern(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("home: %v", err)
	}
	cases := []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{"trim and clean", " /Users/me//work/ ", "/Users/me/work", false},
		{"windows separators", `D:\repos\a\`, "D:/repos/a", false},
		{"drive root", "D:/", "D:/", false},
		// Windows home 带反斜杠，期望须按契约归一成 /，不能直接拼接 home
		{"home", "~/work", strings.ReplaceAll(home, `\`, "/") + "/work", false},
		{"deep glob", "/Users/**/client", "/Users/**/client", false},
		{"relative", "work/repo", "", true},
		{"empty", " ", "", true},
		{"bad class", "/Users/[ab", "", true},
		{"embedded double star", "/Users/a**b", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := normalizeTabGroupPattern(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("normalize(%q) = %q, want error", tc.in, got)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("normalize(%q) = %q, %v; want %q", tc.in, got, err, tc.want)
			}
		})
	}
}

// 预填真实路径时把 glob 元字符按字面转义，目录名里的 * ? [ 不会改变语义。
// 远程 tab 预填规则路径：剥掉 ssh:// 连接规格，只留远程纯路径（规则
// 匹配口径同 ws.pureRoot）。
func TestOpenTabGroupsDialogStripsRemoteSpec(t *testing.T) {
	a := newApplication("")
	a.openTabGroupsDialog("ssh://u@h:2222/srv/proj")
	if a.tabGroups.path != "/srv/proj" {
		t.Fatalf("prefill = %q, want /srv/proj without ssh spec", a.tabGroups.path)
	}
}

func TestTabGroupPatternLiteral(t *testing.T) {
	cases := map[string]string{
		"/Users/me/work": "/Users/me/work",
		"/tmp/proj[1]":   "/tmp/proj[[]1]",
		"/tmp/a*b?c":     "/tmp/a[*]b[?]c",
	}
	for in, want := range cases {
		if got := tabGroupPatternLiteral(in); got != want {
			t.Fatalf("literal(%q) = %q, want %q", in, got, want)
		}
	}
}

// 规则匹配整条根路径，不自动上溯祖先；** 匹配 0 段，所以 /** 包含自身。
func TestTabGroupMatches(t *testing.T) {
	cases := []struct {
		name    string
		pattern string
		root    string
		want    bool
	}{
		{"literal self", "/Users/me/work", "/Users/me/work", true},
		{"literal child no match", "/Users/me/work", "/Users/me/work/projA", false},
		{"segment boundary", "/Users/me/work", "/Users/me/workspace", false},
		{"star one level", "/Users/*/client", "/Users/me/client", true},
		{"star not deep", "/Users/*/client", "/Users/me/repo/client", false},
		{"star no descendant", "/Users/*/client", "/Users/me/client/sub", false},
		{"double star self", "/Users/me/**", "/Users/me", true},
		{"double star child", "/Users/me/**", "/Users/me/work/proj", true},
		{"double star zero", "/Users/**/client", "/Users/client", true},
		{"double star deep", "/Users/**/client", "/Users/a/b/client", true},
		{"double star suffix", "/Users/**/client", "/Users/a/b/clientX", false},
		{"question", "/Users/??", "/Users/ab", true},
		{"class hit", "/Users/[ab]", "/Users/a", true},
		{"class miss", "/Users/[ab]", "/Users/c", false},
		{"segment star hit", "/Users/proj-*", "/Users/proj-a", true},
		{"segment star no descendant", "/Users/proj-*", "/Users/proj-a/sub", false},
		{"drive child", "D:/repos/*", "D:/repos/a", true},
		{"drive deep", "D:/repos/**", "D:/repos/a/b", true},
		{"drive root catch all", "D:/**", "D:/repos/a", true},
		{"root catch all", "/**", "/Users/me", true},
		{"root only", "/", "/", true},
		{"root not all", "/", "/Users/me", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pattern, err := normalizeTabGroupPattern(tc.pattern)
			if err != nil {
				t.Fatalf("normalize pattern: %v", err)
			}
			if got := matchTabGlob(pattern, cleanTabPath(tc.root)); got != tc.want {
				t.Fatalf("match(%q, %q) = %v, want %v", tc.pattern, tc.root, got, tc.want)
			}
		})
	}
}

// 字面段更多者更具体；同段数 ** 更少者更具体；再比字面字符。
func TestMatchTabGroupPrecedence(t *testing.T) {
	rules := []store.TabGroup{
		{Path: "/Users/**", Color: tabColorRed},
		{Path: "/Users/me/**", Color: tabColorGreen},
		{Path: "/Users/me/work/*", Color: tabColorBlue},
	}
	if got := matchTabGroup(rules, "/Users/me/work/proj"); got != tabColorBlue {
		t.Fatalf("match = %q, want blue (/Users/me/work/*)", got)
	}
	if got := matchTabGroup(rules[:2], "/Users/me/work/proj"); got != tabColorGreen {
		t.Fatalf("match = %q, want green (/Users/me/**)", got)
	}
}

// 精确路径在自己根上压过 /**（后者 ** 更多）；/** 仍覆盖子孙。
func TestMatchTabGroupExactBeatsSubtree(t *testing.T) {
	rules := []store.TabGroup{
		{Path: "/Users/me/**", Color: tabColorGreen},
		{Path: "/Users/me", Color: tabColorRed},
	}
	if got := matchTabGroup(rules, "/Users/me"); got != tabColorRed {
		t.Fatalf("exact match = %q, want red", got)
	}
	if got := matchTabGroup(rules, "/Users/me/work"); got != tabColorGreen {
		t.Fatalf("subtree match = %q, want green", got)
	}
}

func TestSanitizeTabGroups(t *testing.T) {
	out := sanitizeTabGroups([]store.TabGroup{
		{Path: "relative", Color: tabColorRed},
		{Path: "/Users/me/work/", Color: tabColorBlue},
		{Path: "/Users/me/work", Color: tabColorGreen}, // 同路径保留第一条
		{Path: "/Users/me/oss", Color: "neon"},
		{Path: "/Users/[ab", Color: tabColorRed},
	})
	if len(out) != 1 || out[0].Path != "/Users/me/work" || out[0].Color != tabColorBlue {
		t.Fatalf("sanitize = %+v, want only /Users/me/work blue", out)
	}
}

// 目录名本身带 glob 元字符时，从 tab 预填的规则仍能命中该 tab。
func TestTabGroupPrefillEscapesLiteralPath(t *testing.T) {
	a := restoreApplication(testSession(0, "/tmp/proj[1]"))
	a.openTabGroupsDialog("/tmp/proj[1]")
	if a.tabGroups.path != "/tmp/proj[[]1]" {
		t.Fatalf("prefill = %q, want escaped literal", a.tabGroups.path)
	}
	if !a.addTabGroupRule(a.tabGroups.path, tabColorBlue) {
		t.Fatalf("add rule: %s", a.tabGroups.err)
	}
	if got := a.tabs[0].effectiveTabColor(); got != tabColorBlue {
		t.Fatalf("tab color = %q, want blue", got)
	}
}

func TestEffectiveTabColorPrecedence(t *testing.T) {
	a := restoreApplication(testSession(0, "/Users/me/work/proj"))
	a.cfg.TabGroups = []store.TabGroup{{Path: "/Users/me/**", Color: tabColorGreen}}
	ws := a.tabs[0]

	if got := ws.effectiveTabColor(); got != tabColorGreen {
		t.Fatalf("auto color = %q, want green rule", got)
	}
	ws.tabMeta.color = tabColorRed
	if got := ws.effectiveTabColor(); got != tabColorRed {
		t.Fatalf("manual color = %q, want red", got)
	}
	ws.tabMeta.color = tabColorNone
	if got := ws.effectiveTabColor(); got != tabColorNone {
		t.Fatalf("none color = %q, want explicit none", got)
	}
	ws.tabMeta.color = ""
	ws.mode, ws.root = "pick", ""
	if got := ws.effectiveTabColor(); got != "" {
		t.Fatalf("pick color = %q, want empty", got)
	}
}

// config 里的规则在应用构造时清洗：手改配置的非法路径/颜色不进入运行时。
func TestNewApplicationSanitizesTabGroups(t *testing.T) {
	dir := t.TempDir()
	err := store.SaveConfig(dir, store.Config{TabGroups: []store.TabGroup{
		{Path: "/Users/me/work/", Color: tabColorRed},
		{Path: "/Users/me/work", Color: tabColorBlue},
		{Path: "relative", Color: tabColorGreen},
		{Path: "/Users/me/oss", Color: "neon"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	a := newApplication(dir)
	got := a.cfg.TabGroups
	if len(got) != 1 || got[0].Path != "/Users/me/work" || got[0].Color != tabColorRed {
		t.Fatalf("tab groups = %+v, want only normalized first rule", got)
	}
}

// 规则的增删改都立即写 config.json，重启后由 newApplication 读回。
func TestTabGroupRulesPersistToConfig(t *testing.T) {
	dir := t.TempDir()
	a := newApplication(dir)
	if !a.addTabGroupRule("/Users/me/work", tabColorBlue) {
		t.Fatalf("add rule: %s", a.tabGroups.err)
	}
	cfg := store.LoadConfig(dir)
	if len(cfg.TabGroups) != 1 || cfg.TabGroups[0].Path != "/Users/me/work" || cfg.TabGroups[0].Color != tabColorBlue {
		t.Fatalf("persisted rules = %+v, want one blue rule", cfg.TabGroups)
	}
	a.setTabGroupColor(0, tabColorGreen)
	if cfg := store.LoadConfig(dir); len(cfg.TabGroups) != 1 || cfg.TabGroups[0].Color != tabColorGreen {
		t.Fatalf("persisted recolor = %+v, want green", cfg.TabGroups)
	}
	a.removeTabGroupRule(0)
	if cfg := store.LoadConfig(dir); len(cfg.TabGroups) != 0 {
		t.Fatalf("persisted rules = %+v, want empty after delete", cfg.TabGroups)
	}
}

// 添加同一路径是改色而非重复项；非法输入只在模态内报错，不改配置。
func TestTabGroupRuleCRUD(t *testing.T) {
	a := &application{}
	a.tabGroups.color = tabColorBlue
	if a.addTabGroupRule("relative", tabColorBlue) {
		t.Fatal("relative path accepted")
	}
	if a.tabGroups.err == "" {
		t.Fatal("missing validation error")
	}
	if a.addTabGroupRule("/Users/me/work", "neon") {
		t.Fatal("unknown color accepted")
	}
	if len(a.cfg.TabGroups) != 0 {
		t.Fatalf("rules = %+v, want empty", a.cfg.TabGroups)
	}
	if !a.addTabGroupRule("/Users/me/work/", tabColorBlue) {
		t.Fatalf("valid add failed: %s", a.tabGroups.err)
	}
	if !a.addTabGroupRule("/Users/me/work", tabColorGreen) {
		t.Fatalf("update failed: %s", a.tabGroups.err)
	}
	if len(a.cfg.TabGroups) != 1 || a.cfg.TabGroups[0].Color != tabColorGreen {
		t.Fatalf("rules = %+v, want one updated rule", a.cfg.TabGroups)
	}
	a.removeTabGroupRule(0)
	if len(a.cfg.TabGroups) != 0 {
		t.Fatalf("rules = %+v, want empty after delete", a.cfg.TabGroups)
	}
}
