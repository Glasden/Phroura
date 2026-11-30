package view

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"phroura/internal/proto"
	"phroura/internal/ui/icons"
	"phroura/internal/ui/locales"
	"phroura/internal/ui/theme"
	"phroura/internal/ui/uitest"
	"phroura/internal/ui/widget"
)

func worktreeTestModel(t testing.TB, loc string, now time.Time) *Model {
	t.Helper()
	const (
		mainPath    = "/home/dev/atlas-web"
		managedPath = "/home/dev/atlas-web/.phroura/worktrees/feat-auth"
		hotfixPath  = "/home/dev/atlas-web-hotfix"
	)
	m := mainModel(t, "en", now, false)
	projectsModel("en", m)
	m.Shown = "ph-atlas-1"
	m.Groups = []Group{
		{
			Project:       "atlas-web",
			Dir:           mainPath,
			Pinned:        true,
			CanWorktree:   true,
			DefaultBranch: "main",
			Worktrees: []ProjectWorktree{
				{Path: mainPath, Name: "atlas-web", Branch: "main", Main: true, Base: "main"},
				{Path: managedPath, Name: "feat-auth", Branch: "feat-auth", Managed: true, Base: "main", BaseKnown: true, BaseAhead: 0, Changes: 0},
				{Path: hotfixPath, Name: "atlas-web-hotfix", Branch: "hotfix", Managed: false, Base: "main", BaseKnown: true, BaseAhead: 3, Changes: 2},
			},
			SessionWorktrees: map[string]string{
				"ph-atlas-1": mainPath,
				"ph-atlas-2": hotfixPath,
			},
			Sessions: []widget.Session{
				{Name: "ph-atlas-1", Icon: icons.Claude, State: widget.SessionRunning, Title: "API auth endpoints"},
				{Name: "ph-atlas-2", Icon: AgentInfoOf(proto.AgentCodex).Icon, State: widget.SessionIdle, Title: "Hotfix caching"},
			},
		},
	}
	if d := m.Right.Tabs[1].Diff; d != nil {
		d.Write = true
		d.Split = true
		d.Repo = hotfixPath
		d.Branch = "hotfix"
		d.Worktrees = []DiffWorktree{
			{Path: mainPath, Branch: "main", Main: true, Base: "main", Changes: 0, Sessions: 1},
			{Path: managedPath, Branch: "feat-auth", Managed: true, Base: "main", BaseKnown: true, BaseAhead: 0, Changes: 0, Sessions: 0},
			{Path: hotfixPath, Branch: "hotfix", Managed: false, Base: "main", BaseKnown: true, BaseAhead: 3, Changes: 2, Sessions: 1},
		}
	}
	return m
}

func TestWorktreeSidebarZeroNoiseAndGrouped(t *testing.T) {
	tx := locales.In("en")
	// 1. Single-worktree group renders identically without subheaders or badges.
	var actions []Action
	ttZero, mZero, _ := run(t, func(now time.Time) *Model {
		m := worktreeTestModel(t, "en", now)
		m.Groups[0].Worktrees = nil
		m.Groups[0].SessionWorktrees = nil
		m.Do = func(a Action) { actions = append(actions, a) }
		return m
	})
	ttZero.Frame()
	if ttZero.HasText("feat-auth") || ttZero.HasText(tx.WorktreeMerged("main")) {
		t.Fatalf("single-worktree sidebar leaked worktree subheaders: %v", ttZero.Texts())
	}
	_ = mZero

	// 2. Multi-worktree project renders subheaders, badges, idle empty state, and actions.
	for _, env := range []uitest.Env{
		{Dark: true, Locale: "zh-Hans"},
		{Dark: false, Locale: "zh-Hans"},
		{Dark: true, Locale: "en"},
		{Dark: false, Locale: "en"},
	} {
		t.Run(env.String(), func(t *testing.T) {
			ltx := locales.In(env.Locale)
			var got []Action
			var m *Model
			tt := uitest.New(t, env, 1180, 740, func(c *ui.Context, _ *theme.Tokens) {
				if m == nil {
					m = worktreeTestModel(t, env.Locale, time.Date(2026, 4, 15, 14, 0, 0, 0, time.UTC))
					m.Do = func(a Action) { got = append(got, a) }
				}
				Window(c, m)
			})
			wants := []string{
				"main",
				"feat-auth",
				ltx.WorktreeMerged("main"),
				"hotfix",
				ltx.WorktreeDirtyCount(2),
			}
			if !strings.EqualFold("main", ltx.WorktreeMainBadge()) {
				wants = append(wants, ltx.WorktreeMainBadge())
			}
			for _, want := range wants {
				if !tt.HasText(want) {
					t.Errorf("missing %q in sidebar texts %v", want, tt.Texts())
				}
			}
			uitest.Save(t, tt, "worktree-sidebar-"+env.String())

			if env == (uitest.Env{Dark: true, Locale: "en"}) {
				if err := tt.RightClick("feat-auth"); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				tt.Frame()
				if err := tt.Click(ltx.WorktreeMenuChanges()); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if !slices.Contains(got, Action{Kind: DoOpenChanges, Dir: "/home/dev/atlas-web/.phroura/worktrees/feat-auth"}) {
					t.Fatalf("View changes action mismatch: %+v", got)
				}

				got = nil
				if err := tt.RightClick("feat-auth"); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				tt.Frame()
				if err := tt.Click(ltx.WorktreeMenuRemove()); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				if !m.forms.worktree.removeOpen {
					t.Fatal("Remove worktree dialog did not open from context menu")
				}
				// Clean merged worktree defaults to deleting branch and non-forced Remove.
				if !tt.HasText(ltx.WorktreeRemoveAction()) || tt.HasText(ltx.WorktreeRemoveForceAction()) {
					t.Fatalf("clean worktree remove button wrong: %v", tt.Texts())
				}
			}
		})
	}
}

func TestWorktreeNewDialogAndValidation(t *testing.T) {
	for _, env := range []uitest.Env{
		{Dark: true, Locale: "zh-Hans"},
		{Dark: true, Locale: "en"},
	} {
		t.Run(env.String(), func(t *testing.T) {
			tx := locales.In(env.Locale)
			var got []Action
			var m *Model
			tt := uitest.New(t, env, 1180, 740, func(c *ui.Context, _ *theme.Tokens) {
				if m == nil {
					m = worktreeTestModel(t, env.Locale, time.Date(2026, 4, 15, 14, 0, 0, 0, time.UTC))
					m.Do = func(a Action) { got = append(got, a) }
				}
				Window(c, m)
			})
			// Open New Session popover via the terminal tab bar "+".
			if err := tt.Click(tx.SidebarNewSession()); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			tt.Frame()
			if !tt.HasText(tx.WorktreeLabel()) || !tt.HasText(tx.WorktreeNew()) {
				t.Fatalf("New Session popover missing Worktree selector: %v", tt.Texts())
			}

			// Open New Worktree dialog from "+ New worktree…".
			if err := tt.Click(tx.WorktreeNew()); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			tt.Frame()
			if !m.forms.worktree.newOpen || !tt.HasText(tx.WorktreeNewTitle()) {
				t.Fatal("New Worktree dialog did not open")
			}

			// Invalid name shows validation hint and does not submit on Enter.
			tt.Type("-bad")
			tt.Frame()
			if !tt.HasText(tx.WorktreeNameInvalid()) {
				t.Fatalf("expected invalid name hint, got %v", tt.Texts())
			}
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			if len(got) != 0 || !m.forms.worktree.newOpen {
				t.Fatalf("invalid name submitted: %+v", got)
			}

			// Clear and enter duplicate name -> duplicate hint.
			tt.Key(ui.Ctrl, ui.KeyA)
			tt.Key(0, ui.KeyBackspace)
			tt.Type("feat-auth")
			tt.Frame()
			if !tt.HasText(tx.WorktreeNameTaken("feat-auth")) {
				t.Fatalf("expected taken name hint, got %v", tt.Texts())
			}

			// Clear and enter valid name.
			tt.Key(ui.Ctrl, ui.KeyA)
			tt.Key(0, ui.KeyBackspace)
			tt.Type("feat-search")
			tt.Frame()
			if !tt.HasText(tx.WorktreePathPreview("/home/dev/atlas-web/.phroura/worktrees/feat-search")) {
				previewMissing := true
				for _, txt := range tt.Texts() {
					if strings.Contains(txt, ".phroura/worktrees/feat-search") {
						previewMissing = false
						break
					}
				}
				if previewMissing {
					t.Fatalf("missing path preview in %v", tt.Texts())
				}
			}
			uitest.Save(t, tt, "worktree-new-dialog-"+env.String())

			if err := tt.Click(tx.WorktreeCreateAction()); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if len(got) != 1 || got[0].Kind != DoNewWorktree || got[0].Name != "feat-search" ||
				got[0].Dir != "/home/dev/atlas-web" || got[0].Project != "atlas-web" || !got[0].On {
				t.Fatalf("DoNewWorktree action = %+v", got)
			}
		})
	}
}

func TestWorktreeRemoveDialogRisksAndForceSafeguard(t *testing.T) {
	for _, env := range []uitest.Env{
		{Dark: true, Locale: "zh-Hans"},
		{Dark: false, Locale: "zh-Hans"},
		{Dark: true, Locale: "en"},
		{Dark: false, Locale: "en"},
	} {
		t.Run(env.String(), func(t *testing.T) {
			tx := locales.In(env.Locale)
			var got []Action
			var m *Model
			tt := uitest.New(t, env, 1180, 740, func(c *ui.Context, _ *theme.Tokens) {
				if m == nil {
					m = worktreeTestModel(t, env.Locale, time.Date(2026, 4, 15, 14, 0, 0, 0, time.UTC))
					m.Do = func(a Action) { got = append(got, a) }
				}
				Window(c, m)
			})
			hotfixWT := DiffWorktree{
				Path:      "/home/dev/atlas-web-hotfix",
				Branch:    "hotfix",
				Main:      false,
				Managed:   false,
				Base:      "main",
				BaseKnown: true,
				BaseAhead: 3,
				Changes:   2,
				Sessions:  1,
			}
			askRemoveWorktree(m, "/home/dev/atlas-web", "diff-atlas", hotfixWT)
			tt.Frame()
			tt.Frame()

			for _, want := range []string{
				tx.WorktreeRemoveForceHint(),
				tx.WorktreeRiskDirty(2),
				tx.WorktreeRiskUnmergedCommits("hotfix", 3, "main"),
				tx.WorktreeRiskSessions(1),
				tx.WorktreeRemoveForceAction(),
			} {
				if !tt.HasText(want) {
					t.Errorf("missing risk warning %q in %v", want, tt.Texts())
				}
			}
			uitest.Save(t, tt, "worktree-remove-risks-"+env.String())

			// Enter must hit Cancel (initial focus), NEVER Force remove.
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			if len(got) != 0 || m.forms.worktree.removeOpen {
				t.Fatalf("Enter force-removed worktree or stayed open: got=%+v open=%v", got, m.forms.worktree.removeOpen)
			}

			// Reopen and explicitly click Force remove.
			askRemoveWorktree(m, "/home/dev/atlas-web", "diff-atlas", hotfixWT)
			tt.Frame()
			tt.Frame()
			if err := tt.Click(tx.WorktreeRemoveForceAction()); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if len(got) != 1 || got[0].Kind != DoRemoveWorktree || !got[0].On || got[0].Path != "/home/dev/atlas-web-hotfix" {
				t.Fatalf("Force remove action = %+v", got)
			}
		})
	}
}

func TestWorktreeRemoveUnknownMergeStatusRequiresForce(t *testing.T) {
	for _, tc := range []struct {
		name      string
		env       uitest.Env
		base      string
		baseKnown bool
	}{
		{name: "colliding-display-names", env: uitest.Env{Dark: true, Locale: "en"}, base: "origin/main"},
		{name: "missing-base", env: uitest.Env{Locale: "zh-Hans"}, baseKnown: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx := locales.In(tc.env.Locale)
			var m *Model
			var actions []Action
			tt := uitest.New(t, tc.env, 1180, 740, func(c *ui.Context, _ *theme.Tokens) {
				if m == nil {
					m = worktreeTestModel(t, tc.env.Locale, time.Date(2026, 4, 15, 14, 0, 0, 0, time.UTC))
					m.Do = func(a Action) { actions = append(actions, a) }
				}
				Window(c, m)
			})
			wt := DiffWorktree{
				Path: "/repo/.phroura/worktrees/shadow", Branch: "origin/main", Managed: true,
				Base: tc.base, BaseKnown: tc.baseKnown,
			}
			askRemoveWorktree(m, "/repo", "", wt)
			tt.Frame()
			tt.Frame()
			if !tt.HasText(tx.WorktreeRemoveForceAction()) || !tt.HasText(tx.WorktreeRiskBranchUnknown(wt.Branch)) {
				t.Errorf("unknown merge status did not warn and require Force remove: %v", tt.Texts())
			}
			if m.forms.worktree.removeDeleteBranch {
				t.Error("unknown merge status preselected branch deletion")
			}
			uitest.Save(t, tt, "worktree-remove-unknown-"+tc.name)
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			if len(actions) != 0 || m.forms.worktree.removeOpen {
				t.Fatalf("Enter did not cancel: actions=%+v open=%v", actions, m.forms.worktree.removeOpen)
			}
			askRemoveWorktree(m, "/repo", "", wt)
			tt.Frame()
			tt.Frame()
			if err := tt.Click(tx.WorktreeRemoveForceAction()); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if len(actions) != 1 || actions[0].Kind != DoRemoveWorktree || !actions[0].On || actions[0].DeleteBranch {
				t.Fatalf("Force remove emitted %+v", actions)
			}
		})
	}
}

func TestWorktreeGitPopoverActions(t *testing.T) {
	// 1. Single-worktree writable Git tab still shows chooser so "+ New worktree…" is accessible.
	var got []Action
	ttOne, mOne, _ := run(t, func(now time.Time) *Model {
		m := worktreeTestModel(t, "en", now)
		m.Right.Chosen = 1
		d := m.Right.Tabs[1].Diff
		d.Worktrees = d.Worktrees[:1]
		d.Repo = d.Worktrees[0].Path
		m.Do = func(a Action) { got = append(got, a) }
		return m
	})
	_ = mOne
	ttOne.Frame()
	if err := ttOne.Click(locales.In("en").DiffWorktreeChoose()); err != nil {
		t.Fatalf("writable single-worktree Git tab missing chooser: %v", err)
	}
	ttOne.Frame()
	if !ttOne.HasText(locales.In("en").WorktreeNew()) {
		t.Fatalf("writable worktree popover missing New worktree action: %v", ttOne.Texts())
	}

	// 2. Multi-worktree popover shows badges/sessions and saves screenshots.
	for _, env := range []uitest.Env{
		{Dark: true, Locale: "zh-Hans"},
		{Dark: true, Locale: "en"},
	} {
		t.Run(env.String(), func(t *testing.T) {
			tx := locales.In(env.Locale)
			var m *Model
			tt := uitest.New(t, env, 1180, 740, func(c *ui.Context, _ *theme.Tokens) {
				if m == nil {
					m = worktreeTestModel(t, env.Locale, time.Date(2026, 4, 15, 14, 0, 0, 0, time.UTC))
					m.Right.Chosen = 1
				}
				Window(c, m)
			})
			if err := tt.Click(tx.DiffWorktreeChoose()); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			tt.Frame()
			wants := []string{tx.WorktreeNew(), tx.WorktreeMerged("main"), tx.WorktreeSessionsCount(1)}
			if !strings.EqualFold("main", tx.WorktreeMainBadge()) {
				wants = append(wants, tx.WorktreeMainBadge())
			}
			for _, want := range wants {
				if !tt.HasText(want) {
					t.Errorf("Git popover missing %q in %v", want, tt.Texts())
				}
			}
			uitest.Save(t, tt, "worktree-git-popover-"+env.String())
		})
	}
}

func TestWorktreeDetachedRisksExplicitProjectAndMergedDirtySubheader(t *testing.T) {
	tx := locales.In("en")
	now := time.Date(2026, 4, 15, 14, 0, 0, 0, time.UTC)

	// 1. Detached HEAD with ahead commits and unknown merge status both require Force remove and focus Cancel.
	var got []Action
	var m *Model
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 1180, 740, func(c *ui.Context, _ *theme.Tokens) {
		if m == nil {
			m = worktreeTestModel(t, "en", now)
			m.WorktreeSessions = map[string]int{"/home/dev/atlas-web/.phroura/worktrees/feat-auth": 1}
			m.Do = func(a Action) { got = append(got, a) }
		}
		Window(c, m)
	})
	detachedAhead := DiffWorktree{Path: "/home/dev/wt-det", Head: "abcdef12", Base: "main", BaseKnown: true, BaseAhead: 2, Changes: 0}
	askRemoveWorktree(m, "/home/dev/atlas-web", "", detachedAhead)
	tt.Frame()
	tt.Frame()
	if !tt.HasText(tx.WorktreeRiskDetachedCommits(2, "main")) || !tt.HasText(tx.WorktreeRemoveForceAction()) {
		t.Fatalf("detached ahead missing risk/force: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if len(got) != 0 || m.forms.worktree.removeOpen {
		t.Fatalf("Enter force-removed detached worktree: got=%+v open=%v", got, m.forms.worktree.removeOpen)
	}

	// Authoritative WorktreeSessions overrides SessionWorktrees on subagents.
	askRemoveWorktree(m, "/home/dev/atlas-web", "", DiffWorktree{
		Path: "/home/dev/atlas-web/.phroura/worktrees/feat-auth", Branch: "feat-auth", Head: "beef1234",
		Base: "main", BaseKnown: true, BaseAhead: 0, Changes: 0,
	})
	tt.Frame()
	if !tt.HasText(tx.WorktreeRiskSessions(1)) || !tt.HasText(tx.WorktreeRemoveForceAction()) {
		t.Fatalf("missing WorktreeSessions occupancy warning: %v", tt.Texts())
	}
	tt.Click(tx.WorktreeRemoveForceAction())
	tt.Frame()
	if len(got) != 1 || got[0].Head != "beef1234" {
		t.Fatalf("DoRemoveWorktree missing Head check: %+v", got)
	}

	// 2. Explicitly added linked worktree matches its own group first in groupForSessionDir,
	// subdir project uses MainRoot for path preview and HEAD placeholder, and merged+dirty badges both show.
	m.Groups = []Group{
		{
			Project: "repo", Dir: "/repo/src", MainRoot: "/repo", CanWorktree: true, DefaultBranch: "origin/main",
			Worktrees: []ProjectWorktree{
				{Path: "/repo", Branch: "main", Main: true, Base: "origin/main", Changes: 1},
				{Path: "/repo-wt", Branch: "wt/merged-dirty", Base: "origin/main", BaseKnown: true, BaseAhead: 0, Changes: 3},
			},
		},
		{Project: "repo-wt", Dir: "/repo-wt"},
	}
	if grp := m.groupForSessionDir("/repo-wt"); grp == nil || grp.Dir != "/repo-wt" {
		t.Fatalf("explicit linked-worktree group hijacked: %+v", grp)
	}
	f := &newForm{picked: "/repo-wt", dir: "/repo-wt"}
	if opts := m.dirOptions(f); len(opts) != 2 {
		t.Fatalf("dirOptions duplicated explicit picked group: %+v", opts)
	}
	tt.Frame()
	if !tt.HasText(tx.WorktreeMerged("origin/main")) || !tt.HasText(tx.WorktreeDirtyCount(3)) {
		t.Fatalf("merged + dirty worktree lost one badge in %v", tt.Texts())
	}

	askNewWorktree(m, mainPathOfGroup(m.Groups[0]), m.Groups[0].Project, m.Groups[0].DefaultBranch, "", true)
	tt.Frame()
	tt.Frame()
	if m.forms.worktree.newRepo != "/repo" || m.forms.worktree.newBase != "" {
		t.Fatalf("new worktree dialog wrong repo/base: repo=%q base=%q", m.forms.worktree.newRepo, m.forms.worktree.newBase)
	}
	if !slices.ContainsFunc(tt.Texts(), func(s string) bool { return strings.Contains(s, "/repo/.phroura/worktrees/feat-auth") }) {
		t.Fatalf("missing initial MainRoot preview path: %v", tt.Texts())
	}
	tt.Type("sub")
	tt.Frame()
	if !slices.ContainsFunc(tt.Texts(), func(s string) bool { return strings.Contains(s, "/repo/.phroura/worktrees/sub") }) {
		t.Fatalf("missing subdir MainRoot preview path: %v", tt.Texts())
	}
}

func TestWorktreeShadowBranchCollisionAndReadOnlyCapability(t *testing.T) {
	tx := locales.In("en")
	now := time.Date(2026, 4, 15, 14, 0, 0, 0, time.UTC)

	var m *Model
	tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 1180, 740, func(c *ui.Context, _ *theme.Tokens) {
		if m == nil {
			m = worktreeTestModel(t, "en", now)
			m.Groups[0].CanWorktree = false
			for i := range m.Right.Tabs {
				if m.Right.Tabs[i].Diff != nil {
					m.Right.Tabs[i].Diff.Write = false
				}
			}
		}
		Window(c, m)
	})

	// 1. Read-only mode (Git < 2.25): worktree subheaders remain visible, but Remove is disabled and + New worktree… absent.
	if !tt.HasText("feat-auth") || !tt.HasText(tx.WorktreeMerged("main")) {
		t.Fatalf("read-only mode hid worktree subheaders: %v", tt.Texts())
	}
	if err := tt.RightClick("feat-auth"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Frame()
	_ = tt.Click(tx.WorktreeMenuRemove())
	tt.Frame()
	if m.forms.worktree.removeOpen {
		t.Fatal("disabled Remove worktree action opened dialog when CanWorktree is false")
	}

	// 2. Local branch named "origin/main" ahead of remote "origin/main" must trigger Force remove.
	askRemoveWorktree(m, "/repo", "", DiffWorktree{
		Path:      "/repo/.phroura/worktrees/shadow",
		Branch:    "origin/main",
		Head:      "abc1234",
		Base:      "origin/main",
		BaseKnown: true,
		BaseAhead: 2,
		Changes:   0,
	})
	tt.Frame()
	tt.Frame()
	if !tt.HasText(tx.WorktreeRemoveForceAction()) {
		t.Fatalf("shadowed origin/main branch ahead by 2 skipped Force remove: %v", tt.Texts())
	}

	// 3. Long branch/base sharing a 48-char prefix must not collide via truncation before unmerged check.
	prefix := strings.Repeat("a", 50)
	askRemoveWorktree(m, "/repo", "", DiffWorktree{
		Path:      "/repo/.phroura/worktrees/long",
		Branch:    prefix + "-feature",
		Head:      "def5678",
		Base:      prefix + "-main",
		BaseKnown: false,
		Changes:   0,
	})
	tt.Frame()
	tt.Frame()
	if !tt.HasText(tx.WorktreeRemoveForceAction()) {
		t.Fatalf("long prefix-colliding branch skipped Force remove: %v", tt.Texts())
	}
}

// A tree known only by its path (outside a truncated list) has nothing a
// remove could be bound to: no remove entry, and no dialog.
func TestWorktreeRemoveNeedsAnIdentity(t *testing.T) {
	tx := locales.In("en")
	m := &Model{}
	items := worktreeMenuItems(tx, m, ProjectWorktree{Path: "/x/w33", Name: "w33", Changes: -1}, true)
	if last := items[len(items)-1]; last.Label != tx.WorktreeMenuRemove() || !last.Disabled {
		t.Fatalf("remove entry = %+v", last)
	}
	items = worktreeMenuItems(tx, m, ProjectWorktree{Path: "/x/w02", Name: "w02", Branch: "b02", Changes: -1}, true)
	if last := items[len(items)-1]; last.Disabled {
		t.Fatalf("remove entry disabled for a known tree: %+v", last)
	}
	askRemoveWorktree(m, "/x/app", "", DiffWorktree{Path: "/x/w33", Changes: -1})
	if m.forms.worktree.removeOpen {
		t.Fatal("remove dialog opened for a tree without branch or HEAD")
	}
	// Such a tree is not called detached (a detached one has a commit), and
	// its row in the chooser is not blank.
	if got := projectWorktreeTitle(tx, ProjectWorktree{Path: "/x/w33"}); got != tx.WorktreeHeadUnreadable() {
		t.Fatalf("section title = %q", got)
	}
	if got := diffWorktreeLabel(tx, DiffWorktree{Path: "/x/w33"}); got != tx.WorktreeHeadUnreadable() {
		t.Fatalf("chooser label = %q", got)
	}
	if got := diffWorktreeLabel(tx, DiffWorktree{Path: "/x/w34", Head: "0123456789abcdef"}); got != "0123456" {
		t.Fatalf("detached chooser label = %q", got)
	}
}

// TestWorktreeNewSessionOpensPopover checks a worktree's New session here
// (§9.13): its + and menu in the left column, and its menu in a Git tab's
// chooser, open the new-session popover with the worktree chosen. What runs is
// the card the user picks; Enter makes the first on the projects' rows.
func TestWorktreeNewSessionOpensPopover(t *testing.T) {
	const (
		mainPath    = "/home/dev/atlas-web"
		managedPath = "/home/dev/atlas-web/.phroura/worktrees/feat-auth"
		hotfixPath  = "/home/dev/atlas-web-hotfix"
	)
	tx := locales.In("en")
	setup := func(t *testing.T, edit func(*Model)) (*ui.Tester, *Model, *[]Action) {
		t.Helper()
		var got []Action
		var m *Model
		tt := uitest.New(t, uitest.Env{Dark: true, Locale: "en"}, 1180, 740, func(c *ui.Context, _ *theme.Tokens) {
			if m == nil {
				m = worktreeTestModel(t, "en", time.Date(2026, 4, 15, 14, 0, 0, 0, time.UTC))
				m.Do = func(a Action) { got = append(got, a) }
				if edit != nil {
					edit(m)
				}
			}
			Window(c, m)
		})
		tt.Frame()
		return tt, m, &got
	}
	// opened checks that the popover shows, the first card focused, and that
	// nothing was made yet.
	opened := func(t *testing.T, tt *ui.Tester, m *Model, got []Action, dir string) quickEntry {
		t.Helper()
		tt.Frame()
		tt.Frame()
		first := quickEntryOf(&m.Settings, tx, quickFirst(&m.Settings))
		if !tt.HasText(tx.NewSessionRun()) || !tt.Focused(first.newSessionLabel(tx)) {
			t.Fatalf("popover %v, first card focused %v", tt.HasText(tx.NewSessionRun()), tt.Focused(first.newSessionLabel(tx)))
		}
		if len(got) != 0 {
			t.Fatalf("a session was made before a card was chosen: %+v", got)
		}
		if m.forms.form.dir != dir {
			t.Fatalf("popover's directory %q, want %q", m.forms.form.dir, dir)
		}
		return first
	}

	t.Run("sidebar", func(t *testing.T) {
		tt, m, got := setup(t, nil)
		// feat-auth's +: on its label, shown as the pointer comes (ADR-0092).
		hoverText(t, tt, "feat-auth")
		plus, ok := tt.Find(tx.WorktreeNewSessionIn("feat-auth"))
		if !ok || plus.W == 0 {
			t.Fatalf("no + on feat-auth's label (%v, %v): %v", ok, plus, tt.Texts())
		}
		// The pointer comes to the label first: closed, the popover leaves
		// the + out of the way until then.
		clickPlus := func() {
			hoverText(t, tt, "feat-auth")
			tt.ClickAt(plus.X+plus.W/2, plus.Y+plus.H/2)
		}
		clickPlus()
		first := opened(t, tt, m, *got, managedPath)
		uitest.Save(t, tt, "worktree-new-session-sidebar")
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		want := Action{Kind: DoNewSession, Project: "atlas-web", Dir: managedPath, Agent: first.agent()}
		if len(*got) != 1 || (*got)[0] != want {
			t.Fatalf("Enter made %+v, want %+v", *got, want)
		}
		if tt.HasText(tx.NewSessionRun()) {
			t.Fatal("the popover stayed")
		}

		// Another card runs another agent, in the same worktree.
		*got = nil
		clickPlus()
		opened(t, tt, m, *got, managedPath)
		if err := tt.Click("Codex"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		want.Agent = AgentCodex
		if len(*got) != 1 || (*got)[0] != want {
			t.Fatalf("the Codex card made %+v, want %+v", *got, want)
		}

		// The + again closes it.
		*got = nil
		clickPlus()
		opened(t, tt, m, *got, managedPath)
		clickPlus()
		tt.Frame()
		tt.Frame()
		if m.forms.newOpen[newFromWorktree] || len(*got) != 0 {
			t.Fatalf("the + again left the popover %v, made %+v", m.forms.newOpen[newFromWorktree], *got)
		}

		// The header's menu opens it too, for its own worktree.
		if err := tt.RightClick("hotfix"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
		// The menu's first item, a row above View changes: the headers' +
		// buttons have its label too.
		changes, ok := tt.Find(tx.WorktreeMenuChanges())
		browse, ok2 := tt.Find(tx.WorktreeMenuBrowse())
		if !ok || !ok2 {
			t.Fatalf("no menu: %v", tt.Texts())
		}
		*got = nil
		step := browse.Y - changes.Y
		tt.ClickAt(changes.X+changes.W/2, changes.Y+changes.H/2-step)
		opened(t, tt, m, *got, hotfixPath)
		if m.forms.newAt != (worktreeHeadKey{mainPath, hotfixPath}) {
			t.Fatalf("popover opened from %#v, want hotfix's header", m.forms.newAt)
		}
	})

	t.Run("git tab", func(t *testing.T) {
		// No headers in the left column, so that the chooser's are the only
		// worktree actions.
		tt, m, got := setup(t, func(m *Model) {
			m.Groups[0].Worktrees = nil
			m.Groups[0].SessionWorktrees = nil
			m.Right.Chosen = 1
		})
		if err := tt.Click(tx.DiffWorktreeChoose()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
		if err := tt.Click(tx.WorktreeMenuMore()); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
		if err := tt.Click(tx.WorktreeMenuNewSession()); err != nil {
			t.Fatal(err)
		}
		first := opened(t, tt, m, *got, mainPath)
		uitest.Save(t, tt, "worktree-new-session-git")
		if _, ok := m.forms.newAt.(diffNewAt); !ok {
			t.Fatalf("popover opened from %#v, want the Git tab's chooser", m.forms.newAt)
		}
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		want := Action{Kind: DoNewSession, Project: "atlas-web", Dir: mainPath, Agent: first.agent()}
		if len(*got) != 1 || (*got)[0] != want {
			t.Fatalf("Enter made %+v, want %+v", *got, want)
		}
	})
}
