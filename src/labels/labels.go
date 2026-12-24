// Package labels holds the vertical label packs (ut-docs#8354): the data
// model, the engine and the store use neutral nouns (person, service,
// practitioner, place) and neutral states; the words a shop sees come from
// the pack it picked (salon, barber, clinic, generic). A pack is a set of
// locale keys in locales/en.json, never data: switching packs changes words
// only. Pure: no host calls, no I/O.
package labels

// Noun is a neutral contract noun.
type Noun string

// The neutral nouns a screen may name.
const (
	Person       Noun = "person"       // the one being served (client, customer, patient)
	Service      Noun = "service"      // what is booked (service, treatment)
	Practitioner Noun = "practitioner" // a bookable person (stylist, barber, practitioner)
	Place        Noun = "place"        // a bookable place (chair, room)
	AnyResource  Noun = "any_resource" // the "first free ..." choice
	Walkin       Noun = "walkin"       // a person who came without a booking
)

// Nouns lists every noun a pack must name.
func Nouns() []Noun { return []Noun{Person, Service, Practitioner, Place, AnyResource, Walkin} }

// Status is a neutral arrival state (appointment-v1 states plus the
// handed_to_till state card 8354 adds; the engine owns the states, a pack only
// names them).
type Status string

// The arrival flow a pack names.
const (
	Booked       Status = "booked"
	Confirmed    Status = "confirmed"
	CheckedIn    Status = "checked_in"
	InService    Status = "in_service"
	HandedToTill Status = "handed_to_till"
	Completed    Status = "completed"
)

// Statuses lists the states every pack names, in flow order.
func Statuses() []Status {
	return []Status{Booked, Confirmed, CheckedIn, InService, HandedToTill, Completed}
}

// Pack is one vertical's wording.
type Pack struct {
	ID string
	// QueueByDefault is whether the walk-in queue module is on by default for
	// this vertical (on for barbers and salons, off for clinics).
	QueueByDefault bool
	// SpecialCategory is whether this vertical's clients' details may reveal
	// health data (clinics): online booking then gives no client link and the
	// cloud imports no client list (ut-docs#8351, #8286).
	SpecialCategory bool
}

// Default is the pack of a shop that has not picked one. The host does not
// tell a plugin the shop type (shop.context.v2 has no such field), so the
// neutral pack is the safe default for every vertical.
const Default = "generic"

var packs = []Pack{
	{ID: "generic", QueueByDefault: true},
	{ID: "salon", QueueByDefault: true},
	{ID: "barber", QueueByDefault: true},
	{ID: "clinic", QueueByDefault: false, SpecialCategory: true},
}

// IDs lists the packs in display order, the default first.
func IDs() []string {
	out := make([]string, len(packs))
	for i, p := range packs {
		out[i] = p.ID
	}
	return out
}

// Valid reports whether id names a pack.
func Valid(id string) bool {
	for _, p := range packs {
		if p.ID == id {
			return true
		}
	}
	return false
}

// Get returns the pack id names, or the default pack.
func Get(id string) Pack {
	for _, p := range packs {
		if p.ID == id {
			return p
		}
	}
	return packs[0]
}

// NameKey is the locale key of the pack's own name (the settings picker).
func (p Pack) NameKey() string { return "appointments.label." + p.ID + ".name" }

// Key is the locale key of a noun in this pack.
func (p Pack) Key(n Noun) string { return "appointments.label." + p.ID + "." + string(n) }

// StatusKey is the locale key of a status in this pack.
func (p Pack) StatusKey(s Status) string {
	return "appointments.label." + p.ID + ".status." + string(s)
}

// ResourceNoun is the noun for a stored resource kind: a place kind (chair,
// room, equipment) or a practitioner (staff and anything unknown).
func ResourceNoun(kind string) Noun {
	switch kind {
	case "chair", "room", "equipment":
		return Place
	}
	return Practitioner
}
