package helper

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"

	"phroura/internal/proto"
)

const usageSecret = "usage: phroura secret request|run|list|path|rm [arguments]"

func (c *cli) secret(args []string) int {
	if len(args) == 0 {
		return c.usageError("missing secret command", usageSecret)
	}
	if args[0] == "--help" || args[0] == "-h" {
		fmt.Fprintln(c.stdout, usageSecret)
		return 0
	}
	if args[0] == "request" {
		return c.secretRequest(args[1:])
	}
	return c.localSecret(args[0], args[1:])
}
func (c *cli) secretRequest(args []string) int {
	const usage = "usage: phroura secret request <NAME>... --why reason [--multiline] [--global] [--ttl S] [--file PATH] [--wait S] [--json]"
	f, err := parseArgs(args, flagSpec{"why": true, "ttl": true, "wait": true, "file": true, "multiline": false, "global": false, "json": false})
	if err != nil {
		return c.usageError(err.Error(), usage)
	}
	if f.help {
		fmt.Fprintln(c.stdout, usage)
		return 0
	}
	p := proto.SecretRequestParams{Names: f.args, Why: f.values["why"], Multiline: f.bools["multiline"], Wait: 60}
	if f.bools["global"] {
		p.Scope = "global"
	}
	if file, given := f.values["file"]; given {
		_, global := f.bools["global"]
		_, multiline := f.bools["multiline"]
		_, ttl := f.values["ttl"]
		if global || multiline || ttl {
			return c.usageError("--file cannot be combined with --global, --ttl, or --multiline", usage)
		}
		if file == "" {
			return c.usageError("--file needs a path", usage)
		}
		if !path.IsAbs(file) {
			cwd := c.env.getwd()
			if !path.IsAbs(cwd) {
				return c.usageError("relative --file needs a working directory", usage)
			}
			file = path.Join(cwd, file)
		}
		p.File = path.Clean(file)
	}
	if n, given, e := f.seconds("wait", proto.MaxWait); e != nil {
		return c.usageError(e.Error(), usage)
	} else if given {
		p.Wait = n
	}
	if n, given, e := f.seconds("ttl", proto.MaxRequestSecretTTL); e != nil {
		return c.usageError(e.Error(), usage)
	} else if given {
		if n < 60 {
			return c.usageError("--ttl must be at least 60", usage)
		}
		p.TTL = n
	}
	if err := p.Validate(); err != nil {
		return c.usageError(err.Message, usage)
	}
	s, err := c.connect()
	if err != nil {
		return c.fail(err)
	}
	defer s.close()
	raw, err := s.call(proto.MethodSecretRequest, p, p.Wait+pingTimeout)
	if err != nil {
		return c.fail(err)
	}
	if code, ok := c.pending(raw, f.bools["json"]); ok {
		return code
	}
	return c.requestResult(raw, f.bools["json"])
}
func (c *cli) printSecretRequest(r proto.SecretRequestResult) int {
	for _, s := range r.Secrets {
		if r.File == "" {
			fmt.Fprintf(c.stdout, "provided %s (scope %s, expires %s)\n", s.Name, s.Scope, s.ExpiresAt)
			continue
		}
		action := "provided"
		if s.Kept {
			action = "kept"
		}
		fmt.Fprintf(c.stdout, "%s %s (file %s)\n", action, s.Name, r.File)
	}
	fmt.Fprintf(c.stdout, "use: %s\n", r.Usage)
	return 0
}

// Parse the command separator before parsing flags so child arguments remain
// entirely opaque to phroura, including --scope and --no-redact.
func (c *cli) secretLocalArgs(command string, args []string) (*parsedArgs, []string, error) {
	var child []string
	if command == "run" {
		i := slices.Index(args, "--")
		if i < 0 || i == len(args)-1 {
			return nil, nil, fmt.Errorf("secret run requires -- <command>")
		}
		child = args[i+1:]
		args = args[:i]
	}
	spec := flagSpec{"scope": true, "json": false}
	if command == "run" {
		spec["no-redact"] = false
	}
	f, err := parseArgs(args, spec)
	if err != nil {
		return nil, nil, err
	}
	if _, given := f.values["scope"]; given && !proto.ValidSessionName(f.values["scope"]) {
		return nil, nil, fmt.Errorf("invalid scope")
	}
	if command == "list" {
		if len(f.args) != 0 || len(f.values) != 0 {
			return nil, nil, fmt.Errorf("secret list takes no names or scope")
		}
	} else {
		if len(f.args) == 0 || command != "run" && len(f.args) != 1 {
			return nil, nil, fmt.Errorf("provide secret names")
		}
		// Local commands accept the same names as secret.store (protocol §6.10).
		seen := map[string]bool{}
		for _, name := range f.args {
			p := proto.SecretDeleteParams{Scope: "global", Name: name}
			if p.Validate() != nil || seen[name] {
				return nil, nil, fmt.Errorf("invalid or duplicate secret name")
			}
			seen[name] = true
		}
	}
	return f, child, nil
}
func printSecretMetadata(c *cli, r proto.SecretListResult, asJSON bool) int {
	if asJSON {
		b, _ := json.Marshal(r)
		c.printRaw(b)
	} else {
		for _, s := range r.Secrets {
			fmt.Fprintf(c.stdout, "%s (scope %s, expires %s)\n", s.Name, s.Scope, s.ExpiresAt)
		}
	}
	return 0
}
func missingSecret(name string) error {
	return proto.Errorf(proto.CodeNotFound, "secret unavailable; run: phroura secret request %s --why reason", name)
}
