package chana

import (
	"context"
	"strconv"
	"time"

	"phroura/internal/proto"
)

// filePick asks the user for local files (§5.5 file.pick). Its card stays
// while the host uploads what the user chose, so the request waits for the
// upload as for the user: the host submits the proto.FilePickResult once
// every file is on the server, or a *proto.Error that ends the request,
// as not_found for a destination that is gone. A cancelled or expired
// request closes the card, and the host removes what it uploaded.
func (s *session) filePick(ctx context.Context, req *proto.Request) (any, string, error) {
	summary := "pick"
	var p proto.FilePickParams
	if err := req.Decode(&p); err != nil {
		return nil, summary, err
	}
	if err := p.Validate(); err != nil {
		return nil, summary, err
	}
	if s.a.containsToken(p.Dest) {
		return nil, summary, proto.Errorf(proto.CodeInvalidParams, "dest contains protected channel data")
	}
	origin := s.origin
	result, err := s.authorize(ctx, req, Situation{}, p.Wait, p.Why, "",
		func(_ context.Context, owner *proto.SessionInfo, input any) (any, error) {
			var result any
			var err error
			switch v := input.(type) {
			case proto.FilePickResult:
				if v.Files == nil {
					v.Files = []proto.PickedFile{}
				}
				result = v
			case *proto.Error:
				err = v
			default:
				err = proto.Errorf(proto.CodeInternalError, "invalid file pick submission")
			}
			event := Event{Time: time.Now(), Method: proto.MethodFilePick, Origin: origin, Session: owner, Summary: summary, Err: err}
			if r, ok := result.(proto.FilePickResult); ok {
				event.Summary += " " + strconv.Itoa(len(r.Files)) + " files"
			}
			s.a.emit(event)
			return result, err
		})
	return result, summary, err
}
