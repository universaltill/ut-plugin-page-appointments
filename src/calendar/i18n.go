package calendar

import (
	"fmt"

	"github.com/universaltill/ut-plugin-page-appointments/locales"
)

// tr resolves a key for table cells and composed literals, where the view
// format carries plain text, not keys. It goes through locales.Lookup, so the
// bundles embedded from Weblate (ADR-0160) apply as soon as they exist and
// everything else falls back to English.
type tr struct{ locale string }

func (t tr) s(key string, args ...any) string {
	v := locales.Lookup(t.locale, key)
	if len(args) == 0 {
		return v
	}
	// A translator's bad verb must not print %!s(MISSING): use the English
	// text when the verbs differ from English.
	if en := locales.Lookup("en", key); en != v && !locales.SameVerbs(en, v) {
		v = en
	}
	return fmt.Sprintf(v, args...)
}

// lit is a composed literal in the operator's language.
func (t tr) lit(key string, args ...any) Component { return Lit(t.s(key, args...)) }

// n is a counted text with a plural form (tester round 3: "1 walk-in(s)"):
// prefix+"one" for exactly one, prefix+"other" otherwise (prefix ends in
// ".", so the key test sees the family). The count is the first
// argument. Languages with more forms get them from Weblate as more keys
// later; until then .other covers them.
func (t tr) n(prefix string, count int, args ...any) string {
	form := "other"
	if count == 1 {
		form = "one"
	}
	return t.s(prefix+form, append([]any{count}, args...)...)
}
