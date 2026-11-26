package view

import (
	"strings"

	"phroura/internal/proto"
	"phroura/internal/textsafe"
)

// ChatScreenClean makes a prompt's screen as the server read it (protocol §6.14) safe
// to show (§3.2 rule 7): its rows, question, options and the field's text all come from
// the agent and its screen. A row keeps its spaces, as they lay it out; a span left
// with no text goes. The token and the keys stay as they came: the server checks them
// as they go back. It returns nil for nil.
func ChatScreenClean(s *proto.ChatScreen) *proto.ChatScreen {
	if s == nil {
		return nil
	}
	out := &proto.ChatScreen{Token: s.Token, Cut: s.Cut, Lines: make([][]proto.ChatSpan, len(s.Lines))}
	for i, line := range s.Lines {
		var spans []proto.ChatSpan
		for _, span := range line {
			span.Text = chatSpanText(span.Text)
			if span.Text != "" {
				spans = append(spans, span)
			}
		}
		out.Lines[i] = spans
	}
	if f := s.Form; f != nil {
		form := &proto.ChatForm{
			Question: textsafe.Line(f.Question, proto.MaxChatFormTextChars),
			Multi:    f.Multi,
			Next:     append([]string(nil), f.Next...),
			Cancel:   append([]string(nil), f.Cancel...),
			Options:  make([]proto.ChatFormOption, len(f.Options)),
		}
		for i, o := range f.Options {
			o.Label = textsafe.Line(o.Label, proto.MaxChatFormTextChars)
			o.Detail = chatFormText(o.Detail)
			o.Keys = append([]string(nil), o.Keys...)
			if o.Checked != nil {
				checked := *o.Checked
				o.Checked = &checked
			}
			form.Options[i] = o
		}
		if in := f.Input; in != nil {
			input := *in
			input.Text = chatFormText(input.Text)
			if in.Checked != nil {
				checked := *in.Checked
				input.Checked = &checked
			}
			form.Input = &input
		}
		out.Form = form
	}
	return out
}

// chatSpanText is a span's text made safe, on one row: what breaks the row is a space.
func chatSpanText(s string) string {
	s = textsafe.Reading(s)
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return ' '
		}
		return r
	}, s)
}

// chatFormText is a form's text of several lines made safe: an option's detail, what
// the field holds.
func chatFormText(s string) string {
	return textsafe.Truncate(strings.TrimRight(textsafe.Reading(s), " \n"), proto.MaxChatFormTextChars)
}
