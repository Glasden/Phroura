package helper

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"time"

	"phroura/internal/proto"
)

const (
	phoneClientSocketEnv      = "PHROURA_PHONE_SOCK"
	unattendedClientSocketEnv = "PHROURA_UNATTENDED_SOCK"
	unattendedNotice          = "phroura: no Phroura device is online; only presets that start without a card can run\n"
)

func phoneClientSocketPath(env Env) (string, error) {
	if sock := env.getenv(phoneClientSocketEnv); sock != "" {
		return sock, nil
	}
	return defaultSocketPath(env, phoneSocketName)
}

func phoneClientTokenPath(sock string) string { return path.Join(path.Dir(sock), phoneTokenName) }

func unattendedClientSocketPath(env Env) (string, error) {
	if sock := env.getenv(unattendedClientSocketEnv); sock != "" {
		return sock, nil
	}
	return defaultSocketPath(env, unattendedSocketName)
}

func unattendedClientTokenPath(sock string) string {
	return path.Join(path.Dir(sock), unattendedTokenName)
}

func (c *cli) connectPhone(origin proto.Origin) (*session, error) {
	sock, err := phoneClientSocketPath(c.env)
	if err != nil {
		return nil, err
	}
	token, err := readToken(phoneClientTokenPath(sock))
	if err != nil {
		return nil, err
	}
	c.phoneAuthToken = token
	return connectChannelA(context.Background(), sock, token, origin, true, c.onNotify)
}

// connectSpawn chooses the endpoint before sending the first command request.
// Only the unavailable errors, including an unanswered hello, allow fallback.
func (c *cli) connectSpawn() (*session, error) {
	s, err := c.fallbackToPhone(c.connect())
	if !errors.Is(err, errNotConnected) {
		return s, err
	}
	unattended, unattendedErr := c.connectUnattended()
	if errors.Is(unattendedErr, errNotConnected) {
		return nil, err
	}
	if unattendedErr == nil {
		c.delegateProgress("%s", unattendedNotice)
	}
	return unattended, unattendedErr
}

func (c *cli) fallbackToPhone(s *session, desktopErr error) (*session, error) {
	if errors.Is(desktopErr, errNotConnected) {
		if phone, err := c.connectPhone(DetectOrigin(c.env)); !errors.Is(err, errNotConnected) {
			return phone, err
		}
	}
	return s, desktopErr
}

func (c *cli) connectUnattended() (*session, error) {
	sock, err := unattendedClientSocketPath(c.env)
	if err != nil {
		return nil, err
	}
	token, err := readToken(unattendedClientTokenPath(sock))
	if err != nil {
		return nil, err
	}
	c.unattendedAuthToken = token
	s, err := connectChannelA(context.Background(), sock, token, DetectOrigin(c.env), false, nil)
	if e, ok := proto.AsError(err); ok && e.Code == proto.CodeNotReady {
		return nil, errNotConnected
	}
	return s, err
}

// phoneApproval tracks the request currently being waited on. Notifications
// from other calls cannot cause a later spawn to resume the wrong request.
type phoneApproval struct {
	requestID string
	offered   string
}

func (s *session) notePending(id string) {
	s.approvalMu.Lock()
	defer s.approvalMu.Unlock()
	if a := s.approval; a != nil && a.requestID == "" && a.offered == "" {
		a.requestID = id
	}
}

func (s *session) noteOffered(id string) bool {
	s.approvalMu.Lock()
	defer s.approvalMu.Unlock()
	a := s.approval
	if s.phone || a == nil || a.offered != "" || (a.requestID != "" && a.requestID != id) {
		return false
	}
	a.offered = id
	return true
}

// callApproval continues on the phone only when the desktop reported a
// forwarded card and then lost the connection before a final response.
// The returned ID identifies a request queried on the phone after a drop.
func (c *cli) callApproval(s *session, method string, params any, id string, wait, secs int) (json.RawMessage, error, string) {
	if s.phone {
		raw, err := s.call(method, params, secs)
		return raw, err, ""
	}
	s.approvalMu.Lock()
	s.approval = &phoneApproval{requestID: id}
	s.approvalMu.Unlock()
	start := time.Now()
	raw, err := s.call(method, params, secs)
	var link *linkError
	lost := errors.Is(err, errConnectionLost) || errors.As(err, &link)
	if lost {
		// Finish processing desktop notifications before replacing its connection.
		s.close()
	}
	s.approvalMu.Lock()
	offered := s.approval.offered
	s.approval = nil
	s.approvalMu.Unlock()
	if !lost || offered == "" {
		return raw, err, ""
	}
	phone, err := c.connectPhone(s.origin)
	if err != nil {
		return nil, err, offered
	}
	defer phone.close()
	remaining := max(0, wait-int(time.Since(start)/second))
	raw, err = phone.call(proto.MethodRequestWait, proto.RequestWaitParams{RequestID: offered, Timeout: &remaining}, remaining+pingTimeout)
	return raw, err, offered
}
