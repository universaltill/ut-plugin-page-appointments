//go:build !wasip1

package lazyre_test

import (
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/universaltill/ut-plugin-page-appointments/src/lazyre"
)

// The till starts the plugin anew for every ask, so a pattern compiled at
// package level is compiled each time, needed or not (ut-docs#8351). Each
// pattern must also compile, which a lazy one only shows when it is used.
func TestPatternsAreLazyAndCompile(t *testing.T) {
	eager := regexp.MustCompile(`(?m)^(var\s+|\t)\w+\s*=\s*regexp\.MustCompile`)
	lazy := regexp.MustCompile("lazyre\\.New\\(`([^`]*)`\\)")
	n := 0
	for _, dir := range []string{"..", "../../locales"} {
		err := fs.WalkDir(os.DirFS(dir), ".", func(p string, _ fs.DirEntry, err error) error {
			if err != nil || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return err
			}
			b, err := fs.ReadFile(os.DirFS(dir), p)
			for _, m := range eager.FindAllString(string(b), -1) {
				t.Errorf("%s/%s: %q is compiled at every start", dir, p, strings.TrimSpace(m))
			}
			for _, m := range lazy.FindAllStringSubmatch(string(b), -1) {
				n++
				if _, err := regexp.Compile(m[1]); err != nil {
					t.Errorf("%s/%s: %v", dir, p, err)
				}
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if n < 18 {
		t.Errorf("found %d lazy patterns, want at least 18", n)
	}
	re := lazyre.New(`^a+$`)
	first := re.Get()
	if !first.MatchString("aa") || first.MatchString("b") || re.Get() != first {
		t.Error("a lazy pattern does not match as its regexp, or is compiled twice")
	}
}
