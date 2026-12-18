package main

import (
	"errors"
	"fmt"
	"os"
	"path"
	"runtime"
	"strings"

	"zhimareview/internal/store"
)

// 自动配色规则（tabGroups）：按标签页根路径匹配，只决定 tab 底部色条。
// 规则是应用级配置，跨 tab 共享；手动颜色仍归 session（见 tabMeta.color）。

// normalizeTabGroupPattern 把用户输入规整成可持久化的绝对路径 glob：
// ~ 展开、分隔符统一为 /、Clean，并校验通配符。规则与根路径都按 / 比较，
// 避免同一路径出现两种拼写。
func normalizeTabGroupPattern(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", errors.New("请输入路径")
	}
	// 反斜杠一律按分隔符处理：Windows 粘贴的路径可直接用，代价是不支持
	// path.Match 的转义语法（普通路径里用不到）。
	p = strings.ReplaceAll(p, `\`, "/")
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", errors.New("无法展开 ~")
		}
		if p == "~" {
			p = home
		} else {
			p = home + p[1:]
		}
	}
	p = cleanTabPath(p)
	if !isAbsTabPath(p) {
		return "", errors.New("请输入绝对路径（可用 ~/ 开头）")
	}
	for _, seg := range tabPathSegments(p) {
		if seg == "**" {
			continue
		}
		if strings.Contains(seg, "**") {
			return "", errors.New("** 只能作为完整路径段")
		}
		if _, err := path.Match(seg, ""); err != nil {
			return "", fmt.Errorf("通配符无效：%s", seg)
		}
	}
	return p, nil
}

// tabGroupPatternLiteral 把真实路径转成只匹配自身的 glob：路径里的 * ? [
// 在 glob 里有含义，预填当前 tab 根路径时按字面转义，否则合法目录名
// （如 proj[1]）会被当字符类而匹配不到自己。] 在字符类外是字面量。
func tabGroupPatternLiteral(p string) string {
	var b strings.Builder
	b.Grow(len(p))
	for _, r := range p {
		switch r {
		case '*', '?', '[':
			b.WriteByte('[')
			b.WriteRune(r)
			b.WriteByte(']')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// cleanTabPath 统一 / 分隔并去掉冗余段。path.Clean 会把 Windows 盘根
// "D:/" 变成 "D:"，这里补回斜杠，保证祖先路径能停在盘根；反斜杠也在
// 这里处理 ~ 展开后的 Windows home（userHomeDir 返回反斜杠）。
func cleanTabPath(p string) string {
	p = strings.ReplaceAll(p, `\`, "/")
	p = path.Clean(p)
	if isDriveLetterRoot(p) {
		p += "/"
	}
	return p
}

// isAbsTabPath 接受 Unix 绝对路径与 Windows 盘符路径；path 包本身只认
// 前导 /，而测试与 Windows 根路径都用 D:/ 形式。
func isAbsTabPath(p string) bool {
	if strings.HasPrefix(p, "/") {
		return true
	}
	return len(p) >= 3 && isASCIIAlpha(p[0]) && p[1] == ':' && p[2] == '/'
}

func isDriveLetterRoot(p string) bool {
	return len(p) == 2 && isASCIIAlpha(p[0]) && p[1] == ':'
}

func isASCIIAlpha(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// tabPathSegments 按 / 切段并丢掉空段：根 / 与盘根 D:/ 都是零段。
func tabPathSegments(p string) []string {
	parts := strings.Split(p, "/")
	segs := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" {
			segs = append(segs, part)
		}
	}
	return segs
}

// matchTabGlob 是分段 glob：每个非 ** 段交给 path.Match（支持 * ? [a-z]），
// ** 作为整段匹配 0 到多段。匹配整条 name，不自动上溯祖先；额外引第三方
// glob 库不划算，语义也只需要这些。
func matchTabGlob(pattern, name string) bool {
	if runtime.GOOS == "windows" {
		pattern, name = strings.ToLower(pattern), strings.ToLower(name)
	}
	pat := tabPathSegments(pattern)
	segs := tabPathSegments(name)
	// dp[j] = pattern 已处理的前缀是否匹配 name 的前 j 段
	dp := make([]bool, len(segs)+1)
	dp[0] = true
	for i := 1; i <= len(pat); i++ {
		next := make([]bool, len(segs)+1)
		if pat[i-1] == "**" {
			// ** 吃掉 0..j 段：前缀和
			reachable := false
			for j := 0; j <= len(segs); j++ {
				reachable = reachable || dp[j]
				next[j] = reachable
			}
		} else {
			for j := 1; j <= len(segs); j++ {
				if dp[j-1] {
					ok, _ := path.Match(pat[i-1], segs[j-1])
					next[j] = ok
				}
			}
		}
		dp = next
	}
	return dp[len(segs)]
}

// tabGroupLiteralCount 是规则的具体度之一：字面字符越多越具体。
func tabGroupLiteralCount(pattern string) int {
	n := 0
	for _, r := range pattern {
		switch r {
		case '*', '?', '[', ']':
		default:
			n++
		}
	}
	return n
}

// tabGroupScore 是规则的具体度：字面路径段越多越窄，** 越少越窄，
// 再比字面字符数。不参与持久化，只用于多条规则同时命中时的稳定选择。
type tabGroupScore struct {
	literalSegments int
	doubleStars     int
	literalChars    int
}

func tabGroupScoreFor(pattern string) tabGroupScore {
	score := tabGroupScore{literalChars: tabGroupLiteralCount(pattern)}
	for _, seg := range tabPathSegments(pattern) {
		switch {
		case seg == "**":
			score.doubleStars++
		case strings.ContainsAny(seg, "*?["):
			// 普通通配段不算字面段
		default:
			score.literalSegments++
		}
	}
	return score
}

// moreSpecific 判断 s 是否比 other 更具体；严格大于让同分时先添加的规则
// 保持优势（调用方按规则顺序遍历）。
func (s tabGroupScore) moreSpecific(other tabGroupScore) bool {
	if s.literalSegments != other.literalSegments {
		return s.literalSegments > other.literalSegments
	}
	if s.doubleStars != other.doubleStars {
		return s.doubleStars < other.doubleStars
	}
	return s.literalChars > other.literalChars
}

// matchTabGroup 返回 root 命中的规则颜色键。规则匹配整条根路径，不再
// 自动上溯祖先：/Users/me 只命中自身，/Users/me/** 才覆盖子目录（** 匹配
// 0 段，因此也包含自身）。优先级：字面段更多 > ** 更少 > 字面字符更多 >
// 添加顺序——精确路径因此压过它的 /** 版本，* 也压过 /**。
func matchTabGroup(rules []store.TabGroup, root string) string {
	if root == "" {
		return ""
	}
	root = cleanTabPath(root)
	var bestScore tabGroupScore
	hasBest := false
	best := ""
	for _, rule := range rules {
		if !tabColorValid(rule.Color) || !matchTabGlob(rule.Path, root) {
			continue
		}
		score := tabGroupScoreFor(rule.Path)
		if !hasBest || score.moreSpecific(bestScore) {
			bestScore, best, hasBest = score, rule.Color, true
		}
	}
	return best
}

// sanitizeTabGroups 清洗加载/手改配置：丢掉非法路径与颜色，同一路径保留
// 第一条（与「同分先添加优先」一致）。
func sanitizeTabGroups(rules []store.TabGroup) []store.TabGroup {
	var out []store.TabGroup
	seen := make(map[string]bool, len(rules))
	for _, rule := range rules {
		pattern, err := normalizeTabGroupPattern(rule.Path)
		if err != nil || !tabColorValid(rule.Color) || seen[pattern] {
			continue
		}
		seen[pattern] = true
		out = append(out, store.TabGroup{Path: pattern, Color: rule.Color})
	}
	return out
}

// tabColorFor 把规则解析放在配置归属方：workspace 只问自己的根路径是什么
// 色，不直接穿透 application.cfg。
func (a *application) tabColorFor(root string) string {
	if a == nil || root == "" {
		return ""
	}
	return matchTabGroup(a.cfg.TabGroups, root)
}

// autoTabColor 是忽略手动覆盖后的规则命中结果；pick 态没有根路径不参与。
func (ws *workspace) autoTabColor() string {
	if ws.mode != "work" || ws.root == "" || ws.app == nil {
		return ""
	}
	return ws.app.tabColorFor(ws.pureRoot())
}

// effectiveTabColor 决定 tab 展示色：手动色（含 none=不上色）优先，空键
// 才回落到路径规则。
func (ws *workspace) effectiveTabColor() string {
	if ws.tabMeta.color != "" {
		return ws.tabMeta.color
	}
	return ws.autoTabColor()
}
