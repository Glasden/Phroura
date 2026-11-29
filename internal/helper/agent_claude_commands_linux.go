package helper

import (
	"os"
	"path"
)

func (c *cli) openClaudeCommandsFile(sessionID string) (*os.File, os.FileInfo) {
	dir, err := c.lookupReportCache("commands")
	if err != nil {
		return nil, nil
	}
	defer dir.Close()
	f, info, _, err := openChatFile(path.Join(fdPath(dir.File), sessionID), c.env)
	if err != nil {
		return nil, nil
	}
	if info.Size() > maxClaudeCommandsFile {
		f.Close()
		return nil, nil
	}
	return f, info
}
