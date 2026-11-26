package proto

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"
	"sync/atomic"
)

// ErrClosed is returned by calls on a closed Conn.
var ErrClosed = errors.New("proto: connection closed")

// Handler serves a request. It returns the result, sent as the response's
// result ({} when nil), or an error: a *Error is sent as it is, any other
// error as internal_error without its text, as such errors may say more
// than the other end should see.
type Handler func(ctx context.Context, req *Request) (any, error)

// Request is a request a Handler serves.
type Request struct {
	Method string
	Params json.RawMessage

	id       json.RawMessage
	conn     *Conn
	close    bool
	after    []func()
	deferred bool
	// once is made by Defer, so that a Request copies as it did before:
	// a handler that passes on a changed copy, as chana's screenshot does.
	once *sync.Once
}

// Decode unmarshals the params into v, ignoring unknown fields (§3.5).
// Missing params leave v as it is. It returns a *Error with
// CodeInvalidParams when they do not fit v.
func (r *Request) Decode(v any) error {
	if len(r.Params) == 0 {
		return nil
	}
	if err := json.Unmarshal(r.Params, v); err != nil {
		return Errorf(CodeInvalidParams, "invalid params for %s: %v", r.Method, err)
	}
	return nil
}

// Notify sends a notification on the request's connection, before its
// response, as request.pending is (§5.4).
func (r *Request) Notify(method string, params any) error { return r.conn.Notify(method, params) }

// CloseAfterReply closes the connection once the response is written, as
// a refused hello does (§5.1).
func (r *Request) CloseAfterReply() { r.close = true }

// AfterReply runs fn once the response is written, before the next
// request is served: what fn sends follows the response on the wire, as
// tmux.changed follows tmux.subscribe's snapshot (§6.5). It runs only
// after a result, not an error, and not once the connection is closed; fn
// runs on the goroutine that serves requests, so it must not block.
func (r *Request) AfterReply(fn func()) { r.after = append(r.after, fn) }

// Defer takes the request's response out of the order requests are served
// in, for a method that waits on something slow and whose answer nothing
// else depends on (agent.models, §6.27). The handler returns (nil, nil)
// after calling it, and the next request is served at once; the function
// Defer returns, called from any goroutine, writes the response, once.
// Should the handler still return an error or panic, the first of that
// and the function's call is the response. AfterReply and CloseAfterReply do
// not apply. Called after the connection closed, it writes nothing.
func (r *Request) Defer() func(result any, err error) {
	r.deferred = true
	if r.once == nil {
		r.once = new(sync.Once)
	}
	return func(result any, err error) { r.respond(result, err) }
}

// respond writes the response to r, the first time it is called.
func (r *Request) respond(result any, err error) {
	r.once.Do(func() {
		if r.conn.isClosed() {
			return
		}
		r.conn.reply(r.id, result, responseError(err))
	})
}

// responseError is the error a response carries for err: a *Error as it
// is, any other as internal_error without its text.
func responseError(err error) *Error {
	if err == nil {
		return nil
	}
	if e, ok := AsError(err); ok {
		return e
	}
	return Errorf(CodeInternalError, "internal error")
}

// Conn is one end of a connection: it calls the other end, and serves its
// requests with a Handler. Requests are served one at a time, in the order
// they came (§5.1), while responses and notifications keep coming.
type Conn struct {
	rwc      io.ReadWriteCloser
	r        *Reader
	w        *Writer
	handler  Handler
	onNotify func(method string, params json.RawMessage)
	first    string
	unqueued func(method string) bool
	// served is set once the first request has been served; Unqueued
	// requests wait in the order until then, behind hello.
	served atomic.Bool

	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	nextID  int64
	pending map[string]chan *Message
	closed  bool
}

// ConnOptions configure NewConn.
type ConnOptions struct {
	// Handler serves the other end's requests: nil answers them with
	// method_not_found.
	Handler Handler
	// OnNotify hears the other end's notifications, on the goroutine of
	// Run, before the messages after them: a notification sent before a
	// response is heard before Call returns.
	OnNotify func(method string, params json.RawMessage)
	// First, when set, is the method the other end's first message must be
	// a request of, as hello on the channels (§5.1). Any other first
	// message (a request of another method, a notification, a response, a
	// line that is no message) is answered unauthorized, with its ID when
	// it is a request, and closes the connection. The Handler still judges
	// the request itself (the token).
	First string
	// Unqueued, when set, picks the methods whose requests skip the order
	// requests are served in: once the first request has been served, Run
	// hands them to the Handler as it reads them, so a slow request served
	// before them does not hold them up (git.changes and git.worktrees, §6.8).
	// Their Handler must Defer the response or answer at once, as Run reads
	// nothing else while it runs.
	Unqueued func(method string) bool
}

// NewConn returns a Conn on rwc. Call Run to start reading.
func NewConn(rwc io.ReadWriteCloser, opts ConnOptions) *Conn {
	ctx, cancel := context.WithCancel(context.Background())
	return &Conn{
		rwc:      rwc,
		r:        NewReader(rwc),
		w:        NewWriter(rwc),
		handler:  opts.Handler,
		onNotify: opts.OnNotify,
		first:    opts.First,
		unqueued: opts.Unqueued,
		ctx:      ctx,
		cancel:   cancel,
		pending:  map[string]chan *Message{},
	}
}

// Done is closed once the Conn is closed.
func (c *Conn) Done() <-chan struct{} { return c.ctx.Done() }

// Run reads messages until the stream ends or fails, then closes the Conn.
// It returns nil at the end of the stream, and the error otherwise.
func (c *Conn) Run() error {
	reqs := make(chan *Request, 64)
	go c.serve(reqs)
	defer close(reqs)
	defer c.Close()
	gated := c.first != ""
	for {
		m, err := c.r.Read()
		if gated && (err == nil || isMessageError(err)) {
			gated = false
			if err != nil || !m.IsRequest() || m.Method != c.first {
				var id json.RawMessage
				if err == nil && m.IsRequest() {
					id = m.ID
				}
				c.reply(id, nil, Errorf(CodeUnauthorized, "the first message must be %s", c.first))
				return nil
			}
		}
		if err != nil {
			if e, ok := AsError(err); ok {
				var id json.RawMessage
				if m != nil {
					id = m.ID
				}
				c.reply(id, nil, e)
				continue
			}
			if errors.Is(err, ErrTooLarge) {
				c.reply(nil, nil, Errorf(CodeTooLarge, "message over %d bytes", MaxMessageSize))
				return err
			}
			if errors.Is(err, io.EOF) || c.isClosed() {
				return nil
			}
			return err
		}
		switch {
		case m.IsResponse():
			c.mu.Lock()
			ch := c.pending[string(m.ID)]
			delete(c.pending, string(m.ID))
			c.mu.Unlock()
			if ch != nil {
				ch <- m
			}
		case m.IsNotification():
			if c.onNotify != nil {
				c.onNotify(m.Method, m.Params)
			}
		case c.handler == nil:
			c.reply(m.ID, nil, Errorf(CodeMethodNotFound, "unknown method %s", m.Method))
		default:
			req := &Request{Method: m.Method, Params: m.Params, id: m.ID, conn: c}
			if c.unqueued != nil && c.served.Load() && c.unqueued(m.Method) {
				c.serveOne(req)
				continue
			}
			select {
			case reqs <- req:
			default:
				c.reply(m.ID, nil, Errorf(CodeRateLimited, "too many requests in flight"))
			}
		}
	}
}

// isMessageError reports whether err, from Reader.Read, is about one
// message (it was no valid message), after which the stream goes on.
func isMessageError(err error) bool {
	_, ok := AsError(err)
	return ok
}

// serve answers requests one at a time, in order.
func (c *Conn) serve(reqs <-chan *Request) {
	for req := range reqs {
		c.serveOne(req)
		c.served.Store(true)
	}
}

// serveOne serves a request: on serve's goroutine, in order, or on Run's
// for an Unqueued one.
func (c *Conn) serveOne(req *Request) {
	if c.isClosed() {
		return
	}
	result, err := c.handle(req)
	if req.deferred {
		if err != nil {
			req.respond(nil, err)
		}
		return
	}
	e := responseError(err)
	if e != nil {
		result = nil
	}
	c.reply(req.id, result, e)
	if req.close {
		c.Close()
		return
	}
	if e == nil && !c.isClosed() {
		for _, fn := range req.after {
			fn()
		}
	}
}

// handle runs the handler, turning a panic into an internal error.
func (c *Conn) handle(req *Request) (result any, err error) {
	defer func() {
		if p := recover(); p != nil {
			result, err = nil, Errorf(CodeInternalError, "internal error")
		}
	}()
	return c.handler(c.ctx, req)
}

// reply writes the response to the request id: null when the request's
// was unknown.
func (c *Conn) reply(id json.RawMessage, result any, e *Error) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	m := &Message{ID: id}
	if e != nil {
		m.Error = e
	} else {
		raw, err := marshalObject(result)
		if err != nil {
			m.Error = Errorf(CodeInternalError, "internal error")
		} else {
			m.Result = raw
		}
	}
	if err := c.w.Write(m); errors.Is(err, ErrTooLarge) {
		c.w.Write(&Message{ID: id, Error: Errorf(CodeTooLarge, "response over %d bytes", MaxMessageSize)})
	}
}

// Call sends a request and waits for its response, unmarshaling its result
// into result unless nil. An error response returns its *Error. Notifications
// that came before the response have been heard when it returns.
func (c *Conn) Call(ctx context.Context, method string, params, result any) error {
	return c.CallWritten(ctx, method, params, result, nil)
}

// CallWritten is Call that runs written, unless nil, once the request is
// written and before waiting for the response. ctx ends the wait only then:
// a write the other end does not read holds the call.
func (c *Conn) CallWritten(ctx context.Context, method string, params, result any, written func()) error {
	raw, err := marshalObject(params)
	if err != nil {
		return err
	}
	ch := make(chan *Message, 1)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return ErrClosed
	}
	id := json.RawMessage(strconv.FormatInt(c.nextID, 10))
	c.nextID++
	c.pending[string(id)] = ch
	c.mu.Unlock()
	forget := func() {
		c.mu.Lock()
		delete(c.pending, string(id))
		c.mu.Unlock()
	}
	if err := c.w.Write(&Message{ID: id, Method: method, Params: raw}); err != nil {
		forget()
		return err
	}
	if written != nil {
		written()
	}
	answer := func(m *Message) error {
		if m.Error != nil {
			return m.Error
		}
		if result != nil {
			if err := json.Unmarshal(m.Result, result); err != nil {
				return fmt.Errorf("proto: result of %s: %w", method, err)
			}
		}
		return nil
	}
	select {
	case m := <-ch:
		return answer(m)
	case <-ctx.Done():
		forget()
		return ctx.Err()
	case <-c.ctx.Done():
		// A response the other end sent right before closing, as a refused
		// hello's, was handed over before Run saw the end: it wins.
		select {
		case m := <-ch:
			return answer(m)
		default:
		}
		forget()
		return ErrClosed
	}
}

// Notify sends a notification.
func (c *Conn) Notify(method string, params any) error {
	if c.isClosed() {
		return ErrClosed
	}
	raw, err := marshalObject(params)
	if err != nil {
		return err
	}
	return c.w.Write(&Message{Method: method, Params: raw})
}

// Close closes the connection; calls waiting for a response return
// ErrClosed. It is safe to call more than once.
func (c *Conn) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.mu.Unlock()
	c.cancel()
	return c.rwc.Close()
}

func (c *Conn) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

// marshalObject marshals v, with nil as {}.
func marshalObject(v any) (json.RawMessage, error) {
	if v == nil {
		return json.RawMessage("{}"), nil
	}
	return json.Marshal(v)
}
