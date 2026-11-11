package cdpgate

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Limits of the WebSocket layer (protocol §5.7).
const (
	// MaxMessage bounds one message either way: screenshots and PDFs come
	// as base64 in one message.
	MaxMessage = 64 << 20
	// maxHandshake bounds the opening request of a client, and
	// handshakeTimeout the time it may take to send it.
	maxHandshake     = 8 << 10
	handshakeTimeout = 5 * time.Second
)

const wsGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

var errTooLarge = errors.New("ws: message too large")

// wsConn is a WebSocket connection carrying text messages: enough of RFC
// 6455 for the DevTools protocol, without extensions or subprotocols.
type wsConn struct {
	c      net.Conn
	br     *bufio.Reader
	client bool // masks what it sends
	wmu    sync.Mutex
}

// dialWS opens a WebSocket to a ws:// URL on this machine. It sends no
// Origin header: Chrome refuses DevTools connections that carry one it was
// not told to allow (S19).
func dialWS(raw string, timeout time.Duration) (*wsConn, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "ws" {
		return nil, fmt.Errorf("ws: unsupported scheme %q", u.Scheme)
	}
	host := u.Host
	if u.Port() == "" {
		host = net.JoinHostPort(u.Hostname(), "80")
	}
	c, err := net.DialTimeout("tcp", host, timeout)
	if err != nil {
		return nil, err
	}
	c.SetDeadline(time.Now().Add(timeout))
	var nonce [16]byte
	rand.Read(nonce[:])
	key := base64.StdEncoding.EncodeToString(nonce[:])
	req := "GET " + u.RequestURI() + " HTTP/1.1\r\nHost: " + u.Host +
		"\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: " + key +
		"\r\nSec-WebSocket-Version: 13\r\n\r\n"
	if _, err := io.WriteString(c, req); err != nil {
		c.Close()
		return nil, err
	}
	br := bufio.NewReaderSize(c, 64<<10)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet})
	if err != nil {
		c.Close()
		return nil, err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSwitchingProtocols || resp.Header.Get("Sec-WebSocket-Accept") != acceptKey(key) {
		c.Close()
		return nil, fmt.Errorf("ws: handshake refused: %s", resp.Status)
	}
	c.SetDeadline(time.Time{})
	return &wsConn{c: c, br: br, client: true}, nil
}

// handshake is a client's opening request, read by acceptWS.
type handshake struct {
	path string
	key  string
}

// readHandshake reads an opening request of at most maxHandshake bytes. A
// connection sshd forwards has no deadlines (S19: net/http cannot take it
// back from its server either), so a timer closes it if the request takes
// longer than handshakeTimeout.
func readHandshake(c net.Conn, br *bufio.Reader) (*handshake, error) {
	timer := time.AfterFunc(handshakeTimeout, func() { c.Close() })
	defer timer.Stop()
	var head bytes.Buffer
	for {
		line, err := br.ReadSlice('\n')
		if head.Len()+len(line) > maxHandshake {
			return nil, errors.New("ws: opening request too large")
		}
		head.Write(line)
		if err != nil {
			return nil, err
		}
		if len(line) <= 2 && strings.TrimRight(string(line), "\r\n") == "" {
			break
		}
	}
	r, err := http.ReadRequest(bufio.NewReader(&head))
	if err != nil {
		return nil, err
	}
	if r.Method != http.MethodGet || !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") || r.Header.Get("Sec-WebSocket-Key") == "" {
		return &handshake{path: ""}, nil
	}
	return &handshake{path: r.URL.Path, key: r.Header.Get("Sec-WebSocket-Key")}, nil
}

// refuse answers an opening request with status and closes the connection.
// The response never echoes the request: the path carries tokens.
func refuse(c net.Conn, status int) {
	fmt.Fprintf(c, "HTTP/1.1 %d %s\r\nContent-Length: 0\r\nConnection: close\r\n\r\n", status, http.StatusText(status))
	c.Close()
}

// upgrade completes the handshake of a client acceptWS read.
func upgrade(c net.Conn, br *bufio.Reader, key string) (*wsConn, error) {
	resp := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + acceptKey(key) + "\r\n\r\n"
	if _, err := io.WriteString(c, resp); err != nil {
		c.Close()
		return nil, err
	}
	return &wsConn{c: c, br: br}, nil
}

func acceptKey(key string) string {
	sum := sha1.Sum([]byte(key + wsGUID))
	return base64.StdEncoding.EncodeToString(sum[:])
}

// Read returns the next message, answering pings on the way. It returns
// io.EOF once the peer closes.
func (c *wsConn) Read() ([]byte, error) {
	var msg bytes.Buffer
	for {
		var h [2]byte
		if _, err := io.ReadFull(c.br, h[:]); err != nil {
			return nil, err
		}
		fin, op := h[0]&0x80 != 0, h[0]&0x0f
		masked := h[1]&0x80 != 0
		n := uint64(h[1] & 0x7f)
		switch n {
		case 126:
			var b [2]byte
			if _, err := io.ReadFull(c.br, b[:]); err != nil {
				return nil, err
			}
			n = uint64(binary.BigEndian.Uint16(b[:]))
		case 127:
			var b [8]byte
			if _, err := io.ReadFull(c.br, b[:]); err != nil {
				return nil, err
			}
			n = binary.BigEndian.Uint64(b[:])
		}
		if op >= 0x8 && (n > 125 || !fin) {
			return nil, errors.New("ws: bad control frame")
		}
		if n > MaxMessage || uint64(msg.Len())+n > MaxMessage {
			return nil, errTooLarge
		}
		var mask [4]byte
		if masked {
			if _, err := io.ReadFull(c.br, mask[:]); err != nil {
				return nil, err
			}
		}
		// Grows with what arrives, not with what the header claims.
		var p bytes.Buffer
		if _, err := io.CopyN(&p, c.br, int64(n)); err != nil {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
		b := p.Bytes()
		if masked {
			for i := range b {
				b[i] ^= mask[i&3]
			}
		}
		switch op {
		case 0x8: // close
			c.writeFrame(0x8, nil)
			return nil, io.EOF
		case 0x9: // ping
			if err := c.writeFrame(0xA, b); err != nil {
				return nil, err
			}
		case 0xA: // pong
		case 0x0, 0x1, 0x2:
			msg.Write(b)
			if fin {
				return msg.Bytes(), nil
			}
		default:
			return nil, fmt.Errorf("ws: opcode %#x", op)
		}
	}
}

// Write sends one text message. Several goroutines may call it.
func (c *wsConn) Write(p []byte) error {
	if len(p) > MaxMessage {
		return errTooLarge
	}
	return c.writeFrame(0x1, p)
}

func (c *wsConn) writeFrame(op byte, p []byte) error {
	h := make([]byte, 0, 14)
	h = append(h, 0x80|op)
	maskBit := byte(0)
	if c.client {
		maskBit = 0x80
	}
	switch {
	case len(p) < 126:
		h = append(h, maskBit|byte(len(p)))
	case len(p) < 1<<16:
		h = append(h, maskBit|126)
		h = binary.BigEndian.AppendUint16(h, uint16(len(p)))
	default:
		h = append(h, maskBit|127)
		h = binary.BigEndian.AppendUint64(h, uint64(len(p)))
	}
	if c.client {
		var mask [4]byte
		rand.Read(mask[:])
		h = append(h, mask[:]...)
		q := make([]byte, len(p))
		for i := range p {
			q[i] = p[i] ^ mask[i&3]
		}
		p = q
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if _, err := c.c.Write(h); err != nil {
		return err
	}
	_, err := c.c.Write(p)
	return err
}

// Close closes the connection without a closing handshake.
func (c *wsConn) Close() error { return c.c.Close() }
