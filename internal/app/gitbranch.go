package app

import (
	"strings"

	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

func gitBranchParams(act view.Action) proto.GitRunParams {
	p := proto.GitRunParams{Repo: act.Dir}
	switch act.Kind {
	case view.DoGitSwitch:
		p.Op, p.Branch = proto.GitRunSwitch, act.Name
	case view.DoGitBranchCreate:
		p.Op, p.Branch, p.Base = proto.GitRunBranchCreate, act.Name, act.Base
		p.Track, p.Switch = act.Track, act.On
	case view.DoGitBranchDelete:
		p.Op, p.Branch, p.Head, p.Force = proto.GitRunBranchDelete, act.Name, act.Head, act.Force
	case view.DoGitFetch:
		p.Op = proto.GitRunFetch
	case view.DoGitPull:
		p.Op = proto.GitRunPull
	case view.DoGitPush:
		p.Op, p.Remote = proto.GitRunPush, act.Name
	}
	return p
}

func gitBranchOrSync(op string) bool {
	return op == proto.GitRunSwitch || op == proto.GitRunBranchCreate || op == proto.GitRunBranchDelete || proto.GitRunSync(op)
}

const gitHeadsPrefix = "refs/heads/"

func validGitPush(remote, branch, ref string) bool {
	name, ok := strings.CutPrefix(ref, gitHeadsPrefix)
	return ok && proto.ValidGitBranch(remote) && proto.ValidGitBranch(branch) && proto.ValidGitBranch(name)
}

func gitSyncTerminalInput(op string, push *view.GitPush) string {
	switch op {
	case proto.GitRunFetch:
		return "git fetch"
	case proto.GitRunPull:
		return "git pull --no-rebase --ff-only"
	case proto.GitRunPush:
		if push == nil || !validGitPush(push.Remote, push.Branch, push.Ref) {
			return ""
		}
		command := "git push"
		if push.SetUpstream {
			command += " -u"
		}
		return command + " -- " + shellQuote(push.Remote) + " " + shellQuote(gitHeadsPrefix+push.Branch+":"+push.Ref)
	}
	return ""
}
