package helper

import (
	cryptorand "crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"os"
	"path"
	"syscall"

	"phroura/internal/proto"
)

func setupOTelConfig(home string, create bool) (proto.StatsOTelConfig, error) {
	config, err := setupPrivateOTelConfig(home, create)
	if os.IsNotExist(err) && !create {
		return proto.StatsOTelConfig{}, nil
	}
	if err != nil {
		return proto.StatsOTelConfig{}, errSetupOTel
	}
	return config, nil
}

func setupPrivateOTelConfig(home string, create bool) (proto.StatsOTelConfig, error) {
	var config proto.StatsOTelConfig
	uid := os.Getuid()
	root, err := openDirectory(home)
	if err != nil {
		return config, err
	}
	defer root.Close()
	base, err := privateDir(int(root.Fd()), path.Dir(proto.StatsDir), uid, create)
	if err != nil {
		return config, err
	}
	defer base.Close()
	stats, err := privateDir(int(base.Fd()), path.Base(proto.StatsDir), uid, create)
	if err != nil {
		return config, err
	}
	defer stats.Close()
	if create {
		// Concurrent setup processes must render the same receiver config.
		// Closing stats releases this lock.
		for {
			err = syscall.Flock(int(stats.Fd()), syscall.LOCK_EX)
			if !errors.Is(err, syscall.EINTR) {
				break
			}
		}
		if err != nil {
			return config, err
		}
	}
	cache := statuslineCache{File: stats, uid: uid}
	name := path.Base(proto.StatsOTelFile)
	f, err := cache.open(name)
	if err == nil {
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, statsOTelConfigLimit+1))
		if err != nil {
			return config, err
		}
		if len(data) > statsOTelConfigLimit || json.Unmarshal(data, &config) != nil || config.Validate() != nil {
			return proto.StatsOTelConfig{}, errSetupOTel
		}
		return config, nil
	}
	if !create || !os.IsNotExist(err) {
		return config, err
	}
	config.Port, err = setupOTelFreePort()
	if err != nil {
		return config, err
	}
	var token [32]byte
	if _, err := cryptorand.Read(token[:]); err != nil {
		return config, err
	}
	config.Token = base64.RawURLEncoding.EncodeToString(token[:])
	data, err := json.Marshal(config)
	if err != nil {
		return config, err
	}
	temp, err := os.CreateTemp(fdPath(stats), ".otel-*")
	if err != nil {
		return config, err
	}
	defer temp.Close()
	defer os.Remove(temp.Name())
	if err := temp.Chmod(0600); err != nil {
		return config, err
	}
	if _, err := temp.Write(append(data, '\n')); err != nil {
		return config, err
	}
	if err := temp.Close(); err != nil {
		return config, err
	}
	if _, err := os.Lstat(path.Join(fdPath(stats), name)); !os.IsNotExist(err) {
		return config, errSetupOTel
	}
	return config, syscall.Renameat(int(stats.Fd()), path.Base(temp.Name()), int(stats.Fd()), name)
}

func setupOTelFreePort() (int, error) {
	for _, offset := range rand.Perm(proto.MaxSetupOTelPort - proto.MinSetupOTelPort + 1) {
		port := proto.MinSetupOTelPort + offset
		listener, err := listenLoopback(port)
		if err == nil {
			return port, listener.Close()
		}
		// A port may be busy or reserved by the host's port policy.
		if !errors.Is(err, syscall.EADDRINUSE) && !errors.Is(err, syscall.EACCES) {
			return 0, err
		}
	}
	return 0, errSetupOTel
}
