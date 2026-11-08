package app

import (
	"context"
	"encoding/json"
	"errors"
	"path"
	"slices"
	"strings"
	"time"

	"phroura/internal/chana"
	"phroura/internal/fsx"
	"phroura/internal/proto"
	"phroura/internal/ui/view"
)

// pickSubject is the card of a file request (DESIGN §9.5): the agent's
// reason, made safe by the channel, and what the dialog will offer.
func pickSubject(r chana.PendingRequest) view.Request {
	var p proto.FilePickParams
	_ = json.Unmarshal(r.Params, &p)
	return view.Request{Kind: view.ReqPick, Pick: &view.Pick{Why: r.Target, Accept: p.Accept, Multiple: p.Multiple}}
}

func (a *App) pendingPick(id string) *view.Pick {
	i := slices.IndexFunc(a.m.Pending, func(r view.Request) bool { return r.ID == id })
	if i < 0 {
		return nil
	}
	return a.m.Pending[i].Pick
}

// pickProgressEvery is how often an upload's progress reaches the card.
const pickProgressEvery = 100 * time.Millisecond

// pickFiles opens the system's file dialog for the file request id, as the
// user clicked its button: nothing else opens it (protocol §5.5
// file.pick). What the user chooses is uploaded while the card waits.
// UI thread.
func (a *App) pickFiles(id string) {
	card := a.permissionCards[id]
	if card == nil || !a.live(card.connection) || card.picking || a.pendingPick(id) == nil {
		return
	}
	var p proto.FilePickParams
	_ = json.Unmarshal(card.request.Params, &p)
	card.picking = true
	c := card.connection
	a.worker(func() {
		files, err := a.o.Platform.ChooseFiles(p.Multiple, p.Accept)
		if !p.Multiple && len(files) > 1 {
			files = files[:1]
		}
		var total int64
		for _, f := range files {
			total += f.Size
		}
		chosen := err == nil && len(files) > 0
		if chosen && total > proto.PickConfirmBytes {
			chosen = a.o.Platform.ConfirmUpload(total)
		}
		a.o.Platform.Post(func() {
			card := a.permissionCards[id]
			pick := a.pendingPick(id)
			if card == nil || card.connection != c || !a.live(c) || pick == nil {
				return // the request ended while the dialog showed
			}
			if !chosen {
				card.picking = false
				if err != nil {
					pick.Error = view.PickRead
				}
				return
			}
			a.upload(id, card, p, files)
		})
	})
}

// upload sends files to the file request's destination, its progress on
// the card. The card closing (cancelled, expired, the connection lost)
// stops it, and the upload removes what it created. UI thread.
func (a *App) upload(id string, card *permissionCard, p proto.FilePickParams, files []LocalFile) {
	pick := a.pendingPick(id)
	pick.Error = view.PickOK
	pick.Files = make([]view.PickedFile, len(files))
	uploads := make([]fsx.UploadFile, len(files))
	for i, f := range files {
		pick.Files[i] = view.PickedFile{Name: f.Name, Size: f.Size}
		uploads[i] = fsx.UploadFile{Name: f.Name, Open: f.Open}
	}
	c, r := card.connection, card.request
	ctx, cancel := context.WithCancel(c.ctx)
	go func() {
		select {
		case <-r.Closed:
			cancel()
		case <-ctx.Done():
		}
	}()
	day := a.now().Format("20060102")
	a.worker(func() {
		defer cancel()
		var uploaded []fsx.Uploaded
		err := fsx.ErrClosed
		if c.files != nil {
			uploaded, err = a.uploadTo(ctx, c.files, p.Dest, day, uploads, func(i int, done int64) {
				a.o.Platform.Post(func() {
					if pick := a.pendingPick(id); pick != nil && i < len(pick.Files) {
						pick.Files[i].Done = done
					}
				})
			})
		}
		a.o.Platform.Post(func() { a.uploaded(id, c, r, p.Dest, uploaded, err) })
	})
}

// uploadTo uploads into dest, else into today's directory of the
// default uploads, which it creates; progress reaches the card at most
// every pickProgressEvery, and at each file's end.
func (a *App) uploadTo(ctx context.Context, files *fsx.Client, dest, day string, uploads []fsx.UploadFile, progress func(int, int64)) ([]fsx.Uploaded, error) {
	if dest == "" {
		home, err := files.Home(ctx)
		if err != nil {
			return nil, err
		}
		dest = path.Join(home, proto.UploadsDir, day)
		if err := files.MkdirAll(ctx, dest); err != nil {
			return nil, err
		}
	}
	var last time.Time
	lastFile := -1
	return files.Upload(ctx, dest, uploads, func(i int, done int64) {
		if now := time.Now(); i != lastFile || now.Sub(last) >= pickProgressEvery {
			last, lastFile = now, i
			progress(i, done)
		}
	})
}

// uploaded ends an upload: the request gets its files, or the card says
// why it failed and offers to choose again; a destination that is not on
// the server ends the request with not_found (protocol §5.5 file.pick).
// UI thread.
func (a *App) uploaded(id string, c *connection, r chana.PendingRequest, dest string, uploaded []fsx.Uploaded, err error) {
	card := a.permissionCards[id]
	pick := a.pendingPick(id)
	live := card != nil && card.connection == c && a.live(c) && pick != nil
	if err == nil {
		files := make([]proto.PickedFile, len(uploaded))
		for i, u := range uploaded {
			files[i] = proto.PickedFile{Name: u.Name, Path: u.Path, Size: u.Size}
		}
		if live {
			card.picked = files
			for i := range pick.Files {
				pick.Files[i].Done = pick.Files[i].Size
			}
		}
		if !live || !r.Submit(proto.FilePickResult{RequestID: r.ID, Files: files}) {
			// The request ended as the upload did: nothing it asked for stays.
			if live {
				card.picked = nil
			}
			a.removeUploads(c, files)
		}
		return
	}
	if !live {
		return
	}
	select {
	case <-r.Closed:
		return // cancelled or expired: the upload removed what it created
	default:
	}
	card.picking = false
	pick.Files = nil
	switch {
	case dest != "" && (errors.Is(err, fsx.ErrNotFound) || errors.Is(err, fsx.ErrNotDir)):
		if r.Submit(proto.Errorf(proto.CodeNotFound, "dest is not a directory on the server")) {
			card.pickFailed = proto.ReasonOf(proto.CodeNotFound)
			a.notify(view.NoticeError, view.NoticePickDest)
		}
	case errors.Is(err, fsx.ErrLocalRead):
		pick.Error = view.PickRead
	default:
		pick.Error = view.PickFailed
	}
}

// removeUploads removes files a request no longer takes, best effort.
func (a *App) removeUploads(c *connection, files []proto.PickedFile) {
	if c.files == nil || len(files) == 0 {
		return
	}
	paths := make([]string, len(files))
	for i, f := range files {
		paths[i] = f.Path
	}
	a.worker(func() { a.removeUploadPaths(c, paths) })
}

// removeUploadPaths also lets a Chat serialize deletion with its transfers:
// canceling an upload retires its SFTP session and would interrupt a deletion.
func (a *App) removeUploadPaths(c *connection, paths []string) {
	if c.files == nil || len(paths) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := c.files.Remove(ctx, paths...); err != nil {
		a.logf("file request: removing uploads failed (%T)", err)
	}
}

// pickActivity is a closed file request's entry: the files uploaded, by
// their names on the server; or that its destination was not there
// (failed, a protocol error reason); or how it closed without files.
func pickActivity(now time.Time, model view.Request, picked []proto.PickedFile, failed string, outcome view.RequestOutcome, reason string) view.Activity {
	act := view.Activity{Time: now, Session: model.Session, Kind: view.ActPick, Outcome: outcome, Error: reason}
	if failed != "" {
		act.Outcome, act.Error = view.OutcomeUnspecified, failed
	}
	if failed != "" || reason != "" || len(picked) == 0 {
		act.Detail = model.Pick.Why
		return act
	}
	names := make([]string, len(picked))
	for i, f := range picked {
		names[i] = f.Name
	}
	act.Detail, act.Count = strings.Join(names, ", "), len(picked)
	return act
}
