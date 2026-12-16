package main

import (
	"fmt"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"termipug/internal/gdrive"
	"termipug/internal/model"
	"termipug/internal/vault"
)

// team is an owner with a group of three hosts and two people who have joined
// it: lan may edit, minh only looks.
type team struct {
	t              *testing.T
	g              *fakeGoogle
	o, lan, minh   *pc
	group, inGroup string // id for the owner, and for the others
	code           string
}

func newTeam(t *testing.T, ticked ...string) *team {
	t.Helper()
	g := newFakeGoogle(t)
	tm := &team{t: t, g: g, o: loggedIn(t, g, owner)}
	gv, err := tm.o.SaveGroup("", "Game")
	tm.o.must(err)
	tm.group = gv.ID
	var ids []string
	for _, n := range []string{"A", "B", "C"} {
		h := tm.o.add(n, gv.ID, model.AuthPassword)
		if slices.Contains(ticked, n) {
			ids = append(ids, h.ID)
		}
	}
	tm.o.sync()
	info, err := tm.o.ShareGroup(gv.ID, lan, ids, true)
	tm.o.must(err)
	if info, err = tm.o.ShareGroup(gv.ID, minh, nil, false); err != nil {
		t.Fatal(err)
	}
	tm.code = info.Code
	tm.lan, tm.minh = tm.join(lan), tm.join(minh)
	id, _, _ := vault.DecodeShareCode(info.Code)
	tm.inGroup = inboxPrefix + id
	return tm
}

func (tm *team) join(email string) *pc {
	tm.t.Helper()
	p := loggedIn(tm.t, tm.g, email)
	p.must(p.JoinShare(tm.code))
	return p
}

// round lets everybody look at the group once.
func (tm *team) round() {
	tm.t.Helper()
	for _, p := range []*pc{tm.o, tm.lan, tm.minh} {
		if p == tm.o {
			p.must(p.pushShare(tm.t.Context(), tm.group))
		} else {
			p.pullInboxes(tm.t.Context())
		}
	}
}

// in lists the hosts of the group as p sees them, with their passwords.
func (tm *team) in(p *pc) string {
	tm.t.Helper()
	group := tm.inGroup
	if p == tm.o {
		group = tm.group
	}
	l, err := p.List()
	p.must(err)
	var out []string
	for _, h := range l.Hosts {
		if slices.Contains(h.GroupIDs, group) {
			pass, err := p.RevealPassword(h.ID)
			p.must(err)
			out = append(out, h.Name+"="+pass)
		}
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func (tm *team) host(p *pc, name string) HostView {
	tm.t.Helper()
	l, err := p.List()
	p.must(err)
	for _, h := range l.Hosts {
		if h.Name == name {
			return h
		}
	}
	tm.t.Fatalf("%s does not see %s", p.me(), name)
	return HostView{}
}

func edit(h HostView, password string) HostInput {
	return HostInput{ID: h.ID, Name: h.Name, Addr: h.Addr, Port: h.Port, User: h.User, GroupIDs: h.GroupIDs, Auth: h.Auth, KeyID: h.KeyID, Note: h.Note,
		ExpiresAt: h.ExpiresAt, Password: pw(password)}
}

func (tm *team) want(what, want string, ps ...*pc) {
	tm.t.Helper()
	for _, p := range ps {
		if got := tm.in(p); got != want {
			tm.t.Fatalf("%s: %s sees %q, want %q", what, p.me(), got, want)
		}
	}
}

func (tm *team) file() model.SharePayload {
	tm.t.Helper()
	p, err := openShared(tm.t, tm.g, tm.code)
	if err != nil {
		tm.t.Fatal(err)
	}
	return p
}

func TestTeamPicksHosts(t *testing.T) {
	tm := newTeam(t, "A", "B")
	all := "A=" + testPass + " B=" + testPass
	tm.want("ticked hosts", all, tm.lan, tm.minh)
	raw := fmt.Sprintf("%+v", tm.file())
	if strings.Contains(raw, "Name:C") || strings.Contains(raw, "Rieng") {
		t.Fatalf("an unticked host is in the file: %s", raw)
	}
	if l, _ := tm.o.List(); l.Groups[0].Unshared != 1 || !l.Groups[0].Shared {
		t.Fatalf("%+v", l.Groups[0])
	}

	// A host that comes into the group later is not shared by itself.
	d := tm.o.add("D", tm.group, model.AuthPassword)
	tm.round()
	tm.round()
	tm.want("a new host of the owner", all, tm.lan, tm.minh)

	// Ticking shares it without anybody doing anything.
	c := tm.host(tm.o, "C")
	info, err := tm.o.SetSharedHosts(tm.group, []string{tm.host(tm.o, "A").ID, tm.host(tm.o, "B").ID, c.ID, d.ID})
	tm.o.must(err)
	for _, h := range info.Hosts {
		if !h.Shared {
			t.Fatalf("%+v", info.Hosts)
		}
	}
	tm.round()
	tm.want("ticked later", all+" C="+testPass+" D="+testPass, tm.lan, tm.minh)

	// Unticking takes it away, and its password out of the file.
	_, err = tm.o.SetSharedHosts(tm.group, []string{c.ID})
	tm.o.must(err)
	tm.round()
	tm.want("unticked", "C="+testPass, tm.lan, tm.minh)
	tm.want("the owner keeps them", all+" C="+testPass+" D="+testPass, tm.o)
	for _, h := range tm.file().Hosts {
		if h.Deleted && (h.Password != "" || h.PrevPassword != "" || h.Addr != "") {
			t.Fatalf("left in the file: %+v", h)
		}
	}
	// And back again.
	_, err = tm.o.SetSharedHosts(tm.group, []string{c.ID, d.ID})
	tm.o.must(err)
	tm.round()
	tm.want("ticked again", "C="+testPass+" D="+testPass, tm.lan, tm.minh)

	// Moving a host out of the group or deleting it does the same.
	in := edit(tm.host(tm.o, "C"), testPass)
	in.GroupIDs = nil
	_, err = tm.o.SaveHost(in)
	tm.o.must(err)
	tm.o.must(tm.o.DeleteHost(d.ID))
	tm.round()
	tm.want("moved and deleted", "", tm.lan, tm.minh)
}

func TestTeamEditing(t *testing.T) {
	tm := newTeam(t, "A", "B", "C")
	other, err := tm.o.SaveGroup("", "Khac")
	tm.o.must(err)
	in := edit(tm.host(tm.o, "A"), testPass)
	in.Note, in.ExpiresAt, in.GroupIDs = "ghi chu rieng", "2027-03-20", []string{tm.group, other.ID}
	_, err = tm.o.SaveHost(in)
	tm.o.must(err)
	tm.round()

	// lan changes a password; everybody gets it, the owner's private fields stay.
	if h := tm.host(tm.lan, "A"); !h.CanEdit || h.CanDelete || !h.ReadOnly || h.Note != "" || h.ExpiresAt != "" {
		t.Fatalf("%+v", h)
	}
	_, err = tm.lan.SaveHost(edit(tm.host(tm.lan, "A"), "moi-1"))
	tm.lan.must(err)
	in = edit(tm.host(tm.o, "A"), testPass) // at the same time the owner writes a note
	in.Password, in.Note = nil, "ghi chu khac"
	time.Sleep(3 * time.Millisecond)
	_, err = tm.o.SaveHost(in)
	tm.o.must(err)
	tm.lan.pullInboxes(t.Context())
	tm.round()
	tm.want("password changed by lan", "A=moi-1 B="+testPass+" C="+testPass, tm.o, tm.lan, tm.minh)
	h := tm.host(tm.o, "A")
	if h.Note != "ghi chu khac" || h.ExpiresAt != "2027-03-20" || len(h.GroupIDs) != 2 || h.EditedBy != lan || h.EditedAt == 0 || !h.HasPrevPassword {
		t.Fatalf("%+v", h)
	}
	if tm.o.logged(lan) == 0 {
		t.Error("the change is not in the owner's log")
	}

	// The owner brings the old one back, for everybody.
	tm.o.must(tm.o.RestorePassword(h.ID))
	tm.round()
	tm.want("restored", "A="+testPass+" B="+testPass+" C="+testPass, tm.o, tm.lan, tm.minh)

	// lan adds a host. minh sees it, the owner gets it as a host of the group.
	add := HostInput{Name: "L", Addr: "203.0.113.77", User: "root", Auth: model.AuthPassword, Password: pw("cua-lan"), GroupIDs: []string{tm.inGroup}}
	l, err := tm.lan.SaveHost(add)
	tm.lan.must(err)
	if !l.CanDelete || !l.CanEdit {
		t.Fatalf("%+v", l)
	}
	tm.lan.pullInboxes(t.Context())
	tm.round()
	tm.want("added by lan", "A="+testPass+" B="+testPass+" C="+testPass+" L=cua-lan", tm.o, tm.lan, tm.minh)
	info, err := tm.o.ShareInfo(tm.group)
	tm.o.must(err)
	if i := slices.IndexFunc(info.Hosts, func(h ShareHost) bool { return h.Name == "L" }); i < 0 || !info.Hosts[i].Shared || info.Hosts[i].AddedBy != lan {
		t.Fatalf("%+v", info.Hosts)
	}

	// lan can take out only what lan has added. The owner keeps a copy.
	if err := tm.lan.DeleteHost(tm.host(tm.lan, "B").ID); err == nil {
		t.Fatal("lan deleted a host of the owner")
	}
	tm.lan.must(tm.lan.DeleteHost(tm.host(tm.lan, "L").ID))
	tm.lan.pullInboxes(t.Context())
	tm.round()
	tm.want("taken out by lan", "A="+testPass+" B="+testPass+" C="+testPass, tm.lan, tm.minh)
	tm.host(tm.o, "L")

	// Nothing more to do: the file stays as it is.
	before := tm.g.list(gdrive.KindShare)[0].rev
	for range 3 {
		tm.round()
	}
	if after := tm.g.list(gdrive.KindShare)[0].rev; after != before {
		t.Fatalf("%d uploads with nothing new", after-before)
	}
}

func TestTeamRoles(t *testing.T) {
	tm := newTeam(t, "A")
	refused := func(p *pc) {
		t.Helper()
		h := tm.host(p, "A")
		if h.CanEdit || h.CanDelete {
			t.Fatalf("%+v", h)
		}
		if l, _ := p.List(); l.Groups[0].CanAdd {
			t.Fatal("may add")
		}
		if _, err := p.SaveHost(edit(h, "x")); err == nil {
			t.Fatal("edited")
		}
		if _, err := p.SaveHost(HostInput{Name: "X", Addr: "x.example", User: "root", Auth: model.AuthPassword, GroupIDs: []string{tm.inGroup}}); err == nil {
			t.Fatal("added")
		}
		if p.DeleteHost(h.ID) == nil || p.RestorePassword(h.ID) == nil {
			t.Fatal("deleted or restored")
		}
	}
	refused(tm.minh)

	info, err := tm.o.SetRecipientRole(tm.group, minh, true)
	tm.o.must(err)
	if !info.Recipients[1].CanEdit || info.Code != tm.code {
		t.Fatalf("%+v", info)
	}
	tm.round()
	_, err = tm.minh.SaveHost(edit(tm.host(tm.minh, "A"), "minh-doi"))
	tm.minh.must(err)
	tm.minh.pullInboxes(t.Context())
	tm.round()
	tm.want("minh may edit now", "A=minh-doi", tm.lan, tm.minh)
	tm.want("the owner gets it", "A=minh-doi B="+testPass+" C="+testPass, tm.o)

	// Back to looking only. A change made before that news arrived is dropped.
	_, err = tm.o.SetRecipientRole(tm.group, minh, false)
	tm.o.must(err)
	_, err = tm.minh.SaveHost(edit(tm.host(tm.minh, "A"), "qua-muon"))
	tm.minh.must(err)
	tm.round()
	tm.want("the late change", "A=minh-doi", tm.lan, tm.minh)
	refused(tm.minh)

	// Own groups and received ones do not mix, nor do personal keys leave.
	own, err := tm.lan.SaveGroup("", "Cua Lan")
	tm.lan.must(err)
	bad := HostInput{Name: "X", Addr: "x.example", User: "root", Auth: model.AuthPassword, GroupIDs: []string{own.ID, tm.inGroup}}
	if _, err := tm.lan.SaveHost(bad); err == nil {
		t.Fatal("a host in both")
	}
	bad.GroupIDs, bad.Auth = []string{tm.inGroup}, model.AuthMachine
	if _, err := tm.lan.SaveHost(bad); err == nil {
		t.Fatal("the key of one computer in a shared group")
	}
	tm.lan.must(tm.lan.store.Update(func(d *model.Data) error {
		d.Keys = append(d.Keys, model.Key{Meta: model.Meta{ID: "rieng"}, Private: "RIENG", Personal: true}, model.Key{Meta: model.Meta{ID: "chung"}, Private: "CHUNG", Fingerprint: "f"})
		return nil
	}))
	bad.Auth, bad.KeyID = model.AuthVault, "rieng"
	if _, err := tm.lan.SaveHost(bad); err == nil {
		t.Fatal("a personal key was shared")
	}
	bad.KeyID = "chung"
	_, err = tm.lan.SaveHost(bad)
	tm.lan.must(err)
	tm.lan.pullInboxes(t.Context())
	tm.round()
	for _, p := range []*pc{tm.o, tm.minh} {
		r, err := p.resolveHost(tm.host(p, "X").ID)
		if err != nil || r.key == nil || r.key.Private != "CHUNG" {
			t.Fatalf("%s cannot use the key: %v", p.me(), err)
		}
	}
	if strings.Contains(fmt.Sprintf("%+v", tm.file()), "RIENG") {
		t.Fatal("the personal key is in the file")
	}
}

// Both write at the same moment: the one whose upload is overwritten repairs it.
func TestTeamLostUpload(t *testing.T) {
	tm := newTeam(t, "A", "B")
	_, err := tm.lan.SaveHost(edit(tm.host(tm.lan, "A"), "cua-lan"))
	tm.lan.must(err)
	_, err = tm.o.SaveHost(edit(tm.host(tm.o, "B"), "cua-chu"))
	tm.o.must(err)
	reached, release := tm.lan.stall(func(r *http.Request) bool { return r.Method == "PATCH" })
	done := make(chan struct{})
	go func() { tm.lan.pullInboxes(t.Context()); close(done) }()
	<-reached // lan has read the file and is about to write
	tm.o.must(tm.o.pushShare(t.Context(), tm.group))
	release()
	<-done
	for range 2 {
		tm.round()
	}
	tm.want("both changes", "A=cua-lan B=cua-chu", tm.lan, tm.minh)
	tm.want("both changes", "A=cua-lan B=cua-chu C="+testPass, tm.o)
}

func TestTeamAfterSomebodyLeft(t *testing.T) {
	tm := newTeam(t, "A")
	_, err := tm.o.SetRecipientRole(tm.group, minh, true)
	tm.o.must(err)
	tm.round()
	_, err = tm.minh.SaveHost(edit(tm.host(tm.minh, "A"), "minh-doi"))
	tm.minh.must(err)
	tm.minh.pullInboxes(t.Context()) // in the file under the old key, not seen by the owner yet
	info, err := tm.o.Unshare(tm.group, lan)
	tm.o.must(err)
	if info.Code == tm.code {
		t.Fatal("the old code still works")
	}
	tm.want("a change under the old key", "A=minh-doi B="+testPass+" C="+testPass, tm.o)

	// minh edits before entering the new code; it arrives afterwards.
	_, err = tm.minh.SaveHost(edit(tm.host(tm.minh, "A"), "minh-doi-2"))
	tm.minh.must(err)
	tm.minh.pullInboxes(t.Context())
	tm.minh.must(tm.minh.JoinShare(info.Code))
	tm.minh.pullInboxes(t.Context())
	tm.o.must(tm.o.pushShare(t.Context(), tm.group))
	tm.want("after the new code", "A=minh-doi-2", tm.minh)
	tm.want("after the new code", "A=minh-doi-2 B="+testPass+" C="+testPass, tm.o)
	tm.lan.pullInboxes(t.Context())
	if l, _ := tm.lan.List(); len(l.Groups) != 0 {
		t.Fatal("lan still has the group")
	}
}

// Records this app would not write are refused, and own hosts are not harmed.
func TestTeamHostileRecords(t *testing.T) {
	d := &model.Data{Groups: []model.Group{{Meta: model.Meta{ID: "g"}, Name: "G"}}, Shares: []model.Share{{Meta: model.Meta{ID: "g"}, Picked: true, Picks: []model.Pick{{HostID: "a", At: 1}}}}}
	h := model.Host{Meta: model.Meta{ID: "a", UpdatedAt: 5}, Name: "A", Addr: "a.example", Port: 22, User: "root", Auth: model.AuthPassword, Password: "p"}
	h.SetGroups([]string{"g"})
	secret := model.Host{Meta: model.Meta{ID: "s", UpdatedAt: 5}, Name: "S", Addr: "s.example", Port: 22, User: "root", Auth: model.AuthPassword, Password: "bi-mat"}
	d.Hosts = []model.Host{h, secret}
	ok := func(id string) model.Host {
		return model.Host{Meta: model.Meta{ID: id, UpdatedAt: 100}, Name: id, Addr: "x.example", Port: 22, User: "root", Auth: model.AuthPassword, EditedBy: "ai@example.com"}
	}
	addr, port, machine, key, colon, hidden := ok("1"), ok("2"), ok("3"), ok("4"), ok("a:b"), ok("s")
	addr.Addr, port.Port, machine.Auth, key.Auth, key.KeyID = "x y", 0, model.AuthMachine, model.AuthVault, "khong-co"
	own := ok("a")
	own.User = ""
	out, _ := ownerMerge(d, "g", "toi@example.com", model.SharePayload{Hosts: []model.Host{addr, port, machine, key, colon, own, hidden}}, 200)
	if len(d.Hosts) != 2 || d.Hosts[0].User != "root" || d.Hosts[0].Password != "p" {
		t.Fatalf("%+v", d.Hosts)
	}
	for _, r := range out.Hosts {
		if r.Deleted == (r.ID == "a") {
			t.Errorf("%s: deleted %v", r.ID, r.Deleted)
		}
	}
	if strings.Contains(fmt.Sprintf("%+v", out), "bi-mat") {
		t.Fatal("asking for the id of an unshared host handed it out")
	}
}

// TestTeamConverges lets an owner and three editors do random things in random
// order, with uploads that overwrite each other. In the end all must agree, and
// nobody's last change to a host may be missing.
func TestTeamConverges(t *testing.T) {
	rounds := 300
	if testing.Short() {
		rounds = 30
	}
	for seed := range rounds {
		rnd := rand.New(rand.NewPCG(uint64(seed), 7))
		now := int64(1000)
		tick := func() int64 { now += int64(rnd.IntN(3)) + 1; return now }
		d := &model.Data{Groups: []model.Group{{Meta: model.Meta{ID: "g"}, Name: "G"}}, Shares: []model.Share{{Meta: model.Meta{ID: "g"}, Picked: true}}}
		for i := range 4 {
			h := model.Host{Meta: model.Meta{ID: fmt.Sprint("h", i), UpdatedAt: tick()}, Name: fmt.Sprint("h", i), Addr: "x.example", Port: 22, User: "root", Auth: model.AuthPassword, Password: "0"}
			h.SetGroups([]string{"g"})
			d.Hosts = append(d.Hosts, h)
			d.Shares[0].Picks = append(d.Shares[0].Picks, model.Pick{HostID: h.ID, At: now})
		}
		var file model.SharePayload
		replicas := make([]model.SharePayload, 3)
		last := map[string]string{} // host -> password of the latest change
		syncOwner := func(lose bool) {
			out, _ := ownerMerge(d, "g", "chu", file, tick())
			if !lose {
				file = out
			}
		}
		syncEditor := func(i int, lose bool) {
			replicas[i] = vault.MergeShared(replicas[i], file)
			if !lose {
				file = replicas[i]
			}
		}
		syncOwner(false)
		for step := range 40 {
			i := rnd.IntN(3)
			switch rnd.IntN(6) {
			case 0:
				syncOwner(rnd.IntN(4) == 0)
			case 1, 2:
				syncEditor(i, rnd.IntN(4) == 0)
			case 3: // an editor changes a password
				if hs := replicas[i].Hosts; len(hs) > 0 {
					h := &hs[rnd.IntN(len(hs))]
					if !h.Deleted {
						h.Password, h.EditedBy = fmt.Sprint("e", step), fmt.Sprint("nguoi", i)
						h.UpdatedAt = max(tick(), h.UpdatedAt+1)
						last[h.ID] = h.Password
					}
				}
			case 4: // the owner does, or writes a note
				h := &d.Hosts[rnd.IntN(len(d.Hosts))]
				if rnd.IntN(2) == 0 {
					keepConn(h)
					h.Note, h.UpdatedAt = fmt.Sprint(step), tick()
				} else {
					h.Password, h.EditedBy = fmt.Sprint("o", step), "chu"
					h.ConnAt = max(tick(), connAt(*h)+1)
					last[h.ID] = h.Password
				}
			case 5: // an editor adds a host
				id := fmt.Sprintf("n%d-%d", seed, step)
				replicas[i].Hosts = append(replicas[i].Hosts, model.Host{Meta: model.Meta{ID: id, UpdatedAt: tick()}, Name: id, Addr: "y.example", Port: 22, User: "root",
					Auth: model.AuthPassword, Password: "n", AddedBy: fmt.Sprint("nguoi", i), EditedBy: fmt.Sprint("nguoi", i)})
				last[id] = "n"
			}
		}
		for range 3 {
			for i := range replicas {
				syncEditor(i, false)
			}
			syncOwner(false)
		}
		final := file
		for i := range replicas {
			syncEditor(i, false)
			if !vault.SameShared(replicas[i], final) {
				t.Fatalf("seed %d: editor %d differs", seed, i)
			}
		}
		stable := fmt.Sprintf("%+v", d)
		syncOwner(false)
		if !vault.SameShared(file, final) || fmt.Sprintf("%+v", d) != stable {
			t.Fatalf("seed %d: not stable", seed)
		}
		for id, pass := range last {
			own, rec := find(d.Hosts, id), find(final.Hosts, id)
			if own == nil || rec == nil || own.Password != pass || rec.Password != pass {
				t.Fatalf("seed %d: the last change of %s (%s) is lost: %+v / %+v", seed, id, pass, own, rec)
			}
		}
	}
}
