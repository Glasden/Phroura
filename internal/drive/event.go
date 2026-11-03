package drive

// Event is an automation input event. Coordinates and wheel deltas are DIPs.
// Empty fields are omitted; the protocol treats omitted coordinates as zero.
type Event struct {
	Type    string   `json:"type"`
	X       float64  `json:"x,omitempty"`
	Y       float64  `json:"y,omitempty"`
	Button  string   `json:"button,omitempty"`
	Clicks  int      `json:"clicks,omitempty"`
	DX      float64  `json:"dx,omitempty"`
	DY      float64  `json:"dy,omitempty"`
	Precise bool     `json:"precise,omitempty"`
	Key     string   `json:"key,omitempty"`
	Mods    []string `json:"mods,omitempty"`
	Text    string   `json:"text,omitempty"`
}

// Click moves the pointer, then presses and releases the left button.
func Click(x, y float64, mods ...string) Event {
	return Event{Type: "click", X: x, Y: y, Mods: mods}
}

// PointerMove moves the pointer without pressing a button.
func PointerMove(x, y float64, mods ...string) Event {
	return Event{Type: "pointerMove", X: x, Y: y, Mods: mods}
}

// Key presses and releases an accelerator, such as Escape or CmdOrCtrl+A.
func Key(accel string) Event { return Event{Type: "key", Key: accel} }

// Text sends text input, as committed by an input method.
func Text(s string) Event { return Event{Type: "text", Text: s} }
