package store

import (
	"sync"
	"time"
)

// Zone is time.LoadLocation, remembering the zone it found: an ask needs the
// shop's more than once, and finding it reads through the whole zone list.
func Zone(name string) (*time.Location, error) {
	if l, ok := zones.Load(name); ok {
		return l.(*time.Location), nil
	}
	l, err := time.LoadLocation(name)
	if err == nil {
		zones.Store(name, l)
	}
	return l, err
}

var zones sync.Map
