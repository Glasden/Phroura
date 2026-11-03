package helper

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestWaitAndCancelCLI(t *testing.T) {
	for _, tc := range []struct {
		args   []string
		result any
		err    error
		method string
		params string
		code   int
		out    string
	}{
		{[]string{"wait"}, proto.PendingResult{Pending: true, RequestID: "rq_7"}, nil, proto.MethodRequestWait, `{"timeout":60}`, 5, "pending rq_7 — run: phroura wait rq_7\n"},
		{[]string{"wait", "rq_7", "--timeout", "0"}, proto.PreviewOpenResult{PreviewID: "pv_4", LocalURL: "http://example.com/", Warnings: []string{}}, nil, proto.MethodRequestWait, `{"requestId":"rq_7","timeout":0}`, 0, "opened http://example.com/ in phroura (pv_4)\n"},
		{[]string{"wait", "rq_7", "--json"}, map[string]any{"files": 2}, nil, proto.MethodRequestWait, `{"requestId":"rq_7","timeout":60}`, 0, "{\"files\":2}\n"},
		{[]string{"wait", "rq_7"}, map[string]any{"files": 2}, nil, proto.MethodRequestWait, `{"requestId":"rq_7","timeout":60}`, 0, "opened changes in phroura (2 files)\n"},
		{[]string{"cancel"}, struct{}{}, nil, proto.MethodRequestCancel, `{}`, 0, "cancel requested\n"},
		{[]string{"cancel", "rq_7", "--json"}, struct{}{}, nil, proto.MethodRequestCancel, `{"requestId":"rq_7"}`, 0, "{}\n"},
		{[]string{"wait", "rq_7"}, nil, proto.Errorf(proto.CodeDenied, "request denied"), proto.MethodRequestWait, `{"requestId":"rq_7","timeout":60}`, 4, ""},
		{[]string{"wait", "rq_7"}, nil, proto.Errorf(proto.CodeExpired, "request expired"), proto.MethodRequestWait, `{"requestId":"rq_7","timeout":60}`, 5, ""},
		{[]string{"cancel", "missing"}, nil, proto.Errorf(proto.CodeNotFound, "request not found"), proto.MethodRequestCancel, `{"requestId":"missing"}`, 6, ""},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			f := newFakeTerminal(t, fakeOpts{handle: func(context.Context, *proto.Request, *proto.Conn) (any, error) { return tc.result, tc.err }})
			code, out, stderr := f.run(t, tc.args...)
			if code != tc.code || out != tc.out || (tc.err == nil && stderr != "") {
				t.Fatalf("got %d %q %q", code, out, stderr)
			}
			got := f.lastCall(t)
			var params, want any
			json.Unmarshal(got.params, &params)
			json.Unmarshal([]byte(tc.params), &want)
			b, _ := json.Marshal(params)
			w, _ := json.Marshal(want)
			if got.method != tc.method || string(b) != string(w) {
				t.Fatalf("wire %s %s", got.method, b)
			}
		})
	}
	for _, args := range [][]string{{"wait", "--timeout", "601"}, {"wait", "--timeout", "-1"}, {"wait", "a", "b"}, {"cancel", "a", "b"}, {"cancel", "--timeout", "1"}} {
		code, _, _ := runCLI(t, testEnv(nil), args...)
		if code != proto.ExitUsage {
			t.Fatalf("args %v code %d", args, code)
		}
	}
}
