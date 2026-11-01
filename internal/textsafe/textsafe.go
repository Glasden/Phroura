// Package textsafe 清洗界面中显示的不可信文本。
// 不要把 secret 值、口令或 token 交给这些函数（AGENTS.md 不变量 3）。
// 返回值只用于显示，不能用于安全判断，也不能替代协议参数校验。
package textsafe

import (
	"path"
	"strings"
	"unicode"
)

// Line 把不可信文本清洗成单行，合并空白，再按 rune 数截断到 max。
// 非法 UTF-8 字节替换为 U+FFFD；保留文字和 emoji 需要的连接符及变体选择符。
// max <= 0 时不截断。
func Line(s string, max int) string {
	return Truncate(clean(s, false), max)
}

// Block 清洗多行文本，统一换行、合并行内空白并去掉行首行尾空白，最多保留一个空行。
// 整体首尾空白会被去掉；max 按 rune 数计，max <= 0 时不截断。
// 显示行数由界面限制。
func Block(s string, max int) string {
	return Truncate(clean(s, true), max)
}

func clean(s string, block bool) string {
	var out []rune
	for _, r := range strings.ReplaceAll(s, "\r\n", "\n") {
		switch r {
		case '\r', '\n', '\v', '\f', '\u0085', '\u2028', '\u2029':
			if block {
				r = '\n'
			} else {
				r = ' '
			}
		case '\t':
			r = ' '
		default:
			if unicode.IsControl(r) || bidi(r) || r == '\ufeff' || r >= 0xe0000 && r <= 0xe007f {
				continue
			}
		}
		if block && r == '\n' {
			if len(out) > 0 && out[len(out)-1] == ' ' {
				out = out[:len(out)-1]
			}
			if len(out) < 2 || out[len(out)-1] != '\n' || out[len(out)-2] != '\n' {
				out = append(out, '\n')
			}
		} else if unicode.IsSpace(r) {
			if len(out) > 0 && out[len(out)-1] != ' ' && out[len(out)-1] != '\n' {
				out = append(out, ' ')
			}
		} else {
			out = append(out, r)
		}
	}
	return strings.TrimSpace(string(out))
}

func bidi(r rune) bool {
	return r == 0x061c || r == 0x200e || r == 0x200f ||
		r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069
}

// Truncate 按 Unicode rune 数限制长度，省略号 … 计入 max；max <= 0 时不截断。
// 超长时保留完整的近似字符簇前缀，去掉其末尾空白，再加省略号。
// 近似规则连接 Mn、Me、ZWJ、变体选择符、肤色修饰符和 ZWJ 后的非空白字符，
// 并把连续的区域指示符两两配对；这不是完整的 Unicode grapheme 切分。
// 因此结果可以短于 max。非法 UTF-8 字节会替换为 U+FFFD；本函数不清洗控制符。
func Truncate(s string, max int) string {
	r := []rune(s)
	if max <= 0 || len(r) <= max {
		return string(r)
	}
	end := prefixEnd(r, max-1)
	return strings.TrimRightFunc(string(r[:end]), unicode.IsSpace) + "…"
}

// MiddlePath 先按 Line 清洗服务器路径或文件名，再在中间插入 …，总长度不超过 limit。
// limit <= 0 时不截断。省略号之外的预算通常给开头四分之一（最多 4 rune）；
// 预算至少为 2 时尽量给前缀 1 rune，其余留给结尾。
// 若完整文件名能放下，会缩短或放弃前缀以保留文件名。
// 否则优先保留 path.Ext 得到的、不超过 10 rune 的扩展名，必要时放弃前缀；
// 连扩展名也放不下时只保留尽量多的结尾。若尾部字符簇必须放弃前缀才能放下，
// 优先保留尾部。两端都遵循 Truncate 的近似字符簇规则。
func MiddlePath(p string, limit int) string {
	p = Line(p, 0)
	r := []rune(p)
	if limit <= 0 || len(r) <= limit {
		return p
	}
	budget := limit - 1
	front := min(4, budget/4)
	if budget >= 2 {
		front = max(1, front)
	}
	_, name := path.Split(p)
	nameLen := len([]rune(name))
	extLen := len([]rune(path.Ext(name)))
	if nameLen <= budget {
		front = min(front, budget-nameLen)
	} else if extLen <= 10 {
		front = min(front, max(0, budget-extLen))
	}
	end := prefixEnd(r, front)
	prefix := strings.TrimRightFunc(string(r[:end]), unicode.IsSpace)
	tailBudget := budget - len([]rune(prefix))
	start := 0
	for len(r)-start > tailBudget {
		start = clusterEnd(r, start)
	}
	if start == len(r) && prefix != "" {
		start = 0
		for len(r)-start > budget {
			start = clusterEnd(r, start)
		}
		if start < len(r) {
			prefix = ""
		}
	}
	return prefix + "…" + string(r[start:])
}

func prefixEnd(r []rune, budget int) int {
	end := 0
	for end < len(r) {
		next := clusterEnd(r, end)
		if next > budget {
			break
		}
		end = next
	}
	return end
}

func clusterEnd(r []rune, start int) int {
	end := start + 1
	riRun := 0
	if regional(r[start]) {
		riRun = 1
	}
	for end < len(r) {
		joined := r[end-1] == '\u200d' && !unicode.IsSpace(r[end])
		if !continuation(r[end]) && !joined &&
			!(regional(r[end]) && regional(r[end-1]) && riRun%2 == 1) {
			break
		}
		if regional(r[end]) {
			riRun++
		} else {
			riRun = 0
		}
		end++
	}
	return end
}

func continuation(r rune) bool {
	return unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || r == '\u200d' ||
		r >= 0xfe00 && r <= 0xfe0f || r >= 0xe0100 && r <= 0xe01ef ||
		r >= 0x1f3fb && r <= 0x1f3ff
}

func regional(r rune) bool { return r >= 0x1f1e6 && r <= 0x1f1ff }
