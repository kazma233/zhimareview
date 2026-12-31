package main

import (
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// imageExtensions 是支持预览的图片扩展名（位图 + SVG 矢量）。
var imageExtensions = map[string]bool{
	"png": true, "jpg": true, "jpeg": true, "gif": true, "webp": true, "bmp": true,
	"svg": true,
}

// imageExt 取末段文件名的扩展名（小写，不带点）：只看末段，避免 ssh://
// 主机名里的点干扰判断。
func imageExt(p string) string {
	base := p
	if i := strings.LastIndexAny(base, "/\\"); i >= 0 {
		base = base[i+1:]
	}
	dot := strings.LastIndexByte(base, '.')
	if dot < 0 {
		return ""
	}
	return strings.ToLower(base[dot+1:])
}

// isImagePath 按扩展名判断是否可作图片预览。
func isImagePath(p string) bool {
	return imageExtensions[imageExt(p)]
}

// isSVGPath 按扩展名判断 SVG。
func isSVGPath(p string) bool {
	return imageExt(p) == "svg"
}

// imageSide 是一侧图片预览的解码结果；src 为 nil 表示该侧无字节或解码失败。
type imageSide struct {
	src         ui.ImageSource
	unsupported []string
}

// decodeImageSide 解码一侧图片字节；失败返回零值（渲染时按占位提示处理）。
func decodeImageSide(p string, data []byte) imageSide {
	src, unsupported, err := decodeImagePreview(p, data)
	if err != nil {
		return imageSide{}
	}
	return imageSide{src: src, unsupported: unsupported}
}

// decodeImagePreview 是文件查看与 diff 图片预览的统一解码入口：SVG 走矢量
// 解析并带回不支持特性列表，其余扩展名按位图解码（与 Markdown 图片共用）。
func decodeImagePreview(p string, data []byte) (ui.ImageSource, []string, error) {
	if isSVGPath(p) {
		svg, err := ui.ParseSVG(data)
		if err != nil {
			return nil, nil, err
		}
		return svg, svg.Unsupported(), nil
	}
	bmp, err := ui.DecodeBitmap(data)
	if err != nil {
		return nil, nil, err
	}
	return bmp, nil, nil
}

// imageSourceSize 返回图片来源的自然尺寸（DIP）：位图取像素尺寸，SVG 取
// viewBox/width/height 解析结果。
func imageSourceSize(src ui.ImageSource) (float32, float32) {
	switch v := src.(type) {
	case *ui.Bitmap:
		if v == nil {
			return 0, 0
		}
		w, h := v.Size()
		return float32(w), float32(h)
	case *ui.SVG:
		if v == nil {
			return 0, 0
		}
		return v.Size()
	}
	return 0, 0
}

// formatImageDim 把尺寸分量格式化为紧凑文本：整数不带小数点，SVG 的非整数
// 尺寸保留有效小数。
func formatImageDim(v float32) string {
	return strconv.FormatFloat(float64(v), 'f', -1, 32)
}

// svgUnsupportedFooter 是图片区域底部的不支持特性提示行；列表为空时调用方
// 不挂载这一行（不保留占位）。长列表单行省略，完整内容走 tooltip。
func svgUnsupportedFooter(tk tokens, list []string) ui.Element {
	text := "不支持的特性：" + strings.Join(list, "、")
	return ui.Row().Style(s.Width(s.Fill), s.Background(tk.Surface), s.Padding(func() s.Edges {
		return s.Pad(tk.Space(1.5)(), tk.Space(2)(), tk.Space(1.5)(), tk.Space(2)())
	}), s.Align(s.Center)).Children(func() {
		ui.Text(text).Style(s.FontSize(tk.FontXS), s.TextColor(tk.Muted), s.SingleLine(true), s.Overflow(s.ClipX), s.Grow(1)).Tooltip(text)
	})
}
