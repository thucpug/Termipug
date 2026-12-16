package vault

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"reflect"
	"testing"
	"time"

	"termipug/internal/model"
)

// randomData draws from few IDs, times and values, so collisions, ties and
// duplicate IDs are common.
func randomData(r *rand.Rand) model.Data {
	meta := func(prefix string) model.Meta {
		return model.Meta{ID: fmt.Sprint(prefix, r.IntN(5)), UpdatedAt: int64(1000 + r.IntN(4)), Deleted: r.IntN(3) == 0}
	}
	text := func() string { return fmt.Sprint("v", r.IntN(3)) }
	var d model.Data
	for range r.IntN(6) {
		d.Hosts = append(d.Hosts, model.Host{Meta: meta("h"), Name: text(), Password: text(), Note: text(), Port: r.IntN(2)})
		d.Groups = append(d.Groups, model.Group{Meta: meta("g"), Name: text()})
		d.Keys = append(d.Keys, model.Key{Meta: meta("k"), Private: text(), Passphrase: text()})
		d.KnownHosts = append(d.KnownHosts, model.KnownHost{Meta: meta("n"), Key: text()})
		d.Shares = append(d.Shares, model.Share{Meta: meta("s"), Key: []byte(text()), Recipients: []model.Recipient{{Email: text()}}})
		d.Inboxes = append(d.Inboxes, model.Inbox{Meta: meta("i"), Key: []byte(text()), Payload: model.SharePayload{GroupName: text()}})
	}
	d.Settings = model.Settings{UpdatedAt: int64(r.IntN(3)), FontSize: r.IntN(3)}
	return d
}

func TestMergeProperties(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for i := range 3000 {
		a, b, c := randomData(r), randomData(r), randomData(r)
		before := canonical(a)
		ab := Merge(a, b)
		if !reflect.DeepEqual(ab, Merge(b, a)) {
			t.Fatalf("round %d: not commutative", i)
		}
		if !reflect.DeepEqual(Merge(ab, c), Merge(a, Merge(b, c))) {
			t.Fatalf("round %d: not associative", i)
		}
		if !reflect.DeepEqual(Merge(ab, ab), ab) || !reflect.DeepEqual(Merge(ab, b), ab) {
			t.Fatalf("round %d: not idempotent", i)
		}
		if !bytes.Equal(before, canonical(a)) {
			t.Fatalf("round %d: input changed", i)
		}
		for j := 1; j < len(ab.Hosts); j++ {
			if ab.Hosts[j-1].ID >= ab.Hosts[j].ID {
				t.Fatalf("round %d: output not sorted by ID", i)
			}
		}
	}
}

func TestMergeRules(t *testing.T) {
	host := func(at int64, deleted bool, name string) model.Data {
		return model.Data{Hosts: []model.Host{{Meta: model.Meta{ID: "h", UpdatedAt: at, Deleted: deleted}, Name: name}}}
	}
	for name, c := range map[string]struct {
		a, b model.Data
		want string
		gone bool
	}{
		"newer wins":                   {host(1, false, "zzz"), host(2, false, "aaa"), "aaa", false},
		"newer edit beats delete":      {host(1, true, "old"), host(2, false, "new"), "new", false},
		"newer delete beats edit":      {host(2, true, "old"), host(1, false, "new"), "old", true},
		"tie: delete wins":             {host(1, true, "aaa"), host(1, false, "zzz"), "aaa", true},
		"tie: larger JSON bytes win":   {host(1, false, "aaa"), host(1, false, "bbb"), "bbb", false},
		"record on one side only kept": {model.Data{}, host(1, false, "x"), "x", false},
	} {
		got := Merge(c.a, c.b)
		if len(got.Hosts) != 1 || got.Hosts[0].Name != c.want || got.Hosts[0].Deleted != c.gone {
			t.Errorf("%s: got %+v", name, got.Hosts)
		}
	}
}

func TestMergeDoesNotShareMemoryWithInputs(t *testing.T) {
	a := model.Data{Shares: []model.Share{{Meta: model.Meta{ID: "s", UpdatedAt: 1}, Key: []byte{1, 2, 3}}}}
	out := Merge(a, model.Data{})
	a.Shares[0].Key[0] = 9
	if out.Shares[0].Key[0] != 1 {
		t.Fatal("output aliases the input")
	}
}

func TestDropExpired(t *testing.T) {
	now := time.UnixMilli(1_800_000_000_000)
	age := func(d time.Duration) int64 { return now.Add(-d).UnixMilli() }
	const day = 24 * time.Hour
	d := model.Data{Groups: []model.Group{
		{Meta: model.Meta{ID: "expired", UpdatedAt: age(181 * day), Deleted: true}},
		{Meta: model.Meta{ID: "recent", UpdatedAt: age(179 * day), Deleted: true}},
		{Meta: model.Meta{ID: "live", UpdatedAt: age(999 * day)}},
	}}
	dropExpired(&d, now)
	var ids []string
	for _, g := range d.Groups {
		ids = append(ids, g.ID)
	}
	if !reflect.DeepEqual(ids, []string{"recent", "live"}) {
		t.Fatalf("kept %v", ids)
	}
}

// fill gives every field, at any depth, a non-zero value.
func fill(v reflect.Value) {
	switch v.Kind() {
	case reflect.Struct:
		for i := range v.NumField() {
			fill(v.Field(i))
		}
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fill(v.Index(0))
	case reflect.String:
		v.SetString("x")
	case reflect.Int, reflect.Int64:
		v.SetInt(7)
	case reflect.Uint8:
		v.SetUint(7)
	case reflect.Bool:
		v.SetBool(true)
	default:
		panic("model has a new kind of field, extend cloneData: " + v.Kind().String())
	}
}

func assertNoAlias(t *testing.T, path string, a, b reflect.Value) {
	switch a.Kind() {
	case reflect.Struct:
		for i := range a.NumField() {
			assertNoAlias(t, path+"."+a.Type().Field(i).Name, a.Field(i), b.Field(i))
		}
	case reflect.Slice:
		if a.Pointer() == b.Pointer() {
			t.Errorf("%s is shared between the copy and the original", path)
		}
		assertNoAlias(t, path+"[0]", a.Index(0), b.Index(0))
	}
}

// Fails when model gains a slice that cloneData forgets.
func TestCloneIsDeep(t *testing.T) {
	var d model.Data
	fill(reflect.ValueOf(&d).Elem())
	c := cloneData(&d)
	if !reflect.DeepEqual(d, *c) {
		t.Fatal("clone differs")
	}
	assertNoAlias(t, "Data", reflect.ValueOf(d), reflect.ValueOf(*c))
}
