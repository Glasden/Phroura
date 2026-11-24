package proto

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	AgentWaitingPermission = "permission"
	AgentWaitingQuestion   = "question"
	AgentWaitingDialog     = "dialog"
	// AgentWaitingSubagent: one of agy's subagents waits for approval while the
	// composer stays usable (§6.5, ADR-0110).
	AgentWaitingSubagent = "subagent"
	MaxChatFormOptions   = 20
	MaxChatFormTextChars = 2000
	MaxChatScreenBytes   = 512 << 10
	ChatTokenHexChars    = 64
	ChatFormInputAnswer  = "answer"
	ChatFormInputDeny    = "deny"
	ChatFormInputRevise  = "revise"
)

// ValidChatToken checks the opaque screen digest's wire format (§6.14).
func ValidChatToken(token string) bool {
	if len(token) != ChatTokenHexChars {
		return false
	}
	for _, c := range token {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// ChatColor is either a palette Index (0–255), or RGB in #rrggbb form (§6.14).
// A nonempty RGB takes precedence over Index. Use a nil *ChatColor for default
// colors; the zero ChatColor represents palette index 0, not the default color.
type ChatColor struct {
	Index int
	RGB   string
}

func validChatRGB(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for _, c := range s[1:] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

func (c ChatColor) MarshalJSON() ([]byte, error) {
	if c.RGB != "" {
		if !validChatRGB(c.RGB) {
			return nil, errors.New("invalid chat RGB color")
		}
		return json.Marshal(strings.ToLower(c.RGB))
	}
	if c.Index < 0 || c.Index > 255 {
		return nil, errors.New("invalid chat palette index")
	}
	return []byte(strconv.Itoa(c.Index)), nil
}

func (c *ChatColor) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) > 0 && data[0] == '"' {
		var rgb string
		if err := json.Unmarshal(data, &rgb); err != nil {
			return err
		}
		if !validChatRGB(rgb) {
			return errors.New("invalid chat RGB color")
		}
		*c = ChatColor{RGB: strings.ToLower(rgb)}
		return nil
	}
	var index int
	if len(data) == 0 || bytes.Equal(data, []byte("null")) || json.Unmarshal(data, &index) != nil || index < 0 || index > 255 {
		return errors.New("invalid chat palette index")
	}
	*c = ChatColor{Index: index}
	return nil
}

// ChatSpan is visible text with the supported SGR styles (§6.14).
type ChatSpan struct {
	Text      string     `json:"text"`
	FG        *ChatColor `json:"fg,omitempty"`
	BG        *ChatColor `json:"bg,omitempty"`
	Bold      bool       `json:"bold,omitempty"`
	Dim       bool       `json:"dim,omitempty"`
	Italic    bool       `json:"italic,omitempty"`
	Underline bool       `json:"underline,omitempty"`
	Reverse   bool       `json:"reverse,omitempty"`
}

type ChatFormOption struct {
	Label   string   `json:"label"`
	Detail  string   `json:"detail,omitempty"`
	Current bool     `json:"current,omitempty"`
	Checked *bool    `json:"checked,omitempty"`
	Keys    []string `json:"keys"`
}

// ChatFormInput describes the prompt's own text field (§6.14).
type ChatFormInput struct {
	Kind    string `json:"kind"`
	Submit  bool   `json:"submit"`
	Text    string `json:"text,omitempty"`
	Checked *bool  `json:"checked,omitempty"`
}

type ChatForm struct {
	Question string           `json:"question,omitempty"`
	Options  []ChatFormOption `json:"options"`
	Multi    bool             `json:"multi,omitempty"`
	Input    *ChatFormInput   `json:"input,omitempty"`
	// Next finishes this page and goes on, for a page whose options do not submit (§6.14).
	Next   []string `json:"next,omitempty"`
	Cancel []string `json:"cancel,omitempty"`
}

// ChatScreen holds the prompt's visible lines, digest, and optional form (§6.14).
type ChatScreen struct {
	Token string       `json:"token"`
	Lines [][]ChatSpan `json:"lines"`
	Cut   int          `json:"cut,omitempty"`
	Form  *ChatForm    `json:"form,omitempty"`
}

// MarshalJSON always encodes empty lines as [], including nil rows. It does not
// mutate the screen, so digest generation and concurrent readers see no changes.
func (s ChatScreen) MarshalJSON() ([]byte, error) {
	type wire ChatScreen
	lines := make([][]ChatSpan, len(s.Lines))
	for i, line := range s.Lines {
		if line == nil {
			lines[i] = []ChatSpan{}
		} else {
			lines[i] = line
		}
	}
	s.Lines = lines
	return json.Marshal(wire(s))
}

// Validate checks a received or constructed screen, including its encoded size.
// It does not truncate text or lines: the producer must do that before sending.
func (s ChatScreen) Validate() *Error {
	if !ValidChatToken(s.Token) || s.Cut < 0 {
		return Errorf(CodeInvalidParams, "invalid chat screen parameters")
	}
	for _, line := range s.Lines {
		for _, span := range line {
			if span.Text == "" || !validChatText(span.Text, MaxChatScreenBytes) {
				return Errorf(CodeInvalidParams, "invalid chat screen text")
			}
		}
	}
	if f := s.Form; f != nil {
		validText := func(text string) bool {
			return utf8.ValidString(text) && utf8.RuneCountInString(text) <= MaxChatFormTextChars
		}
		optionalKeys := func(keys []string) bool { return len(keys) <= MaxChatKeys && validChatKeys(keys) }
		if len(f.Options) < 1 || len(f.Options) > MaxChatFormOptions || !validText(f.Question) || !optionalKeys(f.Next) || !optionalKeys(f.Cancel) {
			return Errorf(CodeInvalidParams, "invalid chat screen form")
		}
		if input := f.Input; input != nil {
			switch input.Kind {
			case ChatFormInputAnswer, ChatFormInputDeny, ChatFormInputRevise:
			default:
				return Errorf(CodeInvalidParams, "invalid chat screen input kind")
			}
			if !validText(input.Text) {
				return Errorf(CodeInvalidParams, "invalid chat screen input text")
			}
			if input.Checked != nil && !f.Multi {
				return Errorf(CodeInvalidParams, "invalid chat screen input checkbox")
			}
		}
		for _, option := range f.Options {
			if !validText(option.Label) || !validText(option.Detail) || len(option.Keys) < 1 || len(option.Keys) > MaxChatKeys || !validChatKeys(option.Keys) || option.Checked != nil && !f.Multi {
				return Errorf(CodeInvalidParams, "invalid chat screen option")
			}
		}
	}
	encoded, err := json.Marshal(s)
	if err != nil || len(encoded) > MaxChatScreenBytes {
		return Errorf(CodeInvalidParams, "invalid chat screen encoding or size")
	}
	return nil
}
