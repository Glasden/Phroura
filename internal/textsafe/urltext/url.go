// Package urltext 为终端界面生成无 userinfo、ASCII 主机名的 URL 文本。
// helper 不应依赖此包。结果用于显示，以及作为打开的地址：打开预览或链接时
// 用 String()，不用原始字符串，显示的主机才一定是访问的主机（DESIGN §3.2
// 第 7 条）。它不能用于授权、来源或其它安全判断；即使 Activity 去掉了查询和
// 片段，路径中仍可能有敏感信息。
//
// Parse 力求只接受浏览器（WHATWG URL）也接受、且主机相同的 URL。已知会多接受
// 几种浏览器拒绝的主机，都是 x/net/idna 校验的缺口：含非 ASCII 字符的
// "xn--" 标签、映射后才出现的 RTL 字符（如 U+2135）没做 Bidi 检查、ZWNJ
// 后接数字没报 ContextJ 错误、解码后仍以 "xn--" 开头的标签。这些 URL 浏览器
// 打不开；按上面的规则用 String() 打开时，访问的仍是显示的主机。
package urltext

import (
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/idna"
)

// URL 是 glaterm 显示的 URL：没有 userinfo，主机采用 ASCII 形式。
// 应通过 Parse 构造；String 和 Activity 不校验手动填入的字段。
type URL struct {
	Scheme   string // 小写。
	Host     string // 小写 ASCII/punycode；IPv6 带方括号，有端口时含 :port。
	Path     string // 转义形式。
	Query    string // 原始转义形式，不含 ?。
	Fragment string // 转义形式，不含 #。
}

var errInvalidURL = errors.New("invalid display URL")

// hostProfile 按 WHATWG URL 标准的 domain to ASCII 转换主机，使显示的主机
// 和 WebView2 实际访问的一致：UTS #46 非过渡处理、映射大小写和全角等兼容字符、
// 检查 Bidi 规则和连接符，但不套用 STD3 规则（允许下划线），也不检查连字符位置
// （允许 r3---sn-xxx 这类标签）。结果中 ASCII 以外的字符另行拒绝。
var hostProfile = idna.New(
	idna.MapForLookup(),
	idna.BidiRule(),
	idna.Transitional(false),
	idna.StrictDomainName(false),
	idna.CheckHyphens(false),
)

// Parse 解析 http、https、ws、wss URL，移除 userinfo 并转成 ASCII 主机名。
// 拒绝非法 UTF-8、反斜杠、控制符、空白、双向控制符、空主机及无效端口。
// 域名主机中的百分号编码、带 zone 的 IPv6 直接拒绝。
// 非规范 IPv4 写法（如 127.1、八进制、十六进制）也拒绝，以免浏览器解释成另一主机。
// 错误不包含原始输入，避免泄露 userinfo、查询或片段中的敏感内容。
func Parse(raw string) (URL, error) {
	if !utf8.ValidString(raw) {
		return URL{}, errInvalidURL
	}
	for _, r := range raw {
		if r == '\\' || unicode.IsControl(r) || unicode.IsSpace(r) ||
			r == 0x061c || r == 0x200e || r == 0x200f ||
			r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 {
			return URL{}, errInvalidURL
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return URL{}, errInvalidURL
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "http", "https", "ws", "wss":
	default:
		return URL{}, errInvalidURL
	}
	// 域名不先转小写：大小写由 hostProfile 按 IDNA 映射。strings.ToLower
	// 把 U+0130 变成普通的 i，IDNA 却映射成 i 加 U+0307，"İcloud.com"
	// 就会显示成另一个域名。
	host := u.Hostname()
	if strings.HasPrefix(u.Host, "[") {
		// WHATWG 不接受 IPv6 zone，浏览器打不开这样的 URL。
		ip, err := netip.ParseAddr(host)
		if err != nil || !ip.Is6() || ip.Zone() != "" || strings.Contains(host, "%") {
			return URL{}, errInvalidURL
		}
		host = "[" + ip.String() + "]"
	} else {
		// 检查原始 authority：net/url 可能已解码主机中的非 ASCII 字节。
		// userinfo 中的百分号编码不影响主机，可以保留到这里再丢弃。
		_, authority, _ := strings.Cut(raw, "://")
		if end := strings.IndexAny(authority, "/?#"); end >= 0 {
			authority = authority[:end]
		}
		authority = authority[strings.LastIndexByte(authority, '@')+1:]
		if strings.Contains(authority, "%") || strings.Contains(host, "%") {
			return URL{}, errInvalidURL
		}
		ascii, err := hostProfile.ToASCII(host)
		if err != nil || ascii == "" || !sameLabels(host, ascii) {
			return URL{}, errInvalidURL
		}
		host = strings.ToLower(ascii)
		for _, r := range host {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_') {
				return URL{}, errInvalidURL
			}
		}
		if endsInNumber(host) {
			ip, err := netip.ParseAddr(host)
			if err != nil || !ip.Is4() || host != ip.String() {
				return URL{}, errInvalidURL
			}
		}
	}
	if port := u.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return URL{}, errInvalidURL
		}
		host += ":" + port
	} else if strings.HasSuffix(u.Host, ":") {
		return URL{}, errInvalidURL
	}
	return URL{scheme, host, u.EscapedPath(), u.RawQuery, u.EscapedFragment()}, nil
}

// String 返回 scheme://host、转义路径及非空的查询和片段，不含 userinfo。
// 空的 ? 和 # 标记不保留；不截断长度。
func (u URL) String() string {
	s := u.Activity()
	if u.Query != "" {
		s += "?" + u.Query
	}
	if u.Fragment != "" {
		s += "#" + u.Fragment
	}
	return s
}

// Activity 返回 scheme://host 和转义路径，去掉查询、片段和 userinfo，供活动流显示。
func (u URL) Activity() string { return u.Scheme + "://" + u.Host + u.Path }

// sameLabels 检查 IDNA 转换没有吞掉标签。x/net/idna 把内容为空的 "xn--"
// 标签解码成空串："trusted.example.xn--" 变成 "trusted.example."，浏览器
// 却原样访问。所以纯 ASCII 的主机转换后只许变成小写；含其他字符的主机，
// 结果里不许有空标签，末尾的点也要和原主机一致（原主机以点号或映射成点号的
// 字符结尾）。
func sameLabels(host, ascii string) bool {
	if isASCII(host) {
		return ascii == strings.ToLower(host)
	}
	trimmed, rooted := strings.CutSuffix(ascii, ".")
	last, _ := utf8.DecodeLastRuneInString(host)
	if rooted != strings.ContainsRune(".。．｡", last) {
		return false
	}
	for _, label := range strings.Split(trimmed, ".") {
		if label == "" {
			return false
		}
	}
	return true
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// WHATWG 把以十进制或十六进制数字结尾的主机当作 IPv4 解析。
func endsInNumber(host string) bool {
	last := strings.TrimSuffix(host, ".")
	last = last[strings.LastIndexByte(last, '.')+1:]
	if last == "" {
		return false
	}
	base := 10
	if strings.HasPrefix(last, "0x") {
		last = last[2:]
		base = 16
	}
	for _, r := range last {
		if !(r >= '0' && r <= '9' || base == 16 && r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}
