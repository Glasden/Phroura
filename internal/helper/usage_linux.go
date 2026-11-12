package helper

// Pin the same private directories as the writer, but never create them.
func (c *cli) readUsageCache() (*statuslineCache, error) {
	home, err := c.env.homeDir()
	if err != nil {
		return nil, err
	}
	parent, err := openDirectory(home)
	if err != nil {
		return nil, err
	}
	uid := 0
	if c.env.Getuid != nil {
		uid = c.env.Getuid()
	}
	for _, name := range []string{".phroura", "run", "usage"} {
		child, err := privateDir(int(parent.Fd()), name, uid, false)
		parent.Close()
		if err != nil {
			return nil, err
		}
		parent = child
	}
	return &statuslineCache{File: parent, uid: uid}, nil
}
