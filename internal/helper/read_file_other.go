//go:build !unix

package helper

import "os"

const readFileFlags = os.O_RDONLY
