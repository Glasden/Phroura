package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"strconv"
	"strings"

	"phroura/internal/proto"
)

func (c *cli) absoluteFile(p string) (string, error) {
	if p == "" {
		return "", proto.Errorf(proto.CodeInvalidParams, "path is required")
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := c.env.homeDir()
		if err != nil {
			return "", proto.Errorf(proto.CodeInvalidParams, "home directory is unavailable")
		}
		p = path.Join(home, strings.TrimPrefix(p, "~"))
	}
	if !path.IsAbs(p) {
		cwd := c.env.getwd()
		if !path.IsAbs(cwd) {
			return "", proto.Errorf(proto.CodeInvalidParams, "working directory is unavailable")
		}
		p = path.Join(cwd, p)
	}
	return path.Clean(p), nil
}

// Only the last one or two numeric colon suffixes are locations. All earlier
// colons belong to the POSIX filename; overflow is an invalid location.
func splitFileLocation(raw string) (proto.FileOpenParams, error) {
	p := proto.FileOpenParams{Path: raw}
	pop := func(s string) (string, *int, error) {
		i := strings.LastIndexByte(s, ':')
		if i < 0 || !isDigits(s[i+1:]) {
			return s, nil, nil
		}
		n, err := strconv.Atoi(s[i+1:])
		if err != nil {
			return "", nil, proto.Errorf(proto.CodeInvalidParams, "file location is out of range")
		}
		return s[:i], &n, nil
	}
	prefix, last, err := pop(raw)
	if err != nil {
		return p, err
	}
	if last == nil {
		return p, nil
	}
	first, line, err := pop(prefix)
	if err != nil {
		return p, err
	}
	p.Path, p.Line = prefix, last
	if line != nil {
		p.Path, p.Line, p.Column = first, line, last
	}
	if p.Path == "" {
		return p, proto.Errorf(proto.CodeInvalidParams, "path is required")
	}
	return p, nil
}

func (c *cli) filesCommand(command string, args []string) int {
	method := proto.MethodFileOpen
	usage := "usage: phroura open <path[:line[:column]]> [--json]"
	spec := flagSpec{"json": false}
	switch command {
	case "diff":
		method = proto.MethodDiffOpen
		usage = "usage: phroura diff [path] [--base REV] [--staged] [--commit REV] [--head REV] [--json]"
		spec["base"], spec["staged"] = true, false
		spec["commit"], spec["head"] = true, true
	case "download":
		method = proto.MethodFileDownload
		usage = "usage: phroura download <path> [--open] [--wait S] [--json]"
		spec["open"], spec["wait"] = false, true
	}
	flags, err := parseArgs(args, spec)
	if err != nil {
		return c.usageError(err.Error(), usage)
	}
	if flags.help {
		fmt.Fprintln(c.stdout, usage)
		return proto.ExitOK
	}
	if len(flags.args) > 1 || command != "diff" && len(flags.args) != 1 {
		return c.usageError("expected one path", usage)
	}
	var params any
	timeout := pingTimeout
	switch command {
	case "open":
		original, err := c.absoluteFile(flags.args[0])
		if err != nil {
			return c.fail(err)
		}
		p := proto.FileOpenParams{Path: original}
		if err := p.Validate(); err != nil {
			return c.fail(err)
		}
		_, statErr := os.Stat(original)
		if errors.Is(statErr, os.ErrNotExist) {
			p, err = splitFileLocation(flags.args[0])
			if err != nil {
				return c.fail(err)
			}
			p.Path, err = c.absoluteFile(p.Path)
			if err != nil {
				return c.fail(err)
			}
			if err := p.Validate(); err != nil {
				return c.fail(err)
			}
			_, statErr = os.Stat(p.Path)
		}
		if statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				return c.fail(proto.Errorf(proto.CodeNotFound, "file does not exist"))
			}
			return c.fail(proto.Errorf(proto.CodeTransferFailed, "cannot stat file"))
		}
		params = p
	case "diff":
		p := proto.DiffOpenParams{Base: flags.values["base"], Staged: flags.bools["staged"], Commit: flags.values["commit"], Head: flags.values["head"]}
		cwd := c.env.getwd()
		if !path.IsAbs(cwd) {
			return c.fail(proto.Errorf(proto.CodeInvalidParams, "working directory is unavailable"))
		}
		// Validate the revision even when git is missing.
		p.Repo = cwd
		if e := p.Validate(); e != nil {
			return c.fail(e)
		}
		runner, err := newGitRunner(c.env, cwd)
		if err != nil {
			return c.fail(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
		p.Repo, err = runner.root(ctx)
		cancel()
		if err != nil {
			return c.fail(err)
		}
		if len(flags.args) == 1 {
			absolute, err := c.absoluteFile(flags.args[0])
			if err != nil {
				return c.fail(err)
			}
			switch {
			case absolute == p.Repo:
				p.Path = "."
			case strings.HasPrefix(absolute, strings.TrimSuffix(p.Repo, "/")+"/"):
				p.Path = strings.TrimPrefix(absolute, strings.TrimSuffix(p.Repo, "/")+"/")
			default:
				return c.fail(proto.Errorf(proto.CodeInvalidParams, "path must be inside the repository"))
			}
		}
		if e := p.Validate(); e != nil {
			return c.fail(e)
		}
		params = p
	case "download":
		p := proto.FileDownloadParams{Open: flags.bools["open"]}
		p.Path, err = c.absoluteFile(flags.args[0])
		if err != nil {
			return c.fail(err)
		}
		wait, given, e := flags.seconds("wait", proto.MaxWait)
		if e != nil {
			return c.usageError(e.Error(), usage)
		}
		if !given {
			wait = defaultConfirmWait
		}
		p.Wait = wait
		if e := p.Validate(); e != nil {
			return c.fail(e)
		}
		params = p
		timeout += wait
	}
	s, err := c.connect()
	if err != nil {
		return c.fail(err)
	}
	defer s.close()
	raw, err := s.call(method, params, timeout)
	if err != nil {
		return c.fail(err)
	}
	if code, ok := c.pending(raw, flags.bools["json"]); ok {
		return code
	}
	if command == "open" && !flags.bools["json"] {
		var result proto.FileOpenResult
		if json.Unmarshal(raw, &result) != nil {
			return c.fail(errBadAnswer)
		}
		fmt.Fprintln(c.stdout, "opened in phroura")
		return proto.ExitOK
	}
	return c.requestResult(raw, flags.bools["json"])
}

func (c *cli) printFileResult(raw json.RawMessage) int {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return c.fail(errBadAnswer)
	}
	if _, ok := fields["localPath"]; ok {
		var result proto.FileDownloadResult
		if json.Unmarshal(raw, &result) != nil {
			return c.fail(errBadAnswer)
		}
		fmt.Fprintf(c.stdout, "saved %s (%d bytes)\n", result.LocalPath, result.Size)
		for _, w := range result.Warnings {
			c.stderr.printf("phroura: warning: %s\n", w)
		}
	} else if _, ok := fields["files"]; ok {
		var result proto.DiffOpenResult
		if string(fields["files"]) == "null" || json.Unmarshal(raw, &result) != nil {
			c.printRaw(raw)
			return proto.ExitOK
		}
		fmt.Fprintf(c.stdout, "opened changes in phroura (%d files)\n", result.Files)
	} else if len(fields) == 0 {
		fmt.Fprintln(c.stdout, "done")
	} else {
		c.printRaw(raw)
	}
	return proto.ExitOK
}
