package drive

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTree(t *testing.T) {
	var tree Tree
	if err := json.Unmarshal([]byte(`{"window":7,"focus":"2","nodes":[
		{"id":"1","role":"button","key":5173,"label":"Port","states":["offscreen"],"actions":["scrollIntoView"],"bounds":{"x":2,"y":3,"width":10,"height":20}},
		{"id":"2","parent":"1","role":"textField","key":"term","label":"Name","value":"Ada","description":"Your name","placeholder":"Type here"},
		{"id":"3","role":"text","key":"5173","label":"Port extended"},
		{"id":"4","role":"button","key":true,"label":"Name"}
	]}`), &tree); err != nil {
		t.Fatal(err)
	}
	if tree.Window != 7 || tree.Nodes[1].Parent != "1" || tree.Nodes[1].Description != "Your name" || tree.Nodes[1].Placeholder != "Type here" {
		t.Fatalf("parsed tree: %+v", tree)
	}
	for _, tc := range []struct {
		s  Selector
		id string
	}{
		{ByKey(5173), "1"}, {ByKey("term"), "2"}, {ByKey("5173"), "3"},
		{ByKey(true), "4"}, {ByLabel("Port"), "1"}, {ByLabel("Name").Role("textField"), "2"},
		{ByLabelPrefix("Port").Role("text"), "3"},
	} {
		n, err := tree.One(tc.s)
		if err != nil || n.ID != tc.id {
			t.Errorf("%s: got %+v, %v", tc.s, n, err)
		}
	}
	if got := tree.Find(ByLabelPrefix("Port")); len(got) != 2 {
		t.Fatalf("prefix matches: %v", got)
	}
	for _, s := range []Selector{ByLabel("absent"), ByLabel("Name")} {
		_, err := tree.One(s)
		if err == nil || !strings.Contains(err.Error(), s.String()) || !strings.Contains(err.Error(), `role="textField" key="term" label="Name"`) {
			t.Errorf("candidate diagnostic: %v", err)
		}
	}
	if n, ok := tree.Focused(); !ok || n.ID != "2" {
		t.Errorf("focused: %v, %v", n, ok)
	}
	tree.Focus = ""
	if _, ok := tree.Focused(); ok {
		t.Error("absent focus reported a node")
	}
	if !tree.Nodes[0].Has("offscreen") || !tree.Nodes[0].Can("scrollIntoView") || tree.Nodes[0].Has("disabled") || tree.Nodes[0].Can("focus") {
		t.Error("states/actions mismatch")
	}
	if x, y, ok := tree.Nodes[0].Center(); !ok || x != 7 || y != 13 {
		t.Errorf("center: %v %v %v", x, y, ok)
	}
	for _, n := range []Node{{}, {Bounds: &Rect{}}} {
		if _, _, ok := n.Center(); ok {
			t.Error("missing/empty bounds have a center")
		}
	}
	for i, want := range []string{"5173", "term", "5173", "true"} {
		if got := tree.Nodes[i].KeyText(); got != want {
			t.Errorf("KeyText: %q, want %q", got, want)
		}
	}
	if (Node{}).KeyText() != "" {
		t.Error("absent key has text")
	}
}

func TestEventJSON(t *testing.T) {
	// Shapes follow automation.md's input example and event field table.
	for _, tc := range []struct {
		event Event
		want  string
	}{
		{Click(200, 99), `{"type":"click","x":200,"y":99}`},
		{Text("Grace"), `{"type":"text","text":"Grace"}`},
		{Key("CmdOrCtrl+A"), `{"type":"key","key":"CmdOrCtrl+A"}`},
		{PointerMove(20, 30, "shift", "ctrl"), `{"type":"pointerMove","x":20,"y":30,"mods":["shift","ctrl"]}`},
		{Click(0, 0), `{"type":"click"}`},
		{Event{Type: "wheel", DY: 42, Precise: true}, `{"type":"wheel","dy":42,"precise":true}`},
		{Event{Type: "click", Button: "right", Clicks: 2}, `{"type":"click","button":"right","clicks":2}`},
	} {
		b, err := json.Marshal(tc.event)
		if err != nil || string(b) != tc.want {
			t.Errorf("event JSON: %s, %v; want %s", b, err, tc.want)
		}
	}
}

func TestKeyEncoding(t *testing.T) {
	tree := Tree{Nodes: []Node{
		{ID: "1", Key: json.RawMessage(`"<a&b>"`)},
		{ID: "2", Key: json.RawMessage(`"\u0074erm"`)},
		{ID: "3", Key: json.RawMessage(`18446744073709551615`)},
		{ID: "4"},
	}}
	for _, tc := range []struct {
		key any
		id  string
	}{{"<a&b>", "1"}, {"term", "2"}, {uint64(18446744073709551615), "3"}} {
		if n, err := tree.One(ByKey(tc.key)); err != nil || n.ID != tc.id {
			t.Errorf("key %v: %+v, %v", tc.key, n, err)
		}
	}
	if got := tree.Find(ByKey(nil)); len(got) != 0 {
		t.Fatalf("missing key matched null: %v", got)
	}
	if _, err := tree.One(ByKey(make(chan int))); err == nil || !strings.Contains(err.Error(), "invalid key") {
		t.Fatalf("invalid key diagnostic: %v", err)
	}
}
