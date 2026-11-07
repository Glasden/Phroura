package textsafe

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Hidden 是 Code 换成占位的一个字符：Text 里 [Start, End) 字节是它的占位。
type Hidden struct {
	Start, End int
	Rune       rune
}

// Code 清洗要在文件查看器里显示的代码（DESIGN §9.11.3）。和 Line、Block 不同，
// 它保留缩进、空白和每一行，只把看不见、却能改变代码看起来的样子的字符换成
// 写着码位的占位（如 "U+202E"），并返回每个占位的位置，让查看器给它们上底色：
//
//   - 双向控制符（Trojan Source 一类的攻击）；
//   - 零宽和不可见的字符：U+200B、U+2060–U+2064、行中的 U+FEFF、U+180E、
//     U+00AD、Hangul 填充符、tag 字符（U+E0000–U+E007F）；
//   - 控制字符：除 \t、\n 以外的 C0、DEL、C1，单独的 \r，U+2028、U+2029。
//
// ZWJ（U+200D）、ZWNJ（U+200C）和变体选择符保留：emoji 和一些文字要用。
// 开头的 BOM 去掉，\r\n 统一成 \n。非法 UTF-8 字节换成 U+FFFD。
// 和本包其他函数一样，返回值只用于显示，不能用于安全判断。
func Code(src string) (text string, hidden []Hidden) {
	return code(strings.TrimPrefix(src, "\ufeff"))
}

// Pasted 和 Code 一样，只是开头的 BOM 也换成占位：给要原样粘贴出去的文本
// （复制卡片，protocol §5.5 clipboard.write）用，BOM 会跟着别的字符一起进剪贴板。
func Pasted(src string) (text string, hidden []Hidden) {
	return code(src)
}

func code(src string) (text string, hidden []Hidden) {
	var b strings.Builder
	b.Grow(len(src))
	for i := 0; i < len(src); {
		r, size := utf8.DecodeRuneInString(src[i:])
		if r == utf8.RuneError && size == 1 {
			b.WriteRune(utf8.RuneError)
			i++
			continue
		}
		if r == '\r' && i+1 < len(src) && src[i+1] == '\n' {
			i++ // \r\n: the \n comes next
			continue
		}
		if invisible(r) {
			start := b.Len()
			fmt.Fprintf(&b, "U+%04X", r)
			hidden = append(hidden, Hidden{Start: start, End: b.Len(), Rune: r})
		} else {
			b.WriteString(src[i : i+size])
		}
		i += size
	}
	return b.String(), hidden
}

// invisible reports whether Code shows r as a placeholder.
func invisible(r rune) bool {
	switch {
	case r == '\t' || r == '\n':
		return false
	case unicode.IsControl(r): // C0, DEL, C1, a lone \r
		return true
	case bidi(r):
		return true
	case r == 0x200b || r >= 0x2060 && r <= 0x2064 || r == 0xfeff || r == 0x180e || r == 0x00ad:
		return true
	case r == 0x115f || r == 0x1160 || r == 0x3164 || r == 0xffa0: // Hangul fillers
		return true
	case r >= 0xe0000 && r <= 0xe007f:
		return true
	case r == 0x2028 || r == 0x2029:
		return true
	}
	return false
}

// Reading 清洗要在 Chat 里阅读的文本（ADR-0023）。和 Code 一样保留缩进、空白和每一行，
// 但看不见的字符直接去掉，不留占位：这里是读内容，不是查代码。终端的 CSI 和 OSC 序列
// 整段去掉，工具输出里常有，只去掉 ESC 会留下一串 "[31m"。非法 UTF-8 字节换成 U+FFFD。
// 和本包其他函数一样，返回值只用于显示和复制，不能用于安全判断。
func Reading(src string) string {
	var b strings.Builder
	b.Grow(len(src))
	for i := 0; i < len(src); {
		if src[i] == 0x1b {
			i += escapeLen(src[i:])
			continue
		}
		r, size := utf8.DecodeRuneInString(src[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			b.WriteRune(utf8.RuneError)
		case r == '\r' && i+1 < len(src) && src[i+1] == '\n':
		case !invisible(r):
			b.WriteString(src[i : i+size])
		}
		i += size
	}
	return b.String()
}

// escapeLen is how many bytes of s, which starts at an ESC, make its sequence: the
// ESC alone when no sequence follows, and all of s when one never ends.
func escapeLen(s string) int {
	if len(s) < 2 {
		return 1
	}
	switch s[1] {
	case '[': // CSI: parameters, intermediates, a final byte
		for i := 2; i < len(s); i++ {
			if c := s[i]; c >= 0x40 && c <= 0x7e {
				return i + 1
			} else if c < 0x20 || c > 0x3f {
				return i // not a sequence after all: what breaks it stays
			}
		}
		return len(s)
	case ']': // OSC: ends at BEL or ST
		for i := 2; i < len(s); i++ {
			switch {
			case s[i] == 0x07:
				return i + 1
			case s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\':
				return i + 2
			}
		}
		return len(s)
	}
	return 1
}
