package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
)

const (
	usageWorktreeCreate = "usage: phroura worktree create <name> [--base REV] [--branch B] [--detach] [--reuse] [--json]"
	usageWorktreeList   = "usage: phroura worktree list [--json]"
	usageWorktreeRemove = "usage: phroura worktree remove <name|path> [--force] [--delete-branch] [--json]"
	usageWorktreePath   = "usage: phroura worktree path <name> [--json]"
	usageWorktree       = usageWorktreeCreate + "\n" + usageWorktreeList + "\n" + usageWorktreeRemove + "\n" + usageWorktreePath
	worktreeHelp        = usageWorktree + `

Manage git worktrees for this repository under <main-repo>/.phroura/worktrees/.
Creating a worktree automatically adds /.phroura/ to .git/info/exclude; do not
edit .gitignore. Runs git directly as you (never via the terminal or sandbox rules).
`
)

func (c *cli) worktree(args []string) int {
	defer c.captureSensitiveOutput()()
	if len(args) == 0 {
		return c.usageError("missing worktree subcommand", usageWorktree)
	}
	if args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(c.stdout, worktreeHelp)
		return proto.ExitOK
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "create":
		return c.worktreeCreate(rest)
	case "list":
		return c.worktreeList(rest)
	case "remove":
		return c.worktreeRemove(rest)
	case "path":
		return c.worktreePath(rest)
	default:
		return c.usageError("unknown worktree subcommand", usageWorktree)
	}
}

func (c *cli) worktreeCreate(args []string) int {
	f, err := parseArgs(args, flagSpec{"base": true, "branch": true, "detach": false, "reuse": false, "json": false})
	if err != nil {
		return c.usageError(err.Error(), usageWorktreeCreate)
	}
	if f.help {
		fmt.Fprintln(c.stdout, usageWorktreeCreate)
		return proto.ExitOK
	}
	if len(f.args) != 1 {
		return c.usageError("worktree create takes one name", usageWorktreeCreate)
	}
	name := f.args[0]
	if !proto.ValidWorktreeName(name) {
		return c.usageError("invalid worktree name", usageWorktreeCreate)
	}
	branch := f.values["branch"]
	base := f.values["base"]
	detach := f.bools["detach"]
	if detach && branch != "" {
		return c.usageError("--detach and --branch are mutually exclusive", usageWorktreeCreate)
	}
	if branch != "" && !proto.ValidGitBranch(branch) {
		return c.usageError("invalid branch name", usageWorktreeCreate)
	}
	if base != "" && !proto.ValidGitRevision(base) {
		return c.usageError("invalid base revision", usageWorktreeCreate)
	}
	cwd := c.env.getwd()
	if !path.IsAbs(cwd) {
		return c.fail(proto.Errorf(proto.CodeInvalidParams, "working directory is unavailable"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*second)
	defer cancel()
	res, err := createManagedWorktree(ctx, c.env, cwd, worktreeCreateOptions{
		Name:   name,
		Branch: branch,
		Base:   base,
		Detach: detach,
		Reuse:  f.bools["reuse"],
	})
	if err != nil {
		return c.fail(err)
	}
	if res.Warning != "" {
		c.stderr.printf("phroura: warning: %s\n", res.Warning)
	}
	if f.bools["json"] {
		b, _ := json.Marshal(res)
		c.printRaw(b)
		return proto.ExitOK
	}
	fmt.Fprintln(c.stdout, res.Path)
	return proto.ExitOK
}

func (c *cli) worktreeList(args []string) int {
	f, err := parseArgs(args, flagSpec{"json": false})
	if err != nil {
		return c.usageError(err.Error(), usageWorktreeList)
	}
	if f.help {
		fmt.Fprintln(c.stdout, usageWorktreeList)
		return proto.ExitOK
	}
	if len(f.args) != 0 {
		return c.usageError("worktree list takes no arguments", usageWorktreeList)
	}
	cwd := c.env.getwd()
	if !path.IsAbs(cwd) {
		return c.fail(proto.Errorf(proto.CodeInvalidParams, "working directory is unavailable"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	res, err := listManagedWorktrees(ctx, c.env, cwd)
	if err != nil {
		return c.fail(err)
	}
	if f.bools["json"] {
		b, _ := json.Marshal(res)
		c.printRaw(b)
		return proto.ExitOK
	}
	for _, w := range res.Worktrees {
		// No branch and no commit: git could not read HEAD.
		label := "(HEAD unreadable)"
		if w.Branch != "" {
			label = "[" + textsafe.Line(w.Branch, 64) + "]"
		} else if w.Head != nil && len(*w.Head) >= 7 {
			label = "(detached " + (*w.Head)[:7] + ")"
		}
		var parts []string
		if w.Main {
			parts = append(parts, "main")
		}
		if w.Changes != nil {
			if *w.Changes == 0 {
				parts = append(parts, "clean")
			} else {
				parts = append(parts, fmt.Sprintf("%d changes", *w.Changes))
			}
		}
		if w.Base != "" && w.BaseAhead != nil && !w.Main {
			if *w.BaseAhead == 0 {
				parts = append(parts, "merged in "+textsafe.Line(w.Base, 48))
			} else {
				parts = append(parts, fmt.Sprintf("ahead %d of %s", *w.BaseAhead, textsafe.Line(w.Base, 48)))
			}
		}
		if len(w.Sessions) > 0 {
			parts = append(parts, "sessions: "+textsafe.Line(strings.Join(w.Sessions, ","), 120))
		}
		marker := "  "
		if w.Path == res.Current {
			marker = "* "
		}
		detail := ""
		if len(parts) > 0 {
			detail = "  (" + strings.Join(parts, ", ") + ")"
		}
		fmt.Fprintf(c.stdout, "%s%s  %s%s\n", marker, textsafe.Line(w.Path, 256), label, detail)
	}
	return proto.ExitOK
}

func (c *cli) worktreeRemove(args []string) int {
	f, err := parseArgs(args, flagSpec{"force": false, "delete-branch": false, "json": false})
	if err != nil {
		return c.usageError(err.Error(), usageWorktreeRemove)
	}
	if f.help {
		fmt.Fprintln(c.stdout, usageWorktreeRemove)
		return proto.ExitOK
	}
	if len(f.args) != 1 {
		return c.usageError("worktree remove takes one worktree name or path", usageWorktreeRemove)
	}
	if !proto.ValidWorktreePathInput(f.args[0], true) {
		return c.usageError("invalid worktree name or path", usageWorktreeRemove)
	}
	cwd := c.env.getwd()
	if !path.IsAbs(cwd) {
		return c.fail(proto.Errorf(proto.CodeInvalidParams, "working directory is unavailable"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*second)
	defer cancel()
	res, err := removeManagedWorktree(ctx, c.env, cwd, f.args[0], worktreeRemoveOptions{
		Force:         f.bools["force"],
		DeleteBranch:  f.bools["delete-branch"],
		AllowRelative: true,
	})
	if err != nil {
		var conflict *worktreeConflictError
		if errors.As(err, &conflict) {
			return c.fail(&exitError{conflict.reason + ": " + conflict.msg, proto.ExitError})
		}
		return c.fail(err)
	}
	if res.Warning != "" {
		c.stderr.printf("phroura: warning: %s\n", textsafe.Line(res.Warning, 300))
	}
	if f.bools["json"] {
		b, _ := json.Marshal(res)
		c.printRaw(b)
		return proto.ExitOK
	}
	msg := "removed " + res.Path
	if res.BranchDeleted {
		msg += " (deleted branch " + textsafe.Line(res.Branch, 64) + ")"
	}
	fmt.Fprintln(c.stdout, msg)
	return proto.ExitOK
}

func (c *cli) worktreePath(args []string) int {
	f, err := parseArgs(args, flagSpec{"json": false})
	if err != nil {
		return c.usageError(err.Error(), usageWorktreePath)
	}
	if f.help {
		fmt.Fprintln(c.stdout, usageWorktreePath)
		return proto.ExitOK
	}
	if len(f.args) != 1 {
		return c.usageError("worktree path takes one name", usageWorktreePath)
	}
	if !proto.ValidWorktreeName(f.args[0]) {
		return c.usageError("invalid worktree name", usageWorktreePath)
	}
	cwd := c.env.getwd()
	if !path.IsAbs(cwd) {
		return c.fail(proto.Errorf(proto.CodeInvalidParams, "working directory is unavailable"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	repo, err := resolveWorktreeRepo(ctx, c.env, cwd)
	if err != nil {
		return c.fail(err)
	}
	wt, _, err := resolveWorktreeTarget(repo, cwd, f.args[0], false)
	if err != nil {
		return c.fail(err)
	}
	if f.bools["json"] {
		b, _ := json.Marshal(struct {
			Path   string `json:"path"`
			Branch string `json:"branch,omitempty"`
		}{wt.Path, wt.Branch})
		c.printRaw(b)
		return proto.ExitOK
	}
	fmt.Fprintln(c.stdout, wt.Path)
	return proto.ExitOK
}
