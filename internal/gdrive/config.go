package gdrive

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"

	"termipug/internal/i18n"
)

// The whole folder is embedded so that the build works without
// oauth_client.json: README.txt is always there.
//
//go:embed client
var clientFS embed.FS

type oauthConfig struct {
	ClientID string `json:"client_id"`
	// ClientSecret of a Desktop client ships inside the exe. Google does not
	// treat it as confidential; PKCE is what protects the login.
	ClientSecret string `json:"client_secret"`
}

// loadConfig reads the JSON downloaded from Google Cloud. It returns nil and
// an error matching ErrNotConfigured when there is no usable client.
func loadConfig(fsys fs.FS) (*oauthConfig, error) {
	raw, err := fs.ReadFile(fsys, "client/oauth_client.json")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotConfigured
	}
	var doc struct {
		Installed *oauthConfig `json:"installed"`
	}
	if err == nil {
		err = json.Unmarshal(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")), &doc)
	}
	if err != nil || doc.Installed == nil || doc.Installed.ClientID == "" {
		return nil, withKind(ErrNotConfigured, i18n.Error("File oauth_client.json không đúng. Hãy tải lại file JSON của OAuth client loại Desktop app rồi build lại Termipug."))
	}
	return doc.Installed, nil
}
