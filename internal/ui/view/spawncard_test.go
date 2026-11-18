package view

import (
	"slices"
	"strings"
	"testing"
	"time"

	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/widget"
)

const (
	spawnExecCodex  = `codex exec --skip-git-repo-check -o "$PHROURA_RESULT_FILE" - < "$PHROURA_PROMPT_FILE"`
	spawnExecClaude = `claude -p --output-format json < "$PHROURA_PROMPT_FILE" > "$PHROURA_RESULT_FILE"`
)

// spawnTask1 is a task an agent writes for a sub-agent: a few lines, one long
// enough to wrap.
const spawnTask1 = "Review the search page's pagination in src/lib/server/search.ts.\n\n" +
	"Report anything that breaks when the offset is past the last page, with the file and line of each and a test that shows it.\nDo not change the code.\n"

// spawnTaskLong is past what a card shows unopened.
func spawnTaskLong() string {
	var b strings.Builder
	b.WriteString("Port the search index migration to the new schema:\n")
	for i := range 12 {
		b.WriteString("- table ")
		b.WriteString(itoa(i))
		b.WriteString(": keep the columns, rewrite the indexes\n")
	}
	return b.String()
}

// spawnRequests are sub-agent cards in each of their shapes.
func spawnRequests(now time.Time) []Request {
	origin := func(id string, rows ...SpawnRow) Request {
		return Request{ID: id, Kind: ReqConfirm, Session: "ph-atlas-1", Agent: "Claude Code", Dir: "~/atlas-web",
			Arrived: now.Add(-10 * time.Second), Expires: now.Add(9 * time.Minute),
			Confirm: &Confirm{Method: ConfirmSpawn, Spawn: rows}}
	}
	exec := func(name, kind, command string) SpawnRow {
		return SpawnRow{Name: name, Kind: kind, Preset: "exec", Mode: "exec", Command: command,
			CWD: "/home/dev/atlas-web", Worktree: "/home/dev/atlas-web", Prompt: spawnTask1}
	}
	sub := exec("codex-3", "codex", spawnExecCodex)
	sub.CWD, sub.Worktree = "/home/dev/atlas-web/packages/search/src/lib", "/home/dev/atlas-web"
	sub.Others = []string{"ph-atlas-1", "ph-atlas-2"}
	sub.Prompt = spawnTaskLong()
	open := exec("review", "codex", spawnExecCodex)
	open.Prompt, open.Open = spawnTaskLong(), true
	resumed := exec("claude-1", "claude", `claude -p --resume 01a1a7c5-1379-7112-b97c-4f6100a42c7b --output-format json < "$PHROURA_PROMPT_FILE" > "$PHROURA_RESULT_FILE"`)
	resumed.Resume = "01a1a7c5-1379-7112-b97c-4f6100a42c7b"
	system := exec("review", "codex", spawnExecCodex)
	system.Preset, system.System = "review", spawnTaskLong()
	hidden := exec("codex-4", "codex", spawnExecCodex)
	hidden.Prompt = "Clean up the build folder.‮/ ~ ‬#\n"
	// A delegation's third round (ADR-0027): it closes the second's session
	// first, which the user typed in a minute ago.
	send := exec("auth", "claude", `claude --resume 01a1a7c5-1379-7112-b97c-4f6100a42c7b --disallowedTools AskUserQuestion`)
	send.Preset, send.Mode, send.Resume = "impl", "tui", "01a1a7c5-1379-7112-b97c-4f6100a42c7b"
	send.Round, send.Replaces, send.RecentInput = 3, "ph-atlas-6", true
	send.Writes, send.Checks = []string{"src/lib/server/search.ts", "src/lib/server/search.test.ts"}, []string{"npm test -- search"}
	send.Prompt = "Two checks failed: the offset past the last page still returns the first page.\nFix it and keep the test you added.\n"
	return []Request{
		origin("spawn-one", exec("codex-1", "codex", spawnExecCodex)),
		origin("spawn-batch", exec("codex-1", "codex", spawnExecCodex), exec("codex-2", "codex", spawnExecCodex), sub),
		origin("spawn-resume", resumed),
		origin("spawn-open", open),
		origin("spawn-hidden", hidden),
		origin("spawn-others", sub),
		origin("spawn-system", system),
		origin("spawn-send", send),
	}
}

// spawnOutsideRequests are cards that ask because of a child's folder
// (ADR-0066): a repository's, a folder outside any, and both in one batch.
func spawnOutsideRequests(now time.Time) []Request {
	card := func(id string, places []SpawnPlace, rows ...SpawnRow) Request {
		return Request{ID: id, Kind: ReqConfirm, Session: "ph-atlas-1", Agent: "Claude Code", Dir: "~/atlas-web",
			Arrived: now.Add(-10 * time.Second), Expires: now.Add(9 * time.Minute),
			Confirm: &Confirm{Method: ConfirmSpawn, Spawn: rows, Places: places}}
	}
	row := func(name, cwd, worktree string) SpawnRow {
		return SpawnRow{Name: name, Kind: "codex", Preset: "impl", Mode: "tui", Command: "codex-sub --no-daemon --yolo",
			CWD: cwd, Worktree: worktree, Prompt: spawnTask1, Outside: true}
	}
	billing := row("billing", "/home/dev/billing/services/api", "/home/dev/billing")
	scratch := row("scratch", "/home/dev/scratch", "")
	inside := row("codex-1", "/home/dev/atlas-web", "/home/dev/atlas-web")
	inside.Outside = false
	repo := SpawnPlace{Repo: "/home/dev/billing/.git"}
	dir := SpawnPlace{Dir: "/home/dev/scratch"}
	return []Request{
		card("spawn-outside", []SpawnPlace{repo}, billing),
		card("spawn-outside-dir", []SpawnPlace{dir}, scratch),
		card("spawn-outside-many", []SpawnPlace{repo, dir}, inside, billing, scratch),
	}
}

func spawnRequest(t testing.TB, now time.Time, id string) Request {
	rs := spawnRequests(now)
	i := slices.IndexFunc(rs, func(r Request) bool { return r.ID == id })
	if i < 0 {
		t.Fatalf("no sub-agent request %q", id)
	}
	return rs[i]
}

// spawnSessions puts a parent's children under it, the way the app sorts them:
// a parent's title, two running children and one finished with an update.
func spawnSessions(m *Model) {
	g := &m.Groups[0]
	children := []widget.Session{
		{Name: "ph-atlas-5", Child: "review", Preset: "review", Parent: g.Sessions[0].Name, Icon: icons.OpenAI, State: widget.SessionRunning},
		{Name: "ph-atlas-6", Child: "codex-2", Preset: "impl", Parent: g.Sessions[0].Name, Icon: icons.OpenAI, State: widget.SessionRunning},
		{Name: "ph-atlas-7", Child: "claude-1", Preset: "default", Parent: g.Sessions[0].Name, Icon: icons.Claude, State: widget.SessionIdle, Updated: true},
	}
	g.Sessions = slices.Insert(g.Sessions, 1, children...)
}

var spawnScreens = []screen{
	{name: "spawn-cards", w: 1176, h: 2000,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.Pending = spawnRequests(now)
			return m
		},
		draw: cardSheet,
		want: func(tx locales.Messages) []string {
			return []string{tx.ConfirmSpawn(), tx.CardSpawnCount(3), tx.CardSpawnCount(1),
				tx.CardSpawnCommand(), tx.CardSpawnDir(), tx.CardSpawnWorktree(), tx.CardSpawnResume(), tx.CardSpawnPrompt(),
				tx.CardSpawnOthers("ph-atlas-1, ph-atlas-2"), tx.CardCopyHidden(2), "U+202E", tx.CardWhyMore(), tx.CardWhyLess(), tx.CardSpawnNote()}
		}},
	{name: "peek-spawn", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.Pending = []Request{spawnRequest(t, now, "spawn-batch")}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.ConfirmSpawn(), tx.CardSpawnCount(3), tx.CardAllow(), tx.CardDeny()}
		}},
	{name: "spawn-outside-cards", w: 1176, h: 1500,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.Pending = spawnOutsideRequests(now)
			return m
		},
		draw: cardSheet,
		want: func(tx locales.Messages) []string {
			return []string{tx.CardSpawnOutside(), tx.CardSpawnAllowRepo(), tx.CardSpawnAllowDir(), tx.CardSpawnAllowMany(),
				tx.CardSpawnPlaceRepo("/home/dev/billing"), tx.CardSpawnPlaceDir("/home/dev/scratch"), tx.CardSpawnGrantScope()}
		}},
	{name: "peek-spawn-outside", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.Pending = spawnOutsideRequests(now)[:1]
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.ConfirmSpawn(), tx.CardAllow(), tx.CardSpawnAllowRepo(), tx.CardDeny()}
		}},
	{name: "peek-spawn-send", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			m.Pending = []Request{spawnRequest(t, now, "spawn-send")}
			return m
		},
		want: func(tx locales.Messages) []string {
			return []string{tx.ConfirmSpawnSend(), tx.DelegationRound(3), tx.CardSpawnReplaces(), "ph-atlas-6",
				tx.CardSpawnRecentInput("ph-atlas-6")}
		}},
	// Delegations in each verdict (ADR-0027), as overview cards, and the rows of
	// a parent whose results nobody picked up.
	{name: "delegation-verdicts", w: 1200, h: 760, model: delegationModel, draw: delegationSheet,
		want: func(tx locales.Messages) []string {
			return []string{tx.SessionVerdictDone(), tx.SessionVerdictClaimed(), tx.SessionVerdictUnmet(), tx.SessionWordNeedsYou(),
				tx.SessionVerdictPartial(), tx.SessionVerdictQuestion(), tx.SessionVerdictFailed(), tx.SessionVerdictNoReport(),
				tx.SessionVerdictNoReply(), tx.SessionVerdictInterrupted(), tx.SessionWordError(), tx.SessionVerdictClosed(),
				tx.DelegationRound(3) + " · Claude Code", "auth"}
		}},
	{name: "sidebar-children", w: 1440, h: 900,
		model: func(t testing.TB, l lang, now time.Time) *Model {
			m := mainModel(t, l, now, false)
			spawnSessions(m)
			return m
		},
		want: func(tx locales.Messages) []string { return []string{"review", "codex-2", "claude-1", "· impl"} }},
}

func TestSpawnScreens(t *testing.T) { runScreens(t, spawnScreens) }

// TestSpawnCardDecides checks that the buttons are a confirmation's: not
// before the card is armed, and with no "always" (protocol §5.3), since a
// batch has no one thing to grant.
func TestSpawnCardDecides(t *testing.T) {
	tx := locales.In("en")
	var done []Action
	tt, _, tok := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		r := spawnRequest(t, now, "spawn-batch")
		r.Arrived = now
		m.Pending = []Request{r}
		m.Do = func(a Action) { done = append(done, a) }
		return m
	})
	tt.Frame()
	if err := tt.Click(tx.CardAllow()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(done) != 0 {
		t.Fatalf("a click as the card came did %v", done)
	}
	tt.Advance(tok.Card.ArmDelay)
	tt.Frame()
	if tt.HasText(tx.CardAllowAlways()) {
		t.Fatal("a sub-agent card offers to always allow")
	}
	if err := tt.Click(tx.CardAllow()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if want := []Action{{Kind: DoAllow, Request: "spawn-batch"}}; !slices.Equal(done, want) {
		t.Fatalf("did %v, want %v", done, want)
	}
}

// TestSpawnCardShowsWhatRuns checks what the user agrees to: each child's whole
// command, even in a batch, and the task unopened and opened.
func TestSpawnCardShowsWhatRuns(t *testing.T) {
	tx := locales.In("en")
	tt, m, tok := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		r := spawnRequest(t, now, "spawn-batch")
		r.Arrived = now
		m.Pending = []Request{r}
		return m
	})
	tt.Frame()
	tt.Advance(tok.Card.ArmDelay)
	tt.Frame()
	if !tt.HasText(spawnExecCodex) {
		t.Fatalf("the card does not show the whole command: %q", tt.Texts())
	}
	// The task past six lines, on a card of its own: in a batch's list its
	// toggle may be past the list's end.
	m.Pending = []Request{spawnRequest(t, tt.Now(), "spawn-others")}
	tt.Frame()
	tt.Advance(tok.Card.ArmDelay)
	tt.Frame()
	const tail = "- table 11: keep the columns, rewrite the indexes"
	if strings.Contains(strings.Join(tt.Texts(), "\n"), tail) {
		t.Fatal("a long task shows whole, unopened")
	}
	if err := tt.Click(tx.CardWhyMore()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !m.Pending[0].Confirm.Spawn[0].Open || !tt.HasText(tx.CardWhyLess()) {
		t.Fatal("the toggle did not open the long task")
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), tail) {
		t.Fatal("the opened task does not show its end")
	}
}

// TestSpawnCardShowsTheContract: a delegation's card says what it may write and
// which checks its parent runs on what it did (ADR-0077), neither of which its task
// may show; one that may write nothing says so, and a child that is no delegation has
// neither.
func TestSpawnCardShowsTheContract(t *testing.T) {
	tx := locales.In("en")
	tt, m, tok := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		r := spawnRequest(t, now, "spawn-send")
		r.Arrived = now
		m.Pending = []Request{r}
		return m
	})
	tt.Frame()
	tt.Advance(tok.Card.ArmDelay)
	tt.Frame()
	for _, s := range []string{tx.CardSpawnWrites(), "src/lib/server/search.ts\nsrc/lib/server/search.test.ts", tx.CardSpawnChecks(), "npm test -- search"} {
		if !tt.HasText(s) {
			t.Fatalf("no %q on the card: %q", s, tt.Texts())
		}
	}
	// The command as it runs, every space kept.
	m.Pending[0].Confirm.Spawn[0].Checks = []string{"test -f 'a  b'"}
	tt.Frame()
	if !tt.HasText("test -f 'a  b'") {
		t.Fatalf("the check is not shown as it runs: %q", tt.Texts())
	}
	m.Pending[0].Confirm.Spawn[0].Writes, m.Pending[0].Confirm.Spawn[0].Checks = nil, nil
	tt.Frame()
	if !tt.HasText(tx.CardSpawnReadOnly()) || tt.HasText(tx.CardSpawnChecks()) {
		t.Fatalf("a read-only delegation without checks: %q", tt.Texts())
	}
	m.Pending = []Request{spawnRequest(t, tt.Now(), "spawn-one")}
	tt.Frame()
	if tt.HasText(tx.CardSpawnWrites()) || tt.HasText(tx.CardSpawnReadOnly()) {
		t.Fatal("a child that is no delegation shows a contract")
	}
}

// TestSpawnCardOpensTheWholeSystem opens a system prompt past the limit a task
// stops at, on the card: it is what runs, so its end shows.
func TestSpawnCardOpensTheWholeSystem(t *testing.T) {
	tx := locales.In("en")
	const tail = "the last rule of the system prompt"
	long := strings.Repeat("a rule of the system prompt\n", CopyPreviewRunes/20) + tail
	tt, m, tok := run(t, func(now time.Time) *Model {
		m := mainModel(t, "en", now, false)
		r := spawnRequest(t, now, "spawn-others")
		r.Arrived = now
		r.Confirm.Spawn[0].System = long
		m.Pending = []Request{r}
		return m
	})
	tt.Frame()
	tt.Advance(tok.Card.ArmDelay)
	tt.Frame()
	if strings.Contains(strings.Join(tt.Texts(), "\n"), tail) {
		t.Fatal("a long system prompt shows whole, unopened")
	}
	if err := tt.Click(tx.CardWhyMore()); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !m.Pending[0].Confirm.Spawn[0].SystemOpen {
		t.Fatal("the first toggle is not the system prompt's")
	}
	if !strings.Contains(strings.Join(tt.Texts(), "\n"), tail) {
		t.Fatal("the opened system prompt does not show its end")
	}
}

// TestSpawnPromptOf checks what a card keeps of a task: a task past the limit
// is cut, says so, and is still searched whole for invisible characters.
func TestSpawnPromptOf(t *testing.T) {
	long := strings.Repeat("x", CopyPreviewRunes+7) + "‮"
	p := spawnPromptOf(long)
	if p.rest != 8 || p.count != CopyPreviewRunes+8 {
		t.Fatalf("rest %d, count %d", p.rest, p.count)
	}
	if p.hidden != 1 {
		t.Fatalf("hidden %d past the limit, want 1", p.hidden)
	}
	if !strings.HasSuffix(p.open, "…") {
		t.Fatalf("a cut task does not say so: %q", p.open[len(p.open)-8:])
	}
	if short := spawnPromptOf("a task\n"); short.rest != 0 || short.cut || short.hidden != 0 {
		t.Fatalf("a short task: %+v", short)
	}
}

func TestSpawnActivityTitles(t *testing.T) {
	tx := locales.In("en")
	for _, tc := range []struct {
		a    Activity
		want string
	}{
		{Activity{Kind: ActSpawn, Count: 3}, "Started 3 sub-agents"},
		{Activity{Kind: ActSpawn, Count: 1}, "Started 1 sub-agent"},
		{Activity{Kind: ActSpawn, Count: 2, Failed: 1}, "Started 2 of 3 sub-agents"},
		{Activity{Kind: ActSpawn, Error: "limit_reached"}, "Sub-agents not started · too many sub-agents"},
	} {
		if got := activityTitle(tx, tc.a); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.a, got, tc.want)
		}
	}
	// A decided card's summary says how many, not "0" and not an empty target.
	q := &Confirm{Method: ConfirmSpawn, Spawn: make([]SpawnRow, 2)}
	if got := targetText(tx, q); got != tx.CardSpawnCount(2) {
		t.Errorf("target %q", got)
	}
}
