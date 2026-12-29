package providerstore

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

const maxProfile = 128 << 10

// readProfile is confined to the caller's isolated adapter output. Source
// and destination can be different mounts. Read only a bounded regular file
// and verify its identity both at open and after the read.
func (t target) readProfile() ([]byte, error) {
	root, err := t.open()
	if err != nil {
		return nil, errProfile
	}
	defer root.Close()
	want, err := checkedFile(root, profileName)
	if err != nil || want == nil || want.Size() <= 0 || want.Size() > maxProfile {
		return nil, errProfile
	}
	f, err := root.OpenFile(profileName, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errProfile
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !privateFile(fi) || !os.SameFile(fi, want) || fi.Size() != want.Size() {
		return nil, errProfile
	}
	data := make([]byte, want.Size())
	var extra [1]byte
	_, readErr := io.ReadFull(f, data)
	_, tailErr := f.Read(extra[:])
	if readErr != nil || tailErr != io.EOF || !unchanged(root, profileName, want) || !validProfile(data) {
		clear(data)
		return nil, errProfile
	}
	return data, nil
}

// Match the connection emitted by Sleipnir v1.22.2 internal/chatgptauth.Login.
// Only the native adapter confirms the account. This checks file structure
// and never exchanges, decodes, authenticates or refreshes individual tokens.
// Exact field names and token types prevent duplicate or aliased JSON fields.
func validProfile(data []byte) bool {
	if len(data) > maxProfile || !utf8.Valid(data) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if !delimiter(d, '{') {
		return false
	}
	var saved time.Time
	var expiry int64
	seen := make(map[string]bool)
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok || seen[name] {
			return false
		}
		seen[name] = true
		value, err := d.Token()
		if err != nil {
			return false
		}
		switch name {
		case "version":
			if value != json.Number("1") {
				return false
			}
		case "host_id", "client_id", "subject", "access_token", "refresh_token", "id_token":
			if !profileText(value, false) {
				return false
			}
		case "email", "name":
			if !profileText(value, true) {
				return false
			}
		case "saved_at":
			text, ok := value.(string)
			saved, err = time.Parse(time.RFC3339Nano, text)
			if !ok || err != nil || saved.IsZero() {
				return false
			}
		case "expires_at_ms":
			n, ok := value.(json.Number)
			expiry, err = n.Int64()
			if !ok || err != nil || expiry <= 0 {
				return false
			}
		case "scopes":
			if value != json.Delim('[') {
				return false
			}
			for count := 0; d.More(); count++ {
				scope, err := d.Token()
				if err != nil || count >= 256 || !profileText(scope, false) {
					return false
				}
			}
			if !delimiter(d, ']') {
				return false
			}
		default:
			return false
		}
	}
	for _, field := range [...]string{"version", "host_id", "client_id", "subject", "saved_at", "expires_at_ms", "access_token", "refresh_token", "id_token"} {
		if !seen[field] {
			return false
		}
	}
	if !delimiter(d, '}') || expiry <= saved.UnixMilli() {
		return false
	}
	_, err := d.Token()
	return err == io.EOF
}

func delimiter(d *json.Decoder, want json.Delim) bool {
	t, err := d.Token()
	return err == nil && t == want
}

func profileText(token json.Token, human bool) bool {
	text, ok := token.(string)
	if !ok || strings.TrimSpace(text) == "" || strings.IndexFunc(text, unicode.IsControl) >= 0 {
		return false
	}
	return human || strings.IndexFunc(text, unicode.IsSpace) < 0
}
