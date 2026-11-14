package proto

// TurnsSubscribeParams selects live step details (§6.22). A new subscription
// replaces the connection's previous subscription, including its baseline.
type TurnsSubscribeParams struct {
	Steps bool `json:"steps,omitempty"`
}

func (*TurnsSubscribeParams) Validate() *Error { return nil }

type TurnsUnsubscribeParams struct{}

func (*TurnsUnsubscribeParams) Validate() *Error { return nil }

type TurnsSubscribeResult struct {
	Panes []PaneTurns `json:"panes"`
}

type TurnsUnsubscribeResult struct{}

type TurnsChangedParams struct {
	Panes []PaneTurns `json:"panes"`
	Gone  []string    `json:"gone"`
}

// PaneTurns identifies the snapshot pane and transcript these summaries belong to.
// Turns is always an array, including when the transcript has no visible rows.
type PaneTurns struct {
	Pane   string `json:"pane"`
	Agent  string `json:"agent"`
	Path   string `json:"path"`
	LastAt string `json:"lastAt,omitempty"`
	Turns  []Turn `json:"turns"`
}

// Turn is a recent conversation turn. Running turns omit work details in the
// default subscription mode; Partial turns have no known starting row.
type Turn struct {
	StartedAt  string    `json:"startedAt,omitempty"`
	Origin     string    `json:"origin,omitempty"`
	Prompt     string    `json:"prompt,omitempty"`
	Images     int       `json:"images,omitempty"`
	Partial    bool      `json:"partial,omitempty"`
	EndedAt    string    `json:"endedAt,omitempty"`
	End        string    `json:"end,omitempty"`
	DurationMs *float64  `json:"durationMs,omitempty"`
	Reply      string    `json:"reply,omitempty"`
	Error      string    `json:"error,omitempty"`
	Steps      int       `json:"steps,omitempty"`
	Files      int       `json:"files,omitempty"`
	Added      int       `json:"added,omitempty"`
	Removed    int       `json:"removed,omitempty"`
	Step       *TurnStep `json:"step,omitempty"`
}

type TurnStep struct {
	Tool    string `json:"tool"`
	Summary string `json:"summary,omitempty"`
	Title   string `json:"title,omitempty"`
	At      string `json:"at,omitempty"`
}
