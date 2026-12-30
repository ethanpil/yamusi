package config

import (
	"os"
	"strings"
	"testing"
)

// The README lists every option.
func TestReadmeHasAllOptions(t *testing.T) {
	readme, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range options {
		row := "`" + o.Env + "` |"
		if o.Flag != "" {
			row = "| `-" + o.Flag + "` | " + row
		}
		if !strings.Contains(string(readme), row) {
			t.Errorf("the README has no row %q", row)
		}
	}
}
