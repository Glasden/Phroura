package app

import (
	"context"
	"path"
	"slices"
	"strings"

	"phroura/internal/chanb"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// The Git tab's writes (ADR-0031): git.run, only ever from the
// user's click in the tab (view.DoGit*), never from an automatic path or
// channel A. A job runs on serve; its end comes as git.job.

// gitWriteState is a diff tab's side of its writes.
type gitWriteState struct {
	// job is the running job's ID, "" for none; jobConn and serveConn identify
	// the app connection and underlying serve instance it runs on; repo is the
	// worktree the last job was started in, which the tab may have turned from
	// since (retargetDiff). cancel says Stop was pressed before git.run
	// answered with the ID.
	job       string
	jobConn   *connection
	serveConn *proto.Conn
	repo      string
	cancel    bool
	// amend says the last commit amends; message is its message, which
	// "Run in terminal" commits again; paths are the files it staged
	// first, nil for none, which the terminal stages again too.
	amend   bool
	message string
	paths   []string
	// The original target of a branch deletion, for "Delete anyway".
	deleteBranch, deleteHead string
	// amendHead is the commit Amendable was found for, "" for none yet;
	// amendBusy says it is being found.
	amendHead string
	amendBusy bool
}

// gitBusyReason is the view's reason for a write refused as another runs
// in the repository.
const gitBusyReason = "busy"

func (a *App) gitAction(act view.Action) {
	if doc, ok := a.rightTabs[act.Tab].(*changeDoc); ok {
		if act.Kind == view.DoGitHunk {
			a.gitChangeHunk(doc, act)
		}
		return
	}
	tab, _ := a.rightTabs[act.Tab].(*diffTab)
	if tab == nil {
		return
	}
	tab.auto = false
	d := tab.diff
	switch act.Kind {
	case view.DoGitDismiss:
		if d.Job != nil && d.Job.State != view.GitJobRunning {
			d.Job = nil
		}
		return
	case view.DoGitCancel:
		a.cancelGit(tab)
		return
	case view.DoGitTerminal:
		a.gitTerminal(tab)
		return
	case view.DoGitAmend:
		a.amendMessage(tab)
		return
	}
	// The click was in the worktree the tab still shows.
	if d.Repo == "" || act.Dir != d.Repo || tab.gitRunning() {
		return
	}
	if p := gitBranchParams(act); p.Op != "" {
		if d.Runs {
			a.runGitAction(tab, p)
		}
		return
	}
	if !d.Write || !d.Split || d.Compare != nil {
		return
	}
	p := proto.GitRunParams{Repo: d.Repo}
	switch act.Kind {
	case view.DoGitStage, view.DoGitUnstage, view.DoGitDiscard:
		if act.Changes == nil || len(*act.Changes) == 0 {
			return
		}
		p.Op = map[view.ActionKind]string{view.DoGitStage: proto.GitRunStage, view.DoGitUnstage: proto.GitRunUnstage, view.DoGitDiscard: proto.GitRunDiscard}[act.Kind]
		seen := map[string]bool{}
		add := func(list *[]string, p string) {
			if p != "" && !seen[p] {
				seen[p] = true
				*list = append(*list, p)
			}
		}
		for _, f := range *act.Changes {
			switch {
			case act.Kind == view.DoGitDiscard && f.Status == '?':
				add(&p.Untracked, f.Path)
			case act.Kind == view.DoGitUnstage:
				// A rename leaves the index by both its paths.
				add(&p.Paths, f.Path)
				add(&p.Paths, f.Old)
			default:
				add(&p.Paths, f.Path)
			}
		}
	case view.DoGitHunk:
		h := act.Hunk
		f, ok := selectedDiff(d)
		// The hunk is the shown body's: its file, its group. Its lines are
		// of the versions it was shown in, which it gives back: a dialog
		// may have stayed open while the body was read again, and serve
		// then says changed instead of writing other lines.
		if h == nil || !ok || f.Path != act.Path || tab.bodyPath != f.Path || tab.bodyStaged != f.Staged || !d.Body.Hunks ||
			h.OldID == "" || h.NewID == "" || f.Staged != (h.Op == proto.GitRunUnstage) {
			return
		}
		p = gitHunkParams(d.Repo, f.Path, h)
	case view.DoGitCommit:
		box := &d.Commit
		p.Op, p.Message, p.Amend = proto.GitRunCommit, strings.TrimRight(box.Message, " \t\n"), box.Amend && box.Amendable
		staged := slices.ContainsFunc(d.Files, func(f view.DiffFile) bool { return f.Staged && f.Status != 'U' })
		if !staged && !p.Amend {
			// Nothing staged: all the files listed, as the button said.
			for _, f := range d.Files {
				if !f.Staged && f.Status != 'U' {
					p.Paths = append(p.Paths, f.Path)
				}
			}
		}
		tab.write.amend, tab.write.message, tab.write.paths = p.Amend, p.Message, p.Paths
	default:
		return
	}
	a.runGitAction(tab, p)
}

func (a *App) gitChangeHunk(doc *changeDoc, act view.Action) {
	ch, tab, h := doc.change, doc.git, act.Hunk
	if h == nil || !ch.Write || !ch.Split || ch.Gone || ch.File.Status == 'U' ||
		act.Dir != ch.Repo || ch.Repo != tab.diff.Repo || act.Path != ch.File.Path ||
		!ch.Body.Hunks || h.OldID == "" || h.NewID == "" || h.OldID != ch.Body.OldID || h.NewID != ch.Body.NewID ||
		ch.File.Staged != (h.Op == proto.GitRunUnstage) || tab.gitRunning() {
		return
	}
	tab.auto = false
	a.runGitAction(tab, gitHunkParams(ch.Repo, ch.File.Path, h))
}

func gitHunkParams(repo, file string, h *view.GitHunkRef) proto.GitRunParams {
	return proto.GitRunParams{
		Repo: repo, Op: h.Op, Path: file,
		Hunk:     &proto.GitHunk{OldStart: h.OldStart, OldEnd: h.OldEnd, NewStart: h.NewStart, NewEnd: h.NewEnd},
		Versions: &proto.GitVersions{Old: h.OldID, New: h.NewID},
	}
}

func (a *App) runGitAction(tab *diffTab, p proto.GitRunParams) {
	if p.Validate() != nil {
		a.logf("git write refused: invalid params for %s", p.Op)
		return
	}
	a.runGit(tab, p)
}

// diffWritable enables git.run according to serve's git version, and limits
// file and commit writes to a grouped working-tree listing. UI thread.
func (a *App) diffWritable(tab *diffTab, serve *chanb.Client, head *string) {
	hello, _ := serve.Hello()
	tab.diff.Runs = proto.GitRunSupported(hello.Git)
	tab.diff.Write = tab.diff.Runs && tab.lastSplit && tab.diff.Compare == nil
	if tab.diff.Write {
		a.checkAmendable(tab, head)
	}
}

// gitRunning says a write of the tab's runs.
func (tab *diffTab) gitRunning() bool {
	return tab.write.job != "" || tab.diff.Job != nil && tab.diff.Job.State == view.GitJobRunning
}

// runGit starts p as a job and shows it running.
func (a *App) runGit(tab *diffTab, p proto.GitRunParams) {
	c := a.current
	if c == nil || !a.live(c) || c.serveClient() == nil {
		return
	}
	serve := c.serveClient()
	job := &view.GitJob{Op: p.Op, State: view.GitJobRunning, Started: a.now(), Exit: -1}
	tab.diff.Job = job
	tab.write.repo, tab.write.cancel = p.Repo, false
	if p.Op == proto.GitRunBranchDelete {
		tab.write.deleteBranch, tab.write.deleteHead = p.Branch, p.Head
	}
	lost := c.gitLost
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		r, serveConn, err := serve.GitRunConn(ctx, p)
		a.o.Platform.Post(func() {
			if a.rightTabs[tab.id] != tab || tab.diff.Job != job {
				return
			}
			if err != nil || !a.live(c) {
				job.State = view.GitJobFailed
				if e, ok := proto.AsError(err); ok && e.Code == proto.CodeBusy {
					job.Reason = gitBusyReason
				}
				a.logf("git write failed to start (%s)", codeReason(err))
				return
			}
			if c.gitLost != lost {
				// Serve ended after answering, and its jobs were given up
				// before this one was known: it went with them.
				job.State = view.GitJobLost
				tab.dirtyAll = true
				return
			}
			tab.write.job, tab.write.jobConn, tab.write.serveConn = r.Job, c, serveConn
			if a.gitJobs == nil {
				a.gitJobs = map[string]*diffTab{}
			}
			a.gitJobs[r.Job] = tab
			if early, ok := a.gitEarly[r.Job]; ok {
				delete(a.gitEarly, r.Job)
				a.gitJobEnded(c, early)
				return
			}
			if tab.write.cancel {
				a.cancelGit(tab)
			}
		})
	})
}

// gitJobEnded is a git.job: the tab of the job shows how it went and lists
// its changes anew. UI thread.
func (a *App) gitJobEnded(c *connection, j proto.GitJob) {
	if a.worktreeJobEnded(c, j) {
		return
	}
	tab := a.gitJobs[j.Job]
	if tab == nil || tab.write.jobConn != c {
		// Before git.run's answer: they race (chanb). Kept until it comes,
		// within reason.
		if a.live(c) {
			if a.gitEarly == nil {
				a.gitEarly = map[string]proto.GitJob{}
			}
			if len(a.gitEarly) < 16 {
				a.gitEarly[j.Job] = j
			}
		}
		return
	}
	delete(a.gitJobs, j.Job)
	tab.write.job, tab.write.jobConn, tab.write.serveConn, tab.write.cancel = "", nil, nil, false
	stillOpen := a.rightTabs[tab.id] == tab
	if !stillOpen || tab.write.repo != tab.diff.Repo {
		if gitBranchOrSync(j.Op) {
			a.refreshProjectWorktrees(c, tab.write.repo, true)
		}
	}
	if !stillOpen {
		return
	}
	if tab.write.repo != tab.diff.Repo {
		// The tab turned to another worktree while it ran: how it went
		// there is not this one's.
		if tab.diff.Job != nil && tab.diff.Job.State == view.GitJobRunning {
			tab.diff.Job = nil
		}
		return
	}
	job := tab.diff.Job
	if job == nil || job.State != view.GitJobRunning {
		job = &view.GitJob{Op: j.Op}
		tab.diff.Job = job
	}
	job.Reason, job.ServeEnv, job.Output, job.Cut, job.Exit = j.Reason, j.Env == proto.GitEnvServe, j.Output, j.OutputTruncated, -1
	if j.Exit != nil {
		job.Exit = *j.Exit
	}
	switch j.State {
	case proto.GitJobDone:
		job.State = view.GitJobDone
	case proto.GitJobCanceled:
		job.State = view.GitJobCanceled
	default:
		job.State = view.GitJobFailed
	}
	if job.State == view.GitJobDone && j.Commit != nil && proto.ValidGitRevision(j.Commit.Hash) {
		job.Hash, job.Files = j.Commit.Hash, max(0, j.Commit.Files)
	}
	if b := j.Branch; b != nil && proto.ValidGitBranch(b.Name) && b.Hash != "" && proto.ValidGitRevision(b.Hash) {
		job.Branch, job.BranchHash = b.Name, b.Hash
	}
	if job.Op == proto.GitRunBranchDelete && job.State == view.GitJobFailed && j.Reason == proto.GitJobUnmerged {
		job.Branch, job.BranchHash = tab.write.deleteBranch, tab.write.deleteHead
	}
	if p := j.Push; p != nil && validGitPush(p.Remote, p.Branch, p.Ref) {
		job.Push = &view.GitPush{Remote: p.Remote, Branch: p.Branch, Ref: p.Ref, SetUpstream: p.SetUpstream}
	}
	if j.Reason == proto.GitJobPushed {
		// Pushed since it was found amendable: find out again.
		tab.diff.Commit.Amendable, tab.diff.Commit.Amend, tab.write.amendHead = false, false, ""
	}
	if job.State == view.GitJobDone && job.Op == proto.GitRunCommit {
		box := &tab.diff.Commit
		if strings.TrimRight(box.Message, " \t\n") == tab.write.message {
			box.Message = ""
		}
		box.Amend = false
	}
	// "Run in terminal" asks for the passphrase signing wants, or runs the
	// hooks where the login shell's environment is.
	job.Terminal = job.State == view.GitJobFailed && job.Op == proto.GitRunCommit && a.tmuxAvailable &&
		(job.Reason == proto.GitJobSign || job.ServeEnv && job.Reason == "")
	if proto.GitRunSync(job.Op) {
		job.Terminal = job.State == view.GitJobFailed && j.Exit != nil && j.Reason != proto.GitJobDiverged && a.tmuxAvailable &&
			(job.Op != proto.GitRunPush || job.Push != nil)
	}
	if gitBranchOrSync(job.Op) {
		// The branches were read for the popover, which may still be
		// open: read them again rather than leave it empty.
		read := tab.diff.Refs.Branches != nil || tab.refsBusy
		tab.invalidateRefs()
		if read {
			defer a.readRefs(tab)
		}
		tab.refreshGitState = true
		if tab.diff.History.State == view.HistoryFailed {
			tab.diff.History.State = view.HistoryUnread
		}
	}
	a.logf("git job %s ended: %s", j.Op, j.State)
	// What it changed shows now, not at the next refresh.
	tab.dirtyAll = true
	tab.next = tab.next.AddDate(-1, 0, 0)
	tab.stopTimer()
	a.requestDiff(tab)
}

// gitJobsLost ends the jobs on c, whose serve ended before they did: how
// they went is not known. UI thread.
func (a *App) gitJobsLost(c *connection) {
	c.gitLost++
	a.worktreeJobsLost(c)
	if !a.gitRunSupported(c) {
		for _, registered := range a.rightTabs {
			if tab, ok := registered.(*diffTab); ok && tab.connection == c {
				tab.diff.Write, tab.diff.Runs = false, false
			}
		}
	}
	for id, tab := range a.gitJobs {
		if tab.write.jobConn != c {
			continue
		}
		delete(a.gitJobs, id)
		tab.write.job, tab.write.jobConn, tab.write.serveConn, tab.write.cancel = "", nil, nil, false
		if j := tab.diff.Job; j != nil && j.State == view.GitJobRunning {
			j.State = view.GitJobLost
		}
		tab.dirtyAll = true
	}
	clear(a.gitEarly)
}

// cancelGit stops the tab's running job; it then ends as canceled. Before
// git.run has answered with its ID, it is stopped as soon as it does.
func (a *App) cancelGit(tab *diffTab) {
	id, c, serveConn := tab.write.job, tab.write.jobConn, tab.write.serveConn
	if id == "" && a.cancelWorktreeGit(tab) {
		return
	}
	if id == "" && tab.diff.Job != nil && tab.diff.Job.State == view.GitJobRunning {
		tab.write.cancel = true
		return
	}
	if id == "" || c == nil || !a.live(c) || c.serveClient() == nil {
		return
	}
	serve := c.serveClient()
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		if err := serve.GitCancelConn(ctx, serveConn, id); err != nil {
			a.logf("git cancel failed (%s)", codeReason(err))
		}
	})
}

// gitTerminal retries a failed job in a new session in its worktree, where
// git can prompt for credentials (ADR-0031). For a commit, its message and
// the paths to stage first go in files so the command fits on one line.
func (a *App) gitTerminal(tab *diffTab) {
	d, c := tab.diff, a.current
	if d.Job == nil || !d.Job.Terminal || d.Repo == "" || tab.write.repo != d.Repo || c == nil || !a.live(c) {
		return
	}
	if proto.GitRunSync(d.Job.Op) {
		a.startGitTerminal(d.Repo, gitSyncTerminalInput(d.Job.Op, d.Job.Push))
		return
	}
	if d.Job.Op != proto.GitRunCommit || c.files == nil || tab.write.message == "" {
		return
	}
	root, message, amend, paths := d.Repo, tab.write.message, tab.write.amend, tab.write.paths
	day := a.now().Format("20060102")
	stamp := a.now().Format("150405.000000000")
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, fileReadTimeout)
		defer cancel()
		file, list := "", ""
		home, err := c.files.Home(ctx)
		if err == nil {
			dir := path.Join(home, proto.UploadsDir, day)
			if err = c.files.MkdirAll(ctx, dir); err == nil {
				file = path.Join(dir, "commit-message-"+stamp+".txt")
				err = c.files.WriteFile(ctx, file, []byte(message+"\n"))
			}
			if err == nil && len(paths) > 0 {
				list = path.Join(dir, "commit-paths-"+stamp+".txt")
				err = c.files.WriteFile(ctx, list, []byte(strings.Join(paths, "\x00")+"\x00"))
			}
		}
		a.o.Platform.Post(func() {
			if err != nil || !a.live(c) {
				a.logf("git terminal: writing the message failed (%s)", codeReason(err))
				return
			}
			a.startGitTerminal(root, gitTerminalInput(file, list, amend))
		})
	})
}

func (a *App) startGitTerminal(root, input string) {
	if input == "" || !proto.ValidInputLine(input) {
		return
	}
	project := path.Base(root)
	for _, g := range a.m.Groups {
		if g.Dir == root {
			project = g.Project
		}
	}
	a.makeSession(view.Action{Kind: view.DoNewSession, Project: project, Dir: root}, input, false)
}

// gitTerminalInput is the line "Run in terminal" types: the commit with
// its message from file, amending or not. The job staged the listed files
// before committing, and may have failed doing so: with list, the file of
// those paths, the terminal stages the same ones again first, as serve
// does (protocol §6.8): by the list, names literal.
func gitTerminalInput(file, list string, amend bool) string {
	input := ""
	if list != "" {
		input = "git --literal-pathspecs add -A --pathspec-from-file=" + shellQuote(list) + " --pathspec-file-nul && "
	}
	input += "git commit "
	if amend {
		input += "--amend "
	}
	return input + "-F " + shellQuote(file)
}

// amendMessage fills the commit box with the last commit's message as the
// user turns Amend on with nothing written.
func (a *App) amendMessage(tab *diffTab) {
	d, c := tab.diff, a.current
	if d.Repo == "" || c == nil || !a.live(c) || c.serveClient() == nil || strings.TrimSpace(d.Commit.Message) != "" {
		return
	}
	serve, repo := c.serveClient(), d.Repo
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		r, err := serve.GitLog(ctx, proto.GitLogParams{Repo: repo, Limit: 1, Body: true})
		a.o.Platform.Post(func() {
			if a.rightTabs[tab.id] != tab || !a.live(c) || err != nil || len(r.Commits) != 1 || !d.Commit.Amend || strings.TrimSpace(d.Commit.Message) != "" {
				return
			}
			message := r.Commits[0].Subject
			if b := r.Commits[0].Body; b != nil && strings.TrimSpace(*b) != "" {
				message += "\n\n" + strings.TrimRight(*b, "\n")
			}
			d.Commit.Message = message
		})
	})
}

// checkAmendable finds out whether the commit at head can be amended: no
// remote branch has it (no force push, ADR-0031). Once a commit.
func (a *App) checkAmendable(tab *diffTab, head *string) {
	d, c := tab.diff, a.current
	if head == nil {
		d.Commit.Amendable, tab.write.amendHead = false, ""
		return
	}
	if tab.write.amendHead == *head || tab.write.amendBusy || c == nil || !a.live(c) || c.serveClient() == nil {
		return
	}
	serve, repo, at := c.serveClient(), d.Repo, *head
	tab.write.amendBusy = true
	a.worker(func() {
		ctx, cancel := context.WithTimeout(c.ctx, chanb.CallTimeout)
		defer cancel()
		amendable := false
		r, err := serve.GitLog(ctx, proto.GitLogParams{Repo: repo, Rev: at, Limit: 1})
		if err == nil && len(r.Commits) == 1 {
			// local is left out where there are no remote branches at all.
			amendable = r.Commits[0].Local
			if !amendable {
				refs, e := serve.GitRefs(ctx, proto.GitRefsParams{Repo: repo})
				err, amendable = e, e == nil && len(refs.Remotes) == 0
			}
		}
		a.o.Platform.Post(func() {
			if a.rightTabs[tab.id] != tab {
				return
			}
			tab.write.amendBusy = false
			if err != nil || d.Repo != repo {
				return
			}
			tab.write.amendHead, d.Commit.Amendable = at, amendable
		})
	})
}

// gitAgentsChanged has each Git tab say whether an agent is at work in its
// worktree: a session running, whose agent last said it works there.
func (a *App) gitAgentsChanged() {
	for _, registered := range a.rightTabs {
		tab, ok := registered.(*diffTab)
		if !ok {
			continue
		}
		here := false
		for _, st := range a.statuses {
			if st.state == proto.StateRunning && st.cwd != "" && diffWorktreeOf(tab.diff, st.cwd) == tab.diff.Repo {
				here = true
				break
			}
		}
		tab.diff.AgentHere = here
	}
}

// diffWorktreeOf is the worktree of d's repository that dir lies in: the
// deepest that holds it, "" for none.
func diffWorktreeOf(d *view.Diff, dir string) string {
	found := ""
	roots := []string{d.Repo}
	for _, w := range d.Worktrees {
		roots = append(roots, w.Path)
	}
	for _, root := range roots {
		if root != "" && (dir == root || strings.HasPrefix(dir, strings.TrimSuffix(root, "/")+"/")) && len(root) > len(found) {
			found = root
		}
	}
	return found
}
