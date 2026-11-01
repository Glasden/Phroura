// Package proto is the one implementation of the protocol between the
// helper and the terminal (docs/protocol.md): NDJSON framing, JSON-RPC 2.0
// messages, error codes and the types of the methods. Both ends import it;
// change docs/protocol.md first, then this package, then the ends
// (AGENTS.md invariant 2).
package proto

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sync"
)

// Version is the protocol version both ends exchange in hello (§3.5). Only
// incompatible changes raise it.
const Version = 1

// MaxMessageSize is the largest message either end accepts, in bytes,
// without its newline (§4.1).
const MaxMessageSize = 1 << 20

// ErrTooLarge is returned for a message over MaxMessageSize. A Reader that
// returned it cannot find the next message: close the stream.
var ErrTooLarge = errors.New("proto: message too large")

// Message is one JSON-RPC 2.0 message (§4.2): a request has Method and ID,
// a notification Method alone, and a response ID with Result or Error.
type Message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// IsRequest reports whether m is a request, which needs a response.
func (m *Message) IsRequest() bool { return m.Method != "" && hasID(m.ID) }

// IsNotification reports whether m is a notification, which gets none.
func (m *Message) IsNotification() bool { return m.Method != "" && !hasID(m.ID) }

// IsResponse reports whether m is a response.
func (m *Message) IsResponse() bool { return m.Method == "" && len(m.ID) > 0 }

// hasID reports whether a request carries an ID. JSON-RPC 2.0 discourages
// a null ID; such a message is taken as a notification.
func hasID(id json.RawMessage) bool {
	return len(id) > 0 && !bytes.Equal(bytes.TrimSpace(id), []byte("null"))
}

// validID reports whether id is a string or a number, the IDs JSON-RPC 2.0
// allows besides null.
func validID(id json.RawMessage) bool {
	id = bytes.TrimSpace(id)
	if len(id) == 0 {
		return false
	}
	switch c := id[0]; {
	case c == '"':
		var s string
		return json.Unmarshal(id, &s) == nil
	case c == '-' || c >= '0' && c <= '9':
		var n json.Number
		return json.Unmarshal(id, &n) == nil
	}
	return false
}

// Reader reads messages, one per line.
type Reader struct {
	br  *bufio.Reader
	buf []byte
}

// NewReader returns a Reader of r.
func NewReader(r io.Reader) *Reader {
	return &Reader{br: bufio.NewReaderSize(r, 64<<10)}
}

// Read returns the next message, skipping blank lines. At the end of the
// stream it returns io.EOF. A line over MaxMessageSize returns ErrTooLarge.
// A line that is not JSON returns a *Error with CodeParseError, and one that
// is not a JSON-RPC 2.0 message (a batch, which §4.2 rules out, a scalar, a
// method that is no string…) a *Error with CodeInvalidRequest together
// with the message, whose ID the error response repeats; after both the
// Reader goes on with the next line.
func (r *Reader) Read() (*Message, error) {
	for {
		line, err := r.line()
		if err != nil {
			return nil, err
		}
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			continue
		}
		var m Message
		if err := json.Unmarshal(line, &m); err != nil {
			if !json.Valid(line) {
				return nil, Errorf(CodeParseError, "message is not valid JSON")
			}
			// JSON, but not a message object: keep its id when one can
			// be read, for the error response to repeat.
			var probe struct {
				ID json.RawMessage `json:"id"`
			}
			bad := &Message{}
			if json.Unmarshal(line, &probe) == nil && validID(probe.ID) {
				bad.ID = probe.ID
			}
			return bad, Errorf(CodeInvalidRequest, "message is not a JSON-RPC 2.0 object")
		}
		if m.JSONRPC != "2.0" {
			return &m, Errorf(CodeInvalidRequest, `jsonrpc must be "2.0"`)
		}
		switch {
		case m.Method != "" && (m.Result != nil || m.Error != nil):
			return &m, Errorf(CodeInvalidRequest, "a request has no result or error")
		case m.Method == "" && len(m.ID) == 0:
			return &m, Errorf(CodeInvalidRequest, "message has neither method nor id")
		case m.Method == "" && m.Result == nil && m.Error == nil:
			return &m, Errorf(CodeInvalidRequest, "a response needs a result or an error")
		}
		return &m, nil
	}
}

// line reads up to the next newline, without it. The last line of a
// stream may lack its newline.
func (r *Reader) line() ([]byte, error) {
	r.buf = r.buf[:0]
	for {
		chunk, err := r.br.ReadSlice('\n')
		r.buf = append(r.buf, chunk...)
		if len(bytes.TrimRight(r.buf, "\r\n")) > MaxMessageSize {
			return nil, ErrTooLarge
		}
		switch {
		case err == nil:
			return bytes.TrimRight(r.buf, "\r\n"), nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case errors.Is(err, io.EOF) && len(r.buf) > 0:
			return r.buf, nil
		default:
			return nil, err
		}
	}
}

// Writer writes messages, one per line. Its methods are safe from any
// goroutine: each message is written whole.
type Writer struct {
	mu sync.Mutex
	w  io.Writer
}

// NewWriter returns a Writer to w.
func NewWriter(w io.Writer) *Writer { return &Writer{w: w} }

// Write writes m with JSONRPC set to "2.0". A message over MaxMessageSize
// is not written and returns ErrTooLarge.
func (w *Writer) Write(m *Message) error {
	m.JSONRPC = "2.0"
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(m); err != nil { // Encode ends the line with '\n'
		return err
	}
	if b.Len()-1 > MaxMessageSize {
		return ErrTooLarge
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	_, err := w.w.Write(b.Bytes())
	return err
}
