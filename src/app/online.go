package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/universaltill/universal-till/sdk/plugin"

	"github.com/universaltill/ut-plugin-page-appointments/src/adapter"
	"github.com/universaltill/ut-plugin-page-appointments/src/engine"
	"github.com/universaltill/ut-plugin-page-appointments/src/feed"
	"github.com/universaltill/ut-plugin-page-appointments/src/labels"
	"github.com/universaltill/ut-plugin-page-appointments/src/lazyre"
	"github.com/universaltill/ut-plugin-page-appointments/src/online"
	"github.com/universaltill/ut-plugin-page-appointments/src/store"
)

// Online booking on the main till (ut-docs#8637, ADR-0267, ADR-0270; shared
// contract of 2026-12-23). Up: feed P, the availability snapshot, handed to
// core with cloud_snapshot_put; core uploads it, the plugin has no network.
// Down: two events core dispatches from a cloud directive, a booking made on
// the public page and the page's link.

// Version is the plugin version, sent as the feed's engine_version (a test
// pins it to manifest.json).
const Version = "0.7.0"

// Events the cloud sends through core's plugin event directive (manifest
// hooks; a test pins both names).
const (
	BookingCreatedEvent = PluginID + ".booking.created"
	OnlinePageEvent     = PluginID + ".online.page"
	// AvailabilityWantedEvent: the cloud deleted its copy of the feed while
	// its own switch or the plan was off, and wants it again (ut-docs#8705).
	AvailabilityWantedEvent = PluginID + ".availability.wanted"
	// The client's own changes through the link of a booking (ut-docs#8351):
	// a cancel the cloud already made, and a move this till decides.
	BookingCancelledEvent = PluginID + ".booking.cancelled"
	BookingMoveEvent      = PluginID + ".booking.move"
	// MoveUndoneEvent: the cloud could not keep a move this till made and
	// asks it to put the visit back (review 2026-12-24, round 2).
	MoveUndoneEvent = PluginID + ".booking.move_undone"
)

// Plugin settings a manager sets on the till's plugin settings form (the
// manifest declares both). Core's upload gate reads the first one itself
// (cloud_records requires_setting): while it is off nothing leaves the till.
const (
	SettingOnlineEnabled = "online_booking_enabled"
	SettingOnlineMode    = "online_booking_mode"
)

// Notes kept beside the plugin's settings.
const (
	noteFeedHash  = "feed_hash"
	noteFeedPutAt = "feed_put_at"
	// noteFeedReleased: "1" when the last queued feed carried a released
	// list; noteReleasedHold: until when (Unix seconds) the list is held
	// back after the cloud refused it.
	noteFeedReleased = "feed_put_released"
	noteReleasedHold = "feed_released_hold"
	notePageKey      = "online_public_key"
	notePageURL      = "online_url"
	// noteCloudAccepts: the optional feed fields the cloud said it decodes
	// (online.page "accepts"), comma-separated (review 2026-12-24).
	noteCloudAccepts = "cloud_accepts"
)

// optionalFields are the feed fields sent only to a cloud that takes them.
var optionalFields = []string{"self_cutoff_min", "special_category"}

// feedFreshness: an unchanged feed is put again after this long, so the
// cloud knows the till is alive (it stops offering times after 72 hours).
const feedFreshness = 6 * time.Hour

// refusedRetry: an unchanged feed whose last upload the cloud refused is put
// again after this long (at most one refused upload an hour).
const refusedRetry = time.Hour

// releasedPast: a cancelled or no-show online visit is listed in the feed
// until its start is this far in the past. Long enough for a till that was
// offline over a weekend's closing to tell the cloud; short enough that the
// list never grows with the shop's history.
const releasedPast = 48 * time.Hour

// A cloud that does not know the released list refuses the whole snapshot
// with refusalUnknownField (its decode is strict), and core never resends a
// refused revision. The list is then held back for releasedBackoff, so the
// availability keeps arriving; after it one snapshot tries the list again.
const (
	refusalUnknownField = "invalid_request"
	releasedBackoff     = 6 * time.Hour
)

// releasedHeldBack reports whether this feed must leave its released list
// out: a hold is running, or the last queued feed carried a list and the
// cloud refused it as an unknown field (the hold then starts now). The
// upload state is read only when the last queued feed carried a list, so a
// feed with nothing released, or one whose last put was plain, costs no
// host call.
func releasedHeldBack(ctx context.Context, repo *store.Repository, d Deps, now time.Time) (bool, error) {
	v, err := repo.Note(ctx, noteReleasedHold)
	if err != nil {
		return false, err
	}
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		// a hold further ahead than one backoff is a clock that stepped back
		if until := time.Unix(n, 0); now.Before(until) && !until.After(now.Add(releasedBackoff)) {
			return true, nil
		}
	}
	cr, ok := d.Cloud.(CloudRefusals)
	if !ok {
		return false, nil
	}
	if carried, err := repo.Note(ctx, noteFeedReleased); err != nil || carried != "1" {
		return false, err
	}
	if cr.LastRefusal(feed.Name) != refusalUnknownField {
		return false, nil
	}
	return true, repo.SaveNote(ctx, noteReleasedHold, strconv.FormatInt(now.Add(releasedBackoff).Unix(), 10))
}

// Cloud is the plugin cloud records channel (cloud_snapshot_put; permission
// cloud:records, manifest cloud_records). A nil Cloud turns the feed off.
type Cloud interface {
	SnapshotPut(name string, v any) (plugin.CloudPut, error)
}

// HostCloud is Cloud over the Go guest SDK.
type HostCloud struct{}

func (HostCloud) SnapshotPut(name string, v any) (plugin.CloudPut, error) {
	return plugin.CloudSnapshotPut(name, v)
}

// CloudRefusals is the part of the channel that tells the upload state
// (cloud_records_status): the code the cloud last refused the named
// snapshot with, "" when it was not refused or the state cannot be read.
type CloudRefusals interface {
	LastRefusal(name string) string
}

// LastRefusal reads the snapshot's last refusal code from the host.
func (HostCloud) LastRefusal(name string) string {
	rows, err := plugin.CloudRecordsStatus()
	if err != nil {
		return ""
	}
	for _, s := range rows {
		if s.Name == name {
			return s.LastRefusal
		}
	}
	return ""
}

// CloudHeld is the part of the channel that tells whether core still holds
// the named snapshot (cloud_records_status has a row for it). known is
// false when the state cannot be read. No row while the setting is on means
// the snapshot was withdrawn behind the plugin's back (the permission was
// revoked and granted again, the plugin was disabled and enabled): core
// dropped it and the cloud deleted its copy (ADR-0270 section 5).
type CloudHeld interface {
	Held(name string) (held, known bool)
}

// Held reads from the host whether core holds the snapshot.
func (HostCloud) Held(name string) (held, known bool) {
	rows, err := plugin.CloudRecordsStatus()
	if err != nil {
		return false, false
	}
	for _, s := range rows {
		if s.Name == name {
			return true, true
		}
	}
	return false, true
}

// setting reads one of the plugin's own settings from the host ("" when it
// is unset, unreadable or there is no host).
func (d Deps) setting(key string) string {
	if d.Setting == nil {
		return ""
	}
	v, err := d.Setting(key)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(v)
}

// onlineOn reports whether a manager switched online booking on.
func (d Deps) onlineOn() bool {
	v := strings.Trim(d.setting(SettingOnlineEnabled), `"`)
	return strings.EqualFold(v, "true") || v == "1"
}

// sellable lists the shop's services that are in the till's catalogue and
// active there, with the catalogue's name and price.
func sellable(ctx context.Context, repo *store.Repository, d Deps) ([]online.Service, error) {
	st := &adapter.Store{Ctx: ctx, Repo: repo, Catalogue: d.Catalogue, OriginTill: OriginTill}
	infos, err := st.Services()
	if err != nil {
		return nil, err
	}
	out := make([]online.Service, 0, len(infos))
	for _, s := range infos {
		if s.Active && !s.NotInCatalogue {
			out = append(out, online.Service{Service: s.Service, Name: s.Name, Price: s.Price})
		}
	}
	return out, nil
}

// publishFeed builds feed P and hands it to core when its content changed
// since the last put, or the last put is older than feedFreshness. It does
// nothing while online booking is off, on a replica, or when the shop has
// no one who serves. A put the gate refuses (plan, switch) is not recorded,
// so the next trigger tries again.
func publishFeed(ctx context.Context, repo *store.Repository, d Deps, now time.Time) error {
	if d.Cloud == nil || d.isReplica() {
		return nil
	}
	if !d.onlineOn() {
		// Switched off: the cloud deletes what it stored (ADR-0270 section
		// 5), so what was last put no longer stands for what the cloud has.
		// Forgetting it makes the first trigger after switching on again put
		// the feed at once, not after feedFreshness.
		if last, err := repo.Note(ctx, noteFeedHash); err != nil || last == "" {
			return err
		}
		return repo.SaveNote(ctx, noteFeedHash, "")
	}
	set, err := repo.Settings(ctx)
	if err != nil {
		return err
	}
	zone, err := set.Location()
	if err != nil {
		return err
	}
	recs, err := repo.Resources(ctx)
	if err != nil {
		return err
	}
	svcs, err := sellable(ctx, repo, d)
	if err != nil {
		return err
	}
	takes, err := cloudTakes(ctx, repo)
	if err != nil {
		return err
	}
	in := feed.Input{Now: now, Zone: zone, ZoneName: set.ShopZone, Version: Version, Mode: strings.Trim(d.setting(SettingOnlineMode), `"`),
		StepMin: set.SlotStepMin, LeadMin: set.Online.LeadMin, HorizonDays: set.Online.HorizonDays, Currency: set.Currency}
	// An older cloud decodes strictly and refuses the whole upload with a
	// field it does not know: such a field goes only to a cloud that said it
	// takes it (review 2026-12-24, B-M2).
	if takes("self_cutoff_min") {
		in.SelfCutoffMin = set.SelfCutoffMin
	}
	if takes("special_category") {
		in.SpecialCategory = labels.Get(set.LabelPack).SpecialCategory
	}
	for _, r := range recs {
		in.Resources = append(in.Resources, feed.Resource{Resource: r.Resource, Label: r.DisplayName})
	}
	for _, s := range svcs {
		in.Services = append(in.Services, feed.Service{Service: s.Service, Name: s.Name, PriceMinor: s.Price.Minor()})
	}
	horizon := in.HorizonDays // what the feed may describe at most
	if horizon <= 0 {
		horizon = feed.DefaultHorizon
	}
	horizon = min(horizon, feed.MaxHorizon)
	from, to := now.Add(-48*time.Hour), now.Add(time.Duration(horizon+3)*24*time.Hour)
	// read in windows: two months of a busy shop in one result would pass
	// the host's result cap
	if in.Existing, err = repo.Occupied(ctx, from, to); err != nil {
		return err
	}
	if in.Blocks, err = repo.Blocks(ctx, from, to); err != nil {
		return err
	}
	// Cancel from the till (ut-docs#8692): the cloud's ids of the online
	// bookings whose visit stopped holding its time. The list is part of the
	// content hash, so a cancel is put at once and not held back as
	// unchanged.
	if in.Released, in.Moved, err = repo.ReleasedOnline(ctx, now.Add(-releasedPast), now, to, feed.MaxReleased); err != nil {
		return err
	}
	p, err := feed.Build(in)
	if errors.Is(err, feed.ErrNothingToOffer) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(p.Released) > 0 {
		held, err := releasedHeldBack(ctx, repo, d, now)
		if err != nil {
			return err
		}
		if held {
			p.Released, p.ReleasedMoved = nil, nil // a plain feed: availability first, the cancel later
		}
	}
	hash := feed.Hash(p)
	last, err := repo.Note(ctx, noteFeedHash)
	if err != nil {
		return err
	}
	withdrawn := false
	if last == hash {
		// Unchanged, but does core still hold it? A feed withdrawn behind
		// the plugin's back is put again now, not after feedFreshness. One
		// host call per trigger with an unchanged feed; at most one put per
		// trigger whatever the host answers.
		if ch, ok := d.Cloud.(CloudHeld); ok {
			held, known := ch.Held(feed.Name)
			withdrawn = known && !held
		}
	}
	if last == hash && !withdrawn {
		at, _ := repo.Note(ctx, noteFeedPutAt)
		if n, err := strconv.ParseInt(at, 10, 64); err == nil {
			age := now.Sub(time.Unix(n, 0))
			if age >= 0 && age < refusedRetry {
				return nil
			}
			// A feed the cloud refused (its switch or the plan was off) is
			// tried again after refusedRetry: the cloud keeps nothing while
			// the feature is off there, so the page stays closed until a
			// feed is accepted. The upload state is read only then.
			if cr, ok := d.Cloud.(CloudRefusals); age < feedFreshness && (!ok || cr.LastRefusal(feed.Name) == "") {
				return nil
			}
		}
	}
	raw, err := feed.Encode(p)
	if err != nil {
		return err
	}
	res, err := d.Cloud.SnapshotPut(feed.Name, json.RawMessage(raw))
	if err != nil || res != plugin.CloudQueued {
		return err // not queued: nothing recorded, the next trigger tries again
	}
	if err := repo.SaveNote(ctx, noteFeedHash, hash); err != nil {
		return err
	}
	carried := "0"
	if len(p.Released) > 0 {
		carried = "1"
	}
	if err := repo.SaveNote(ctx, noteFeedReleased, carried); err != nil {
		return err
	}
	return repo.SaveNote(ctx, noteFeedPutAt, strconv.FormatInt(now.Unix(), 10))
}

// errNotMain: a booking event reached a till that is not the writer.
var errNotMain = errors.New("appointments: online bookings are applied on the main till only")

// onBooking applies a booking made on the public page, or the client's own
// change of one, and returns the reply core posts back to the cloud.
// Afterwards the replica snapshot and the feed are refreshed (what is busy
// changed); neither can fail the reply.
func onBooking(ctx context.Context, d Deps, repo *store.Repository, ids engine.IDGen, now time.Time, ev plugin.Event) (any, error) {
	if d.isReplica() {
		return nil, errNotMain
	}
	h := online.Handler{Repo: repo, IDs: ids, Clock: fixedClock{now}, OriginTill: OriginTill,
		Services: func() ([]online.Service, error) { return sellable(ctx, repo, d) }}
	apply := h.Created
	switch ev.Type {
	case BookingCancelledEvent:
		apply = h.Cancelled
	case BookingMoveEvent:
		apply = h.Move
	case MoveUndoneEvent:
		apply = h.MoveUndone
	}
	reply, err := apply(ctx, ev.Payload)
	if err != nil {
		return nil, err
	}
	_ = publishSnapshot(ctx, repo, d, now)
	_ = publishFeed(ctx, repo, d, now)
	return reply, nil
}

var pageKeyRe = lazyre.New(`^[0-9a-f]{32}$`)

// pageURL keeps a link only when it is a plain https address: the Settings
// page shows it as text for the owner to copy, and nothing else may get
// there. Anything else is stored as no link.
func pageURL(s string) string {
	if s == "" || len(s) > 200 || strings.ContainsAny(s, " \t\r\n\"'<>\\") {
		return ""
	}
	for _, r := range s {
		if r < 0x21 || r > 0x7e {
			return ""
		}
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return ""
	}
	return s
}

// onOnlinePage stores the shop's public page key and link the cloud minted
// when it first stored the feed. The plugin never fetches the link.
func onOnlinePage(ctx context.Context, d Deps, repo *store.Repository, ev plugin.Event) (any, error) {
	if d.isReplica() {
		return nil, errNotMain
	}
	var p struct {
		V         int      `json:"v"`
		PublicKey string   `json:"public_key"`
		URL       string   `json:"url"`
		Accepts   []string `json:"accepts"`
	}
	if err := json.Unmarshal(ev.Payload, &p); err != nil || p.V != 1 || !pageKeyRe.Get().MatchString(p.PublicKey) {
		return nil, fmt.Errorf("appointments: bad online page event")
	}
	var takes []string
	for _, f := range optionalFields {
		if slices.Contains(p.Accepts, f) {
			takes = append(takes, f)
		}
	}
	if err := repo.SaveNote(ctx, noteCloudAccepts, strings.Join(takes, ",")); err != nil {
		return nil, err
	}
	if err := repo.SaveNote(ctx, notePageKey, p.PublicKey); err != nil {
		return nil, err
	}
	if err := repo.SaveNote(ctx, notePageURL, pageURL(p.URL)); err != nil {
		return nil, err
	}
	return json.RawMessage(`{"result":"ok"}`), nil
}

// onAvailabilityWanted puts the feed at once, changed or not: the cloud has
// deleted its copy and asks for it (ut-docs#8705). While online booking is
// off here nothing is sent; the answer is ok either way, so the cloud does
// not count a shop that is off as a fault. The payload carries nothing but
// its version, so a later version asks for the same.
func onAvailabilityWanted(ctx context.Context, d Deps, repo *store.Repository, now time.Time) (any, error) {
	if d.isReplica() {
		return nil, errNotMain
	}
	if err := repo.SaveNote(ctx, noteFeedHash, ""); err != nil {
		return nil, err
	}
	if err := publishFeed(ctx, repo, d, now); err != nil {
		return nil, err
	}
	return json.RawMessage(`{"result":"ok"}`), nil
}

// onlinePage reads the stored link for the Settings page ("" none, or while
// online booking is off).
// cloudTakes reads which optional feed fields the cloud said it decodes.
func cloudTakes(ctx context.Context, repo *store.Repository) (func(string) bool, error) {
	v, err := repo.Note(ctx, noteCloudAccepts)
	if err != nil {
		return nil, err
	}
	got := strings.Split(v, ",")
	return func(f string) bool { return v != "" && slices.Contains(got, f) }, nil
}

// uploadRefused is the code the cloud last refused the feed with, for the
// settings page; "" when it was not refused or it cannot be read.
func uploadRefused(d Deps) func() string {
	return func() string {
		cr, ok := d.Cloud.(CloudRefusals)
		if !ok || !d.onlineOn() {
			return ""
		}
		return cr.LastRefusal(feed.Name)
	}
}

func onlinePage(ctx context.Context, d Deps, repo *store.Repository) func() string {
	return func() string {
		if !d.onlineOn() {
			return ""
		}
		v, err := repo.Note(ctx, notePageURL)
		if err != nil {
			return ""
		}
		return pageURL(v)
	}
}
