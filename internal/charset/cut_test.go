package charset

import "testing"

func TestCut(t *testing.T) {
	for _, c := range []struct {
		text  string
		limit int
		want  string
	}{
		{"ab", 2, "ab"},
		{"\u05e9\u05dc\u05d5\u05dd", 4, "\u05e9\u05dc\u05d5\u05dd"},
		{"\u05e9\u05dc\u05d5\u05dd", 3, "\u05e9\u05dc\u05d5"},
		{"a\u05e9\u05b8\u05c1", 2, "a"},
		{"a\U0001f469\u200d\U0001f680", 3, "a"},
		{"a\U0001f469\u200d\U0001f680", 2, "a"},
		{"\u0301\u0301\u0301", 2, "\u0301\u0301"},
	} {
		if got := Cut(c.text, c.limit); got != c.want {
			t.Errorf("Cut(%q, %d) = %q, want %q", c.text, c.limit, got, c.want)
		}
	}
}
