//go:build !linux

package helper

import (
	"context"
	"errors"
	"os"

	"phroura/internal/proto"
)

func (s *serveState) serveStats() int {
	return s.cli.fail(proto.Errorf(proto.CodeUnsupported, "stats process requires Linux"))
}

func (*serveState) scheduleStatsCheck() {}

func startStats(Env) error { return errors.ErrUnsupported }

type statsDirectory struct{}

func (*cli) openStatsDir(bool) (*statsDirectory, error)            { return nil, errors.ErrUnsupported }
func (*statsDirectory) Close() error                               { return nil }
func (*statsDirectory) name() string                               { return "" }
func (*statsDirectory) atomic(string, []byte) error                { return errors.ErrUnsupported }
func (*statsDirectory) open(string, bool) (*os.File, error)        { return nil, errors.ErrUnsupported }
func (*statsDirectory) locked(context.Context, func() error) error { return errors.ErrUnsupported }
func (*statsDirectory) scanLock(context.Context) (*os.File, error) { return nil, errors.ErrUnsupported }

func statsFileIdentity(os.FileInfo) (uint64, uint64) { return 0, 0 }

func statsOpenTranscript(string, Env) (*os.File, os.FileInfo, error) {
	return nil, nil, errors.ErrUnsupported
}

func (*cli) connectStats(context.Context) (*proto.Conn, proto.StatsHelloResult, error) {
	return nil, proto.StatsHelloResult{}, errors.ErrUnsupported
}
