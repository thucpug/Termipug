package main

import (
	"errors"
	"strings"
	"sync"

	"termipug/internal/i18n"
	"termipug/internal/sshx"
)

// HostCheck is what one host answered.
type HostCheck struct {
	ID      string `json:"id"`
	OK      bool   `json:"ok"`
	MS      int64  `json:"ms"`
	Message string `json:"message"` // why not
}

const checksAtOnce = 10

// CheckHosts knocks on the SSH or Remote Desktop port of each host without logging in. Every
// answer is sent as host:check when it comes; the call returns after the last.
func (a *App) CheckHosts(ids []string) error {
	if !a.checking.TryLock() {
		return errors.New(i18n.T("Đang kiểm tra rồi. Đợi xong rồi bấm lại."))
	}
	defer a.checking.Unlock()
	var wg sync.WaitGroup
	slots := make(chan struct{}, checksAtOnce)
	for _, id := range ids {
		if strings.HasPrefix(id, wslPrefix) {
			continue
		}
		r, _ := a.resolveHost(id) // a missing key is no reason not to knock
		if r.host.ID == "" {      // deleted meanwhile, or the vault is locked
			continue
		}
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			res := HostCheck{ID: id}
			probe := sshx.Probe
			if isRDP(r.host) {
				probe = sshx.ProbeRDP
			}
			took, err := probe(a.ctx, r.host.Addr, r.host.Port)
			if err != nil {
				res.Message = err.Error()
			} else {
				res.OK, res.MS = true, max(took.Milliseconds(), 1)
			}
			a.emit("host:check", res)
		})
	}
	wg.Wait()
	return nil
}
