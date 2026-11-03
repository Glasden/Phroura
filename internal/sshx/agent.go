package sshx

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

const (
	agentListTimeout = 5 * time.Second
	agentSignTimeout = 30 * time.Second
)

// Both net.Conn and an overlapped Windows pipe support these operations.
type agentTransport interface {
	io.ReadWriteCloser
	SetDeadline(time.Time) error
}

type agentConnection struct {
	conn agentTransport
	stop func() bool
}

func identityAgentPath(configured string) string {
	if strings.EqualFold(configured, "none") {
		return ""
	}
	if configured != "" && configured != "SSH_AUTH_SOCK" {
		return configured
	}
	if socket := os.Getenv("SSH_AUTH_SOCK"); socket != "" {
		return socket
	}
	return defaultAgentPath()
}

func (l *identities) closeAgent() {
	if l.agent != nil {
		l.agent.stop()
		l.agent.conn.Close()
	}
	for _, signer := range l.signers {
		if lazy, ok := signer.(*lazySigner); ok {
			clear(lazy.encrypted)
			lazy.encrypted = nil
		}
	}
}

func (l *identities) loadAgent() ([]ssh.Signer, error) {
	if l.agentPath == "" {
		return nil, nil
	}
	unavailable := func(reason string) ([]ssh.Signer, error) {
		l.triedAgent = []TriedIdentity{{File: "ssh-agent (" + l.agentPath + ")", Reason: reason}}
		if err := l.ctx.Err(); err != nil {
			l.err = err
			return nil, err
		}
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(l.ctx, agentListTimeout)
	defer cancel()
	conn, err := openAgent(ctx, l.agentPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return unavailable("not running")
		}
		return unavailable("unreachable")
	}
	l.agent = &agentConnection{conn: conn, stop: context.AfterFunc(l.ctx, func() { conn.Close() })}
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		conn.Close()
		return unavailable("unreachable")
	}
	signers, err := agent.NewClient(conn).Signers()
	if err != nil {
		conn.Close()
		return unavailable("unreachable")
	}
	if len(signers) == 0 {
		conn.Close()
		return unavailable("no keys")
	}
	l.agentKeys = make(map[string]bool)
	byKey := make(map[string]ssh.Signer)
	for _, signer := range signers {
		byKey[string(signer.PublicKey().Marshal())] = signer
	}
	var selected []ssh.Signer
	for _, file := range l.files {
		if pub := identityPublicKey(file); pub != nil {
			key := string(pub.Marshal())
			if signer := byKey[key]; signer != nil && !l.agentKeys[key] {
				l.agentKeys[key] = true
				selected = append(selected, &agentSigner{AlgorithmSigner: signer.(ssh.AlgorithmSigner), owner: l})
			}
		}
	}
	for _, signer := range signers {
		key := string(signer.PublicKey().Marshal())
		if l.identitiesOnly || l.agentKeys[key] {
			continue
		}
		l.remainingAgent = append(l.remainingAgent, &agentSigner{AlgorithmSigner: signer.(ssh.AlgorithmSigner), owner: l})
	}
	if len(selected) == 0 && len(l.remainingAgent) == 0 {
		conn.Close()
		return unavailable("no matching keys")
	}
	return selected, nil
}

// The agent package's Signers returns AlgorithmSigners, including RSA SHA2.
// Set each operation's deadline afresh: listing's deadline must not expire
// while the server is still deciding whether to accept a public key.
type agentSigner struct {
	ssh.AlgorithmSigner
	owner *identities
}

func (s *agentSigner) Sign(rand io.Reader, data []byte) (*ssh.Signature, error) {
	return s.SignWithAlgorithm(rand, data, "")
}

func (s *agentSigner) SignWithAlgorithm(rand io.Reader, data []byte, algorithm string) (*ssh.Signature, error) {
	if err := s.owner.agent.conn.SetDeadline(time.Now().Add(agentSignTimeout)); err != nil {
		return nil, s.signError("ssh: agent is unavailable")
	}
	sig, err := s.AlgorithmSigner.SignWithAlgorithm(rand, data, algorithm)
	if err != nil {
		return nil, s.signError("ssh: agent could not sign the accepted identity")
	}
	return sig, nil
}

func (s *agentSigner) signError(message string) error {
	// An agent's error text is not trusted to omit secret material. Do not
	// stop authentication: the identity files may still sign. x/crypto
	// gives up the agent's other keys of this step with this one, so no
	// file is skipped for being in the agent any more.
	s.owner.agentKeys = nil
	if err := s.owner.ctx.Err(); err != nil {
		s.owner.err = err
		return err
	}
	return errors.New(message)
}
