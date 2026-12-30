package model

import "testing"

func TestIsolated(t *testing.T) {
	for name, want := range map[string]string{
		"Kitchen": "Kitchen", "Caff\u00e8 \u6771\u4eac": "Caff\u00e8 \u6771\u4eac", "": "",
		"\u05e1\u05dc\u05d5\u05df 2":  "\u2068\u05e1\u05dc\u05d5\u05df 2\u2069", // סלון 2
		"TV \u063a\u0631\u0641\u0629": "\u2068TV \u063a\u0631\u0641\u0629\u2069",
	} {
		if got := Isolated(name); got != want {
			t.Errorf("Isolated(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestSentence(t *testing.T) {
	for text, want := range map[string]string{
		"": "", "try again": "Try again.", "\u00e9lan is off": "\u00c9lan is off.", "\u05e1\u05dc\u05d5\u05df is off": "\u05e1\u05dc\u05d5\u05df is off.",
		"\u2068\u05e1\u05dc\u05d5\u05df\u2069 is off": "\u2068\u05e1\u05dc\u05d5\u05df\u2069 is off.", "\u10d0\u10d1 is off": "\u10d0\u10d1 is off.",
	} {
		if got := Sentence(text); got != want {
			t.Errorf("Sentence(%q) = %q, want %q", text, got, want)
		}
	}
}
