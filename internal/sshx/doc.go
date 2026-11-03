// Package sshx is the terminal's SSH layer (ADR-0001): it reads the subset of
// OpenSSH's ssh_config that Phroura supports, verifies host keys against
// known_hosts, authenticates with ssh-agent and private key files, dials the
// server (optionally through ProxyJump hosts) and keeps the connection alive.
//
// All paths handled here are paths on the local (Windows) machine, so this
// package uses path/filepath; server paths never pass through it.
//
// # ssh_config
//
// ParseConfig and LoadConfig understand the OpenSSH file format: keywords are
// case-insensitive, "Key Value" and "Key=Value" are both accepted, arguments
// may be quoted with " or ' (backslash escapes \", \', \\ and, outside
// quotes, "\ "), and an argument starting with # begins a comment. For each
// keyword the first value obtained wins, across all Host blocks that match the
// alias; options before the first Host line apply to every host. Host lines
// take several patterns with the * and ? wildcards and !negation (a matching
// negated pattern excludes the block).
//
// Config.Hosts lists literal aliases for the connection picker in file order,
// preserving the first spelling and skipping wildcards, negations and aliases
// excluded by their own block. Config.Target resolves one connection input using
// ProxyJump's [user@]host[:port] syntax (including ssh:// and bracketed IPv6),
// with explicit user and port taking precedence over matching Host options.
//
// Supported keywords: Host, HostName, HostKeyAlias, User, Port, IdentityFile,
// IdentityAgent, IdentitiesOnly, ProxyJump, ProxyCommand (recorded only so
// that Dial can refuse it), UserKnownHostsFile, StrictHostKeyChecking,
// ServerAliveInterval, ServerAliveCountMax and ConnectTimeout. IdentityFile
// accumulates over all matching lines; UserKnownHostsFile takes several
// files on one line and, as in OpenSSH, the first line obtained wins.
// IdentityFile and UserKnownHostsFile expand a leading ~ and the tokens %d
// (home), %u (local user), %h (remote host name), %r (remote user), %p
// (port), %n (alias as given), %l and %L (local host name, with and without
// domain) and %%. HostName expands %h (the alias) and %%.
//
// Not supported:
//   - Match blocks: their contents are skipped until the next Host line.
//   - Include: the line is ignored.
//   - Every other keyword is ignored, notably CanonicalizeHostname,
//     CheckHostIP, GlobalKnownHostsFile, CertificateFile,
//     AddKeysToAgent, ForwardAgent and the -o style overrides.
//   - The tokens %C, %i, %j, %k and ${VAR} environment references are left
//     as written outside IdentityAgent. IdentityAgent accepts a whole-value
//     $VAR or ${VAR} reference, or expands paths like IdentityFile.
//
// Differences from OpenSSH:
//   - Host patterns match case-insensitively.
//   - Relative IdentityFile and UserKnownHostsFile paths resolve against the
//     home directory (OpenSSH uses the working directory, which means nothing
//     for a GUI application).
//   - When UserKnownHostsFile is not set, ~/.ssh/known_hosts and
//     ~/.ssh/known_hosts2 are read, as OpenSSH does; there is no global file.
//
// # Host keys
//
// Host keys are always checked strictly against the user's known_hosts
// files, whatever StrictHostKeyChecking says (the value is only reported in
// HostConfig): an unknown host fails with *UnknownHostError and a changed key
// with *HostKeyMismatchError. After explicit user approval, AddKnownHost appends
// an unknown key to the first UserKnownHostsFile (the default is
// ~/.ssh/known_hosts). It creates missing directories/files with 0700/0600,
// preserves existing bytes, and writes unhashed names with LF and no BOM.
// HostKeyAlias is written without a port; other names include non-default
// ports. UnknownHostError carries the certified key for an unverified host
// certificate. No write is available for changed keys, UserKnownHostsFile none,
// or a replacement HostKeyCallback. Unlike OpenSSH, there is no automatic
// trust-on-first-use mode.
// The connection only offers the host key algorithms of the keys known_hosts
// has for the host, so that a server with several host keys presents the one
// that can be verified.
// HostKeyAlias uses its lower-case value without token expansion or a port
// for known_hosts and certificate principals; the dialed address is unchanged.
//
// Host certificates are accepted when an @cert-authority line for the host
// holds the CA that signed them and they are valid for HostKeyAlias, or the
// host name dialed when no alias is set.
// When a CA is known for the host, every certificate algorithm is offered,
// first; otherwise only the certificates of the known key types, after the
// plain ones. As in OpenSSH, a certificate that does not verify is judged as the plain
// key it certifies (so it may still match a host key line, or fail as
// unknown), except that a certificate from a trusted CA that is invalid
// (expired, other principals) fails with an error naming the certificate,
// and one whose CA is marked @revoked is refused. CA lines never count as
// host keys: a host covered only by a CA that presents a plain key is
// unknown, not changed.
//
// # Authentication
//
// Public key authentication tries ssh-agent keys in agent order, then the
// IdentityFile list, or ~/.ssh/id_ed25519, id_ecdsa and id_rsa when none is
// configured. IdentityAgent none disables the agent; an unset value or
// SSH_AUTH_SOCK uses that environment variable, then on Windows the named pipe
// \\.\pipe\openssh-ssh-agent. Other paths use Unix sockets; Windows also
// accepts named pipes. Missing/unreachable/empty agents fall back to files;
// their diagnostic appears only if no identity is usable. Agent operations
// have deadlines (5 seconds to connect/list, 30 seconds to sign); context
// cancellation or the handshake timeout closes the connection, and each hop
// closes its agent after authentication. Files matching agent keys are skipped.
// IdentitiesOnly yes selects only agent keys matching configured/default files'
// public keys, without asking for passphrases.
//
// As in OpenSSH, encrypted keys with an accessible public key (OpenSSH's clear
// public key or a sibling .pub file) are offered before asking for a passphrase.
// Only an accepted key invokes DialOptions.Passphrase, with the hop's target
// and attempt number. RSA uses negotiated SHA2 signatures when supported.
// Incorrect passphrases are retried up to three times. Canceling or exhausting
// attempts aborts authentication with *PassphraseError, which is not retryable.
// Unlike OpenSSH, old encrypted PEM files without a public key must be
// decrypted before offering them; canceling or exhausting attempts skips that
// file. A nil callback skips encrypted keys. The handshake budget is suspended
// during file loading/decryption/prompts, but context cancellation returns
// without waiting for the callback and clears any late passphrase answer.
// Passphrase slices are cleared after use; errors omit secrets and parser or
// callback error text. DialOptions.Keys can retain decrypted signers in memory
// across reconnects; unencrypted files are reread and file changes invalidate
// cached signers. Unlike OpenSSH, decrypted keys are never added to an agent.
//
// TODO: keyboard-interactive and password authentication.
package sshx
