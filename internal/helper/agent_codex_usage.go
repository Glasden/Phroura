package helper

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"maps"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"phroura/internal/proto"
)

// ReadUsage reads the rate limits of the last token_count in each record
// that is Codex's, merging each configuration directory's by window (§6.19,
// ADR-0043, ADR-0095): sessions in parallel each write their own last
// response's, the newest line not always the most used.
func (codexAgent) ReadUsage(ctx context.Context, c *cli, records []string) []proto.AgentUsage {
	byHome := map[string]proto.AgentUsage{}
	for _, record := range records {
		if ctx.Err() != nil {
			break
		}
		u, ok := c.readCodexUsage(ctx, record)
		if !ok {
			continue
		}
		if old, seen := byHome[u.Home]; seen {
			u = proto.MergeRecordUsage(old, u)
		}
		byHome[u.Home] = u
	}
	return slices.Collect(maps.Values(byHome))
}

func (c *cli) readCodexUsage(ctx context.Context, name string) (proto.AgentUsage, bool) {
	spec, _ := proto.LookupAgent(proto.AgentCodex)
	home := spec.TranscriptRoot(name)
	if !proto.ValidUsagePath(home) {
		return proto.AgentUsage{}, false
	}
	// name is untrusted: openChatFile opens only a regular file the user
	// owns, without following a last symbolic link.
	f, info, _, err := openChatFile(name, c.env)
	if err != nil {
		return proto.AgentUsage{}, false
	}
	defer f.Close()
	u, ok := readUsageTail(ctx, f, info.Size(), func(line []byte) (proto.AgentUsage, bool) {
		return codexUsageLine(line, home, info.ModTime())
	})
	if ok {
		u.Account = codexUsageAccount(f)
	}
	return u, ok
}

// maxCodexAccountPart is how long each of the ids an account's digest is
// made of may be (§6.19).
const maxCodexAccountPart = 256

// codexUsageAccount is the digest of the account and user a record's
// conversation was begun by, from its first line (§6.19, ADR-0099); ""
// where it tells none. The ids stay on the server: the terminal needs only
// to tell whether two directories' are the same.
func codexUsageAccount(f *os.File) string {
	head, err := io.ReadAll(io.NewSectionReader(f, 0, sessionWindow))
	if err != nil {
		return ""
	}
	kind, m, ok := codexMetaLine(head)
	if !ok || kind != "session_meta" {
		return ""
	}
	var account, user string
	if json.Unmarshal(m.CreatorAccountID, &account) != nil || json.Unmarshal(m.CreatorUserID, &user) != nil || !codexAccountPart(account) || !codexAccountPart(user) {
		return ""
	}
	sum := sha256.Sum256([]byte(account + "\x00" + user))
	return hex.EncodeToString(sum[:])[:proto.UsageAccountLen]
}

func codexAccountPart(s string) bool {
	return s != "" && len(s) <= maxCodexAccountPart && !strings.ContainsRune(s, 0)
}

func codexUsageLine(line []byte, home string, mtime time.Time) (proto.AgentUsage, bool) {
	// Most lines are the conversation, some of them large: decode only those
	// that can be one.
	if !bytes.Contains(line, []byte(`"rate_limits"`)) {
		return proto.AgentUsage{}, false
	}
	fields := usageObject(line)
	if claudeModelText(fields["type"]) != "event_msg" {
		return proto.AgentUsage{}, false
	}
	payload := usageObject(fields["payload"])
	if claudeModelText(payload["type"]) != "token_count" {
		return proto.AgentUsage{}, false
	}
	limits := usageObject(payload["rate_limits"])
	if id := limits["limit_id"]; len(id) > 0 && !bytes.Equal(id, []byte("null")) {
		if claudeModelText(id) != "codex" {
			return proto.AgentUsage{}, false
		}
	}
	u := proto.AgentUsage{Agent: proto.AgentCodex, Home: home, At: proto.UsageTime(mtime)}
	if at, err := time.Parse(time.RFC3339, claudeModelText(fields["timestamp"])); err == nil {
		u.At = proto.UsageTime(at)
	}
	for _, key := range []string{"primary", "secondary"} {
		var window int
		_ = json.Unmarshal(usageObject(limits[key])["window_minutes"], &window)
		l, ok := usageWindow(limits[key], window, "used_percent")
		if ok && !slices.ContainsFunc(u.Limits, func(old proto.UsageLimit) bool { return old.Window == l.Window }) {
			u.Limits = append(u.Limits, l)
		}
	}
	slices.SortFunc(u.Limits, func(a, b proto.UsageLimit) int { return a.Window - b.Window })
	u.Credits = codexUsageCredits(limits["credits"])
	return u, u.Valid()
}

var codexCreditDecimal = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)

func codexUsageCredits(raw json.RawMessage) *proto.UsageCredits {
	fields := usageObject(raw)
	var unlimited bool
	if flag := fields["unlimited"]; len(flag) > 0 && json.Unmarshal(flag, &unlimited) != nil {
		return nil
	}
	if unlimited {
		return &proto.UsageCredits{Unlimited: true}
	}
	if !bytes.Equal(fields["has_credits"], []byte("true")) {
		return nil
	}
	var balance *float64
	rawBalance := fields["balance"]
	if len(rawBalance) > 0 && rawBalance[0] == '"' {
		decimal := claudeModelText(rawBalance)
		if !codexCreditDecimal.MatchString(decimal) {
			return nil
		}
		v, err := strconv.ParseFloat(decimal, 64)
		if err != nil {
			return nil
		}
		balance = &v
	} else if json.Unmarshal(rawBalance, &balance) != nil {
		return nil
	}
	credits := &proto.UsageCredits{Balance: balance}
	if !credits.Valid() {
		return nil
	}
	return credits
}
