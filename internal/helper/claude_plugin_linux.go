package helper

import (
	"bytes"
	"io"
	"os"
	"path"
	"strings"
	"syscall"

	"phroura/internal/proto"
)

// Pin private directories with openat and never follow a child link. These
// files belong to Phroura; Claude's plugin registries are never touched.
func updateClaudePlugin(home string, create bool) error {
	root, err := openDirectory(home)
	if err != nil {
		return err
	}
	defer root.Close()
	base, err := privateDir(int(root.Fd()), ".phroura", os.Getuid(), create)
	if err != nil {
		return err
	}
	defer base.Close()
	plugin, err := privateDir(int(base.Fd()), path.Base(proto.ClaudePluginDir), os.Getuid(), create)
	if err != nil {
		return err
	}
	defer plugin.Close()
	for _, name := range []string{proto.ClaudeMarketplaceFile, proto.ClaudePluginManifestFile, proto.ClaudePluginHooksFile, proto.ClaudePluginModuleFile} {
		if err := writeClaudePluginFile(plugin, name); err != nil {
			return err
		}
	}
	return nil
}

func writeClaudePluginFile(root *os.File, name string) error {
	data, err := claudePlugin.ReadFile("claude-plugin/" + name)
	if err != nil {
		return err
	}
	fd, err := syscall.Dup(int(root.Fd()))
	if err != nil {
		return err
	}
	syscall.CloseOnExec(fd)
	parent := os.NewFile(uintptr(fd), ".")
	for _, part := range strings.Split(path.Dir(name), "/") {
		child, err := privateDir(int(parent.Fd()), part, os.Getuid(), true)
		parent.Close()
		if err != nil {
			return err
		}
		parent = child
	}
	defer parent.Close()
	cache := &statuslineCache{File: parent, uid: os.Getuid()}
	current, err := cache.open(path.Base(name))
	if err == nil {
		old, readErr := io.ReadAll(io.LimitReader(current, int64(len(data))+1))
		current.Close()
		if readErr != nil {
			return readErr
		}
		if bytes.Equal(old, data) {
			return nil
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	temp, err := os.CreateTemp(fdPath(parent), ".plugin-*")
	if err != nil {
		return err
	}
	defer syscall.Unlinkat(int(parent.Fd()), path.Base(temp.Name()))
	defer temp.Close()
	if err := temp.Chmod(0600); err != nil {
		return err
	}
	if _, err := temp.Write(data); err != nil {
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	// Recheck the target before replacement as well as before reading it.
	current, err = cache.open(path.Base(name))
	if err == nil {
		current.Close()
	} else if !os.IsNotExist(err) {
		return err
	}
	return syscall.Renameat(int(parent.Fd()), path.Base(temp.Name()), int(parent.Fd()), path.Base(name))
}
