//go:build !linux

package helper

import "phroura/internal/proto"

func (*serveState) executeFSCopy(j *fsJob, _ func(proto.FSJob)) proto.FSJob {
	return proto.FSJob{Job: j.id, Op: j.p.Op, State: proto.FSJobFailed}
}
