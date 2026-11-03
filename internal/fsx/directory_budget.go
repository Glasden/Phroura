package fsx

import (
	"encoding/binary"
	"io"
	"sync"

	"github.com/pkg/sftp"
)

// v1.13.12 没有公开的分批目录 API。这里在解码前限制每个目录句柄的
// NAME 响应；超限的批次替换成本地 STATUS，ReadDirContext 随即关闭句柄。
// 不新增 SSH channel，也不依赖 sftp 的私有字段或函数。
const (
	sftpOpenDir          = 11
	sftpReadDir          = 12
	sftpClose            = 4
	sftpHandle           = 102
	sftpName             = 104
	sftpStatus           = 101
	maxSFTPPacket        = 256 << 10  // 与锁定版本 sftp 的 maxMsgLength 一致。
	directoryLimitStatus = 0x50485201 // 仅供本地传输层返回 ErrTooLarge。
	// 一个目录最多收这么多 NAME 响应字节和条目。DESIGN §9.11.5 要十几万
	// 项的目录照常列出前 2000 项，每项在线上约 100 字节；超过时和目录
	// 大小预检一样按"太大"处理。
	maxDirectoryBytes   = 16 << 20
	maxDirectoryEntries = 200_000
)

// directoryUsage 是一个目录句柄已收的响应字节和条目数。
type directoryUsage struct{ bytes, entries uint64 }

type directoryRequest struct {
	open   bool
	handle string
}

type directoryBudget struct {
	mu      sync.Mutex
	pending map[uint32]directoryRequest
	used    map[string]directoryUsage
}

// NewClientPipe applies directory response budgets and private creation modes.
// Both Connect and custom Dial implementations must use it to create clients.
func NewClientPipe(rd io.Reader, wr io.WriteCloser) (*sftp.Client, error) {
	budget := &directoryBudget{pending: make(map[uint32]directoryRequest), used: make(map[string]directoryUsage)}
	return sftp.NewClientPipe(&directoryReader{rd: rd, budget: budget}, &directoryWriter{WriteCloser: wr, budget: budget})
}

// 所有字符串都先验证长度；不相信服务端返回的句柄或条目数。
func packetString(b []byte) (string, bool) {
	if len(b) < 4 {
		return "", false
	}
	n := uint64(binary.BigEndian.Uint32(b))
	if n > uint64(len(b)-4) {
		return "", false
	}
	return string(b[4 : 4+int(n)]), true
}

func (b *directoryBudget) request(p []byte) {
	if len(p) < 5 {
		return
	}
	typ, id := p[0], binary.BigEndian.Uint32(p[1:])
	b.mu.Lock()
	defer b.mu.Unlock()
	switch typ {
	case sftpOpenDir:
		b.pending[id] = directoryRequest{open: true}
	case sftpReadDir:
		if handle, ok := packetString(p[5:]); ok {
			b.pending[id] = directoryRequest{handle: handle}
		}
	case sftpClose:
		if handle, ok := packetString(p[5:]); ok {
			delete(b.used, handle)
		}
	}
}

func (b *directoryBudget) response(p []byte) []byte {
	if len(p) < 5 {
		return p
	}
	typ, id := p[0], binary.BigEndian.Uint32(p[1:])
	b.mu.Lock()
	defer b.mu.Unlock()
	req, ok := b.pending[id]
	delete(b.pending, id)
	if !ok {
		return p
	}
	if req.open {
		if typ == sftpHandle {
			if handle, ok := packetString(p[5:]); ok {
				if _, exists := b.used[handle]; !exists {
					b.used[handle] = directoryUsage{}
				}
			}
		}
		return p
	}
	if typ != sftpName || len(p) < 9 {
		return p
	}
	// count 是服务端自报的，只用来提前拒绝：条目再多，字节也受限。
	count := uint64(binary.BigEndian.Uint32(p[5:]))
	used, exists := b.used[req.handle]
	used.bytes += uint64(len(p) + 4)
	used.entries += count
	if !exists || used.bytes > maxDirectoryBytes || used.entries > maxDirectoryEntries {
		// STATUS 的消息和语言都为空，错误不带服务端内容。
		status := make([]byte, 17)
		status[0] = sftpStatus
		binary.BigEndian.PutUint32(status[1:], id)
		binary.BigEndian.PutUint32(status[5:], directoryLimitStatus)
		return status
	}
	b.used[req.handle] = used
	return p
}

type directoryReader struct {
	rd     io.Reader
	budget *directoryBudget
	packet []byte
}

func (r *directoryReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if len(r.packet) == 0 {
		var header [4]byte
		if _, err := io.ReadFull(r.rd, header[:]); err != nil {
			return 0, err
		}
		size := binary.BigEndian.Uint32(header[:])
		if size == 0 || size > maxSFTPPacket {
			return 0, errIO
		}
		packet := make([]byte, 4+int(size))
		if _, err := io.ReadFull(r.rd, packet[4:]); err != nil {
			return 0, err
		}
		response := r.budget.response(packet[4:])
		if len(response)+4 > cap(packet) {
			packet = make([]byte, len(response)+4)
		}
		r.packet = packet[:4+len(response)]
		binary.BigEndian.PutUint32(r.packet, uint32(len(response)))
		copy(r.packet[4:], response)
	}
	n := copy(p, r.packet)
	r.packet = r.packet[n:]
	return n, nil
}

type directoryWriter struct {
	io.WriteCloser
	budget *directoryBudget
	packet []byte // sftp 串行写入，但包头和 payload 可能分两次 Write。
}

func (w *directoryWriter) Write(p []byte) (int, error) {
	// 先登记请求再发出：net.Pipe 和真实 SSH 都可能立即收到响应。
	w.packet = append(w.packet, p...)
	for len(w.packet) >= 4 {
		size := uint64(binary.BigEndian.Uint32(w.packet))
		if size > maxSFTPPacket {
			return 0, errIO
		}
		if size+4 > uint64(len(w.packet)) {
			break
		}
		w.budget.request(w.packet[4 : 4+int(size)])
		packet := uploadPermissions(w.packet[:4+int(size)])
		n, err := w.WriteCloser.Write(packet)
		if err != nil {
			return 0, err
		}
		if n != len(packet) {
			return 0, io.ErrShortWrite
		}
		w.packet = w.packet[4+int(size):]
	}
	return len(p), nil
}
