package caldav

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFoldLine_keepsCharactersWhole(t *testing.T) {
	line := "DESCRIPTION:" + strings.Repeat("aé日😀", 60)
	folded := foldLine(line)
	for _, l := range strings.Split(folded, "\r\n") {
		if len(l) > 75 || !utf8.ValidString(l) {
			t.Errorf("bad folded line (%d octets): %q", len(l), l)
		}
	}
	if got := strings.ReplaceAll(folded, "\r\n ", ""); got != line {
		t.Errorf("unfolding does not restore the line")
	}
}
