package app

import (
	"cmp"
	"crypto/rand"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/i18n"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/view"
)

type notificationGroup struct {
	id, body string
	title    string // an in-app group's first title
	level    string // and its first level
	at       time.Time
	more     int
}

func (a *App) outOfSight(session string) bool {
	return !a.o.Platform.Focused() || a.m.Page != view.PageMain || session != "" && session != a.m.Watched()
}

func (a *App) notifySession(session, body string) {
	now := a.now()
	group := a.notifications[session]
	if a.m.Settings.NotifyMerge && group.id != "" && now.Sub(group.at) >= 0 && now.Sub(group.at) <= 5*time.Second {
		group.more++
		body = group.body + "\n" + locales.In(i18n.Locale()).NotifyMore(group.more)
	} else {
		group = notificationGroup{id: "phroura-" + rand.Text(), body: body, at: now}
	}
	if a.notifications == nil {
		a.notifications = map[string]notificationGroup{}
	}
	if a.m.Settings.NotifyMerge {
		a.notifications[session] = group
	} else {
		delete(a.notifications, session)
	}
	title := "Phroura"
	if name, ok := a.notificationName(session); ok {
		// The session's name alone (DESIGN §9.6), "Phroura" when nothing of it is left.
		title = cmp.Or(textsafe.Line(name, 64), title)
	}
	identity, known := a.sessionIdentity(session)
	a.o.Platform.Notify(Notification{ID: group.id, Title: title, Body: body, OnClick: func() {
		a.notificationClick(session, identity, known)
	}})
}

// notificationName is what a notification may call session: what its row and
// tab call it (DESIGN §9.6), the title of its agent's conversation once there is
// one. The name comes from the server: untrusted text, and the server has
// channel A's token before the channel exists to clean it out. So a connection
// without a channel shows none.
func (a *App) notificationName(session string) (string, bool) {
	if session == "" {
		return "", false
	}
	name := a.m.SessionTitle(session)
	if name == session && a.tmux != nil {
		// A child's name, while no row has it yet.
		for _, ts := range a.tmux.Sessions {
			if ts.Name == session && ts.Spawn != nil {
				name = cmp.Or(ts.Spawn.Name, session)
				break
			}
		}
	}
	c := a.current
	if c == nil {
		return name, true
	}
	c.mu.Lock()
	channel := c.channel
	c.mu.Unlock()
	if channel == nil {
		return "", false
	}
	return channel.SafeText(name), true
}

// notificationClick brings the window up and opens session, only while it
// is still the tmux session the notification came from: one closed and
// made again under its name is another (protocol §5.3's identity).
func (a *App) notificationClick(session string, identity tmuxIdentity, known bool) {
	if a.shutdown {
		return
	}
	a.o.Platform.Activate()
	if session != "" && a.hasRow(session) && !a.replacedSession(session, identity, known) {
		a.do(view.Action{Kind: view.DoOpenSession, Session: session})
	}
	a.m.Page = view.PageMain
}

const (
	// openingSentences and openingMax bound a reply's opening in a notification:
	// a toast shows about three lines of its body, whatever comes after is cut.
	openingSentences = 3
	openingMax       = 120
	// sentenceStops end a sentence whatever follows; asciiStops only before a
	// space or the end, as in main.go and v1.2 they don't.
	sentenceStops   = "。！？"
	asciiStops      = ".!?"
	sentenceClosers = "\"'”’）)」』】"
	// wideSentenceEnds need no space before the next sentence.
	wideSentenceEnds = sentenceStops + "”’）」』】"
)

var (
	// openingSkipped are lines that say little alone: headings, tables, rules.
	openingSkipped = regexp.MustCompile(`^(?:#{1,6}\s|\||[-*_]{3,}$)`)
	openingMarker  = regexp.MustCompile(`^(?:>\s*)*(?:(?:[-*+]|\d+[.)])\s+)?`)
	openingLink    = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	openingMarks   = strings.NewReplacer("**", "", "`", "")
)

// replyOpening is the first few sentences of an agent's reply as one line of
// plain text for a notification's body, "" when it has none: Markdown's marks
// would show as they are, and a toast has no room for code. The reply is
// untrusted text, and hooks cut it at proto.MaxStatusMessageLen, so its last
// sentence may be only part of one.
func replyOpening(reply string) string {
	var sentences []string
	fence := false
	for _, line := range strings.Split(textsafe.Block(reply, 0), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			fence = !fence
			continue
		}
		if fence || line == "" || openingSkipped.MatchString(line) {
			continue
		}
		line = openingLink.ReplaceAllString(openingMarker.ReplaceAllString(line, ""), "$1")
		sentences = append(sentences, splitSentences(openingMarks.Replace(line))...)
	}
	if len(sentences) > 1 && utf8.RuneCountInString(reply) >= proto.MaxStatusMessageLen {
		sentences = sentences[:len(sentences)-1]
	}
	var opening strings.Builder
	for i, s := range sentences {
		if prev, _ := lastRune(sentences, i); i > 0 && !strings.ContainsRune(wideSentenceEnds, prev) {
			s = " " + s
		}
		if i == openingSentences || i > 0 && utf8.RuneCountInString(opening.String()+s) > openingMax {
			break
		}
		opening.WriteString(s)
	}
	return textsafe.Line(opening.String(), openingMax)
}

// lastRune is the last rune of the sentence before sentences[i].
func lastRune(sentences []string, i int) (rune, int) {
	if i == 0 {
		return utf8.RuneError, 0
	}
	return utf8.DecodeLastRuneInString(sentences[i-1])
}

// splitSentences cuts one line at the ends of its sentences. A closing quote or
// bracket and further stops stay with the sentence they follow.
func splitSentences(line string) []string {
	var out []string
	r := []rune(line)
	start := 0
	for i := 0; i < len(r); i++ {
		next := func(set string) bool { return i+1 < len(r) && strings.ContainsRune(set, r[i+1]) }
		end := strings.ContainsRune(sentenceStops, r[i])
		if strings.ContainsRune(asciiStops, r[i]) {
			end = i+1 == len(r) || unicode.IsSpace(r[i+1]) || next(sentenceClosers)
		}
		if !end {
			continue
		}
		for next(sentenceClosers + sentenceStops + asciiStops) {
			i++
		}
		out = append(out, strings.TrimSpace(string(r[start:i+1])))
		start = i + 1
	}
	if rest := strings.TrimSpace(string(r[start:])); rest != "" {
		out = append(out, rest)
	}
	return out
}

func testNotification(p Platform, onClick func()) {
	p.Notify(Notification{ID: "phroura-test-" + rand.Text(), Title: "Phroura",
		Body: locales.In(i18n.Locale()).NotifyTestBody(), OnClick: onClick})
}
