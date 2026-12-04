package mdtable

import "testing"

func TestCSV(t *testing.T) {
	for _, tt := range []struct {
		name  string
		cells [][]string
		want  string
	}{
		{
			name: "escaping and padding",
			cells: [][]string{
				{"名称", "details"},
				{"a,b", `a"b`, "two\nlines", "carriage\rreturn"},
				{" leading", "trailing ", "with\r\nCRLF", "\u00a0space"},
			},
			want: "名称,details,,\r\n" +
				"\"a,b\",\"a\"\"b\",\"two\nlines\",\"carriage\rreturn\"\r\n" +
				"\" leading\",\"trailing \",\"with\r\nCRLF\",\"\u00a0space\"\r\n",
		},
		{
			name: "formulas",
			cells: [][]string{
				{"=SUM(A1)", "@x", "-x", "+x", "\tx", "\rx"},
				{"-5", "+3.2", "-1e3", "-", "plain text", ""},
				{"-5 ", "+3.2 ", "\t42", "\r-2", "+", "="},
			},
			want: "'=SUM(A1),'@x,'-x,'+x,\"'\tx\",\"'\rx\"\r\n" +
				"-5,+3.2,-1e3,-,plain text,\r\n" +
				"\"-5 \",\"+3.2 \",\"\t42\",\"\r-2\",+,=\r\n",
		},
		{name: "empty"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			want := "\xef\xbb\xbf" + tt.want
			if got := string(CSV(tt.cells)); got != want {
				t.Errorf("CSV = %q, want %q", got, want)
			}
		})
	}
}

func TestHTML(t *testing.T) {
	cells := [][]string{
		{"<script> &"},
		{`<img src="example">'text'`, "one\ntwo"},
		{"last"},
	}
	want := `<table border="1"><thead><tr><th>&lt;script&gt; &amp;</th><th></th></tr></thead><tbody>` +
		`<tr><td>&lt;img src=&#34;example&#34;&gt;&#39;text&#39;</td><td>one<br>two</td></tr>` +
		`<tr><td>last</td><td></td></tr></tbody></table>`
	if got := HTML(cells); got != want {
		t.Errorf("HTML = %q, want %q", got, want)
	}
	if got, want := HTML(nil), `<table border="1"><tbody></tbody></table>`; got != want {
		t.Errorf("empty HTML = %q, want %q", got, want)
	}
}
