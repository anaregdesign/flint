package mail

import (
	"bytes"
	"io"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/server/internal/identity"
)

func TestTranslatedMessage(t *testing.T) {
	smtp := &SMTP{issuer: "https://id.example", from: "flint@example.org", defaultDisplayName: "Example ID"}
	expires := time.Date(2030, 1, 1, 17, 0, 0, 0, time.FixedZone("JST", 9*60*60))
	for _, purpose := range []string{"signup", "email", "recovery", "changed", "replaced",
		"key-added", "key-removed", "recovery-locked", "recovery-unlocked"} {
		m := identity.Message{Purpose: purpose, Address: "user@example.net", Deadline: expires}
		link := purpose == "signup" || purpose == "email" || purpose == "recovery"
		if link {
			m.Token = identity.Random()
		}
		for _, tc := range []struct{ language, signup, expiry string }{
			{"ja", "メールアドレスを確認してください", "心当たり"},
			{"en", "Confirm your email", "Expires"},
			{"es", "Confirma tu correo electrónico", "Este enlace caduca"},
			{"fr", "Confirmez votre adresse e-mail", "Ce lien expire"},
			{"", "Confirm your email", "Expires"},
		} {
			m.Language = tc.language
			data, err := smtp.render(m)
			if err != nil {
				t.Fatal(err)
			}
			message, err := mail.ReadMessage(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if message.Header.Get("To") != m.Address || message.Header.Get("Content-Transfer-Encoding") != "quoted-printable" {
				t.Fatal("invalid mail headers")
			}
			subject, err := new(mime.WordDecoder).DecodeHeader(message.Header.Get("Subject"))
			if err != nil || subject == "" || (purpose == "signup" && subject != tc.signup) ||
				(tc.language != "" && tc.language != "en" && subject == translations["en"].subjects[purpose]) {
				t.Fatalf("subject %s %s %q", purpose, tc.language, subject)
			}
			b, err := io.ReadAll(quotedprintable.NewReader(message.Body))
			if err != nil {
				t.Fatal(err)
			}
			body := string(b)
			if !link && tc.language != "" && !strings.Contains(body, translations[tc.language].alert) {
				t.Fatal("security notice missing localized contact instructions")
			}
			if !strings.Contains(body, subject) || strings.Contains(body, "https://") != link {
				t.Fatal("incorrect message content")
			}
			if link && (!strings.Contains(body, smtp.issuer+"/verify-email?purpose="+purpose+"#token="+m.Token+"\r\n") || !strings.Contains(body, "2030-01-01T08:00:00Z") || !strings.Contains(body, tc.expiry)) {
				t.Fatal("link or expiry changed")
			}
		}
	}
	if _, err := smtp.render(identity.Message{Purpose: "replaced", Token: "invalid"}); err == nil {
		t.Fatal("unexpected authorization link")
	}
}

func TestServiceNameInFromHeader(t *testing.T) {
	smtp := &SMTP{from: "noreply@example.org", defaultDisplayName: "Initial ID"}
	for _, name := range []string{"", "テストサービス", "ID, \"Friends\" <other@example.net>", "🦊 ID", strings.Repeat("海", 64)} {
		data, err := smtp.render(identity.Message{Purpose: "replaced", Address: "user@example.org", DisplayName: name})
		if err != nil {
			t.Fatal(err)
		}
		m, err := mail.ReadMessage(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		addresses, err := m.Header.AddressList("From")
		want := name
		if want == "" {
			want = smtp.defaultDisplayName
		}
		if err != nil || len(addresses) != 1 || addresses[0].Name != want || addresses[0].Address != smtp.from {
			t.Fatalf("malformed sender for %q: %v", name, err)
		}
	}
	if _, err := smtp.render(identity.Message{Purpose: "replaced", DisplayName: "x\r\nBcc: other@example.org"}); err != identity.ErrInvalid {
		t.Fatal("sender injection")
	}
}
