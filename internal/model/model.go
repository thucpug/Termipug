// Package model holds the data types shared by every Termipug package.
// It has no behaviour beyond small helpers and imports nothing from the project.
package model

import (
	"crypto/rand"
	"encoding/hex"
	"slices"
	"time"
)

// AuthKind says how a host is logged in to.
type AuthKind string

const (
	AuthPassword AuthKind = "password" // Host.Password
	AuthMachine  AuthKind = "machine"  // the ~/.ssh key of this computer
	AuthVault    AuthKind = "vault"    // Key with ID == Host.KeyID
)

// Meta is embedded in every record that syncs. Merging is last-write-wins per
// record on UpdatedAt; Deleted records stay as tombstones so they do not return.
type Meta struct {
	ID        string `json:"id"`
	UpdatedAt int64  `json:"updatedAt"` // Unix milliseconds
	Deleted   bool   `json:"deleted,omitempty"`
}

// Touch marks the record as changed now.
func (m *Meta) Touch() { m.UpdatedAt = time.Now().UnixMilli() }

// GetMeta lets generic code (merge) reach the embedded Meta.
func (m Meta) GetMeta() Meta { return m }

type Host struct {
	Meta
	Name        string   `json:"name"`
	Addr        string   `json:"addr"` // IP or domain, no port
	Port        int      `json:"port"`
	User        string   `json:"user"`
	GroupID     string   `json:"groupId,omitempty"` // the first group; use Groups and SetGroups
	MoreGroups  []string `json:"moreGroups,omitempty"`
	Auth        AuthKind `json:"auth"`
	Password    string   `json:"password,omitempty"`
	KeyID       string   `json:"keyId,omitempty"`
	OS          string   `json:"os,omitempty"`       // distro id: ubuntu, debian, almalinux, rocky, centos, ...
	OSManual    bool     `json:"osManual,omitempty"` // true: the user picked OS, do not overwrite
	Note        string   `json:"note,omitempty"`
	LegacyAlgos bool     `json:"legacyAlgos,omitempty"`

	// For hosts in shared groups, see app_team.go.
	ConnAt       int64  `json:"connAt,omitempty"`   // last change of address or login, Unix ms
	EditedBy     string `json:"editedBy,omitempty"` // who made that change
	EditedAt     int64  `json:"editedAt,omitempty"`
	AddedBy      string `json:"addedBy,omitempty"`      // not the owner of the group
	PrevPassword string `json:"prevPassword,omitempty"` // before somebody changed it
	ExpiresAt    string `json:"expiresAt,omitempty"`    // rental end as a calendar date "2006-01-02"; empty = unknown
}

// Groups returns the ids of all groups the host is in.
func (h Host) Groups() []string {
	if h.GroupID == "" {
		return nil
	}
	return append([]string{h.GroupID}, h.MoreGroups...)
}

// InGroup tells whether the host is in the group.
func (h Host) InGroup(id string) bool {
	return id != "" && (h.GroupID == id || slices.Contains(h.MoreGroups, id))
}

// SetGroups replaces the groups of the host. Empty and repeated ids are dropped.
func (h *Host) SetGroups(ids []string) {
	h.GroupID, h.MoreGroups = "", nil
	for _, id := range ids {
		switch {
		case id == "" || h.InGroup(id):
		case h.GroupID == "":
			h.GroupID = id
		default:
			h.MoreGroups = append(h.MoreGroups, id)
		}
	}
}

type Group struct {
	Meta
	Name string `json:"name"`
}

// Key is a private key stored inside the vault.
type Key struct {
	Meta
	Name        string `json:"name"`
	Type        string `json:"type"`    // ssh-ed25519, ssh-rsa, ...
	Private     string `json:"private"` // OpenSSH PEM
	Passphrase  string `json:"passphrase,omitempty"`
	Public      string `json:"public"`             // authorized_keys line
	Fingerprint string `json:"fingerprint"`        // SHA256:...
	Personal    bool   `json:"personal,omitempty"` // the ~/.ssh key of a computer: never shared with others
}

// Command is a saved command. Without HostID and GroupID it is for every host.
type Command struct {
	Meta
	Name    string `json:"name"`
	Text    string `json:"text"`
	Confirm bool   `json:"confirm,omitempty"` // ask before running it
	GroupID string `json:"groupId,omitempty"`
	HostID  string `json:"hostId,omitempty"` // also the id of a received or local (WSL) host
}

// KnownHost is one trusted host key. ID is Addr + " " + Type, so a host may
// have several trusted key types.
type KnownHost struct {
	Meta
	Addr        string `json:"addr"` // host:port
	Type        string `json:"type"`
	Key         string `json:"key"` // base64 of the wire-format public key
	Fingerprint string `json:"fingerprint"`
	AddedAt     int64  `json:"addedAt"`
}

// Share is a group this user shares out. ID == Group.ID.
type Share struct {
	Meta
	FileID     string      `json:"fileId"`
	Owner      string      `json:"owner,omitempty"` // Google account holding the file
	Key        []byte      `json:"key"`             // 32 random bytes encrypting the shared file
	Recipients []Recipient `json:"recipients"`
	OldKey     []byte      `json:"oldKey,omitempty"` // the key before, until the file is written with the new one
	Picked     bool        `json:"picked,omitempty"` // Picks counts; before, every host was shared
	Picks      []Pick      `json:"picks,omitempty"`
}

// Pick is a host the owner has ticked for sharing.
type Pick struct {
	HostID string `json:"hostId"`
	At     int64  `json:"at"`
}

type Recipient struct {
	Email        string `json:"email"`
	PermissionID string `json:"permissionId"`
	AddedAt      int64  `json:"addedAt"`
	CanEdit      bool   `json:"canEdit,omitempty"` // the role on Drive: writer, not reader
}

// Inbox is a group somebody shared with this user. Read-only.
type Inbox struct {
	Meta
	FileID    string       `json:"fileId"`
	Key       []byte       `json:"key"`
	Payload   SharePayload `json:"payload"`
	FetchedAt int64        `json:"fetchedAt"`
	CanEdit   bool         `json:"canEdit,omitempty"` // the role on Drive
}

// SharePayload is the plaintext of a shared file. Hosts and Keys are merged per
// record, deleted ones included. The rest is written by the owner alone and the
// version with the highest OwnerAt counts.
type SharePayload struct {
	GroupName  string      `json:"groupName"`
	Owner      string      `json:"owner"`
	Hosts      []Host      `json:"hosts"`
	Keys       []Key       `json:"keys"`
	KnownHosts []KnownHost `json:"knownHosts"`
	Commands   []Command   `json:"commands,omitempty"`
	OwnerAt    int64       `json:"ownerAt,omitempty"`
}

type Settings struct {
	UpdatedAt    int64  `json:"updatedAt"`
	FontFamily   string `json:"fontFamily"`
	FontSize     int    `json:"fontSize"`
	TermTheme    string `json:"termTheme,omitempty"`   // empty = Termipug's own colours
	NoSuggest    bool   `json:"noSuggest,omitempty"`   // turns command suggestions off
	NoHighlight  bool   `json:"noHighlight,omitempty"` // leaves addresses and errors uncoloured
	NoStats      bool   `json:"noStats,omitempty"`     // hides CPU, RAM and disk use of the VPS
	CopyOnSelect bool   `json:"copyOnSelect"`
	LogOutput    bool   `json:"logOutput"`
	LogKeepDays  int    `json:"logKeepDays"`          // 0 = keep forever
	GroupOrder   string `json:"groupOrder,omitempty"` // group ids joined by commas; the rest follow by name
}

// DefaultSettings has UpdatedAt 0, so any saved settings win a merge.
func DefaultSettings() Settings {
	return Settings{FontFamily: "Cascadia Mono", FontSize: 15, CopyOnSelect: true, LogOutput: true, LogKeepDays: 90}
}

// Data is everything inside the vault.
type Data struct {
	Hosts      []Host      `json:"hosts"`
	Groups     []Group     `json:"groups"`
	Keys       []Key       `json:"keys"`
	KnownHosts []KnownHost `json:"knownHosts"`
	Shares     []Share     `json:"shares"`
	Inboxes    []Inbox     `json:"inboxes"`
	Commands   []Command   `json:"commands,omitempty"`
	Settings   Settings    `json:"settings"`
}

// NewID returns 16 random bytes as hex.
func NewID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
