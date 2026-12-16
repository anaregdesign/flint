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
	for _, purpose := range []string{"signup", "email", "recovery", "changed", "replaced"} {
		m := identity.Message{Purpose: purpose, Address: "user@example.net", Deadline: expires}
		link := purpose != "changed" && purpose != "replaced"
		if link {
			m.Token = identity.Random()
		}
		for _, language := range []string{"ja", "en", ""} {
			m.Language = language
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
			if err != nil || subject == "" || (strings.ContainsAny(subject, "アパメ") != (language == "ja")) {
				t.Fatalf("subject %s %s %q", purpose, language, subject)
			}
			b, err := io.ReadAll(quotedprintable.NewReader(message.Body))
			if err != nil {
				t.Fatal(err)
			}
			body := string(b)
			if !strings.Contains(body, subject) || strings.Contains(body, "https://") != link {
				t.Fatal("incorrect message content")
			}
			if link && (!strings.Contains(body, smtp.issuer+"/verify-email?purpose="+purpose+"#token="+m.Token+"\r\n") || !strings.Contains(body, "2030-01-01T08:00:00Z") || (strings.Contains(body, "心当たり") != (language == "ja"))) {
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
