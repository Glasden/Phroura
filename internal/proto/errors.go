package proto

import (
	"errors"
	"fmt"
)

// Error codes (§4.4). The table codes maps each to its reason and to the
// exit code of the CLI.
const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603

	CodeUnauthorized     = 1001
	CodeProtocolMismatch = 1002
	CodeNotReady         = 1003

	CodeDenied       = 2001
	CodeCancelled    = 2002
	CodeExpired      = 2003
	CodePolicyDenied = 2004
	CodeRateLimited  = 2005
	CodeBusy         = 2006
	CodeLimitReached = 2007

	CodeNotFound         = 3001
	CodePortNotListening = 3002
	CodeTunnelFailed     = 3003
	CodeLoadFailed       = 3004
	CodeTransferFailed   = 3005
	CodeTooLarge         = 3006
	CodeAmbiguous        = 3007

	CodeUnsupported = 4001
)

// Exit codes of the CLI (§7.3).
const (
	ExitOK           = 0
	ExitError        = 1
	ExitUsage        = 2
	ExitNotConnected = 3
	ExitDenied       = 4
	ExitPending      = 5
	ExitNotFound     = 6
)

type codeInfo struct {
	reason string
	exit   int
}

var codes = map[int]codeInfo{
	CodeParseError:       {"parse_error", ExitError},
	CodeInvalidRequest:   {"invalid_request", ExitError},
	CodeMethodNotFound:   {"method_not_found", ExitError},
	CodeInvalidParams:    {"invalid_params", ExitUsage},
	CodeInternalError:    {"internal_error", ExitError},
	CodeUnauthorized:     {"unauthorized", ExitNotConnected},
	CodeProtocolMismatch: {"protocol_mismatch", ExitNotConnected},
	CodeNotReady:         {"not_ready", ExitError},
	CodeDenied:           {"denied", ExitDenied},
	CodeCancelled:        {"cancelled", ExitDenied},
	CodeExpired:          {"expired", ExitPending},
	CodePolicyDenied:     {"policy_denied", ExitDenied},
	CodeRateLimited:      {"rate_limited", ExitError},
	CodeLimitReached:     {"limit_reached", ExitError},
	CodeBusy:             {"busy", ExitError},
	CodeNotFound:         {"not_found", ExitNotFound},
	CodePortNotListening: {"port_not_listening", ExitNotFound},
	CodeTunnelFailed:     {"tunnel_failed", ExitError},
	CodeLoadFailed:       {"load_failed", ExitError},
	CodeTransferFailed:   {"transfer_failed", ExitError},
	CodeTooLarge:         {"too_large", ExitError},
	CodeAmbiguous:        {"ambiguous", ExitUsage},
	CodeUnsupported:      {"unsupported", ExitError},
}

// ReasonOf returns the reason of an error code, or "error" for a code the
// table lacks.
func ReasonOf(code int) string {
	if c, ok := codes[code]; ok {
		return c.reason
	}
	return "error"
}

// ExitCodeOf returns the CLI's exit code for an error code: 1 for a code
// the table lacks.
func ExitCodeOf(code int) int {
	if c, ok := codes[code]; ok {
		return c.exit
	}
	return ExitError
}

// Error is a JSON-RPC error object. Message is English, for people; the
// reason in Data is the stable string for programs (§4.4). Neither may hold
// a secret, a key or the token (AGENTS.md invariant 3).
type Error struct {
	Code    int            `json:"code"`
	Message string         `json:"message"`
	Data    map[string]any `json:"data,omitempty"`
}

// Errorf returns an error of code, with its reason in Data.
func Errorf(code int, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...), Data: map[string]any{"reason": ReasonOf(code)}}
}

// With sets a field of Data and returns e.
func (e *Error) With(key string, value any) *Error {
	if e.Data == nil {
		e.Data = map[string]any{}
	}
	e.Data[key] = value
	return e
}

// Reason returns Data's reason, or the code's when Data has none.
func (e *Error) Reason() string {
	if r, ok := e.Data["reason"].(string); ok && r != "" {
		return r
	}
	return ReasonOf(e.Code)
}

// Error returns "<reason>: <message>", as the CLI prints it after
// "phroura: " (§7.2).
func (e *Error) Error() string { return e.Reason() + ": " + e.Message }

// ExitCode returns the CLI's exit code for e.
func (e *Error) ExitCode() int { return ExitCodeOf(e.Code) }

// AsError returns the *Error in err's chain, if there is one.
func AsError(err error) (*Error, bool) {
	var e *Error
	if errors.As(err, &e) {
		return e, true
	}
	return nil, false
}
