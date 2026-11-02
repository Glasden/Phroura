package proto

// PiHookEvent is Phroura's pi extension envelope (protocol appendix B).
type PiHookEvent struct {
	Event       string `json:"event"`
	Mode        string `json:"mode"`
	SessionID   string `json:"sessionId,omitempty"`
	SessionFile string `json:"sessionFile,omitempty"`
	CWD         string `json:"cwd,omitempty"`
	Reason      string `json:"reason,omitempty"`
	Idle        *bool  `json:"idle,omitempty"`
}
