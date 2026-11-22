package helper

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
)

// Sensitive output is assembled before redaction so writes cannot divide a
// token. Progress is emitted only as complete, independently redacted lines.
type delegateOutputCapture struct {
	bytes.Buffer
	errors bytes.Buffer
	stdout io.Writer
	stderr *syncWriter
	env    Env
	tokens []string
	cli    *cli // keeps the tokens used for hello, even if their files change
}

func outputToken(e Env) string {
	socket, err := socketPath(e)
	if err != nil {
		return ""
	}
	token, _ := readToken(tokenPath(socket))
	return token
}

func phoneOutputToken(e Env) string {
	socket, err := phoneClientSocketPath(e)
	if err != nil {
		return ""
	}
	token, _ := readToken(phoneClientTokenPath(socket))
	return token
}

func unattendedOutputToken(e Env) string {
	socket, err := unattendedClientSocketPath(e)
	if err != nil {
		return ""
	}
	token, _ := readToken(unattendedClientTokenPath(socket))
	return token
}

func outputTokens(e Env) []string {
	return []string{outputToken(e), phoneOutputToken(e), unattendedOutputToken(e)}
}

func (c *cli) commandOutputTokens() []string {
	return append(outputTokens(c.env), c.authToken, c.phoneAuthToken, c.unattendedAuthToken)
}

func redactCommandOutput(text string, tokens ...string) string {
	forms := map[string]bool{}
	for _, token := range tokens {
		if token == "" {
			continue
		}
		forms[token] = true
		encoded, _ := json.Marshal(token)
		forms[string(encoded[1:len(encoded)-1])] = true
		var b bytes.Buffer
		encoder := json.NewEncoder(&b)
		encoder.SetEscapeHTML(false)
		_ = encoder.Encode(token)
		encoded = bytes.TrimSuffix(b.Bytes(), []byte{'\n'})
		forms[string(encoded[1:len(encoded)-1])] = true
	}
	keys := make([]string, 0, len(forms))
	for form := range forms {
		keys = append(keys, form)
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	pairs := make([]string, 0, 2*len(keys))
	for _, key := range keys {
		pairs = append(pairs, key, "[redacted]")
	}
	return strings.NewReplacer(pairs...).Replace(text)
}
func (capture *delegateOutputCapture) redact(text string) string {
	if capture.cli != nil {
		return redactCommandOutput(text, append(capture.cli.commandOutputTokens(), capture.tokens...)...)
	}
	return redactCommandOutput(text, append(outputTokens(capture.env), capture.tokens...)...)
}
func (c *cli) captureSensitiveOutput() func() {
	if _, active := c.stdout.(*delegateOutputCapture); active {
		return func() {}
	}
	capture := &delegateOutputCapture{
		stdout: c.stdout, stderr: c.stderr, env: c.env, cli: c,
		tokens: outputTokens(c.env),
	}
	c.stdout = capture
	c.stderr = &syncWriter{w: &capture.errors}
	return func() {
		// Connections close before this deferred flush; take the writer lock as well.
		c.stderr.mu.Lock()
		errorsText := capture.errors.String()
		c.stderr.mu.Unlock()
		outText := capture.String()
		c.stdout, c.stderr = capture.stdout, capture.stderr
		if errorsText != "" {
			capture.stderr.printf("%s", capture.redact(errorsText))
		}
		if outText != "" {
			_, _ = io.WriteString(capture.stdout, capture.redact(outText))
		}
	}
}
func (c *cli) delegateProgress(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	if capture, ok := c.stdout.(*delegateOutputCapture); ok {
		capture.stderr.printf("%s", capture.redact(line))
		return
	}
	c.stderr.printf("%s", redactCommandOutput(line, c.commandOutputTokens()...))
}
