package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// tabColorMenuIcon 生成 tab 颜色菜单项左侧的彩色圆点图标（与设置规则里的
// 色点同色）：按当前主题解析令牌色，做成非模板 PNG 菜单图标（系统菜单与
// 窗口内绘制的菜单都按原色显示）；同色图标只生成一次。
func tabColorMenuIcon(tk tokens, key string) *mygo.MenuIcon {
	if c := currentUI(); c != nil {
		col, ok := tk.tabColor(key)
		if !ok {
			return nil
		}
		resolved := ui.Untrack(c.Theme).Resolve(col)
		return dotMenuIcon(resolved.R, resolved.G, resolved.B)
	}
	return nil
}

var (
	dotIconMu    sync.Mutex
	dotIconCache = map[[3]uint8]*mygo.MenuIcon{}
	dotIconBad   = map[[3]uint8]bool{}
)

// dotMenuIcon 返回纯色圆点菜单图标：32×32 PNG、直径 20px（16 DIP 图标盒
// 里约 10 DIP，边缘按覆盖率抗锯齿），只按 RGB 缓存。
func dotMenuIcon(r, g, b uint8) *mygo.MenuIcon {
	key := [3]uint8{r, g, b}
	dotIconMu.Lock()
	if ic := dotIconCache[key]; ic != nil {
		dotIconMu.Unlock()
		return ic
	}
	if dotIconBad[key] {
		dotIconMu.Unlock()
		return nil
	}
	dotIconMu.Unlock()

	const size, radius = 32, float32(10)
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	cx, cy := float32(size)/2, float32(size)/2
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			d := float32(math.Hypot(float64(float32(x)+0.5-cx), float64(float32(y)+0.5-cy)))
			// 像素中心到圆边界的有符号距离 → 覆盖率（边缘 1px 过渡）
			cov := max(0, min(1, radius+0.5-d))
			if cov <= 0 {
				continue
			}
			img.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: uint8(cov*255 + 0.5)})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		dotIconMu.Lock()
		dotIconBad[key] = true
		dotIconMu.Unlock()
		return nil
	}
	ic, err := mygo.NewMenuIcon(buf.Bytes(), false)
	dotIconMu.Lock()
	defer dotIconMu.Unlock()
	if err != nil {
		dotIconBad[key] = true
		return nil
	}
	dotIconCache[key] = ic
	return ic
}
