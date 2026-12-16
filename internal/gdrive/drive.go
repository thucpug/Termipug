package gdrive

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/mail"
	"net/textproto"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"termipug/internal/i18n"
)

// Kinds of files, stored in the private appProperties of each file.
const (
	KindVault = "vault"
	KindShare = "share"

	// VaultFileName is what the user sees in Drive.
	VaultFileName = "Termipug vault.tpv"

	kindProperty = "termipug"
)

// ShareFileName is the name in Drive of the file that shares a group.
func ShareFileName(group string) string { return "Termipug - " + group }

const fileFields = "id,name,headRevisionId,md5Checksum,version,modifiedTime,createdTime,trashed,ownedByMe,capabilities(canEdit)"

// File is one file in Drive.
type File struct {
	ID, Name string
	Revision string // changes whenever the content does
	Modified time.Time
	CanEdit  bool // this account may change the content
}

type fileResource struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	HeadRevisionID string    `json:"headRevisionId"`
	MD5Checksum    string    `json:"md5Checksum"`
	Version        string    `json:"version"`
	ModifiedTime   time.Time `json:"modifiedTime"`
	CreatedTime    time.Time `json:"createdTime"`
	Trashed        bool      `json:"trashed"`
	OwnedByMe      bool      `json:"ownedByMe"`
	Capabilities   struct {
		CanEdit bool `json:"canEdit"`
	} `json:"capabilities"`
}

func (r fileResource) file() *File {
	// Readers of somebody else's file may not be given headRevisionId.
	// version is the last resort: it also moves on metadata changes.
	rev := r.HeadRevisionID
	if rev == "" && r.MD5Checksum != "" {
		rev = "md5-" + r.MD5Checksum
	}
	if rev == "" {
		rev = "v-" + r.Version
	}
	return &File{ID: r.ID, Name: r.Name, Revision: rev, Modified: r.ModifiedTime, CanEdit: r.Capabilities.CanEdit}
}

var errBadReply = i18n.Error("Google Drive trả lời không đúng dạng. Hãy thử lại sau.")

// parseFile treats a file in the trash as gone.
func parseFile(body []byte) (*File, error) {
	var r fileResource
	if json.Unmarshal(body, &r) != nil || r.ID == "" {
		return nil, errBadReply
	}
	if r.Trashed {
		return nil, ErrNotFound
	}
	return r.file(), nil
}

// File ids also come from share codes typed by the user, so they are checked
// before they become part of a URL.
var idPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{5,200}$`)

func validID(id string) bool { return idPattern.MatchString(id) }

func (c *Client) fileURL(base, id, suffix, query string) (string, error) {
	if !validID(id) {
		return "", ErrNotFound
	}
	return base + "/files/" + id + suffix + "?" + query, nil
}

// FindVault returns the vault file of this account, nil if there is none. Two
// computers may have created one each; every computer then settles on the
// oldest.
func (c *Client) FindVault(ctx context.Context) (*File, error) {
	var all []fileResource
	page := ""
	for range 20 {
		q := url.Values{
			"q":        {"appProperties has { key='" + kindProperty + "' and value='" + KindVault + "' } and trashed = false and 'me' in owners"},
			"orderBy":  {"createdTime"},
			"pageSize": {"100"},
			"fields":   {"nextPageToken,files(" + fileFields + ")"},
		}
		if page != "" {
			q.Set("pageToken", page)
		}
		res, err := c.call(ctx, request{method: "GET", url: c.ep.api + "/files?" + q.Encode()})
		if err != nil {
			return nil, err
		}
		var list struct {
			NextPageToken string         `json:"nextPageToken"`
			Files         []fileResource `json:"files"`
		}
		if json.Unmarshal(res.body, &list) != nil {
			return nil, errBadReply
		}
		for _, f := range list.Files {
			if f.ID != "" && f.OwnedByMe && !f.Trashed {
				all = append(all, f)
			}
		}
		// Drive may return an empty page that is not the last one.
		if page = list.NextPageToken; page == "" {
			break
		}
	}
	if len(all) == 0 {
		return nil, nil
	}
	return slices.MinFunc(all, func(a, b fileResource) int {
		return cmp.Or(a.CreatedTime.Compare(b.CreatedTime), cmp.Compare(a.ID, b.ID))
	}).file(), nil
}

// Create uploads a new file. kind is KindVault or KindShare.
func (c *Client) Create(ctx context.Context, name string, kind string, data []byte) (*File, error) {
	if kind != KindVault && kind != KindShare {
		return nil, errors.New("gdrive: unknown file kind")
	}
	if len(data) > maxFileSize {
		return nil, ErrTooLarge
	}
	// With an id chosen up front, a retry after a lost answer is refused as
	// a conflict instead of making a second file.
	res, err := c.call(ctx, request{method: "GET", url: c.ep.api + "/files/generateIds?count=1&space=drive&type=files"})
	if err != nil {
		return nil, err
	}
	var gen struct {
		IDs []string `json:"ids"`
	}
	if json.Unmarshal(res.body, &gen) != nil || len(gen.IDs) != 1 || !validID(gen.IDs[0]) {
		return nil, errBadReply
	}
	id := gen.IDs[0]

	fields := map[string]any{
		"id":            id,
		"name":          name,
		"mimeType":      "application/octet-stream",
		"appProperties": map[string]string{kindProperty: kind},
	}
	if kind == KindShare {
		fields["writersCanShare"] = false // only the owner invites
	}
	meta, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for _, part := range []struct {
		typ  string
		data []byte
	}{{"application/json; charset=UTF-8", meta}, {"application/octet-stream", data}} {
		w, err := mw.CreatePart(textproto.MIMEHeader{"Content-Type": {part.typ}})
		if err != nil {
			return nil, err
		}
		w.Write(part.data) // a bytes.Buffer does not fail
	}
	mw.Close()

	res, err = c.call(ctx, request{
		method:      "POST",
		url:         c.ep.upload + "/files?uploadType=multipart&fields=" + fileFields,
		contentType: "multipart/related; boundary=" + mw.Boundary(),
		body:        body.Bytes(),
	}, http.StatusConflict)
	if err != nil {
		return nil, err
	}
	if res.status == http.StatusConflict {
		return c.Stat(ctx, id)
	}
	return parseFile(res.body)
}

// Download returns the content and the metadata read just before it. If the
// file changes in between, the revision is older than the content, so the next
// comparison sees a change and downloads again: nothing is missed.
func (c *Client) Download(ctx context.Context, id string) (data []byte, f *File, err error) {
	if f, err = c.Stat(ctx, id); err != nil {
		return nil, nil, err
	}
	u, err := c.fileURL(c.ep.api, id, "", "alt=media")
	if err != nil {
		return nil, nil, err
	}
	res, err := c.call(ctx, request{method: "GET", url: u, limit: maxFileSize})
	if err != nil {
		return nil, nil, err
	}
	return res.body, f, nil
}

// Update replaces the content. Google documents this kind of upload for files
// up to 5 MB, far more than a vault needs.
func (c *Client) Update(ctx context.Context, id string, data []byte) (*File, error) {
	if len(data) > maxFileSize {
		return nil, ErrTooLarge
	}
	u, err := c.fileURL(c.ep.upload, id, "", "uploadType=media&fields="+fileFields)
	if err != nil {
		return nil, err
	}
	res, err := c.call(ctx, request{method: "PATCH", url: u, contentType: "application/octet-stream", body: data})
	if err != nil {
		return nil, err
	}
	return parseFile(res.body)
}

// Stat returns the metadata; ErrNotFound also for a file in the trash.
func (c *Client) Stat(ctx context.Context, id string) (*File, error) {
	u, err := c.fileURL(c.ep.api, id, "", "fields="+fileFields)
	if err != nil {
		return nil, err
	}
	res, err := c.call(ctx, request{method: "GET", url: u})
	if err != nil {
		return nil, err
	}
	return parseFile(res.body)
}

// Delete removes the file for good, without the trash. ErrNotFound if it is
// already gone.
func (c *Client) Delete(ctx context.Context, id string) error {
	u, err := c.fileURL(c.ep.api, id, "", "")
	if err != nil {
		return err
	}
	_, err = c.call(ctx, request{method: "DELETE", url: u})
	return err
}

func role(canEdit bool) string {
	if canEdit {
		return "writer"
	}
	return "reader"
}

// SetRole changes what a recipient may do.
func (c *Client) SetRole(ctx context.Context, id, permissionID string, canEdit bool) error {
	if !validID(permissionID) {
		return ErrNotFound
	}
	u, err := c.fileURL(c.ep.api, id, "/permissions/"+permissionID, "fields=id")
	if err != nil {
		return err
	}
	body, err := json.Marshal(map[string]string{"role": role(canEdit)})
	if err != nil {
		return err
	}
	_, err = c.call(ctx, request{method: "PATCH", url: u, contentType: "application/json", body: body})
	return err
}

// ShareWith lets email read or also change the file and has Google send the notification
// mail. Sharing twice with the same person returns the same permission id.
func (c *Client) ShareWith(ctx context.Context, id, email string, canEdit bool) (permissionID string, err error) {
	email = strings.TrimSpace(email)
	if !validEmail(email) {
		return "", errors.New(i18n.T("Email không hợp lệ. Hãy nhập dạng ten@gmail.com."))
	}
	if strings.EqualFold(email, c.Email()) {
		return "", errors.New(i18n.T("Đây là email của chính bạn. Hãy nhập email của người nhận."))
	}
	u, err := c.fileURL(c.ep.api, id, "/permissions", "sendNotificationEmail=true&fields=id")
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(map[string]string{"type": "user", "role": role(canEdit), "emailAddress": email})
	if err != nil {
		return "", err
	}
	res, err := c.call(ctx, request{method: "POST", url: u, contentType: "application/json", body: body})
	if err != nil {
		return "", err
	}
	var p struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(res.body, &p) != nil || p.ID == "" {
		return "", errBadReply
	}
	return p.ID, nil
}

// Revoke removes a permission. One that is already gone is fine.
func (c *Client) Revoke(ctx context.Context, id, permissionID string) error {
	if !validID(permissionID) {
		return ErrNotFound
	}
	u, err := c.fileURL(c.ep.api, id, "/permissions/"+permissionID, "")
	if err != nil {
		return err
	}
	_, err = c.call(ctx, request{method: "DELETE", url: u}, http.StatusNotFound)
	return err
}

func validEmail(s string) bool {
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s || len(s) > 254 {
		return false
	}
	domain := s[strings.LastIndexByte(s, '@')+1:]
	dot := strings.LastIndexByte(domain, '.')
	return dot > 0 && dot < len(domain)-1 && !strings.ContainsAny(s, " \t\"")
}
