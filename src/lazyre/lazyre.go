// Package lazyre holds regular expressions that are compiled when first used.
// The till starts the plugin anew for every event, and compiling every
// package's patterns at each start took a sixth of a calendar view
// (ut-docs#8351).
package lazyre

import (
	"regexp"
	"sync"
)

// RE is a pattern, compiled once, on the first Get.
type RE struct{ get func() *regexp.Regexp }

// New is the pattern src. A bad one panics on the first Get, so the
// package's test compiles every pattern in the source.
func New(src string) *RE {
	return &RE{get: sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(src) })}
}

// Get is the compiled pattern.
func (r *RE) Get() *regexp.Regexp { return r.get() }
