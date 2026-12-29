package providerlogin

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const fixtureEmail = "operator@example.invalid"

func fixturePrompts(port int) Prompts {
	return Prompts{
		Authorize: func(raw string) (string, error) {
			if raw != authAddress(port) {
				return "", errors.New("unexpected fixture URL")
			}
			return callbackAddress(port), nil
		},
		Confirm: func() (string, error) { return fixtureEmail, nil },
		Install: func(string) error { return nil },
	}
}

func line(fields map[string]string) string {
	b, _ := json.Marshal(fields)
	return string(b) + "\n"
}

func TestStrictEventLines(t *testing.T) {
	for _, tc := range []struct{ want, raw string }{
		{"authorize", `{"event":"authorize"}`},
		{"authorize", `{"event":"authorize","url":""}`},
		{"authorize", `{"event":"authorize","url":"x","url":"y"}`},
		{"authorize", `{"event":"authorize","url":"x","token":"fixture"}`},
		{"authorize", `{"event":"authorize","URL":"x"}`},
		{"confirm", `{"event":"confirm","email":"fixture"}`},
		{"confirm", `{"event":"confirm","url":null}`},
		{"confirm", `{"event":"confirm","\u0065vent":"confirm"}`},
		{"confirm", `{"event":"saved"}`},
		{"confirm", `{"event":"confirm"}{}`},
		{"confirm", `{"event":"confirm"}bad`},
		{"confirm", `{"event":"confirm"`},
		{"confirm", `{"event":false}`},
		{"confirm", `{"event":{}}`},
		{"confirm", `[{"event":"confirm"}]`},
		{"confirm", `{"Event":"confirm"}`},
		{"confirm", `{"event":"confirm"}` + strings.Repeat(" ", maxLineBytes)},
		{"saved", `{"event":"saved","event":"saved"}`},
		{"saved", "\xff"},
		{"saved", ""},
	} {
		r := bufio.NewReaderSize(strings.NewReader(tc.raw+"\n"), maxLineBytes)
		if address, ok := readEvent(r, tc.want); ok || address != "" {
			t.Errorf("accepted invalid %s line", tc.want)
		}
	}
	r := bufio.NewReader(strings.NewReader(`{"event":"saved"}`))
	if _, ok := readEvent(r, "saved"); ok {
		t.Fatal("accepted unterminated event")
	}
}

func TestExchangeSendsOnlyValidatedAnswers(t *testing.T) {
	auth := line(map[string]string{"event": "authorize", "url": authAddress(fixturePort)})
	confirm := line(map[string]string{"event": "confirm"})
	saved := line(map[string]string{"event": "saved"})
	callbackLine := line(map[string]string{"callback": callbackAddress(fixturePort)})
	emailLine := line(map[string]string{"email": fixtureEmail})
	events := auth + confirm + saved
	answerErr := errors.New("synthetic message that must never be relayed")
	for _, tc := range []struct {
		name, events, sent string
		alter              func(*Prompts)
	}{
		{"complete", events, callbackLine + emailLine, nil},
		{"wrong order", confirm + auth + saved, "", nil},
		{"bad url", strings.ReplaceAll(events, "auth.openai.com", "other.invalid"), "", nil},
		{"no confirmation", auth + saved, callbackLine, nil},
		{"second authorization", auth + auth + saved, callbackLine, nil},
		{"no saved event", auth + confirm, callbackLine + emailLine, nil},
		{"bad callback", events, "", func(p *Prompts) {
			p.Authorize = func(string) (string, error) { return callbackAddress(fixturePort + 1), nil }
		}},
		{"authorization error", events, "", func(p *Prompts) {
			p.Authorize = func(string) (string, error) { return callbackAddress(fixturePort), answerErr }
		}},
		{"confirmation error", events, callbackLine, func(p *Prompts) {
			p.Confirm = func() (string, error) { return fixtureEmail, answerErr }
		}},
		{"bad email", events, callbackLine, func(p *Prompts) {
			p.Confirm = func() (string, error) { return fixtureEmail + "\r\n", nil }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := fixturePrompts(fixturePort)
			if tc.alter != nil {
				tc.alter(&p)
			}
			var input bytes.Buffer
			ok := exchange(t.Context(), fixturePort, p, bufio.NewReader(strings.NewReader(tc.events)), &input)
			if ok != (tc.name == "complete") || input.String() != tc.sent {
				t.Fatal("unexpected exchange result or data relayed beyond the expected fields")
			}
		})
	}
}

func TestConfirmUsesPlainAddressOnly(t *testing.T) {
	for _, bad := range []string{"", "operator", "a@b\x00", " <" + fixtureEmail + ">", "a@b,other@example.invalid",
		"Name <" + fixtureEmail + ">", fixtureEmail + " ", strings.Repeat("a", 255) + "@example.invalid"} {
		if ValidEmail(bad) {
			t.Error("accepted non-plain or oversized address")
		}
	}
}
