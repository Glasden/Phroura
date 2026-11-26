package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"phroura/internal/proto"
)

const (
	publishedPresetsName  = "presets.json"
	publishedPresetsLimit = 1 << 20
)

func (s *serveState) presetsSet(_ context.Context, _ *proto.Request, p proto.PresetsSetParams) (any, error) {
	record, validation := proto.EncodePresetsFile(p, s.cli.env.now())
	if validation != nil {
		return nil, validation
	}
	dir, err := s.cli.launchDir(true)
	if err != nil {
		return nil, proto.Errorf(proto.CodeInternalError, "preset settings are unavailable")
	}
	defer dir.Close()
	if err := dir.lock(); err != nil {
		return nil, proto.Errorf(proto.CodeInternalError, "preset settings lock failed")
	}
	tokens := s.cli.publishedChannelTokens()
	if tokens.contains(string(record)) {
		return nil, proto.Errorf(proto.CodeInvalidParams, "spawn preset contains protected channel data")
	}
	if old, mode, err := readPresetBytes(dir); err == nil {
		if mode == 0600 && samePresetRecord(old, record) {
			return proto.PresetsSetResult{}, nil
		}
	} else if !os.IsNotExist(err) {
		return nil, proto.Errorf(proto.CodeInternalError, "preset settings are unsafe or unreadable")
	}
	if err := writePresetBytes(dir, record); err != nil {
		return nil, proto.Errorf(proto.CodeInternalError, "preset settings write failed")
	}
	return proto.PresetsSetResult{Changed: true}, nil
}

func readPresetBytes(dir *launchDirectory) ([]byte, os.FileMode, error) {
	f, err := openPresetFile(dir)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	data, err := io.ReadAll(io.LimitReader(f, publishedPresetsLimit+1))
	return data, info.Mode(), err
}

func samePresetRecord(old, next []byte) bool {
	if len(old) > publishedPresetsLimit {
		return false
	}
	var a, b map[string]json.RawMessage
	if json.Unmarshal(old, &a) != nil || json.Unmarshal(next, &b) != nil {
		return false
	}
	var at *time.Time
	if json.Unmarshal(a["at"], &at) != nil || at == nil {
		return false
	}
	delete(a, "at")
	delete(b, "at")
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return bytes.Equal(left, right) || setupJSONEqual(left, right)
}

func (s *serveState) readPublishedPresets() (proto.PresetsSetParams, *proto.Error) {
	return s.cli.readPublishedPresets()
}

func (c *cli) readPublishedPresets() (proto.PresetsSetParams, *proto.Error) {
	if dir, err := c.launchDir(false); err == nil {
		defer dir.Close()
		if data, _, err := readPresetBytes(dir); err == nil {
			if p, ok := proto.ParsePresetsFile(data); ok {
				return p, nil
			}
		}
	}
	return proto.PresetsSetParams{}, proto.Errorf(proto.CodeNotReady, "no presets published on this server; connect Phroura on the desktop once")
}

type standinTokens []string

func (c *cli) publishedChannelTokens() standinTokens {
	return standinTokens{c.publishedChannelToken(proto.TokenName), c.publishedChannelToken(phoneTokenName), c.publishedChannelToken(unattendedTokenName)}
}

func (tokens standinTokens) contains(s string) bool {
	s = strings.ToLower(s)
	for _, token := range tokens {
		if token != "" && strings.Contains(s, strings.ToLower(token)) {
			return true
		}
	}
	return false
}

func (tokens standinTokens) safe(s string) string {
	s = redactCommandOutput(s, tokens...)
	for _, token := range tokens {
		if token != "" && strings.Contains(strings.ToLower(s), strings.ToLower(token)) {
			pattern := regexp.MustCompile("(?i)" + regexp.QuoteMeta(token))
			s = pattern.ReplaceAllLiteralString(s, "[redacted]")
		}
	}
	return s
}
