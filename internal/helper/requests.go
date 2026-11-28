package helper

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"

	"phroura/internal/proto"
)

func (c *cli) requests(args []string, cancel bool) int {
	defer c.captureSensitiveOutput()()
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
	raw, err, resumed := c.callRequest(method, params, id, timeout)
	if resumed != "" {
		id = resumed
	}
	if err != nil {
		if !cancel && shouldRollbackWorktreeSpawnError(err) && (resumed == "" || requestErrorCode(err) != proto.CodeNotFound) {
			// Denied or expired: worktree claims a killed delegate command
			// tied to this request protect nothing now.
			c.releasePendingWorktreeClaims(id)
		}
		if !cancel {
			if code, ok := c.finishReviewHandoffDenial(id, err, f.bools["json"]); ok {
				return code
			}
		}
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
	return c.requestResult(raw, f.bools["json"], id)
}

func (c *cli) callRequest(method string, params any, id string, wait int) (json.RawMessage, error, string) {
	s, err := c.fallbackToPhone(c.connect())
	if err != nil {
		return nil, err, ""
	}
	defer s.close()
	secs := wait + pingTimeout
	var raw json.RawMessage
	var resumed string
	if method == proto.MethodRequestWait {
		raw, err, resumed = c.callApproval(s, method, params, id, wait, secs)
	} else {
		raw, err = s.call(method, params, secs)
	}
	if s.phone || resumed != "" || requestErrorCode(err) != proto.CodeNotFound {
		return raw, err, resumed
	}
	s.close()
	phone, phoneErr := c.connectPhone(s.origin)
	if phoneErr != nil {
		return raw, err, ""
	}
	defer phone.close()
	raw, err = phone.call(method, params, secs)
	return raw, err, ""
}

func requestErrorCode(err error) int {
	if e, ok := proto.AsError(err); ok {
		return e.Code
	}
	return 0
}

// requestResult recognizes result shapes without adding a method to the wire.
// Only wait supplies a request ID argument, which can itself be empty.
func (c *cli) requestResult(raw json.RawMessage, asJSON bool, waitID ...string) int {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return c.fail(errBadAnswer)
	}
	if fields["children"] != nil {
		var r proto.AgentSpawnResult
		if json.Unmarshal(raw, &r) != nil {
			return c.fail(errBadAnswer)
		}
		if len(waitID) > 0 {
			if code, ok := c.finishDelegateHandoff(waitID[0], r, asJSON); ok {
				return code
			}
		}
		return c.printSpawnResult(r, raw, asJSON)
	}
	if code, ok := c.browserResult(fields, asJSON); ok {
		return code
	}
	if asJSON {
		c.printRaw(raw)
		return proto.ExitOK
	}
	var secret proto.SecretRequestResult
	if json.Unmarshal(raw, &secret) == nil && len(secret.Secrets) > 0 {
		return c.printSecretRequest(secret)
	}
	var r proto.PreviewOpenResult
	if json.Unmarshal(raw, &r) == nil && r.PreviewID != "" {
		return c.printPreview(r)
	}
	if fields["path"] != nil && fields["width"] != nil {
		var shot proto.PreviewScreenshotResult
		if json.Unmarshal(raw, &shot) == nil && shot.Path != "" && shot.Width > 0 && shot.Height > 0 && shot.Scale > 0 {
			fmt.Fprintf(c.stdout, "saved %s (%dx%d @%sx)\n", shot.Path, shot.Width, shot.Height, strconv.FormatFloat(shot.Scale, 'f', -1, 64))
			return proto.ExitOK
		}
	}
	if files := bytes.TrimSpace(fields["files"]); bytes.HasPrefix(files, []byte("[")) && fields["requestId"] != nil {
		var pick proto.FilePickResult
		if json.Unmarshal(raw, &pick) == nil && pick.RequestID != "" {
			for _, file := range pick.Files {
				fmt.Fprintf(c.stdout, "uploaded %s (%d bytes)\n", file.Path, file.Size)
			}
			return proto.ExitOK
		}
	}
	if fields["id"] != nil && fields["remotePort"] != nil && fields["localPort"] != nil {
		var tunnel proto.TunnelOpenResult
		if json.Unmarshal(raw, &tunnel) == nil && proto.ValidTunnelID(tunnel.ID) && tunnel.RemotePort > 0 && tunnel.LocalPort > 0 {
			return c.printTunnelOpen(tunnel)
		}
	}
	if len(fields) == 1 && fields["id"] != nil {
		var tunnel proto.TunnelCloseResult
		if json.Unmarshal(raw, &tunnel) == nil && proto.ValidTunnelID(tunnel.ID) {
			fmt.Fprintf(c.stdout, "closed %s\n", tunnel.ID)
			return proto.ExitOK
		}
	}
	if tunnels := bytes.TrimSpace(fields["tunnels"]); bytes.HasPrefix(tunnels, []byte("[")) {
		var list proto.TunnelListResult
		if json.Unmarshal(raw, &list) == nil {
			return c.printTunnels(list)
		}
	}
	if fields["shown"] != nil {
		var notice proto.NotifyResult
		if json.Unmarshal(raw, &notice) == nil {
			switch notice.Shown {
			case proto.ShownInApp, proto.ShownSystem, proto.ShownSuppressed:
				fmt.Fprintf(c.stdout, "notified (%s)\n", notice.Shown)
				return proto.ExitOK
			}
		}
	}
	return c.printFileResult(raw)
}
