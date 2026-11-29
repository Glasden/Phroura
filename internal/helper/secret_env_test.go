package helper

import (
	"reflect"
	"strings"
	"testing"

	"phroura/internal/proto"
)

func TestSecretEnvMerge(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
		set  []proto.SecretEnvEntry
		keep []string
		want string
		code int
	}{
		{name: "new", set: []proto.SecretEnvEntry{{Name: "Z", Value: "one"}, {Name: "A", Value: "two"}}, want: "Z=one\nA=two\n"},
		{name: "prefix and duplicates", data: "  \texport\t  KEY \t= old \r\nKEY=again\nKEY=x\r", set: []proto.SecretEnvEntry{{Name: "KEY", Value: ` a # "b" 'c' `}}, want: "  \texport\t  KEY= a # \"b\" 'c' \r\nKEY= a # \"b\" 'c' \nKEY= a # \"b\" 'c' \r"},
		{name: "append and preserve", data: "\r\n \t# KEY=x\r\nKEYX=\nexportKEY=external\nOTHER=\xff\x00", set: []proto.SecretEnvEntry{{Name: "KEY", Value: "fresh"}}, want: "\r\n \t# KEY=x\r\nKEYX=\nexportKEY=external\nOTHER=\xff\x00\nKEY=fresh\n"},
		{name: "keep only", data: "KEY=value\r\nKEY=", keep: []string{"KEY"}, want: "KEY=value\r\nKEY="},
		{name: "keep empty", data: "KEY=''\r\nKEY= \t", set: []proto.SecretEnvEntry{{Name: "OTHER", Value: "new"}}, keep: []string{"KEY"}, code: proto.CodeNotFound},
		{name: "oversized duplicates", data: strings.Repeat("KEY=old\n", 5), set: []proto.SecretEnvEntry{{Name: "KEY", Value: strings.Repeat("x", proto.MaxSecretValueLen)}}, code: proto.CodeTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := mergeSecretEnv([]byte(tc.data), tc.set, tc.keep)
			if tc.code != 0 {
				requireCode(t, err, tc.code)
				return
			}
			if err != nil || string(got) != tc.want {
				t.Fatalf("merge = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestSecretEnvPresent(t *testing.T) {
	data := []byte("EMPTY=\nDOUBLE= \"\"\t\r\nSINGLE=''\nSPACES=  \n# COMMENT=x\nKEYX=x\nDUP=nonempty\nDUP=\n \texport\tfirst \t= x\r\n")
	names := []string{"first", "EMPTY", "DUP", "DOUBLE", "SINGLE", "SPACES", "COMMENT", "KEY"}
	if got := presentSecretEnvNames(data, names); !reflect.DeepEqual(got, []string{"first", "DUP"}) {
		t.Fatalf("present = %v", got)
	}
	if got := presentSecretEnvNames(nil, names); got == nil || len(got) != 0 {
		t.Fatalf("empty present = %#v", got)
	}
}
