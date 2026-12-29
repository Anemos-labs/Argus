package providerlogin

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/mail"
	"unicode/utf8"
)

const maxLineBytes = 16 << 10

// Decode exactly one newline-terminated object with string values. Token
// decoding preserves repeated keys and enforces case-sensitive field names.
func readEvent(r *bufio.Reader, want string) (string, bool) {
	line, err := r.ReadSlice('\n')
	if err != nil || len(line) > maxLineBytes || !utf8.Valid(line) {
		return "", false
	}
	d := json.NewDecoder(bytes.NewReader(line))
	if tok, err := d.Token(); err != nil || tok != json.Delim('{') {
		return "", false
	}
	var event, address string
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return "", false
		}
		value, err := d.Token()
		s, ok := value.(string)
		if err != nil || !ok || s == "" {
			return "", false
		}
		switch key {
		case "event":
			if event != "" || s != want {
				return "", false
			}
			event = s
		case "url":
			if address != "" || want != "authorize" {
				return "", false
			}
			address = s
		default:
			return "", false
		}
	}
	if tok, err := d.Token(); err != nil || tok != json.Delim('}') {
		return "", false
	}
	_, err = d.Token()
	if err != io.EOF || event != want || want == "authorize" && address == "" {
		return "", false
	}
	return address, true
}

// A stalled UI cannot keep the adapter or its private files alive. A late
// answer has no channel back to the child and can never trigger installation.
func answer(ctx context.Context, ask func() (string, error)) string {
	if ctx.Err() != nil {
		return ""
	}
	replies := make(chan string, 1)
	go func() {
		value, err := ask()
		if err != nil {
			value = ""
		}
		replies <- value
	}()
	select {
	case <-ctx.Done():
		return ""
	case value := <-replies:
		return value
	}
}

// ValidEmail matches the email format accepted by the native adapter.
func ValidEmail(email string) bool {
	if len(email) == 0 || len(email) > 254 {
		return false
	}
	for i := range len(email) {
		if email[i] < '!' || email[i] > '~' {
			return false
		}
	}
	a, err := mail.ParseAddress(email)
	return err == nil && a.Name == "" && a.Address == email
}

func exchange(ctx context.Context, port int, p Prompts, out *bufio.Reader, in io.Writer) bool {
	address, ok := readEvent(out, "authorize")
	if !ok {
		return false
	}
	state, err := ValidateAuthorization(address, port)
	if err != nil {
		return false
	}
	send := json.NewEncoder(in)
	callback := answer(ctx, func() (string, error) { return p.Authorize(address) })
	if ValidateCallback(callback, port, state) != nil || ctx.Err() != nil ||
		send.Encode(struct {
			Callback string `json:"callback"`
		}{callback}) != nil {
		return false
	}
	if _, ok := readEvent(out, "confirm"); !ok {
		return false
	}
	email := answer(ctx, p.Confirm)
	if !ValidEmail(email) || ctx.Err() != nil ||
		send.Encode(struct {
			Email string `json:"email"`
		}{email}) != nil {
		return false
	}
	_, ok = readEvent(out, "saved")
	return ok
}
