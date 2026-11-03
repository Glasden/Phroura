package helper

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"phroura/internal/proto"
)

const (
	usageScreenshot  = "usage: phroura screenshot [port|URL|previewId] [--delay MS] [--out PATH] [--wait S] [--json]"
	usageTunnelOpen  = "usage: phroura tunnel open <port> [--local P] [--host H] [--wait S] [--json]"
	usageTunnelList  = "usage: phroura tunnel list [--json]"
	usageTunnelClose = "usage: phroura tunnel close <id|port> [--wait S] [--json]"
	usageTunnel      = usageTunnelOpen + "\n" + usageTunnelList + "\n" + usageTunnelClose
	usagePick        = "usage: phroura pick --why \"reason\" [--multiple] [--accept .png,.jpg] [--dest DIR] [--wait S] [--json]"
	usageCopy        = "usage: phroura copy [text] [--label L] [--wait S] [--json]\n    Offer text on a copy card in the terminal; the user clicks Copy to write the clipboard.\n    Read stdin if text is omitted; --wait waits 0-600 seconds (default 0)."
	usageNotify      = "usage: phroura notify <body>... [--title T] [--level L] [--json]"
)

func (f *parsedArgs) confirmWait() (int, error) {
	n, given, err := f.seconds("wait", proto.MaxWait)
	if !given {
		n = defaultConfirmWait
	}
	return n, err
}

func (c *cli) screenshot(args []string) int {
	f, err := parseArgs(args, flagSpec{"delay": true, "out": true, "wait": true, "json": false})
	if err != nil {
		return c.usageError(err.Error(), usageScreenshot)
	}
	if f.help {
		fmt.Fprintln(c.stdout, usageScreenshot)
		return proto.ExitOK
	}
	if len(f.args) > 1 {
		return c.usageError("screenshot takes at most one target", usageScreenshot)
	}
	p := proto.PreviewScreenshotParams{}
	if len(f.args) == 1 {
		if proto.ValidPreviewID(f.args[0]) {
			p.PreviewID = f.args[0]
		} else if p.URL, err = NormalizePreviewTarget(f.args[0]); err != nil {
			return c.usageError(err.Error(), usageScreenshot)
		}
	}
	if delay, given := f.values["delay"]; given {
		n, e := strconv.Atoi(delay)
		if e != nil {
			return c.usageError("--delay must be an integer number of milliseconds", usageScreenshot)
		}
		p.DelayMs = &n
	}
	if out, given := f.values["out"]; given {
		if p.Out, err = c.absoluteFile(out); err != nil {
			return c.usageError(err.Error(), usageScreenshot)
		}
	}
	if p.Wait, err = f.confirmWait(); err != nil {
		return c.usageError(err.Error(), usageScreenshot)
	}
	if e := p.Validate(); e != nil {
		return c.usageError(e.Message, usageScreenshot)
	}
	// The terminal's own bounds, the delay (by default too), the wait and
	// a margin for the transport and the write.
	timeout := pingTimeout + shotBaseTimeout + (p.Delay()+999)/1000 + p.Wait
	if p.URL != "" {
		timeout += previewBaseTimeout
	}
	return c.displayCommand(proto.MethodPreviewScreenshot, p, timeout, f.bools["json"])
}

func cliPort(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || !isDigits(s) || n < 1 || n > 65535 {
		return 0, fmt.Errorf("port must be 1-65535")
	}
	return n, nil
}

func (c *cli) tunnel(args []string) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintln(c.stdout, usageTunnel)
		return proto.ExitOK
	}
	if len(args) == 0 {
		return c.usageError("missing tunnel subcommand", usageTunnel)
	}
	command := args[0]
	spec := flagSpec{"json": false}
	method, usage := proto.MethodTunnelList, usageTunnelList
	switch command {
	case "open":
		method, usage = proto.MethodTunnelOpen, usageTunnelOpen
		spec["local"], spec["host"], spec["wait"] = true, true, true
	case "close":
		method, usage = proto.MethodTunnelClose, usageTunnelClose
		spec["wait"] = true
	case "list":
	default:
		return c.usageError("unknown tunnel subcommand", usageTunnel)
	}
	f, err := parseArgs(args[1:], spec)
	if err != nil {
		return c.usageError(err.Error(), usage)
	}
	if f.help {
		fmt.Fprintln(c.stdout, usage)
		return proto.ExitOK
	}
	var params any = proto.TunnelListParams{}
	timeout := pingTimeout
	if command == "list" {
		if len(f.args) != 0 {
			return c.usageError("tunnel list takes no arguments", usage)
		}
	} else {
		if len(f.args) != 1 {
			return c.usageError("expected one port or tunnel ID", usage)
		}
		wait, err := f.confirmWait()
		if err != nil {
			return c.usageError(err.Error(), usage)
		}
		timeout += wait
		if command == "open" {
			p := proto.TunnelOpenParams{RemoteHost: f.values["host"], Wait: wait}
			if p.RemotePort, err = cliPort(f.args[0]); err != nil {
				return c.usageError(err.Error(), usage)
			}
			if local, given := f.values["local"]; given {
				if p.LocalPort, err = cliPort(local); err != nil {
					return c.usageError(err.Error(), usage)
				}
			}
			if host, given := f.values["host"]; given {
				if _, e := proto.NormalizeHost(host); e != nil {
					return c.usageError(e.Message, usage)
				}
			}
			if e := p.Validate(); e != nil {
				return c.usageError(e.Message, usage)
			}
			params = p
		} else {
			p := proto.TunnelCloseParams{Wait: wait}
			if proto.ValidTunnelID(f.args[0]) {
				p.ID = f.args[0]
			} else if p.RemotePort, err = cliPort(f.args[0]); err != nil {
				return c.usageError("expected a tunnel ID or a port from 1-65535", usage)
			}
			if e := p.Validate(); e != nil {
				return c.usageError(e.Message, usage)
			}
			params = p
		}
	}
	return c.displayCommand(method, params, timeout, f.bools["json"])
}

func (c *cli) pick(args []string) int {
	f, err := parseArgs(args, flagSpec{"why": true, "multiple": false, "accept": true, "dest": true, "wait": true, "json": false})
	if err != nil {
		return c.usageError(err.Error(), usagePick)
	}
	if f.help {
		fmt.Fprintln(c.stdout, usagePick)
		return proto.ExitOK
	}
	if len(f.args) != 0 {
		return c.usageError("pick takes no positional arguments", usagePick)
	}
	p := proto.FilePickParams{Why: f.values["why"], Multiple: f.bools["multiple"]}
	if accept, given := f.values["accept"]; given {
		for _, ext := range strings.Split(accept, ",") {
			ext = strings.TrimSpace(ext)
			if !strings.HasPrefix(ext, ".") {
				ext = "." + ext
			}
			p.Accept = append(p.Accept, ext)
		}
	}
	if dest, given := f.values["dest"]; given {
		if p.Dest, err = c.absoluteFile(dest); err != nil {
			return c.usageError(err.Error(), usagePick)
		}
	}
	if p.Wait, err = f.confirmWait(); err != nil {
		return c.usageError(err.Error(), usagePick)
	}
	if e := p.Validate(); e != nil {
		return c.usageError(e.Message, usagePick)
	}
	if p.Dest != "" {
		info, err := os.Stat(p.Dest)
		if errors.Is(err, os.ErrNotExist) {
			return c.fail(proto.Errorf(proto.CodeNotFound, "destination directory does not exist"))
		}
		if err != nil {
			return c.fail(proto.Errorf(proto.CodeTransferFailed, "cannot stat destination directory"))
		}
		if !info.IsDir() {
			return c.fail(proto.Errorf(proto.CodeInvalidParams, "destination must be a directory"))
		}
	}
	return c.displayCommand(proto.MethodFilePick, p, pingTimeout+p.Wait, f.bools["json"])
}

func (c *cli) copyText(args []string) int {
	f, err := parseArgs(args, flagSpec{"label": true, "wait": true, "json": false})
	if err != nil {
		return c.usageError(err.Error(), usageCopy)
	}
	if f.help {
		fmt.Fprintln(c.stdout, usageCopy)
		return proto.ExitOK
	}
	if len(f.args) > 1 {
		return c.usageError("copy takes at most one text argument", usageCopy)
	}
	p := proto.ClipboardWriteParams{Label: f.values["label"]}
	if p.Wait, _, err = f.seconds("wait", proto.MaxWait); err != nil {
		return c.usageError(err.Error(), usageCopy)
	}
	if len(f.args) == 1 {
		p.Text = f.args[0]
	} else if c.env.Stdin != nil {
		b, err := io.ReadAll(io.LimitReader(c.env.Stdin, proto.MaxClipboardBytes+1))
		if err != nil {
			// A reader error may include the clipboard text; never echo it.
			return c.fail(fmt.Errorf("cannot read stdin"))
		}
		p.Text = string(b)
	}
	if e := p.Validate(); e != nil {
		return c.usageError(e.Message, usageCopy)
	}
	// Match proto.Conn's params encoding and Writer's envelope. Every CLI
	// connection sends hello (id 0), then this request (id 1).
	params, err := json.Marshal(p)
	if err != nil {
		return c.fail(err)
	}
	var encoded bytes.Buffer
	if err := proto.NewWriter(&encoded).Write(&proto.Message{ID: json.RawMessage("1"), Method: proto.MethodClipboardWrite, Params: params}); err != nil {
		if errors.Is(err, proto.ErrTooLarge) {
			return c.fail(proto.Errorf(proto.CodeTooLarge, "encoded clipboard request exceeds the message limit"))
		}
		return c.fail(err)
	}
	// Set before connect starts the notification reader; copy does not wait
	// by default, so there is no interrupted wait to recover (§7.1).
	c.quietPending = p.Wait == 0
	s, err := c.connect()
	if err != nil {
		return c.fail(err)
	}
	defer s.close()
	raw, err := s.call(proto.MethodClipboardWrite, p, pingTimeout+p.Wait)
	if err != nil {
		return c.fail(err)
	}
	if f.bools["json"] {
		c.printRaw(raw)
		return proto.ExitOK
	}
	var result proto.PendingResult
	if json.Unmarshal(raw, &result) != nil {
		return c.fail(errBadAnswer)
	}
	n := utf8.RuneCountInString(p.Text)
	if result.Pending {
		fmt.Fprintf(c.stdout, "offered %d characters on a copy card (%s); the user copies them with a click\n", n, result.RequestID)
	} else {
		fmt.Fprintf(c.stdout, "copied %d characters to the clipboard\n", n)
	}
	return proto.ExitOK
}

func (c *cli) notify(args []string) int {
	f, err := parseArgs(args, flagSpec{"title": true, "level": true, "json": false})
	if err != nil {
		return c.usageError(err.Error(), usageNotify)
	}
	if f.help {
		fmt.Fprintln(c.stdout, usageNotify)
		return proto.ExitOK
	}
	if len(f.args) == 0 {
		return c.usageError("missing notification body", usageNotify)
	}
	p := proto.NotifyParams{Body: strings.Join(f.args, " "), Title: f.values["title"], Level: f.values["level"]}
	if level, given := f.values["level"]; given && level == "" {
		return c.usageError("--level must be info, success, warning or error", usageNotify)
	}
	if e := p.Validate(); e != nil {
		return c.usageError(e.Message, usageNotify)
	}
	return c.displayCommand(proto.MethodNotify, p, pingTimeout, f.bools["json"])
}

// displayCommand shares the channel A lifecycle with all display commands.
func (c *cli) displayCommand(method string, params any, timeout int, asJSON bool) int {
	s, err := c.connect()
	if err != nil {
		return c.fail(err)
	}
	defer s.close()
	raw, err := s.call(method, params, timeout)
	if err != nil {
		return c.fail(err)
	}
	if code, ok := c.pending(raw, asJSON); ok {
		return code
	}
	return c.requestResult(raw, asJSON)
}

func tunnelAddress(host string, port int) string {
	return net.JoinHostPort(host, strconv.Itoa(port))
}

func (c *cli) printTunnelOpen(r proto.TunnelOpenResult) int {
	line := fmt.Sprintf("tunnel %s: local %d -> remote %s", r.ID, r.LocalPort, tunnelAddress(r.RemoteHost, r.RemotePort))
	if !r.Created {
		line += " (reused)"
	}
	fmt.Fprintln(c.stdout, line)
	for _, w := range r.Warnings {
		c.stderr.printf("phroura: warning: %s\n", w)
	}
	return proto.ExitOK
}

func (c *cli) printTunnels(r proto.TunnelListResult) int {
	if len(r.Tunnels) == 0 {
		fmt.Fprintln(c.stdout, "no tunnels")
	}
	for _, entry := range r.Tunnels {
		owner := entry.CreatedBy
		if entry.Session != nil && *entry.Session != "" {
			// Session names are untrusted: keep them on one output line and
			// remove terminal escapes, bidi controls and Unicode separators.
			owner += " " + strings.Map(func(r rune) rune {
				if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
					return '\uFFFD'
				}
				return r
			}, *entry.Session)
		}
		plural := "s"
		if entry.Connections == 1 {
			plural = ""
		}
		fmt.Fprintf(c.stdout, "%s  local %d -> %s  %s  %d connection%s\n", entry.ID, entry.LocalPort, tunnelAddress(entry.RemoteHost, entry.RemotePort), owner, entry.Connections, plural)
	}
	return proto.ExitOK
}
