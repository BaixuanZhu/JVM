package app

import "strings"

// RuneWidth 返回字符串的显示宽度 (大多数中日韩字符占 2 列, 其余占 1 列)。
// 供 CLI 表格与帮助列对齐使用, 避免中文文案与 ASCII 混排时只数 rune 导致错位。
func RuneWidth(s string) int {
	w := 0
	for _, r := range s {
		if isWideRune(r) {
			w += 2
		} else {
			w++
		}
	}
	return w
}

// isWideRune 粗略判断一个 rune 是否在等宽终端里占 2 列 (CJK 范围)。
func isWideRune(r rune) bool {
	switch {
	case r >= 0x1100 && r <= 0x115F, // Hangul Jamo
		r >= 0x2E80 && r <= 0x303E, // CJK Radicals / 标点
		r >= 0x3040 && r <= 0x33BF, // 平假名/片假名/CJK
		r >= 0x3400 && r <= 0x4DBF, // CJK Ext A
		r >= 0x4E00 && r <= 0x9FFF, // CJK 统一汉字
		r >= 0xA000 && r <= 0xA4CF, // 彝文
		r >= 0xAC00 && r <= 0xD7A3, // 韩文音节
		r >= 0xF900 && r <= 0xFAFF, // CJK 兼容汉字
		r >= 0xFE30 && r <= 0xFE4F, // CJK 兼容标点
		r >= 0xFF00 && r <= 0xFF60, // 全角字符
		r >= 0xFFE0 && r <= 0xFFE6: // 全角符号
		return true
	}
	return false
}

// PadRight 用空格把 s 右侧补齐到显示宽度 w (按显示列数, 而非 rune 数)。
func PadRight(s string, w int) string {
	pad := w - RuneWidth(s)
	if pad <= 0 {
		return s
	}
	return s + strings.Repeat(" ", pad)
}

// PadLeft 用空格把 s 左侧补齐到显示宽度 w (按显示列数, 而非 rune 数)。
func PadLeft(s string, w int) string {
	pad := w - RuneWidth(s)
	if pad <= 0 {
		return s
	}
	return strings.Repeat(" ", pad) + s
}
