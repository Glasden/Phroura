package helper

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"phroura/internal/proto"
)

func (e Env) shmDir() string {
	root := e.ShmRoot
	if root == "" {
		root = "/dev/shm"
	}
	uid := 0
	if e.Getuid != nil {
		uid = e.Getuid()
	}
	return path.Join(root, "phroura-"+strconv.Itoa(uid))
}

// Hold each directory open and address children through its descriptor. Renaming
// a checked directory cannot redirect a subsequent write into another tree.
func privateDir(parent int, name string, uid int, create bool) (*os.File, error) {
	fd, err := syscall.Openat(parent, name, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if errors.Is(err, syscall.ENOENT) && create {
		if err = syscall.Mkdirat(parent, name, 0700); err != nil && !errors.Is(err, syscall.EEXIST) {
			return nil, err
		}
		fd, err = syscall.Openat(parent, name, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	}
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	var stat syscall.Stat_t
	if err = syscall.Fstat(fd, &stat); err != nil || stat.Uid != uint32(uid) || stat.Mode&07777 != 0700 {
		f.Close()
		return nil, errors.New("unsafe private directory")
	}
	return f, nil
}
func fdPath(f *os.File) string { return "/proc/self/fd/" + strconv.Itoa(int(f.Fd())) }
func (s *serveState) secretRoot(create bool) (*os.File, error) {
	e := s.cli.env
	uid := 0
	if e.Getuid != nil {
		uid = e.Getuid()
	}
	root := e.ShmRoot
	if root == "" {
		root = "/dev/shm"
	}
	parent, err := openDirectory(root)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	base, err := privateDir(int(parent.Fd()), path.Base(e.shmDir()), uid, create)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	secrets, err := privateDir(int(base.Fd()), "secrets", uid, create)
	if err != nil {
		return nil, err
	}
	// Each caller opens its own file description. flock therefore serializes
	// independent serve processes as well as independent states in this process.
	for {
		err = syscall.Flock(int(secrets.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		secrets.Close()
		return nil, err
	}
	// Closing this descriptor releases the lock after the complete operation.
	return secrets, nil
}
func (s *serveState) secretScope(root *os.File, scope string, create bool) (*os.File, error) {
	uid := 0
	if s.cli.env.Getuid != nil {
		uid = s.cli.env.Getuid()
	}
	return privateDir(int(root.Fd()), cleanScope(scope), uid, create)
}
func cleanScope(scope string) string { return proto.SecretScopeDir(scope) }

func createPrivateTemp(dir *os.File) (*os.File, error) {
	var random [16]byte
	if _, err := rand.Read(random[:]); err != nil {
		return nil, err
	}
	temp := ".tmp-" + hex.EncodeToString(random[:])
	fd, err := syscall.Openat(int(dir.Fd()), temp, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), temp), nil
}

func atomicPrivateFile(dir *os.File, name string, b []byte) error {
	f, err := createPrivateTemp(dir)
	if err != nil {
		return err
	}
	temp := f.Name()
	defer os.Remove(path.Join(fdPath(dir), temp))
	_, err = f.Write(b)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return syscall.Renameat(int(dir.Fd()), temp, int(dir.Fd()), name)
}
func readMetadata(dir *os.File, name string) (proto.SecretMetadata, error) {
	var m proto.SecretMetadata
	info, err := os.Lstat(path.Join(fdPath(dir), name))
	if err != nil {
		return m, err
	}
	if !info.Mode().IsRegular() {
		return m, errNotRegularFile
	}
	fd, err := syscall.Openat(int(dir.Fd()), name, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return m, err
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	info, err = f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 32768 {
		return m, errors.New("invalid metadata")
	}
	b, err := io.ReadAll(io.LimitReader(f, 32769))
	if err != nil {
		return m, err
	}
	if len(b) > 32768 {
		return m, errors.New("invalid metadata")
	}
	err = json.Unmarshal(b, &m)
	return m, err
}

// secretValueInfo checks the leaf through the already-open scope directory.
// Only ENOENT is absence; a symlink, special file or other error is unsafe.
func secretValueInfo(dir *os.File, name string) (os.FileInfo, error) {
	info, err := os.Lstat(path.Join(fdPath(dir), name))
	if os.IsNotExist(err) {
		regularRemove(fdPath(dir), name+".meta.json")
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errNotRegularFile
	}
	return info, nil
}

func (s *serveState) secretError() error {
	s.diagnostic("secret storage validation or operation failed")
	return proto.Errorf(proto.CodeInternalError, "secret storage validation or operation failed")
}
func (s *serveState) storeSecret(p proto.SecretStoreParams) (any, error) {
	s.secretMu.Lock()
	defer s.secretMu.Unlock()
	root, err := s.secretRoot(true)
	if err != nil {
		return nil, s.secretError()
	}
	defer root.Close()
	dir, err := s.secretScope(root, p.Scope, true)
	if err != nil {
		return nil, s.secretError()
	}
	defer dir.Close()
	// Sanitized scope collisions must not silently mix secrets from two sessions.
	entries, err := os.ReadDir(fdPath(dir))
	if err != nil {
		return nil, s.secretError()
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".meta.json") {
			m, err := readMetadata(dir, entry.Name())
			if err != nil {
				return nil, s.secretError()
			}
			if m.Scope != p.Scope {
				return nil, proto.Errorf(proto.CodeInvalidParams, "scope directory collides with another scope")
			}
		}
	}
	now := s.cli.env.now().UTC()
	expires := now.Add(time.Duration(p.Lifetime()) * time.Second).Format(time.RFC3339)
	m := proto.SecretMetadata{Scope: p.Scope, Name: p.Name, Why: p.Why, CreatedAt: now.Format(time.RFC3339), ExpiresAt: expires}
	metadata, _ := json.Marshal(m)
	// Publish metadata first: a crash never leaves a new value without an expiry.
	if err = atomicPrivateFile(dir, p.Name+".meta.json", metadata); err == nil {
		err = atomicPrivateFile(dir, p.Name, []byte(p.Value))
	}
	if err != nil {
		regularRemove(fdPath(dir), p.Name)
		regularRemove(fdPath(dir), p.Name+".meta.json")
		return nil, s.secretError()
	}
	return proto.SecretStoreResult{Path: path.Join(s.cli.env.shmDir(), "secrets", cleanScope(p.Scope), p.Name), ExpiresAt: expires}, nil
}
func regularRemove(dir, name string) bool {
	file := path.Join(dir, name)
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	return os.Remove(file) == nil
}
func (s *serveState) deleteSecret(p proto.SecretDeleteParams) (any, error) {
	s.secretMu.Lock()
	defer s.secretMu.Unlock()
	root, err := s.secretRoot(false)
	if os.IsNotExist(err) {
		return proto.SecretDeleteResult{}, nil
	}
	if err != nil {
		return nil, s.secretError()
	}
	defer root.Close()
	dir, err := s.secretScope(root, p.Scope, false)
	if os.IsNotExist(err) {
		return proto.SecretDeleteResult{}, nil
	}
	if err != nil {
		return nil, s.secretError()
	}
	defer dir.Close()
	entries, err := os.ReadDir(fdPath(dir))
	if err != nil {
		return nil, s.secretError()
	}
	deleted := 0
	// Corrupt metadata must not prevent deletion. Only a positive attribution
	// to another scope protects a value and its metadata from this request.
	protected := map[string]bool{}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".meta.json") {
			continue
		}
		m, err := readMetadata(dir, entry.Name())
		if err == nil && m.Scope != "" && m.Scope != p.Scope {
			protected[entry.Name()] = true
			protected[strings.TrimSuffix(entry.Name(), ".meta.json")] = true
		}
	}
	for _, entry := range entries {
		name := entry.Name()
		if protected[name] || p.Name != "" && name != p.Name && name != p.Name+".meta.json" {
			continue
		}
		if regularRemove(fdPath(dir), name) && !strings.HasSuffix(name, ".meta.json") && !strings.HasPrefix(name, ".") {
			deleted++
		}
	}
	if p.Name == "" {
		os.Remove(path.Join(fdPath(root), cleanScope(p.Scope)))
	}
	return proto.SecretDeleteResult{Deleted: deleted}, nil
}
func (s *serveState) listSecrets() (any, error) {
	s.secretMu.Lock()
	defer s.secretMu.Unlock()
	result := proto.SecretListResult{Secrets: []proto.SecretMetadata{}}
	root, err := s.secretRoot(false)
	if os.IsNotExist(err) {
		return result, nil
	}
	if err != nil {
		return nil, s.secretError()
	}
	defer root.Close()
	scopes, err := os.ReadDir(fdPath(root))
	if err != nil {
		return nil, s.secretError()
	}
	for _, scope := range scopes {
		if !scope.IsDir() {
			continue
		}
		dir, err := s.secretScope(root, scope.Name(), false)
		if err != nil {
			return nil, s.secretError()
		}
		entries, readErr := os.ReadDir(fdPath(dir))
		if readErr != nil {
			dir.Close()
			return nil, s.secretError()
		}
		for _, entry := range entries {
			if !strings.HasSuffix(entry.Name(), ".meta.json") {
				continue
			}
			m, err := readMetadata(dir, entry.Name())
			if err != nil || entry.Name() != m.Name+".meta.json" || cleanScope(m.Scope) != scope.Name() {
				continue
			}
			if _, err := secretValueInfo(dir, m.Name); os.IsNotExist(err) {
				continue
			} else if err != nil {
				dir.Close()
				return nil, s.secretError()
			}
			if expiry, err := time.Parse(time.RFC3339, m.ExpiresAt); err == nil && expiry.After(s.cli.env.now()) {
				result.Secrets = append(result.Secrets, m)
			}
		}
		dir.Close()
	}
	sort.Slice(result.Secrets, func(i, j int) bool {
		a, b := result.Secrets[i], result.Secrets[j]
		if a.Scope == b.Scope {
			return a.Name < b.Name
		}
		return a.Scope < b.Scope
	})
	return result, nil
}
func (s *serveState) cleanupSecrets(sessions map[string]bool) {
	s.secretMu.Lock()
	defer s.secretMu.Unlock()
	s.cleanupSecretsLocked(sessions)
}
func (s *serveState) cleanupSecretsLocked(sessions map[string]bool) {
	root, err := s.secretRoot(false)
	if os.IsNotExist(err) {
		return
	}
	if err != nil {
		s.secretError()
		return
	}
	defer root.Close()
	scopes, _ := os.ReadDir(fdPath(root))
	liveScopes := map[string]bool{}
	for name := range sessions {
		liveScopes[cleanScope(name)] = true
	}
	for _, scope := range scopes {
		if !scope.IsDir() {
			continue
		}
		dir, err := s.secretScope(root, scope.Name(), false)
		if err != nil {
			s.secretError()
			continue
		}
		entries, _ := os.ReadDir(fdPath(dir))
		scopeGone := sessions != nil && scope.Name() != "global" && !liveScopes[scope.Name()]
		for _, entry := range entries {
			name := entry.Name()
			if scopeGone || strings.HasPrefix(name, ".tmp-") {
				regularRemove(fdPath(dir), name)
				continue
			}
			if strings.HasSuffix(name, ".meta.json") {
				value := strings.TrimSuffix(name, ".meta.json")
				_, err := os.Lstat(path.Join(fdPath(dir), value))
				if os.IsNotExist(err) {
					regularRemove(fdPath(dir), name)
				}
				continue
			}
			m, err := readMetadata(dir, name+".meta.json")
			expired := err != nil
			if err == nil {
				expiry, timeErr := time.Parse(time.RFC3339, m.ExpiresAt)
				expired = timeErr != nil || !expiry.After(s.cli.env.now()) || m.Name != name || cleanScope(m.Scope) != scope.Name() || sessions != nil && m.Scope != "global" && !sessions[m.Scope]
			}
			if expired {
				regularRemove(fdPath(dir), name)
				regularRemove(fdPath(dir), name+".meta.json")
			}
		}
		dir.Close()
		os.Remove(path.Join(fdPath(root), scope.Name()))
	}
}
