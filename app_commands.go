package main

import (
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"termipug/internal/i18n"
	"termipug/internal/model"
)

// Saved commands apply to every host, to the hosts of one group, or to one
// host. Those of a shared group are shared with it.

const maxCommand = 4000 // bytes

type CommandView struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Text     string `json:"text"`
	Confirm  bool   `json:"confirm"`
	Scope    string `json:"scope"` // host, group, all
	Group    string `json:"group"` // name of the group, for scope group
	Shared   bool   `json:"shared"`
	ReadOnly bool   `json:"readOnly"` // somebody else's
}

type CommandInput struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Text    string `json:"text"`
	Confirm bool   `json:"confirm"`
	Scope   string `json:"scope"`
	HostID  string `json:"hostId"` // the host it is saved from
}

// Commands returns what applies to a host: its own, its group's, then the
// general ones, each by name. An empty hostID gives the general ones.
func (a *App) Commands(hostID string) ([]CommandView, error) {
	out := []CommandView{}
	err := a.store.View(func(d *model.Data) error {
		groupID, group, shared := "", "", false
		if h := find(d.Hosts, hostID); h != nil && h.GroupID != "" {
			if g := find(d.Groups, h.GroupID); g != nil {
				groupID, group = g.ID, g.Name
				s := find(d.Shares, g.ID)
				shared = s != nil && len(s.Recipients) > 0
			}
		}
		for _, c := range d.Commands {
			v := CommandView{ID: c.ID, Name: c.Name, Text: c.Text, Confirm: c.Confirm}
			switch {
			case c.Deleted:
				continue
			case c.HostID != "":
				if c.HostID != hostID {
					continue
				}
				v.Scope = "host"
			case c.GroupID != "":
				if c.GroupID != groupID {
					continue
				}
				v.Scope, v.Group, v.Shared = "group", group, shared
			default:
				v.Scope = "all"
			}
			out = append(out, v)
		}
		if rest, ok := strings.CutPrefix(hostID, inboxPrefix); ok {
			inID, _, _ := strings.Cut(rest, ":")
			if in := find(d.Inboxes, inID); in != nil {
				for _, c := range in.Payload.Commands {
					out = append(out, CommandView{ID: inboxPrefix + inID + ":" + c.ID, Name: c.Name, Text: cleanCommand(c.Text), Confirm: c.Confirm,
						Scope: "group", Group: in.Payload.GroupName, Shared: true, ReadOnly: true})
				}
			}
		}
		return nil
	})
	rank := map[string]int{"host": 0, "group": 1, "all": 2}
	slices.SortStableFunc(out, func(x, y CommandView) int {
		if d := rank[x.Scope] - rank[y.Scope]; d != 0 {
			return d
		}
		return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
	})
	return out, err
}

// cleanCommand drops control characters, which could press keys of their own
// when the text is typed into a terminal.
func cleanCommand(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || r >= ' ' && r != 0x7f && !(r >= 0x80 && r < 0xa0) {
			return r
		}
		return -1
	}, s)
	return strings.Trim(s, "\n")
}

func (a *App) SaveCommand(in CommandInput) error {
	in.Name, in.Text = strings.TrimSpace(in.Name), cleanCommand(in.Text)
	switch {
	case strings.HasPrefix(in.ID, inboxPrefix):
		return errors.New(i18n.T("Lệnh này do người khác chia sẻ nên không sửa được."))
	case strings.TrimSpace(in.Text) == "" || !utf8.ValidString(in.Text):
		return errors.New(i18n.T("Hãy nhập lệnh."))
	case len(in.Text) > maxCommand:
		return errors.New(i18n.T("Lệnh quá dài. Hãy đưa nó vào một file script trên VPS."))
	}
	if in.Name == "" {
		in.Name, _, _ = strings.Cut(in.Text, "\n")
	}
	if r := []rune(in.Name); len(r) > 60 {
		in.Name = string(r[:60])
	}
	return a.store.Update(func(d *model.Data) error {
		c := find(d.Commands, in.ID)
		if c == nil {
			if in.ID != "" {
				return errors.New(i18n.T("Lệnh này không còn nữa, có thể đã bị xóa ở máy khác."))
			}
			d.Commands = append(d.Commands, model.Command{Meta: model.Meta{ID: model.NewID()}})
			c = &d.Commands[len(d.Commands)-1]
		}
		c.HostID, c.GroupID = "", ""
		switch in.Scope {
		case "all":
		case "host":
			if in.HostID == "" {
				return errors.New(i18n.T("Hãy lưu host này trước, rồi lưu lệnh cho riêng nó."))
			}
			c.HostID = in.HostID
		case "group":
			h := find(d.Hosts, in.HostID)
			if h == nil || h.GroupID == "" {
				return errors.New(i18n.T("Host này không thuộc nhóm nào của bạn."))
			}
			c.GroupID = h.GroupID
		default:
			return errors.New("unknown scope")
		}
		c.Name, c.Text, c.Confirm = in.Name, in.Text, in.Confirm
		c.Touch()
		return nil
	})
}

func (a *App) DeleteCommand(id string) error {
	if strings.HasPrefix(id, inboxPrefix) {
		return errors.New(i18n.T("Lệnh này do người khác chia sẻ nên không sửa được."))
	}
	return a.store.Update(func(d *model.Data) error {
		if c := find(d.Commands, id); c != nil {
			c.Deleted = true
			c.Touch()
		}
		return nil
	})
}
