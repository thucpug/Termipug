package main

import (
	"errors"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"

	"termipug/internal/model"
	"termipug/internal/rdp"
)

type fakeWindow struct {
	target  rdp.Target
	closed  chan struct{}
	focused int
}

func (w *fakeWindow) Wait()  { <-w.closed }
func (w *fakeWindow) Focus() { w.focused++ }

// rdpApp opens fake windows, which are listed in the returned slice.
func rdpApp(t *testing.T) (*App, *[]*fakeWindow) {
	t.Helper()
	a, _ := testApp(t, t.TempDir())
	if _, err := a.CreateVault(testMaster, false); err != nil {
		t.Fatal(err)
	}
	list := &[]*fakeWindow{}
	a.startRDP = func(tg rdp.Target) (rdpWindow, error) {
		w := &fakeWindow{target: tg, closed: make(chan struct{})}
		*list = append(*list, w)
		return w, nil
	}
	return a, list
}

func winHost(t *testing.T, a *App) HostView {
	t.Helper()
	h, err := a.SaveHost(HostInput{Name: "Win", Addr: "203.0.113.50", User: "Administrator", Auth: model.AuthPassword, Password: pw(testPass), OS: osWindows})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestRDPHostSave(t *testing.T) {
	a, _ := rdpApp(t)
	h := winHost(t, a)
	if h.Port != 3389 || h.OS != osWindows || !h.OSManual {
		t.Fatalf("%+v", h)
	}
	in := HostInput{ID: h.ID, Addr: h.Addr, User: h.User, Auth: model.AuthMachine, OS: osWindows}
	if _, err := a.SaveHost(in); err == nil {
		t.Fatal("a key cannot log in to Remote Desktop")
	}
	in.Auth, in.OS = model.AuthPassword, "" // back to SSH
	if h, err := a.SaveHost(in); err != nil || h.OS != "" || h.OSManual || h.Port != 22 || !h.HasPassword {
		t.Fatalf("%+v %v", h, err)
	}
}

func TestOpenRDP(t *testing.T) {
	a, list := rdpApp(t)
	h := winHost(t, a)
	var wg sync.WaitGroup
	for range 2 { // a double click
		wg.Go(func() {
			if err := a.OpenRDP(h.ID); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	want := rdp.Target{Addr: "203.0.113.50", Port: 3389, User: "Administrator", Password: testPass}
	if len(*list) != 1 || (*list)[0].target != want || (*list)[0].focused != 1 {
		t.Fatalf("%d windows, the first %+v", len(*list), (*list)[0])
	}
	if l, _ := a.List(); l.Hosts[0].LastUsed == 0 {
		t.Error("last use not remembered")
	}
	logs, err := a.Logs()
	if err != nil {
		t.Fatal(err)
	}
	if i := slices.IndexFunc(logs, func(l LogView) bool { return l.Title == "Win" }); i < 0 || logs[i].End != 0 || logs[i].Target != "Administrator@203.0.113.50:3389" {
		t.Fatalf("%+v", logs)
	}

	// A corrected password needs a new window.
	if _, err := a.SaveHost(HostInput{ID: h.ID, Name: "Win", Addr: h.Addr, User: h.User, Auth: model.AuthPassword, Password: pw("moi"), OS: osWindows}); err != nil {
		t.Fatal(err)
	}
	if err := a.OpenRDP(h.ID); err != nil || len(*list) != 2 || (*list)[1].target.Password != "moi" {
		t.Fatalf("%v, %d windows", err, len(*list))
	}
	close((*list)[0].closed)
	close((*list)[1].closed)
	eventually(t, "the log entries end", func() bool {
		logs, _ := a.Logs()
		n := 0
		for _, l := range logs {
			if l.Title == "Win" && l.End != 0 && l.OK {
				n++
			}
		}
		return n == 2
	})
	if err := a.OpenRDP(h.ID); err != nil || len(*list) != 3 {
		t.Fatalf("after closing: %v, %d windows", err, len(*list))
	}
	close((*list)[2].closed)
}

func TestOpenRDPRefusals(t *testing.T) {
	a, list := rdpApp(t)
	ssh, err := a.SaveHost(HostInput{Addr: "203.0.113.51", User: "root", Auth: model.AuthPassword})
	if err != nil {
		t.Fatal(err)
	}
	if a.OpenRDP(ssh.ID) == nil || a.OpenRDP("da-xoa") == nil || len(*list) != 0 {
		t.Fatal("opened")
	}
	a.startRDP = func(rdp.Target) (rdpWindow, error) { return nil, errors.New("hong") }
	if err := a.OpenRDP(winHost(t, a).ID); err == nil || strings.Contains(err.Error(), testPass) {
		t.Fatal(err)
	}
}

func TestCheckRDPHost(t *testing.T) {
	a, _ := rdpApp(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = c.Read(make([]byte, 64))
			_, _ = c.Write([]byte{3, 0, 0, 11, 6, 0xd0, 0, 0, 0, 0, 0})
			c.Close()
		}
	}()
	h, err := a.SaveHost(HostInput{Addr: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, User: "u", Auth: model.AuthPassword, OS: osWindows})
	if err != nil {
		t.Fatal(err)
	}
	var got HostCheck
	a.emit = func(name string, data ...any) {
		if name == "host:check" {
			got = data[0].(HostCheck)
		}
	}
	if err := a.CheckHosts([]string{h.ID}); err != nil || !got.OK {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestTeamRDP(t *testing.T) {
	tm := newTeam(t, "A")
	save := func(p *pc, os string, manual bool) {
		t.Helper()
		in := edit(tm.host(p, "A"), "pw-A")
		in.OS, in.OSManual = os, manual
		_, err := p.SaveHost(in)
		p.must(err)
		if p != tm.o {
			p.pullInboxes(t.Context()) // takes the edit to the file
		}
		tm.round()
		tm.round()
	}
	want := func(os string) {
		t.Helper()
		for _, p := range []*pc{tm.o, tm.lan, tm.minh} {
			if got := tm.host(p, "A").OS; got != os {
				t.Fatalf("%s has %q, want %q", p.me(), got, os)
			}
		}
	}
	save(tm.o, osWindows, true)
	want(osWindows)
	save(tm.lan, "", false)
	want("")
	save(tm.lan, osWindows, true)
	want(osWindows)
	save(tm.o, "", false)
	want("")
}
