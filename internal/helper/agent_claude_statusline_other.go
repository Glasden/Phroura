//go:build !linux

package helper

import "os"

// The deployed helper targets Linux. Other platforms still pass stdin through.
func statuslinePipeSignals() func() { return func() {} }

func statuslineTokenIdentity(string) (string, error) { return "", os.ErrInvalid }

type statuslineCache struct{}

func (c *cli) openStatuslineCache() (*statuslineCache, error) { return nil, os.ErrInvalid }
func (*statuslineCache) Close() error                         { return nil }
func (*statuslineCache) matches(string, any) bool             { return false }
func (*statuslineCache) write(string, any)                    {}
func (*statuslineCache) read(string, any) bool                { return false }

func (c *cli) openReportCache(string) (*statuslineCache, error)   { return nil, os.ErrInvalid }
func (c *cli) lookupReportCache(string) (*statuslineCache, error) { return nil, os.ErrInvalid }
