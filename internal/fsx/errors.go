package fsx

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

var (
	ErrNotFound   = errors.New("file not found")
	ErrExists     = errors.New("file exists")
	ErrLink       = errors.New("symbolic link")
	ErrPermission = errors.New("permission denied")
	ErrNotRegular = errors.New("not a regular file")
	ErrNotDir     = errors.New("not a directory")
	ErrLocalRead  = errors.New("local file read failed")
	ErrNoSFTP     = errors.New("SFTP subsystem unavailable")
	ErrNoSession  = errors.New("SSH session refused")
	ErrClosed     = errors.New("SFTP session closed")
	ErrTooLarge   = errors.New("directory too large")
	// ErrChanged means the file's content is not what the caller expected.
	ErrChanged = errors.New("file changed")
	// ErrPartial means saving failed after opening the file for writing; its
	// contents may already have been truncated or partly written.
	ErrPartial = errors.New("file partly written")
	errIO      = errors.New("SFTP operation failed")
)

// NotRegularError includes the type rejected before reading a file.
type NotRegularError struct{ Kind Kind }

func (e *NotRegularError) Error() string { return fmt.Sprintf("not a regular file (kind %d)", e.Kind) }
func (e *NotRegularError) Unwrap() error { return ErrNotRegular }

// safeError deliberately discards remote messages and paths embedded in errors.
func safeError(err error) error {
	if errors.Is(err, ErrPartial) {
		return fmt.Errorf("%w: %w", ErrPartial, safeErrorCause(err))
	}
	return safeErrorCause(err)
}

func safeErrorCause(err error) error {
	if err == nil {
		return nil
	}
	// Waiting for the shared Dial can time out without ending that Dial.
	// Preserve both identities while still discarding any external messages.
	if errors.Is(err, ErrNoSession) {
		for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
			if errors.Is(err, cause) {
				return fmt.Errorf("%w: %w", ErrNoSession, cause)
			}
		}
	}
	for _, known := range []error{context.Canceled, context.DeadlineExceeded, ErrNotFound, ErrExists, ErrLink, ErrPermission, ErrNotRegular, ErrNotDir, ErrLocalRead, ErrNoSFTP, ErrNoSession, ErrClosed, ErrTooLarge, ErrChanged, fs.ErrInvalid} {
		if errors.Is(err, known) {
			var nr *NotRegularError
			if known == ErrNotRegular && errors.As(err, &nr) {
				return &NotRegularError{Kind: nr.Kind}
			}
			return known
		}
	}
	var channel *ssh.OpenChannelError
	if errors.As(err, &channel) {
		return ErrNoSession
	}
	var status *sftp.StatusError
	if errors.As(err, &status) {
		switch status.Code {
		case directoryLimitStatus:
			return ErrTooLarge
		case 2, 10: // SSH_FX_NO_SUCH_FILE, SSH_FX_NO_SUCH_PATH
			return ErrNotFound
		case 3:
			return ErrPermission
		case 11: // SSH_FX_FILE_ALREADY_EXISTS
			return ErrExists
		case 6, 7:
			return ErrClosed
		}
	}
	switch {
	case errors.Is(err, fs.ErrExist):
		return ErrExists
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, sftp.ErrSSHFxNoSuchFile):
		return ErrNotFound
	case errors.Is(err, fs.ErrPermission), errors.Is(err, sftp.ErrSSHFxPermissionDenied):
		return ErrPermission
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.ErrClosedPipe), errors.Is(err, net.ErrClosed), errors.Is(err, fs.ErrClosed), errors.Is(err, sftp.ErrSSHFxNoConnection), errors.Is(err, sftp.ErrSSHFxConnectionLost):
		return ErrClosed
	}
	return errIO
}

func pathError(op, p string, err error) error {
	if err == nil {
		return nil
	}
	return &fs.PathError{Op: op, Path: p, Err: safeError(err)}
}
