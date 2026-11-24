package helper

import (
	"bufio"
	"context"
	"encoding/hex"
	"net"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"phroura/internal/proto"
)

func portKey(p proto.Port) proto.PortAddress { return proto.PortAddress{Port: p.Port, Host: p.Host} }
func (s *serveState) portsSnapshot(ctx context.Context, previous []proto.Port) (proto.PortsSnapshot, error) {
	if s.portsFirstSeen == nil {
		s.portsFirstSeen = map[proto.PortAddress]string{}
	}
	ports := map[proto.PortAddress]proto.Port{}
	inodes := map[string][]proto.PortAddress{}
	for _, family := range []string{"tcp", "tcp6"} {
		if s.cli.env.ProcRoot == "" {
			continue
		}
		f, err := openRegularFile(path.Join(s.cli.env.ProcRoot, "net", family))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return proto.PortsSnapshot{}, proto.Errorf(proto.CodeInternalError, "port scan failed")
		}
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			fields := strings.Fields(scanner.Text())
			if len(fields) < 10 || fields[3] != "0A" {
				continue
			}
			address, portHex, ok := strings.Cut(fields[1], ":")
			if !ok {
				continue
			}
			b, err := hex.DecodeString(address)
			if err != nil || len(b) != 4 && len(b) != 16 {
				continue
			}
			// Linux procfs prints each native-endian 32-bit word in hexadecimal.
			for i := 0; i < len(b); i += 4 {
				b[i], b[i+1], b[i+2], b[i+3] = b[i+3], b[i+2], b[i+1], b[i]
			}
			n, err := strconv.ParseUint(portHex, 16, 16)
			if err != nil || n == 0 {
				continue
			}
			p := proto.Port{Port: int(n), Host: net.IP(b).String(), Family: "ipv4", Since: s.cli.env.now().UTC().Format(time.RFC3339)}
			if len(b) == 16 {
				p.Family = "ipv6"
			}
			key := portKey(p)
			if since, ok := s.portsFirstSeen[key]; ok {
				p.Since = since
			} else {
				s.portsFirstSeen[key] = p.Since
			}
			ports[key] = p
			inodes[fields[9]] = append(inodes[fields[9]], key)
		}
		err = scanner.Err()
		f.Close()
		if err != nil {
			return proto.PortsSnapshot{}, proto.Errorf(proto.CodeInternalError, "port scan failed")
		}
	}
	panes := map[int]string{}
	if snap, err := s.tmux.snapshot(ctx); err == nil {
		for _, session := range snap.Sessions {
			for _, window := range session.Windows {
				for _, pane := range window.Panes {
					panes[pane.PID] = pane.ID
				}
			}
		}
	}
	tree := scanProcesses(ctx, s.cli.env.ProcRoot)
	entries, _ := os.ReadDir(s.cli.env.ProcRoot)
	// Numeric order makes shared sockets choose a stable, lowest PID owner.
	sort.Slice(entries, func(i, j int) bool {
		a, _ := strconv.Atoi(entries[i].Name())
		b, _ := strconv.Atoi(entries[j].Name())
		return a < b
	})
	for _, entry := range entries {
		if ctx.Err() != nil {
			return proto.PortsSnapshot{}, ctx.Err()
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		dir := path.Join(s.cli.env.ProcRoot, entry.Name())
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() || !processOwnedBy(info, s.cli.env) {
			continue
		}
		fds, _ := os.ReadDir(path.Join(dir, "fd"))
		for _, fd := range fds {
			target, err := os.Readlink(path.Join(dir, "fd", fd.Name()))
			if err != nil || !strings.HasPrefix(target, "socket:[") || !strings.HasSuffix(target, "]") {
				continue
			}
			for _, key := range inodes[strings.TrimSuffix(strings.TrimPrefix(target, "socket:["), "]")] {
				p := ports[key]
				if p.PID != nil {
					continue
				}
				owner := pid
				p.PID = &owner
				if b, err := readFileLimit(path.Join(dir, "comm"), 256); err == nil {
					v := strings.TrimSuffix(string(b), "\n")
					p.Process = &v
				}
				if b, err := readFileLimit(path.Join(dir, "cmdline"), 4096); err == nil {
					v := strings.TrimSpace(strings.ReplaceAll(string(b), "\x00", " "))
					p.Cmdline = &v
				}
				if v, err := os.Readlink(path.Join(dir, "cwd")); err == nil {
					p.CWD = &v
				}
				ancestor := pid
				seen := map[int]bool{}
				for range maxAncestors {
					if ancestor <= 1 || seen[ancestor] {
						break
					}
					seen[ancestor] = true
					if pane, ok := panes[ancestor]; ok {
						p.TmuxPane = &pane
						break
					}
					proc := tree.processes[ancestor]
					if proc == nil || strings.HasPrefix(proc.comm, "tmux") {
						break
					}
					ancestor = proc.parent
				}
				ports[key] = p
			}
		}
	}
	for _, p := range previous {
		if next, ok := ports[portKey(p)]; ok {
			next.Since = p.Since
			ports[portKey(p)] = next
		}
	}
	snapshot := proto.PortsSnapshot{Ports: make([]proto.Port, 0, len(ports))}
	for _, p := range ports {
		snapshot.Ports = append(snapshot.Ports, p)
	}
	sort.Slice(snapshot.Ports, func(i, j int) bool {
		a, b := snapshot.Ports[i], snapshot.Ports[j]
		if a.Host == b.Host {
			return a.Port < b.Port
		}
		return a.Host < b.Host
	})
	return snapshot, nil
}
func portsDiff(old, next []proto.Port) proto.PortsChangedParams {
	before, after := map[proto.PortAddress]bool{}, map[proto.PortAddress]bool{}
	change := proto.PortsChangedParams{Added: []proto.Port{}, Removed: []proto.PortAddress{}}
	for _, p := range old {
		before[portKey(p)] = true
	}
	for _, p := range next {
		after[portKey(p)] = true
		if !before[portKey(p)] {
			change.Added = append(change.Added, p)
		}
	}
	for _, p := range old {
		if !after[portKey(p)] {
			change.Removed = append(change.Removed, portKey(p))
		}
	}
	return change
}
func (e Env) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}
