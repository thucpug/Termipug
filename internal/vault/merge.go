package vault

import (
	"bytes"
	"cmp"
	"encoding/json"
	"slices"
	"time"

	"termipug/internal/model"
)

// tombstoneLife is how long a deleted record is remembered. A computer that
// stays offline longer than this may bring the record back.
const tombstoneLife = 180 * 24 * time.Hour

// Merge combines two versions of the same data. It is commutative, associative
// and idempotent: for every ID the record with the highest UpdatedAt wins. At
// equal times a deleted record wins, then the one whose JSON is larger in byte
// order. The result is sorted by ID and shares no memory with the inputs.
//
// Merge knows nothing about the clock, so it never drops old tombstones. That
// happens in dropExpired, when a machine saves or compares; see MergeRemote.
func Merge(a, b model.Data) model.Data {
	return *cloneData(&model.Data{
		Hosts:      mergeRecords(hosts, a.Hosts, b.Hosts),
		Groups:     mergeRecords(groups, a.Groups, b.Groups),
		Keys:       mergeRecords(keys, a.Keys, b.Keys),
		KnownHosts: mergeRecords(knownHosts, a.KnownHosts, b.KnownHosts),
		Shares:     mergeRecords(shares, a.Shares, b.Shares),
		Inboxes:    mergeRecords(inboxes, a.Inboxes, b.Inboxes),
		Commands:   mergeRecords(commands, a.Commands, b.Commands),
		Settings:   mergeSettings(a.Settings, b.Settings),
	})
}

// normalize gives the form of d that Merge produces.
func normalize(d model.Data) model.Data { return Merge(d, d) }

// kind tells the generic code about one record type.
type kind[T any] struct {
	meta func(*T) *model.Meta
	wipe func(*T) // removes the secrets of a deleted record
}

var (
	hosts = kind[model.Host]{
		func(r *model.Host) *model.Meta { return &r.Meta },
		func(r *model.Host) { r.Password, r.PrevPassword, r.Note = "", "", "" }, // people write secrets in notes too
	}
	groups = kind[model.Group]{
		func(r *model.Group) *model.Meta { return &r.Meta },
		func(*model.Group) {},
	}
	keys = kind[model.Key]{
		func(r *model.Key) *model.Meta { return &r.Meta },
		func(r *model.Key) { r.Private, r.Passphrase = "", "" },
	}
	knownHosts = kind[model.KnownHost]{
		func(r *model.KnownHost) *model.Meta { return &r.Meta },
		func(*model.KnownHost) {},
	}
	shares = kind[model.Share]{
		func(r *model.Share) *model.Meta { return &r.Meta },
		func(r *model.Share) { r.Key, r.OldKey, r.Picks = nil, nil, nil },
	}
	inboxes = kind[model.Inbox]{
		func(r *model.Inbox) *model.Meta { return &r.Meta },
		func(r *model.Inbox) { r.Key, r.Payload = nil, model.SharePayload{} },
	}
	commands = kind[model.Command]{
		func(r *model.Command) *model.Meta { return &r.Meta },
		func(r *model.Command) { r.Text = "" }, // commands may hold passwords
	}
)

func mergeRecords[T any](k kind[T], a, b []T) []T {
	best := make(map[string]T, max(len(a), len(b)))
	for _, list := range [][]T{a, b} {
		for _, r := range list {
			m := k.meta(&r)
			if m.Deleted {
				k.wipe(&r)
			}
			if old, ok := best[m.ID]; !ok || k.beats(&r, &old) {
				best[m.ID] = r
			}
		}
	}
	out := make([]T, 0, len(best))
	for _, r := range best {
		out = append(out, r)
	}
	slices.SortFunc(out, func(x, y T) int { return cmp.Compare(k.meta(&x).ID, k.meta(&y).ID) })
	return out
}

func (k kind[T]) beats(a, b *T) bool {
	x, y := k.meta(a), k.meta(b)
	if x.UpdatedAt != y.UpdatedAt {
		return x.UpdatedAt > y.UpdatedAt
	}
	if x.Deleted != y.Deleted {
		return x.Deleted
	}
	return bytes.Compare(canonical(a), canonical(b)) > 0
}

func mergeSettings(a, b model.Settings) model.Settings {
	if a.UpdatedAt > b.UpdatedAt || a.UpdatedAt == b.UpdatedAt && bytes.Compare(canonical(a), canonical(b)) > 0 {
		return a
	}
	return b
}

// dropExpired forgets tombstones older than tombstoneLife.
func dropExpired(d *model.Data, now time.Time) {
	limit := now.Add(-tombstoneLife).UnixMilli()
	d.Hosts = withoutExpired(hosts, d.Hosts, limit)
	d.Groups = withoutExpired(groups, d.Groups, limit)
	d.Keys = withoutExpired(keys, d.Keys, limit)
	d.KnownHosts = withoutExpired(knownHosts, d.KnownHosts, limit)
	d.Shares = withoutExpired(shares, d.Shares, limit)
	d.Inboxes = withoutExpired(inboxes, d.Inboxes, limit)
	d.Commands = withoutExpired(commands, d.Commands, limit)
}

func withoutExpired[T any](k kind[T], list []T, limit int64) []T {
	return slices.DeleteFunc(list, func(r T) bool {
		m := k.meta(&r)
		return m.Deleted && m.UpdatedAt < limit
	})
}

// finishEdit prepares data changed by a caller for saving: secrets of deleted
// records go away, and every changed record gets an UpdatedAt above the one it
// replaces. Without that, an edit made with a slow clock would be undone by the
// next sync. It returns false when an ID is missing or repeated.
func finishEdit(old, d *model.Data, now time.Time) bool {
	ms := now.UnixMilli()
	ok := finishRecords(hosts, old.Hosts, d.Hosts, ms) &&
		finishRecords(groups, old.Groups, d.Groups, ms) &&
		finishRecords(keys, old.Keys, d.Keys, ms) &&
		finishRecords(knownHosts, old.KnownHosts, d.KnownHosts, ms) &&
		finishRecords(shares, old.Shares, d.Shares, ms) &&
		finishRecords(inboxes, old.Inboxes, d.Inboxes, ms) &&
		finishRecords(commands, old.Commands, d.Commands, ms)
	if d.Settings != old.Settings && d.Settings.UpdatedAt <= old.Settings.UpdatedAt {
		d.Settings.UpdatedAt = max(ms, old.Settings.UpdatedAt+1)
	}
	dropExpired(d, now)
	return ok
}

func finishRecords[T any](k kind[T], old, list []T, now int64) bool {
	before := make(map[string]*T, len(old))
	for i := range old {
		before[k.meta(&old[i]).ID] = &old[i]
	}
	seen := make(map[string]bool, len(list))
	for i := range list {
		r := &list[i]
		m := k.meta(r)
		if m.ID == "" || seen[m.ID] {
			return false
		}
		seen[m.ID] = true
		if m.Deleted {
			k.wipe(r)
		}
		switch prev := before[m.ID]; {
		case prev == nil:
			if m.UpdatedAt <= 0 {
				m.UpdatedAt = now
			}
		case m.UpdatedAt <= k.meta(prev).UpdatedAt && !bytes.Equal(canonical(r), canonical(prev)):
			m.UpdatedAt = max(now, k.meta(prev).UpdatedAt+1)
		}
	}
	return true
}

// cloneData makes a deep copy. TestCloneIsDeep fails if a field is forgotten.
func cloneData(d *model.Data) *model.Data {
	c := *d
	c.Hosts = cloneHosts(d.Hosts)
	c.Groups = slices.Clone(d.Groups)
	c.Keys = slices.Clone(d.Keys)
	c.KnownHosts = slices.Clone(d.KnownHosts)
	c.Shares = slices.Clone(d.Shares)
	for i := range c.Shares {
		s := &c.Shares[i]
		s.Key, s.Recipients = bytes.Clone(s.Key), slices.Clone(s.Recipients)
		s.OldKey, s.Picks = bytes.Clone(s.OldKey), slices.Clone(s.Picks)
	}
	c.Inboxes = slices.Clone(d.Inboxes)
	for i := range c.Inboxes {
		in := &c.Inboxes[i]
		in.Key = bytes.Clone(in.Key)
		p := &in.Payload
		p.Hosts, p.Keys, p.KnownHosts = cloneHosts(p.Hosts), slices.Clone(p.Keys), slices.Clone(p.KnownHosts)
		p.Commands = slices.Clone(p.Commands)
	}
	c.Commands = slices.Clone(d.Commands)
	return &c
}

func cloneHosts(list []model.Host) []model.Host {
	list = slices.Clone(list)
	for i := range list {
		list[i].MoreGroups = slices.Clone(list[i].MoreGroups)
	}
	return list
}

// canonical is the one JSON form used for files and comparisons: field order
// comes from the struct, with no spaces.
func canonical(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // the model has no type that can fail
	}
	return b
}
