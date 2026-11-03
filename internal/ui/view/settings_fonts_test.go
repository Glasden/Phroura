package view

import (
	"reflect"
	"testing"

	"phroura/internal/ui/theme"
	"phroura/internal/ui/widget"
)

func TestMonoChoicesKeepMonospaceFirst(t *testing.T) {
	s := Settings{
		UIFonts: []widget.FontChoice{
			{Family: theme.SansFamily}, {Family: theme.MonoFamily}, {Family: "Arial"}, {Family: "Consolas"},
		},
		MonoFonts: []widget.FontChoice{{Family: theme.MonoFamily}, {Family: "Consolas"}},
	}
	if !reflect.DeepEqual(s.monoChoices(), s.MonoFonts) {
		t.Fatal("proportional fonts shown while all fonts is off")
	}
	s.AllMonoFonts = true
	got := s.monoChoices()
	want := []widget.FontChoice{{Family: theme.MonoFamily}, {Family: "Consolas"}, {Family: theme.SansFamily}, {Family: "Arial"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("all fonts = %v, want monospace first without duplicates: %v", got, want)
	}
}
