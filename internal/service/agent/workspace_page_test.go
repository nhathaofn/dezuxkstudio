package agent

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestReadWorkspacePage(t *testing.T) {
	for _, tc := range []struct {
		in                      string
		start, end, lines, last int
		want                    string
	}{
		{"a\r\nTiếng Việt\r\n", 2, 3, 3, 3, "Tiếng Việt\n"},
		{"\n\nx\ry", 1, 0, 3, 3, "\n\nx\ry"},
		{"", 1, 0, 1, 1, ""},
		{"1\n2\n3", 2, 2, 3, 2, "2"},
		{"one", 4, 0, 1, 3, ""},
	} {
		got, err := readWorkspacePage(strings.NewReader(tc.in), tc.start, tc.end)
		if err != nil || got.content != tc.want || got.lines != tc.lines || got.last != tc.last || got.size != len(tc.in) {
			t.Fatalf("%q: %+v %v", tc.in, got, err)
		}
	}
	for _, s := range []string{"first\n\x00", "first\n\xff"} {
		if _, err := readWorkspacePage(strings.NewReader(s), 1, 1); err == nil {
			t.Fatal("invalid data after requested page accepted")
		}
	}
	got, err := readWorkspacePage(strings.NewReader(strings.Repeat("ệ", 100000)+"\nend"), 1, 0)
	if err != nil || got.last != 1 || got.lines != 2 || len(got.content) != maxWorkspaceReadBytes/3*3 || !utf8.ValidString(got.content) {
		t.Fatalf("bad long line: %d bytes, %v", len(got.content), err)
	}
}
func BenchmarkWorkspacePage(b *testing.B) {
	input := strings.Repeat("one two three\r\n", 500000)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := readWorkspacePage(strings.NewReader(input), 250000, 250010); err != nil {
			b.Fatal(err)
		}
	}
}
