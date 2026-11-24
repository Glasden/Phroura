package helper

import (
	"context"
	"maps"
	"os"
	"slices"
	"sort"

	"phroura/internal/proto"
)

type chatStepReader interface {
	ChatStep(line []byte) (step int64, user, ok bool)
}

type chatStepRecord struct {
	offset, step, maxStep int64
}

type chatRecordValidity map[int64]struct{}

func (v chatRecordValidity) valid(offset int64) bool {
	_, invalid := v[offset]
	return !invalid
}

// The worker updates this index under the subscription's mutex. Readers take
// immutable snapshots of invalid offsets. Unnumbered lines need no index entry.
type chatRewind struct {
	end     int64
	active  []chatStepRecord
	invalid chatRecordValidity
	shared  bool
}

func (r *chatRewind) append(start, end, step int64, user, numbered bool) bool {
	r.end = end
	if !numbered {
		return false
	}
	maxStep := step
	if len(r.active) > 0 {
		maxStep = max(step, r.active[len(r.active)-1].maxStep)
	}
	rewound := user && len(r.active) > 0 && step <= r.active[len(r.active)-1].maxStep
	if rewound {
		if r.invalid == nil {
			r.invalid = make(chatRecordValidity)
		} else if r.shared {
			r.invalid = maps.Clone(r.invalid)
		}
		r.shared = false
		// A late record can have a lower step than the one before it.
		i := sort.Search(len(r.active), func(i int) bool { return r.active[i].maxStep >= step })
		kept := r.active[:i]
		for _, record := range r.active[i:] {
			if record.step >= step {
				r.invalid[record.offset] = struct{}{}
			} else {
				if len(kept) > 0 {
					record.maxStep = max(record.step, kept[len(kept)-1].maxStep)
				} else {
					record.maxStep = record.step
				}
				kept = append(kept, record)
			}
		}
		r.active, maxStep = kept, step
	}
	r.active = append(r.active, chatStepRecord{offset: start, step: step, maxStep: maxStep})
	return rewound
}

type chatStepScan struct {
	reader chatStepReader
	raw    []byte
}

func (s *chatStepScan) step(forward *chatForward, start, end int64) (int64, bool, bool, error) {
	length := end - start - 1
	if length > proto.MaxChatLineBytes || length == 0 {
		return 0, false, false, nil
	}
	var line []byte
	if start >= forward.base && end-1 <= forward.base+int64(len(forward.buf)) {
		line = forward.buf[start-forward.base : end-1-forward.base]
	} else {
		if int64(cap(s.raw)) < length {
			s.raw = make([]byte, length)
		}
		line = s.raw[:length]
		if _, err := forward.f.ReadAt(line, start); err != nil {
			return 0, false, false, err
		}
	}
	step, user, numbered := s.reader.ChatStep(line)
	return step, user, numbered, nil
}

func (r *chatRewind) scan(ctx context.Context, f *os.File, reader chatStepReader, size int64) error {
	forward := chatForward{f: f}
	scan := chatStepScan{reader: reader}
	for r.end < size {
		next, err := forward.next(ctx, r.end, size)
		if err != nil || next == r.end {
			return err
		}
		step, user, numbered, err := scan.step(&forward, r.end, next)
		if err != nil {
			return err
		}
		r.append(r.end, next, step, user, numbered)
	}
	return nil
}

// validRecord tests a physical record's start offset against the active
// subscription. Readers with no rewind index accept all record offsets here.
func (c *chatSubscription) validRecord(offset int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rewind == nil || c.rewind.invalid.valid(offset)
}

// History and search can see bytes the subscription worker has not consumed
// yet. Extend their private snapshot through those bytes, so they see rewinds
// in that suffix without advancing the worker's cursor or suppressing its reset.
func (c *chatSubscription) recordValidity(ctx context.Context, f *os.File, size int64) (chatRecordValidity, error) {
	_, selected := c.record()
	reader, ok := selected.(chatStepReader)
	if !ok {
		return nil, nil
	}
	end, err := chatLastComplete(ctx, f, size)
	if err != nil {
		return nil, err
	}
	var snapshot chatRewind
	c.mu.Lock()
	switch {
	case c.rewind != nil && c.rewind.end == end:
		c.rewind.shared = true
		validity := c.rewind.invalid
		c.mu.Unlock()
		return validity, nil
	case c.rewind != nil && c.rewind.end < end:
		c.rewind.shared = true
		snapshot = *c.rewind
		snapshot.active = slices.Clone(snapshot.active)
	}
	// Past end, the worker's table can hold what a rewind after end took back,
	// which the caller's file does not have yet: a table of its own then.
	c.mu.Unlock()
	if err := snapshot.scan(ctx, f, reader, end); err != nil {
		return nil, err
	}
	return snapshot.invalid, nil
}
