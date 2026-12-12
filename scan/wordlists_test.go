package scan

import (
	"strings"
	"testing"
)

func TestNormalizeWordlist(t *testing.T) {
	raw := []byte("\xef\xbb\xbf  admin  \r\n# comment\r\n\r\napi\nadmin\napi/v1\n")
	got := string(NormalizeWordlist(raw))
	want := "admin\napi\napi/v1\n"
	if got != want {
		t.Fatalf("NormalizeWordlist = %q, want %q", got, want)
	}
}

func TestNormalizeWordlistDropsCommentsOnly(t *testing.T) {
	if got := NormalizeWordlist([]byte("# one\n\n # two\n")); len(got) != 0 {
		t.Fatalf("comment-only wordlist = %q", got)
	}
	if got := string(NormalizeWordlist([]byte("a\nb\n"))); !strings.HasSuffix(got, "\n") {
		t.Fatalf("normalized wordlist must end with a newline: %q", got)
	}
}
