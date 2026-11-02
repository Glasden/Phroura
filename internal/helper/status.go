package helper

import (
	"encoding/json"
	"fmt"

	"phroura/internal/proto"
)

const usageStatus = "usage: phroura status <state> [--message M] [--json]"

func (c *cli) status(args []string) int {
	f, err := parseArgs(args, flagSpec{"message": true, "json": false})
	if err != nil {
		return c.usageError(err.Error(), usageStatus)
	}
	if f.help {
		fmt.Fprintln(c.stdout, usageStatus)
		return proto.ExitOK
	}
	if len(f.args) != 1 {
		return c.usageError("status needs one state", usageStatus)
	}
	p := proto.SessionStatusParams{State: f.args[0], Message: f.values["message"]}
	if err := p.Validate(); err != nil {
		return c.usageError(err.Message, usageStatus)
	}
	s, err := c.connect()
	if err != nil {
		return c.fail(err)
	}
	defer s.close()
	raw, err := s.call(proto.MethodSessionStatus, &p, pingTimeout)
	if err != nil {
		return c.fail(err)
	}
	if code, ok := c.pending(raw, f.bools["json"]); ok {
		return code
	}
	var result map[string]json.RawMessage
	if json.Unmarshal(raw, &result) != nil || result == nil {
		return c.fail(errBadAnswer)
	}
	if f.bools["json"] {
		c.printRaw(raw)
	} else if s.hello.Session != nil {
		fmt.Fprintf(c.stdout, "status %s reported (session %s)\n", p.State, s.hello.Session.Name)
	} else {
		fmt.Fprintf(c.stdout, "status %s reported (no session)\n", p.State)
	}
	return proto.ExitOK
}
