package app

import (
	"bytes"
	"io"
	"slices"
	"sync"
)

// focusReport owns the focus reports (mode 1004) a terminal's program gets,
// tmux in front of the agent (ADR-0119): mygo's view reports only as it is
// built, so a Chat in its place, or a hidden tab, would leave the last report
// standing. The view's own reports are dropped (typedConn); the app says where
// the focus is after every frame, and this writes what changed, off the UI
// thread, once the program has asked for reports. Each tab has one, made on
// the UI thread; a nil one does nothing.
type focusReport struct {
	// wmu orders these writes with the terminal's own.
	wmu sync.Mutex

	mu sync.Mutex
	w  io.Writer // the PTY, once open
	// on says that the program asked for reports, as its output last said;
	// gen counts its changes, which make what was sent before unsent.
	on  bool
	gen int
	// want is where the focus is, known once the app has said.
	want, known bool
	// sent is the last report written since on: 0 none, focusIn or focusOut.
	sent     byte
	flushing bool
	// carry is the start of a mode change cut by the end of a read.
	carry []byte
}

const (
	focusIn  = 'I'
	focusOut = 'O'
	// focusCarryMost bounds what is held of a cut sequence: a mode change
	// longer than this is not one the reports are told by.
	focusCarryMost = 32
)

func focusCode(in bool) byte {
	if in {
		return focusIn
	}
	return focusOut
}

// isFocusReport recognizes a write of the view's own report: mygo writes
// each as a write of its own.
func isFocusReport(b []byte) bool {
	return len(b) == 3 && b[0] == 0x1b && b[1] == '[' && (b[2] == focusIn || b[2] == focusOut)
}

// attach gives it the PTY to write to. Worker goroutine.
func (f *focusReport) attach(w io.Writer) {
	if f == nil {
		return
	}
	f.mu.Lock()
	f.w = w
	f.kick()
	f.mu.Unlock()
}

// set says where the focus is. UI thread; it never waits for the PTY.
func (f *focusReport) set(in bool) {
	if f == nil {
		return
	}
	f.mu.Lock()
	f.want, f.known = in, true
	f.kick()
	f.mu.Unlock()
}

// scan follows the program's mode changes in what it writes. Reader goroutine.
func (f *focusReport) scan(b []byte) {
	if f == nil || len(b) == 0 {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	data := b
	if len(f.carry) > 0 {
		data = append(f.carry, b...)
		f.carry = nil
	}
	for i := 0; i < len(data); {
		k := bytes.IndexByte(data[i:], 0x1b)
		if k < 0 {
			return
		}
		rest := data[i+k:]
		n, on, change, cut := focusModeChange(rest)
		if cut {
			if len(rest) <= focusCarryMost {
				f.carry = slices.Clone(rest)
			}
			return
		}
		if change {
			f.setOn(on)
		}
		i += k + max(n, 1)
	}
}

// focusModeChange reads the sequence at the start of b, which starts with
// ESC: n its length, change that it turns reports on or off, and on which;
// cut that b ends before it does. A full reset (ESC c) turns them off.
func focusModeChange(b []byte) (n int, on, change, cut bool) {
	if len(b) < 2 {
		return 0, false, false, true
	}
	if b[1] == 'c' {
		return 2, false, true, false
	}
	if b[1] != '[' {
		return 1, false, false, false
	}
	if len(b) < 3 {
		return 0, false, false, true
	}
	if b[2] != '?' {
		return 2, false, false, false
	}
	j := 3
	for j < len(b) && (b[j] >= '0' && b[j] <= '9' || b[j] == ';') {
		j++
	}
	if j == len(b) {
		return 0, false, false, true
	}
	if b[j] != 'h' && b[j] != 'l' {
		return j, false, false, false
	}
	for _, p := range bytes.Split(b[3:j], []byte{';'}) {
		if string(p) == "1004" {
			return j + 1, b[j] == 'h', true, false
		}
	}
	return j + 1, false, false, false
}

// setOn: f.mu held.
func (f *focusReport) setOn(on bool) {
	if on == f.on {
		return
	}
	f.on, f.gen, f.sent = on, f.gen+1, 0
	f.kick()
}

// kick starts writing what changed, if nothing writes yet: f.mu held.
func (f *focusReport) kick() {
	if f.flushing || !f.due() {
		return
	}
	f.flushing = true
	go f.flush()
}

// due says that a report is to be written: f.mu held.
func (f *focusReport) due() bool {
	return f.w != nil && f.on && f.known && f.sent != focusCode(f.want)
}

func (f *focusReport) flush() {
	for {
		f.mu.Lock()
		if !f.due() {
			f.flushing = false
			f.mu.Unlock()
			return
		}
		code, gen, w := focusCode(f.want), f.gen, f.w
		f.mu.Unlock()
		f.wmu.Lock()
		_, err := w.Write([]byte{0x1b, '[', code})
		f.wmu.Unlock()
		f.mu.Lock()
		if err != nil {
			// The PTY went: nothing more to say to it.
			f.flushing, f.w = false, nil
			f.mu.Unlock()
			return
		}
		if gen == f.gen {
			f.sent = code
		}
		f.mu.Unlock()
	}
}
