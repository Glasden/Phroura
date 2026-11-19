package proto

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestChatColorJSON(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"0", "0"}, {"255", "255"}, {`"#a1b2c3"`, `"#a1b2c3"`},
		{`"#A1B2C3"`, `"#a1b2c3"`}, {`"#000000"`, `"#000000"`},
		{" 42 ", "42"}, {"-0", "0"},
	} {
		var color ChatColor
		if err := json.Unmarshal([]byte(tc.input), &color); err != nil {
			t.Fatalf("%s: %v", tc.input, err)
		}
		encoded, err := json.Marshal(color)
		if err != nil || string(encoded) != tc.want {
			t.Errorf("%s => %s (%v); want %s", tc.input, encoded, err, tc.want)
		}
	}
	for _, raw := range []string{"256", "-1", "1.5", "1e2", `"#abc"`, `"red"`, `"#gggggg"`, `"#a1b2c3d"`, `"#a1b2c3\n"`, `"0"`, "null", "true", "{}", "[]"} {
		color := ChatColor{RGB: "#112233"}
		if json.Unmarshal([]byte(raw), &color) == nil {
			t.Errorf("invalid color accepted: %s", raw)
		}
		if color != (ChatColor{RGB: "#112233"}) {
			t.Errorf("failed decoding changed the receiver: %s", raw)
		}
	}
	for _, color := range []ChatColor{{Index: -1}, {Index: 256}, {RGB: "red"}, {RGB: "#abc"}} {
		if _, err := json.Marshal(color); err == nil {
			t.Errorf("invalid color encoded: %+v", color)
		}
	}
	encoded, err := json.Marshal(ChatSpan{Text: "test", FG: &ChatColor{}, BG: &ChatColor{RGB: "#ABCDEF"}})
	if err != nil || string(encoded) != `{"text":"test","fg":0,"bg":"#abcdef"}` {
		t.Fatalf("palette zero or truecolor lost: %s (%v)", encoded, err)
	}
}

func testChatScreen() ChatScreen {
	off := false
	return ChatScreen{
		Token: strings.Repeat("a1", 32),
		Lines: [][]ChatSpan{{{Text: "中文 prompt", FG: &ChatColor{Index: 255}, Bold: true}}, nil, {{Text: "1. First"}}},
		Form: &ChatForm{
			Question: "Choose one or more",
			Multi:    true,
			Options:  []ChatFormOption{{Label: "First", Detail: "details\nnext line", Current: true, Checked: &off, Keys: []string{"1"}}},
			Next:     []string{"Tab"},
			Cancel:   []string{"Escape"},
		},
	}
}

func TestChatScreenValidation(t *testing.T) {
	input := &ChatFormInput{Kind: ChatFormInputAnswer, Text: strings.Repeat("字", MaxChatFormTextChars)}
	for _, mutate := range []func(*ChatScreen){
		func(s *ChatScreen) {},
		func(s *ChatScreen) { s.Form = nil },
		func(s *ChatScreen) { s.Form.Question = strings.Repeat("字", MaxChatFormTextChars) },
		func(s *ChatScreen) { s.Form.Options[0].Label = strings.Repeat("字", MaxChatFormTextChars) },
		func(s *ChatScreen) { s.Form.Options[0].Detail = strings.Repeat("字", MaxChatFormTextChars) },
		func(s *ChatScreen) { s.Form.Input = input },
		func(s *ChatScreen) { s.Form.Options = slices.Repeat(s.Form.Options, MaxChatFormOptions) },
		func(s *ChatScreen) { s.Form.Multi, s.Form.Options[0].Checked = false, nil },
		func(s *ChatScreen) { s.Form.Cancel = nil },
		func(s *ChatScreen) { s.Form.Next = nil },
		func(s *ChatScreen) { s.Cut = 3 },
	} {
		s := testChatScreen()
		mutate(&s)
		if err := s.Validate(); err != nil {
			t.Error(err)
		}
	}
	for name, mutate := range map[string]func(*ChatScreen){
		"bad token":          func(s *ChatScreen) { s.Token = "wrong" },
		"negative cut":       func(s *ChatScreen) { s.Cut = -1 },
		"empty span":         func(s *ChatScreen) { s.Lines[0][0].Text = "" },
		"control span":       func(s *ChatScreen) { s.Lines[0][0].Text = "a\x1bb" },
		"tab span":           func(s *ChatScreen) { s.Lines[0][0].Text = "a\tb" },
		"C1 span":            func(s *ChatScreen) { s.Lines[0][0].Text = "a\u0085b" },
		"bad utf8 span":      func(s *ChatScreen) { s.Lines[0][0].Text = string([]byte{0xff}) },
		"bad color":          func(s *ChatScreen) { s.Lines[0][0].FG = &ChatColor{Index: 256} },
		"no options":         func(s *ChatScreen) { s.Form.Options = nil },
		"too many options":   func(s *ChatScreen) { s.Form.Options = slices.Repeat(s.Form.Options, MaxChatFormOptions+1) },
		"long question":      func(s *ChatScreen) { s.Form.Question = strings.Repeat("字", MaxChatFormTextChars+1) },
		"long label":         func(s *ChatScreen) { s.Form.Options[0].Label = strings.Repeat("字", MaxChatFormTextChars+1) },
		"long detail":        func(s *ChatScreen) { s.Form.Options[0].Detail = strings.Repeat("字", MaxChatFormTextChars+1) },
		"bad utf8 question":  func(s *ChatScreen) { s.Form.Question = string([]byte{0xff}) },
		"bad utf8 label":     func(s *ChatScreen) { s.Form.Options[0].Label = string([]byte{0xff}) },
		"bad utf8 detail":    func(s *ChatScreen) { s.Form.Options[0].Detail = string([]byte{0xff}) },
		"unknown input kind": func(s *ChatScreen) { s.Form.Input = &ChatFormInput{Kind: "future"} },
		"long input text": func(s *ChatScreen) {
			s.Form.Input = &ChatFormInput{Kind: ChatFormInputAnswer, Text: input.Text + "字"}
		},
		"bad utf8 input text":   func(s *ChatScreen) { s.Form.Input = &ChatFormInput{Kind: ChatFormInputDeny, Text: "\xff"} },
		"no keys":               func(s *ChatScreen) { s.Form.Options[0].Keys = nil },
		"too many keys":         func(s *ChatScreen) { s.Form.Options[0].Keys = slices.Repeat([]string{"Down"}, MaxChatKeys+1) },
		"invalid option key":    func(s *ChatScreen) { s.Form.Options[0].Keys = []string{"C-c"} },
		"invalid cancel key":    func(s *ChatScreen) { s.Form.Cancel = []string{"escape"} },
		"too many cancel keys":  func(s *ChatScreen) { s.Form.Cancel = slices.Repeat([]string{"Escape"}, MaxChatKeys+1) },
		"invalid next key":      func(s *ChatScreen) { s.Form.Next = []string{"C-i"} },
		"too many next keys":    func(s *ChatScreen) { s.Form.Next = slices.Repeat([]string{"Tab"}, MaxChatKeys+1) },
		"checked single select": func(s *ChatScreen) { s.Form.Multi = false },
		"checked single input": func(s *ChatScreen) {
			s.Form.Multi, s.Form.Options[0].Checked = false, nil
			s.Form.Input = &ChatFormInput{Kind: ChatFormInputAnswer, Submit: true, Checked: new(false)}
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := testChatScreen()
			mutate(&s)
			if err := s.Validate(); err == nil || err.Code != CodeInvalidParams {
				t.Fatal("invalid screen accepted", err)
			}
		})
	}
}

func TestChatFormInputCheckedJSON(t *testing.T) {
	for _, raw := range []string{
		`{"kind":"answer","submit":false,"checked":true}`,
		`{"kind":"answer","submit":false,"checked":false}`,
		`{"kind":"answer","submit":true}`,
	} {
		checkChatVector(t, json.RawMessage(raw), &ChatFormInput{})
	}
}

func TestChatScreenEncoding(t *testing.T) {
	s := testChatScreen()
	encoded, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `,[],`) || !strings.Contains(string(encoded), `"checked":false`) || strings.Contains(string(encoded), `"cut"`) {
		t.Fatalf("empty line, unchecked option, or zero cut encoding: %s", encoded)
	}
	if s.Lines[1] != nil {
		t.Fatal("encoding mutated the screen")
	}
	var decoded ChatScreen
	if err := json.Unmarshal(encoded, &decoded); err != nil || decoded.Validate() != nil || decoded.Lines[1] == nil {
		t.Fatalf("screen did not roundtrip: %v", err)
	}
	empty, err := json.Marshal(ChatScreen{Token: s.Token})
	if err != nil || !strings.Contains(string(empty), `"lines":[]`) {
		t.Fatalf("nil lines encoded as null: %s (%v)", empty, err)
	}
	styled := ChatSpan{Text: "styles", Bold: true, Dim: true, Italic: true, Underline: true, Reverse: true}
	encoded, err = json.Marshal(styled)
	if err != nil {
		t.Fatal(err)
	}
	var roundtrip ChatSpan
	if json.Unmarshal(encoded, &roundtrip) != nil || roundtrip != styled {
		t.Fatal("span styles did not roundtrip")
	}
}

func TestChatScreenEncodedSize(t *testing.T) {
	s := ChatScreen{Token: strings.Repeat("0", ChatTokenHexChars), Lines: [][]ChatSpan{{{Text: "x"}}}}
	encoded, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	s.Lines[0][0].Text = strings.Repeat("x", MaxChatScreenBytes-len(encoded)+1)
	encoded, err = json.Marshal(s)
	if err != nil || len(encoded) != MaxChatScreenBytes || s.Validate() != nil {
		t.Fatalf("exact size rejected: %d (%v)", len(encoded), err)
	}
	s.Lines[0][0].Text += "x"
	if s.Validate() == nil {
		t.Fatal("oversized screen accepted")
	}
	// The bound applies after JSON escaping, not only to source text bytes.
	s.Lines[0][0].Text = strings.Repeat("<", MaxChatScreenBytes/6)
	if s.Validate() == nil {
		t.Fatal("oversized escaped screen accepted")
	}
}
