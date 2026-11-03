package helper

import (
	"encoding/json"
	"fmt"

	"phroura/internal/proto"
)

func (c *cli) requests(args []string, cancel bool) int {
	command, method := "wait", proto.MethodRequestWait
	spec := flagSpec{"timeout": true, "json": false}
	if cancel {
		command, method = "cancel", proto.MethodRequestCancel
		spec = flagSpec{"json": false}
	}
	usage := "usage: phroura " + command + " [requestId]"
	if !cancel {
		usage += " [--timeout S]"
	}
	usage += " [--json]"
	f, err := parseArgs(args, spec)
	if err != nil {
		return c.usageError(err.Error(), usage)
	}
	if f.help {
		fmt.Fprintln(c.stdout, usage)
		return proto.ExitOK
	}
	if len(f.args) > 1 {
		return c.usageError(command+" takes at most one requestId", usage)
	}
	id := ""
	if len(f.args) == 1 {
		id = f.args[0]
	}
	timeout := 60
	var params any = proto.RequestCancelParams{RequestID: id}
	if !cancel {
		seconds, given, e := f.seconds("timeout", proto.MaxWait)
		if e != nil {
			return c.usageError(e.Error(), usage)
		}
		if given {
			timeout = seconds
		}
		params = proto.RequestWaitParams{RequestID: id, Timeout: &timeout}
	}
	s, err := c.connect()
	if err != nil {
		return c.fail(err)
	}
	defer s.close()
	raw, err := s.call(method, params, timeout+pingTimeout)
	if err != nil {
		return c.fail(err)
	}
	if code, ok := c.pending(raw, f.bools["json"]); ok {
		return code
	}
	if cancel {
		if f.bools["json"] {
			c.printRaw(raw)
		} else {
			fmt.Fprintln(c.stdout, "cancel requested")
		}
		return proto.ExitOK
	}
	return c.requestResult(raw, f.bools["json"])
}

// requestResult recognizes result shapes without adding a method to the wire.
func (c *cli) requestResult(raw json.RawMessage, asJSON bool) int {
	var secret proto.SecretRequestResult
	if json.Unmarshal(raw, &secret) == nil && len(secret.Secrets) > 0 && !asJSON {
		return c.printSecretRequest(secret)
	}
	var r proto.PreviewOpenResult
	if json.Unmarshal(raw, &r) != nil {
		return c.fail(errBadAnswer)
	}
	if asJSON {
		c.printRaw(raw)
		return proto.ExitOK
	}
	if r.PreviewID != "" {
		return c.printPreview(r)
	}
	return c.printFileResult(raw)
}
