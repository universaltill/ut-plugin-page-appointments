// Package locales embeds the plugin's own locale bundles. The till reads
// locales/<locale>.json from the plugin bundle for view-document keys; the
// plugin also needs them in-process for table cells, which carry plain text,
// not keys.
package locales

import (
	"embed"
	"encoding/json"
	"strings"

	"github.com/universaltill/ut-plugin-page-appointments/src/flat"
	"github.com/universaltill/ut-plugin-page-appointments/src/lazyre"
)

// EN is locales/en.json, the English source. Other locales come from Weblate
// (ADR-0160); code PRs add English only.
//
//go:embed en.json
var EN []byte

// files holds every locales/*.json, so Weblate bundles dropped into this
// directory are shipped in the module without a code change.
//
//go:embed *.json
var files embed.FS

// bundle is one locale's texts. An ask needs a few of them, and reading them
// all took a fifth of a day view (ut-docs#8351): lines finds each text's
// place, and it is decoded when it is looked up.
type bundle struct {
	quoted map[string]string // a text as it stands in the file, with quotes
	all    map[string]string // every text, once it is needed
	raw    []byte
}

var bundles = map[string]*bundle{}

// open returns the locale's bundle, nil when none is shipped.
func open(locale string) *bundle {
	if b, ok := bundles[locale]; ok {
		return b
	}
	var b *bundle
	if raw, err := files.ReadFile(locale + ".json"); err == nil {
		b = &bundle{raw: raw}
		b.quoted, _ = lines(string(raw))
	}
	bundles[locale] = b
	return b
}

func (b *bundle) text(key string) (string, bool) {
	if b == nil {
		return "", false
	}
	if b.quoted != nil {
		q, ok := b.quoted[key]
		if !ok {
			return "", false
		}
		if t, ok := flat.Text(q); ok {
			return t, true
		}
	}
	t, ok := b.texts()[key]
	return t, ok
}

func (b *bundle) texts() map[string]string {
	if b.all == nil {
		if err := json.Unmarshal(b.raw, &b.all); err != nil {
			panic("locales: " + err.Error())
		}
	}
	return b.all
}

// lines reads a bundle that has one text on a line, as ours and Weblate's do,
// without looking into the texts. false is any other layout, which
// encoding/json reads. A test holds every shipped bundle to one text a line.
func lines(s string) (map[string]string, bool) {
	s, ok := strings.CutPrefix(s, "{\n")
	if !ok {
		return nil, false
	}
	out := make(map[string]string, len(s)/64)
	for {
		l, rest, ok := strings.Cut(s, "\n")
		if l == "}" {
			return out, strings.TrimSpace(rest) == ""
		}
		if !ok {
			return nil, false
		}
		s = rest
		for l != "" && l[0] == ' ' {
			l = l[1:]
		}
		if l == "" || l[0] != '"' {
			return nil, false
		}
		n := strings.IndexByte(l[1:], '"') + 1
		if n < 1 || !strings.HasPrefix(l[n:], `": "`) || strings.IndexByte(l[:n], '\\') >= 0 {
			return nil, false
		}
		out[l[1:n]] = strings.TrimSuffix(l[n+3:], ",")
	}
}

// Bundles returns every embedded bundle by locale code (do not modify the
// inner maps).
func Bundles() map[string]map[string]string {
	es, err := files.ReadDir(".")
	if err != nil {
		panic("locales: " + err.Error())
	}
	out := make(map[string]map[string]string, len(es))
	for _, e := range es {
		l := strings.TrimSuffix(e.Name(), ".json")
		out[l] = open(l).texts()
	}
	return out
}

// Lookup resolves key in the locale ("de", "de-DE" and "de_DE" all mean de),
// falls back to English, and returns the key itself when neither has it.
func Lookup(locale, key string) string {
	if i := strings.IndexAny(locale, "-_"); i > 0 {
		locale = locale[:i]
	}
	if v, ok := open(strings.ToLower(locale)).text(key); ok && v != "" {
		return v
	}
	if v, ok := open("en").text(key); ok {
		return v
	}
	return key
}

var verbRE = lazyre.New(`%[-+# 0-9.]*[a-zA-Z%]`)

// SameVerbs reports whether two format strings have the same % verbs in the
// same order (an escaped %% is ignored). A lone % or a %!x( marker is not a
// valid verb sequence.
func SameVerbs(english, translated string) bool {
	a, b := verbs(english), verbs(translated)
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return !strings.Contains(translated, "%!") && !strings.HasSuffix(strings.ReplaceAll(translated, "%%", ""), "%")
}

func verbs(s string) []string {
	var out []string
	for _, v := range verbRE.Get().FindAllString(s, -1) {
		if v != "%%" {
			out = append(out, v[len(v)-1:])
		}
	}
	return out
}
