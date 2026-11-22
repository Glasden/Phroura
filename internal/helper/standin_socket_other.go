//go:build !linux

package helper

import "os"

func (*cli) openStandinSocket(string, string) (*standinSocket, error) { return nil, os.ErrPermission }
func (*cli) publishedChannelToken(string) string                      { return "" }
func (*cli) standinClaim(string) (*spawnClaim, error)                 { return nil, os.ErrPermission }
func (sock *standinSocket) close()                                    { sock.listener.Close() }
