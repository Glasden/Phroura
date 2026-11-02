package proto

import (
	"encoding/json"
	"strings"
	"testing"
)

// These wire vectors are copied from protocol appendix A.
func TestRequestVectors(t *testing.T) {
	for _, line := range []string{
		`{"jsonrpc":"2.0","id":1,"method":"preview.open","params":{"url":"http://example.com/","wait":0}}`,
		`{"jsonrpc":"2.0","method":"request.pending","params":{"requestId":"rq_8","kind":"confirm","method":"preview.open"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"request.wait","params":{"requestId":"rq_8","timeout":60}}`,
		`{"jsonrpc":"2.0","id":2,"result":{"previewId":"pv_4","localUrl":"http://example.com/","tunnel":null,"warnings":[]}}`,
		`{"jsonrpc":"2.0","id":3,"method":"request.cancel","params":{"requestId":"rq_8"}}`,
		`{"jsonrpc":"2.0","id":3,"result":{}}`,
	} {
		m, err := NewReader(strings.NewReader(line)).Read()
		if err != nil {
			t.Fatal(err)
		}
		switch m.Method {
		case MethodRequestWait:
			var p RequestWaitParams
			if json.Unmarshal(m.Params, &p) != nil || p.RequestID != "rq_8" || p.Seconds() != 60 || p.Validate() != nil {
				t.Fatal("wait vector")
			}
		case MethodRequestCancel:
			var p RequestCancelParams
			if json.Unmarshal(m.Params, &p) != nil || p.RequestID != "rq_8" {
				t.Fatal("cancel vector")
			}
		case NotifyRequestPending:
			var p RequestPendingParams
			if json.Unmarshal(m.Params, &p) != nil || p.Kind != RequestConfirm || p.Method != MethodPreviewOpen {
				t.Fatal("pending vector")
			}
		}
	}
	for _, raw := range []string{`{}`, `{"timeout":0}`, `{"timeout":600}`} {
		var p RequestWaitParams
		if json.Unmarshal([]byte(raw), &p) != nil || p.Validate() != nil {
			t.Fatalf("valid %s", raw)
		}
	}
	for _, n := range []int{-1, 601} {
		if (RequestWaitParams{Timeout: &n}).Validate() == nil {
			t.Fatalf("timeout %d", n)
		}
	}
}
