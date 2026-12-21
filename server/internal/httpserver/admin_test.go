package httpserver_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/teststore"
	"github.com/anaregdesign/flint/server/internal/httpserver"
)

func adminApp(t *testing.T, s *identity.Service) http.Handler {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<main></main>"), 0600); err != nil {
		t.Fatal(err)
	}
	provider := browserProvider(t, s)
	h, err := httpserver.New(s, provider, dir, "only-on-the-operator-channel", "read-metrics")
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestLanguageResolution(t *testing.T) {
	s := service(t)
	app := adminApp(t, s)
	for _, tc := range []struct{ header, cookie, want string }{
		{"", "", "en"}, {"ja-JP", "", "ja"}, {"en;q=0.75, JA-JP;q=0.9", "", "ja"},
		{"de, ja-JP;q=0.7, en;q=0.5", "", "ja"}, {"ja;q=0", "", "en"},
		{"FR-ca, ja-JP;q=0.7, en;q=0.5", "", "fr"}, {"es-419, fr", "", "es"},
		{"es;q=0, fr;q=0.3", "", "fr"}, {"de", "es", "es"}, {"es", "fr", "fr"},
		{"es", "fr-FR", "es"}, {"es;q=.5, fr;q=0", "FR", "en"},
		{"*, ja;q=0.002, en;q=0.001", "", "ja"}, {"en;q=1.0,ja", "", "en"},
		{"ja, en", "", "ja"}, {"JA;q=1.1, ja;q=.9, ja;q=0.9999, ja-", "", "en"},
		{"ja", "en", "en"}, {"en", "ja", "ja"}, {"ja", "EN", "ja"}, {"ja", "ja-JP", "ja"},
	} {
		req := httptest.NewRequest("GET", s.Issuer+"/api/language", nil)
		req.Header.Set("Accept-Language", tc.header)
		if tc.cookie != "" {
			req.AddCookie(&http.Cookie{Name: "flint-language", Value: tc.cookie})
		}
		res := httptest.NewRecorder()
		app.ServeHTTP(res, req)
		if res.Code != 200 || res.Header().Get("Cache-Control") != "no-store" || strings.TrimSpace(res.Body.String()) != fmt.Sprintf(`{"language":"%s"}`, tc.want) {
			t.Errorf("%+v: %s", tc, res.Body.String())
		}
	}
}

// An unresolved write cannot be replayed automatically or acknowledged.
type uncertainAppearanceStore struct {
	identity.Store
	attempts int
}

func (s *uncertainAppearanceStore) Apply(ctx context.Context, batch []identity.Change) error {
	for _, op := range batch {
		if op.Key == "appearance" && op.Kind == "put" {
			s.attempts++
			return identity.ErrUnknown
		}
	}
	return s.Store.Apply(ctx, batch)
}

func TestConsoleBoundary(t *testing.T) {
	s := service(t)
	app := adminApp(t, s)
	seed := s.Begin(t.Context())
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	proof, smtpProof, termsProof := identity.Random(), identity.Random(), identity.Random()
	principal := func(admin bool) (id, raw string) {
		id, raw = identity.Random(), identity.Random()
		a := identity.Account{ID: id, Admin: admin, Email: fmt.Sprintf("member%t@example.org", admin), Status: "active", Revision: identity.Random(), Keys: []identity.Credential{{ID: "private-credential-handle", Data: json.RawMessage(`{}`)}}}
		now := s.Now()
		sess := identity.Session{ID: identity.Key("session", raw), AccountID: id, History: s.History, AuthTime: now, LastActivity: now, Idle: s.Idle, Lifetime: s.Lifetime}
		check(seed.Create(identity.Key("account", id), a, time.Time{}))
		check(seed.Create(sess.ID, sess, now.Add(s.Idle)))
		if admin {
			expiry := now.Add(s.ProofTTL)
			for _, token := range []string{proof, smtpProof, termsProof} {
				check(seed.Create(identity.Key("proof", token), map[string]any{
					"Account": id, "Purpose": "reauth", "History": s.History, "Session": sess.ID, "Revision": a.Revision, "Expires": expiry,
				}, expiry))
			}
		}
		return id, raw
	}
	adminID, admin := principal(true)
	userID, user := principal(false)
	check(seed.Audit(adminID, userID, "promote"))
	check(seed.Commit())
	request := func(path, sid, body string, status int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		req := httptest.NewRequest(method, s.Issuer+path, strings.NewReader(body))
		req.Header.Set("Origin", s.Issuer)
		req.Header.Set("Content-Type", "application/json")
		if sid != "" {
			req.AddCookie(&http.Cookie{Name: identity.SessionCookie, Value: sid})
		}
		res := httptest.NewRecorder()
		app.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("%s: got %d, want %d", path, res.Code, status)
		}
		b := res.Body.String()
		for _, value := range []string{adminID, userID, admin, user, proof, smtpProof, termsProof, "only-on-the-operator-channel", "browser-fixture", identity.Digest([]byte("browser-fixture")), "discard-this-input", "BEGIN PRIVATE KEY", "BEGIN CERTIFICATE"} {
			if strings.Contains(b, value) {
				t.Fatalf("%s leaked restricted data", path)
			}
		}
		if strings.HasPrefix(path, "/api/admin/") && strings.Contains(b, "private-credential-handle") {
			t.Fatal("exposed credential")
		}
		return b
	}
	for _, path := range []string{"/setup", "/admin", "/admin/users/any", "/admin/clients", "/admin/keys", "/admin/mail", "/admin/smtp", "/admin/terms", "/admin/administrators", "/admin/system", "/admin/audit"} {
		request(path, "", "", 200)
	}
	request("/__setup", "", "", 404)
	const read = "/api/admin/read"
	const change = "/api/admin/change"
	const clients = "/api/admin/clients"
	const overview = `{"view":"overview"}`
	request(read, "", overview, 401)
	request(read, user, overview, 403)
	request(clients, user, "", 403)
	request(clients, admin, `{"action":"disable","client_id":"journal"}`, 401)
	request(read, admin, `{"view":"users","VIEW":"system"}`, 400)
	request(change, user, `{"action":"discard-this-input","account":"discard-this-input"}`, 403)
	request(change, admin, `{"action":"suspend","account":"discard-this-input"}`, 401)
	request(change, admin, `{"action":"delete","admin":true}`, 400)
	request("/operator", admin, `{"action":"audit"}`, 403)
	expect := func(value string, matches ...string) {
		t.Helper()
		for _, m := range matches {
			if !strings.Contains(value, m) {
				t.Fatalf("missing %s", m)
			}
		}
	}
	expect(request("/api/account", admin, "", 200), identity.AccountRef(adminID))
	expect(request(clients, admin, "", 200), "journal", "browser")
	check(s.RequestLink(t.Context(), "signup", "private-recipient@example.org", "", ""))
	const mail = `{"view":"mail"}`
	request(read, user, mail, 403)
	pending := request(read, admin, mail, 200)
	expect(pending, `"topic":"mail.auth"`, `"publication_state":"pending"`, `"purpose":"signup"`, `"deadline":`)
	keys, err := s.Store.Expired(t.Context(), s.Now().Add(time.Second), 128)
	check(err)
	var mailRef identity.JobRef
	for _, key := range keys {
		if strings.HasPrefix(key, "mail-") {
			mailRef, err = teststore.Admit(t.Context(), s, key)
			check(err)
			break
		}
	}
	if mailRef.PublicationID == "" || strings.Contains(pending, "publication_id") {
		t.Fatal("invalid admission fixture or premature publication ID")
	}
	rows := request(read, admin, mail, 200)
	expect(rows, `"publication_state":"accepted"`, `"publication_id":"`+mailRef.PublicationID+`"`)
	request(change, admin, fmt.Sprintf(`{"action":"retry-mail","id":%q,"proof":%q}`, mailRef.Key, proof), 400)
	if request(read, admin, mail, 200) != rows {
		t.Fatal("rejected manual retry changed mail")
	}
	stats := request(read, admin, overview, 200)
	expect(stats, `"enabled_clients":1`, `"flashlight_ready":true`, `"mail_pending":1`)
	system := request(read, admin, `{"view":"system"}`, 200)
	expect(system, `"smtp_status":"unknown"`, `"rp_id":"localhost"`)
	for _, forbidden := range []string{"private-recipient", "retry_interval", "mail_failed", "oldest_due_seconds", "retryable", "next_attempt", "attempts", mailRef.Key, mailRef.DeliveryID} {
		if strings.Contains(pending+rows+stats+system, forbidden) {
			t.Fatalf("mail inspection disclosed %s", forbidden)
		}
	}
	worker := s.Begin(t.Context())
	last := identity.SMTPObservation{History: s.History, At: s.Now().UTC(), OK: false}
	check(worker.Create("smtp-observation", last, time.Time{}))
	check(worker.Commit())
	expect(request(read, admin, `{"view":"system"}`, 200), `"smtp_status":"failed"`, `"smtp_observed_at":"`+last.At.Format(time.RFC3339Nano)+`"`)
	const smtpPath = "/api/admin/smtp"
	request(smtpPath, "", "", 401)
	request(smtpPath, user, "", 403)
	request(smtpPath, user, "{}", 403)
	request(smtpPath, admin, "{}", 401)
	request(smtpPath, admin, `{"password":"discard-this-input","PASSWORD":"x"}`, 400)
	view := request(smtpPath, admin, "", 200)
	expect(view, `"has_password":false`, `"overridden":false`, `"has_client_cert":false`, `"trust":"startup"`, `"tls_mode":"starttls"`)
	var smtp identity.SMTPView
	check(json.Unmarshal([]byte(view), &smtp))
	gmail := fmt.Sprintf(`{"host":"smtp.gmail.com","port":587,"tls_mode":"starttls","minimum_tls":"1.2","trust":"system","auth_method":"plain","username":"notice@example.org","from":"notice@example.org","password_action":"replace","password":"discard-this-input","client_cert_action":"clear","version":"%s","proof":"%s"}`, smtp.Version, smtpProof)
	request(smtpPath, admin, strings.Replace(gmail, `"clear"`, `"replace","client_key_pem":"-----BEGIN PRIVATE KEY-----","client_cert_pem":"-----BEGIN CERTIFICATE-----"`, 1), 400)
	if request(smtpPath, admin, "", 200) != view {
		t.Fatal("invalid certificate changed settings")
	}
	saved := request(smtpPath, admin, gmail, 200)
	expect(saved, `"trust":"system"`, `"has_password":true`, `"auth_method":"plain"`)
	request(smtpPath, admin, gmail, 401)
	if strings.Contains(saved, `"password":`) || strings.Contains(saved, "_pem") || request(smtpPath, admin, "", 200) != saved {
		t.Fatal("unexpected SMTP projection")
	}
	expect(request(read, admin, `{"view":"audit","action":"smtp"}`, 200), `"outcome":"success"`, `"outcome":"denied"`)
	const public = "/api/appearance"
	const settings = "/api/admin/appearance"
	before := request(public, "", "", 200)
	var initial identity.Appearance
	check(json.Unmarshal([]byte(before), &initial))
	if initial.DisplayName != "Anareg ID" || initial.Theme != "night" || initial.Version == "" {
		t.Fatal("incorrect initial appearance")
	}
	request(settings, "", "{}", 401)
	request(settings, user, "{}", 403)
	request(settings, admin, "{}", 401)
	for _, bad := range []string{`{"theme":"dawn","theme":"night"}`, `{"version":"x","VERSION":"y"}`, `{"extra":"unused"}`, `{}{}`} {
		request(settings, admin, bad, 400)
	}
	form := func(name, version string) string {
		data, err := json.Marshal(map[string]string{"display_name": name, "theme": "harbor", "version": version, "proof": proof})
		check(err)
		return string(data)
	}
	request(settings, admin, form("discard-this-input", "stale"), 409)
	request(settings, admin, form("discard-this-input\n", initial.Version), 400)
	uncertain := &uncertainAppearanceStore{Store: s.Store}
	s.Store = uncertain
	request(settings, admin, form("discard-this-input", initial.Version), 503)
	s.Store = uncertain.Store
	if uncertain.attempts != 1 || request(public, "", "", 200) != before {
		t.Fatal("failed write was retried or changed appearance")
	}
	submit := form("  新しい名前  ", initial.Version)
	after := request(settings, admin, submit, 200)
	var fields map[string]string
	check(json.Unmarshal([]byte(after), &fields))
	if len(fields) != 3 || fields["version"] == "" || fields["version"] == initial.Version || fields["theme"] != "harbor" || fields["display_name"] != "新しい名前" || request(public, "", "", 200) != after {
		t.Fatal("unconfirmed or over-broad public projection")
	}
	request(settings, admin, submit, 401)
	audit := request(read, admin, `{"view":"audit","target":"appearance","action":"appearance"}`, 200)
	expect(audit, `"target":"appearance"`, `"outcome":"success"`, `"outcome":"denied"`, `"outcome":"unknown"`)
	if strings.Contains(audit, "新しい名前") || strings.Contains(audit, initial.Version) {
		t.Fatal("settings in audit")
	}

	ref := identity.AccountRef(userID)
	expect(request(read, admin, `{"view":"users","admin":false}`, 200), ref)
	for _, view := range []string{"users", "user", "sessions", "consents"} {
		body := request(read, admin, fmt.Sprintf(`{"view":"%s","account":"%s"}`, view, ref), 200)
		if strings.HasPrefix(view, "user") {
			expect(body, ref)
		}
	}
	request(read, admin, fmt.Sprintf(`{"view":"user","account":"%s"}`, userID), 400)
	expect(request(read, admin, `{"view":"audit"}`, 200), "denied", "admin-change", ref)
	expect(request(read, admin, fmt.Sprintf(`{"view":"audit","actor":"%s","target":"%s"}`, identity.AccountRef(adminID), ref), 200), "promote")

	const terms = "/api/admin/terms"
	const published = "/api/terms"
	expect(request(published, "", "", 200), `"default_language":""`, `"texts":{}`)
	request(terms, "", "", 401)
	request(terms, user, "", 403)
	request(terms, user, "{}", 403)
	request(terms, admin, "{}", 401)
	var edition identity.TermsView
	check(json.Unmarshal([]byte(request(terms, admin, "", 200)), &edition))
	submitTerms := func(publication string) string {
		return fmt.Sprintf(`{"proof":%q,"version":%q,%s}`, termsProof, edition.Version, publication)
	}
	for _, invalid := range []string{
		`"texts":{}`, `"default_language":null,"texts":{}`, `"default_language":""`,
		`"default_language":"ja","texts":{"ja":"a","ja":"b"}`,
		`"default_language":"ja","texts":{"ja":null}`,
	} {
		request(terms, admin, submitTerms(invalid), 400)
	}
	body := submitTerms(`"default_language":"fr","texts":{"fr":"Mon service","es":"Mi servicio"}`)
	request(terms, admin, strings.Replace(body, edition.Version, "stale", 1), 409)
	savedTerms := request(terms, admin, body, 200)
	if request(terms, admin, "", 200) != savedTerms {
		t.Fatal("terms did not persist")
	}
	request(terms, admin, body, 401)
	if publicTerms := request(published, "", "", 200); strings.TrimSpace(publicTerms) != `{"default_language":"fr","texts":{"es":"Mi servicio","fr":"Mon service"}}` {
		t.Fatal("unexpected terms projection")
	}
	events := request(read, admin, `{"view":"audit","action":"terms","target":"terms"}`, 200)
	expect(events, `"outcome":"success"`, `"outcome":"denied"`, `"outcome":"failed"`)
	if strings.Contains(events, "Mon service") || strings.Contains(events, edition.Version) {
		t.Fatal("terms in audit")
	}
}
