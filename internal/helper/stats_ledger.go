package helper

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"time"

	"phroura/internal/proto"
)

const statsMonthLayout = "2006-01"
const statsOTelMonthLimit = 256 << 20 // combined on-disk size of JSONL and gzip generations

type statsLedgerKind string

const (
	statsRecords  statsLedgerKind = "records"
	statsOTel     statsLedgerKind = "otel"
	statsCoverage statsLedgerKind = "receiver"
)

var errStatsReadLimit = errors.New("stats ledger read limit exceeded")
var errStatsOTelMonthLimit = errors.New("stats OTel monthly ledger limit exceeded")

func statsMonthName(kind statsLedgerKind, at time.Time) string {
	return string(kind) + "-" + at.UTC().Format(statsMonthLayout) + ".jsonl"
}

func statsMonthStart(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
}

func appendStatsLedger(ctx context.Context, dir *statsDirectory, kind statsLedgerKind, rows []proto.StatsLedgerLine) error {
	data := make(map[string][]byte)
	for _, row := range rows {
		if err := row.Validate(); err != nil {
			return err
		}
		name := statsMonthName(kind, sessionTime(row.End))
		b, err := json.Marshal(row)
		if err != nil {
			return err
		}
		if len(b) > proto.MaxStatsScanLineBytes {
			return errStatsReadLimit
		}
		data[name] = append(append(data[name], b...), '\n')
	}
	return appendStatsFiles(ctx, dir, data, kind == statsOTel)
}

func appendStatsFiles(ctx context.Context, dir *statsDirectory, data map[string][]byte, limitOTel bool) error {
	if len(data) == 0 {
		return nil
	}
	return dir.locked(ctx, func() error {
		if limitOTel {
			// Check every month before any write so one full month rejects
			// the entire batch, even when it spans a month boundary.
			if err := checkStatsOTelCapacity(dir, data); err != nil {
				return err
			}
		}
		for name, b := range data {
			f, err := dir.open(name, true)
			if err != nil {
				return err
			}
			info, err := f.Stat()
			var at int64
			if err == nil {
				at, err = statsCompleteSize(f, info.Size())
			}
			if err == nil && at < info.Size() {
				err = f.Truncate(at)
			}
			if err == nil {
				_, err = f.Write(b)
				if err != nil {
					_ = f.Truncate(at)
				}
			}
			if closeErr := f.Close(); err == nil {
				err = closeErr
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}

func checkStatsOTelCapacity(dir *statsDirectory, data map[string][]byte) error {
	for name, batch := range data {
		left := int64(statsOTelMonthLimit) - int64(len(batch))
		if left < 0 {
			return errStatsOTelMonthLimit
		}
		for _, candidate := range [...]string{name, name + ".gz"} {
			f, err := dir.open(candidate, false)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return err
			}
			info, err := f.Stat()
			f.Close()
			if err != nil {
				return err
			}
			if info.Size() > left {
				return errStatsOTelMonthLimit
			}
			left -= info.Size()
		}
	}
	return nil
}

// A partial last line can survive a process crash. Before appending, restore
// the last newline so the partial row cannot absorb a subsequent valid row.
func statsCompleteSize(f *os.File, size int64) (int64, error) {
	if size == 0 {
		return size, nil
	}
	var buf [1]byte
	if _, err := f.ReadAt(buf[:], size-1); err != nil {
		return 0, err
	}
	if buf[0] == '\n' {
		return size, nil
	}
	block := make([]byte, 64<<10)
	for size > 0 {
		start := max(0, size-int64(len(block)))
		b := block[:size-start]
		if _, err := f.ReadAt(b, start); err != nil {
			return 0, err
		}
		if i := bytes.LastIndexByte(b, '\n'); i >= 0 {
			return start + int64(i) + 1, nil
		}
		size = start
	}
	return 0, nil
}

// A single budget can cover records, OTel, and receiver coverage for a query.
// It counts decompressed bytes, malformed and overlong lines, and raw
// bytes read to verify a prefix already present in an archive.
type statsReadBudget struct{ Left int64 }

func (b *statsReadBudget) take(n int64) error {
	if b != nil {
		if n > b.Left {
			return errStatsReadLimit
		}
		b.Left -= n
	}
	return nil
}

// visitStatsLines returns the number of bytes through the last complete line.
func visitStatsLines(ctx context.Context, r io.Reader, budget *statsReadBudget, visit func([]byte)) (int64, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	var line []byte
	var read, complete int64
	skipping := false
	for {
		if err := ctx.Err(); err != nil {
			return complete, err
		}
		part, err := br.ReadSlice('\n')
		if err := budget.take(int64(len(part))); err != nil {
			return complete, err
		}
		read += int64(len(part))
		if !skipping {
			size := len(line) + len(part)
			if err == nil {
				size--
			}
			if size > proto.MaxStatsScanLineBytes {
				skipping, line = true, nil
			} else if err == nil {
				if len(line) == 0 {
					visit(part)
				} else {
					visit(append(line, part...))
				}
			} else if err == bufio.ErrBufferFull {
				line = append(line, part...)
			}
		}
		if err == nil {
			complete = read
			line, skipping = line[:0], false
		} else if err != bufio.ErrBufferFull {
			if err == io.EOF {
				return complete, ctx.Err()
			}
			return complete, err
		}
	}
}

// Open both generations under the ledger lock, then read the pinned snapshot
// outside it. Late arrivals for an archived month live in the raw suffix.
type statsMonthFiles struct {
	archive, raw         *os.File
	archiveInfo, rawInfo os.FileInfo
}

func (files *statsMonthFiles) close() {
	if files.archive != nil {
		files.archive.Close()
	}
	if files.raw != nil {
		files.raw.Close()
	}
}

func statsMonthSnapshot(ctx context.Context, dir *statsDirectory, name string) (statsMonthFiles, error) {
	var files statsMonthFiles
	err := dir.locked(ctx, func() error {
		var err error
		files.archive, err = dir.open(name+".gz", false)
		if err == nil {
			files.archiveInfo, err = files.archive.Stat()
		}
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		files.raw, err = dir.open(name, false)
		if os.IsNotExist(err) {
			return nil
		}
		if err == nil {
			files.rawInfo, err = files.raw.Stat()
		}
		return err
	})
	if err != nil {
		files.close()
		return statsMonthFiles{}, err
	}
	return files, nil
}

func visitStatsMonth(ctx context.Context, dir *statsDirectory, name string, budget *statsReadBudget, visit func([]byte)) error {
	files, err := statsMonthSnapshot(ctx, dir, name)
	if err != nil {
		return err
	}
	defer files.close()
	_, err = files.visitTail(ctx, true, 0, budget, visit)
	return err
}

// visitTail visits the pinned archive and/or the new bytes from offset in the
// pinned raw file. Its offset excludes partial lines, even overlong ones.
func (files *statsMonthFiles) visitTail(ctx context.Context, full bool, offset int64, budget *statsReadBudget, visit func([]byte)) (int64, error) {
	if full && files.archive != nil {
		z, err := gzip.NewReader(files.archive)
		if err != nil {
			return 0, err
		}
		offset, err = files.archivedPrefix(ctx, z.Header.Extra, budget)
		if err == nil {
			_, err = visitStatsLines(ctx, z, budget, visit)
		}
		z.Close()
		if err != nil {
			return 0, err
		}
	}
	if files.raw != nil {
		r := io.NewSectionReader(files.raw, offset, files.rawInfo.Size()-offset)
		complete, err := visitStatsLines(ctx, r, budget, visit)
		if n, _ := r.Seek(0, io.SeekCurrent); err == nil && n != r.Size() {
			err = io.ErrUnexpectedEOF
		}
		return offset + complete, err
	}
	return 0, ctx.Err()
}

func decodeStatsLedgerRow(line []byte) (proto.StatsLedgerLine, bool) {
	var decoder statsLedgerRowDecoder
	return decoder.decode(line)
}

// Reuse the JSON destination across lines. Decoded strings and slices belong
// to each returned row, so empty the destination before the next unmarshal.
type statsLedgerRowDecoder struct{ row proto.StatsLedgerLine }

func (d *statsLedgerRowDecoder) decode(line []byte) (proto.StatsLedgerLine, bool) {
	d.row = proto.StatsLedgerLine{}
	err := json.Unmarshal(line, &d.row)
	return d.row, err == nil && d.row.Validate() == nil
}

type statsReceiverMark struct {
	At string `json:"at"`
	Up bool   `json:"up"`
}

const statsCoverageMax = 6 * time.Minute

func appendStatsCoverage(ctx context.Context, dir *statsDirectory, at time.Time, up bool) error {
	data, err := json.Marshal(statsReceiverMark{At: at.UTC().Format(time.RFC3339Nano), Up: up})
	if err != nil {
		return err
	}
	return appendStatsFiles(ctx, dir, map[string][]byte{statsMonthName(statsCoverage, at): append(data, '\n')}, false)
}

func readStatsGaps(ctx context.Context, dir *statsDirectory, from, to time.Time, budget *statsReadBudget) ([]proto.StatsGap, error) {
	type mark struct {
		at time.Time
		up bool
	}
	var marks []mark
	for month := statsMonthStart(from.Add(-statsCoverageMax)); from.Before(to) && month.Before(to); month = month.AddDate(0, 1, 0) {
		err := visitStatsMonth(ctx, dir, statsMonthName(statsCoverage, month), budget, func(line []byte) {
			var row struct {
				At string
				Up *bool
			}
			if json.Unmarshal(line, &row) == nil && row.Up != nil {
				at := sessionTime(row.At)
				if !at.IsZero() && !at.Before(from.Add(-statsCoverageMax)) && at.Before(to) {
					marks = append(marks, mark{at: at, up: *row.Up})
				}
			}
		})
		if err != nil {
			return nil, err
		}
	}
	sort.SliceStable(marks, func(i, j int) bool { return marks[i].at.Before(marks[j].at) })
	var gaps []proto.StatsGap
	add := func(start, end time.Time) {
		if start.Before(end) {
			gaps = append(gaps, proto.StatsGap{From: start.UTC().Format(time.RFC3339Nano), To: end.UTC().Format(time.RFC3339Nano)})
		}
	}
	covered := from
	for i, m := range marks {
		if !m.up {
			continue
		}
		end := m.at.Add(statsCoverageMax)
		if i+1 < len(marks) && marks[i+1].at.Before(end) {
			end = marks[i+1].at
		}
		if !end.After(covered) || !end.After(m.at) {
			continue
		}
		add(covered, m.at)
		covered = end
	}
	add(covered, to)
	return gaps, nil
}

func compactStatsMonths(ctx context.Context, dir *statsDirectory, now time.Time) error {
	names, err := os.ReadDir(dir.name())
	if err != nil {
		return err
	}
	var firstErr error
	for _, entry := range names {
		name := entry.Name()
		label, month, split := strings.Cut(strings.TrimSuffix(name, ".jsonl"), "-")
		at, err := time.Parse(statsMonthLayout, month)
		if !split || !strings.HasSuffix(name, ".jsonl") || label != string(statsRecords) && label != string(statsOTel) ||
			err != nil || !at.Before(statsMonthStart(now)) {
			continue
		}
		if err := compactStatsMonth(ctx, dir, name); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// The new archive records the raw prefix it includes. A process killed
// between publishing the gzip and unlinking the raw file leaves two names.
// Readers recognize the identical prefix and see each line once.
const statsArchiveTag = "phroura-stats-v1:"

type statsArchivePrefix struct {
	Device, Inode uint64
	Size          int64
	Digest        [sha256.Size]byte
}

func (files *statsMonthFiles) archivedPrefix(ctx context.Context, data []byte, budget *statsReadBudget) (int64, error) {
	if files.rawInfo == nil || !bytes.HasPrefix(data, []byte(statsArchiveTag)) {
		return 0, nil
	}
	var p statsArchivePrefix
	dev, ino := statsFileIdentity(files.rawInfo)
	if json.Unmarshal(data[len(statsArchiveTag):], &p) != nil || p.Device != dev || p.Inode != ino ||
		p.Size <= 0 || p.Size > files.rawInfo.Size() {
		return 0, nil
	}
	if err := budget.take(p.Size); err != nil {
		return 0, err
	}
	digest, err := statsPrefixDigest(ctx, files.raw, p.Size)
	if err == nil && digest == p.Digest {
		return p.Size, nil
	}
	return 0, err
}

func statsPrefixDigest(ctx context.Context, f *os.File, size int64) ([sha256.Size]byte, error) {
	h := sha256.New()
	_, err := io.Copy(h, statsContextReader{ctx, io.NewSectionReader(f, 0, size)})
	var result [sha256.Size]byte
	copy(result[:], h.Sum(nil))
	return result, err
}

func compactStatsMonth(ctx context.Context, dir *statsDirectory, name string) error {
	files, err := statsMonthSnapshot(ctx, dir, name)
	if err != nil {
		return err
	}
	defer files.close()
	if files.raw == nil {
		return nil
	}
	rawEnd, err := statsCompleteSize(files.raw, files.rawInfo.Size())
	if err != nil {
		return err
	}
	digest, err := statsPrefixDigest(ctx, files.raw, rawEnd)
	if err != nil {
		return err
	}
	dev, ino := statsFileIdentity(files.rawInfo)
	prefix, err := json.Marshal(statsArchivePrefix{Device: dev, Inode: ino, Size: rawEnd, Digest: digest})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir.name(), ".stats-gzip-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err := tmp.Chmod(0600); err != nil {
		return err
	}
	z := gzip.NewWriter(tmp)
	z.Header.Extra = append([]byte(statsArchiveTag), prefix...)
	input := &statsLineCounter{}
	write := io.MultiWriter(z, input)
	offset := int64(0)
	if files.archive != nil {
		oldZ, err := gzip.NewReader(files.archive)
		if err != nil {
			return err
		}
		offset, err = files.archivedPrefix(ctx, oldZ.Header.Extra, nil)
		if err == nil {
			_, err = io.Copy(write, statsContextReader{ctx, oldZ})
		}
		oldZ.Close()
		if err != nil {
			return err
		}
	}
	if _, err := io.Copy(write, statsContextReader{ctx, io.NewSectionReader(files.raw, offset, max(0, rawEnd-offset))}); err != nil {
		return err
	}
	if err := z.Close(); err != nil {
		return err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	check, err := gzip.NewReader(tmp)
	if err != nil {
		return err
	}
	output := &statsLineCounter{}
	_, err = io.Copy(output, statsContextReader{ctx, check})
	check.Close()
	if err != nil {
		return err
	}
	if *input != *output {
		return errors.New("could not verify compressed stats ledger")
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	rawName, target := path.Join(dir.name(), name), path.Join(dir.name(), name+".gz")
	return dir.locked(ctx, func() error {
		if !statsSnapshotCurrent(rawName, files.rawInfo) || !statsSnapshotCurrent(target, files.archiveInfo) {
			return nil // A writer changed the snapshot. Retry on the next scan.
		}
		if err := os.Rename(tmp.Name(), target); err != nil {
			return err
		}
		return os.Remove(rawName)
	})
}

func statsSnapshotCurrent(name string, previous os.FileInfo) bool {
	info, err := os.Lstat(name)
	if previous == nil {
		return os.IsNotExist(err)
	}
	return err == nil && os.SameFile(previous, info) && previous.Size() == info.Size() && previous.ModTime().Equal(info.ModTime())
}

type statsContextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r statsContextReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(b)
}

type statsLineCounter struct{ lines int64 }

func (c *statsLineCounter) Write(b []byte) (int, error) {
	c.lines += int64(bytes.Count(b, []byte{'\n'}))
	return len(b), nil
}
