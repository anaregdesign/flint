package identity_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/teststore"
)

type censusStore struct {
	*teststore.Store
	calls  int
	failAt int
}

func (db *censusStore) PageKeys(ctx context.Context, after time.Time, token string, limit int) ([]string, string, error) {
	db.calls++
	if db.calls == db.failAt {
		return nil, "", identity.ErrUnavailable
	}
	return db.Store.PageKeys(ctx, after, token, limit)
}

func TestAdminCensusAndEncryptedPages(t *testing.T) {
	f := newLifecycle(t)
	db := &censusStore{Store: teststore.New(), failAt: 2}
	sealed, err := identity.SealStore(db, bytes.Repeat([]byte{1}, 32))
	f.ok(err)
	// An existing installation has a deployment marker but no admin state.
	s := &identity.Service{Issuer: f.s.Issuer, History: f.s.History, Store: sealed,
		Now: f.s.Now, PrivacyKey: f.s.PrivacyKey, ReceiptTTL: time.Hour}
	f.ok(s.BeginBootstrap(f.ctx, ""))
	tx := s.Begin(f.ctx)
	for i := range 26 {
		a := identity.Account{ID: fmt.Sprint(i), Status: "active", Admin: i%2 == 0, Email: "private@example.test"}
		switch i {
		case 0:
			a.Status = "suspended"
		case 2:
			a.Status = "pending"
		case 4:
			a.Status = ""
		}
		f.ok(tx.Create(identity.Key("account", a.ID), a, time.Time{}))
	}
	f.ok(tx.Commit())
	if err = s.InitAdminCount(f.ctx); !errors.Is(err, identity.ErrUnavailable) {
		t.Fatalf("interrupted scan: %v", err)
	}
	if r, err := db.Get(f.ctx, "admin-state"); err != nil || !r.Version.IsZero() {
		t.Fatal("published an incomplete census")
	}
	f.ok(s.InitAdminCount(f.ctx))
	db.failAt = db.calls + 1
	f.ok(s.InitAdminCount(f.ctx)) // reopening the marker cannot rescan the database
	db.failAt = 0
	var state identity.AdminState
	tx = s.Begin(f.ctx)
	_, err = tx.Get("admin-state", &state)
	f.ok(err)
	f.ok(tx.Commit())
	if state.Active != 10 || !state.Initialized {
		t.Fatalf("wrong initial admin state: %+v", state)
	}
	admin := true
	filter := identity.AdminFilter{ActorID: "viewer", Current: "session-digest", Limit: 1, Admin: &admin, Status: "suspended"}
	tx = s.Begin(f.ctx)
	_, next, err := s.AdminAccounts(tx, filter)
	f.ok(err)
	f.ok(tx.Commit())
	if next == "" {
		t.Fatal("missing continuation")
	}
	filter.Cursor = next
	for _, mutate := range []func(*identity.AdminFilter){
		func(f *identity.AdminFilter) { f.Cursor += "A" },
		func(f *identity.AdminFilter) { f.ActorID = "other" },
		func(f *identity.AdminFilter) { f.Current = "different" },
		func(f *identity.AdminFilter) { f.Admin = nil },
		func(f *identity.AdminFilter) { f.Status = "active" },
		func(f *identity.AdminFilter) { f.Limit = 2 },
	} {
		changed := filter
		mutate(&changed)
		if _, _, err := s.AdminAccounts(s.Begin(f.ctx), changed); !errors.Is(err, identity.ErrInvalid) {
			t.Fatal("accepted a cursor outside its scope")
		}
	}
	if _, _, err := s.AdminMail(s.Begin(f.ctx), filter); !errors.Is(err, identity.ErrInvalid) {
		t.Fatal("accepted an account cursor on the mail view")
	}
	s.History = "restored"
	if _, _, err := s.AdminAccounts(s.Begin(f.ctx), filter); !errors.Is(err, identity.ErrInvalid) {
		t.Fatal("accepted a cursor from a different history")
	}
	s.History = f.s.History
	filter.Cursor = ""
	var rows []identity.AdminAccount
	for range 50 {
		tx = s.Begin(f.ctx)
		batch, next, err := s.AdminAccounts(tx, filter)
		f.ok(err)
		f.ok(tx.Commit())
		rows = append(rows, batch...)
		filter.Cursor = next
		if next == "" {
			break
		}
	}
	if filter.Cursor != "" || len(rows) != 1 || rows[0].ID != "0" {
		t.Fatalf("filtered walk produced %d rows", len(rows))
	}
}

func TestInventorySessionAndDashboardGuards(t *testing.T) {
	f := newLifecycle(t)
	s := f.s
	tx := s.Begin(f.ctx)
	account := identity.Account{ID: "owner", Status: "active", Epoch: 5}
	ownerKey := identity.Key("account", account.ID)
	f.ok(tx.Create(ownerKey, account, time.Time{}))
	f.ok(tx.Create(identity.Key("account", "other"), identity.Account{ID: "other", Status: "suspended"}, time.Time{}))
	// The cleanup index is intentionally later than all logical deadlines.
	for i := range 9 {
		key := identity.Key("session", fmt.Sprint(i))
		row := identity.Session{ID: key, AccountID: account.ID, History: s.History, Epoch: account.Epoch,
			AuthTime: f.now.Add(-time.Hour), LastActivity: f.now.Add(-time.Minute), Idle: 2 * time.Minute, Lifetime: 2 * time.Hour}
		switch i {
		case 1:
			row.Idle = time.Minute
		case 2:
			row.Lifetime = time.Hour
		case 3:
			row.History = "old"
		case 4:
			row.Epoch--
		case 5:
			row.AccountID = "other"
		case 6:
			row.LastActivity = f.now.Add(time.Second)
		case 7:
			row.ID = "wrong"
		case 8:
			row.AuthTime = f.now
		}
		f.ok(tx.Create(key, row, f.now.Add(24*time.Hour)))
	}
	f.ok(tx.Commit())
	filter := identity.AdminFilter{ActorID: "viewer", AccountID: account.ID, Current: identity.Key("session", "0")}
	stale := s.Begin(f.ctx)
	rows, _, err := s.AdminSessions(stale, filter)
	f.ok(err)
	if len(rows) != 1 || !rows[0].Current || rows[0].ID != filter.Current || !rows[0].Expires.Equal(f.now.Add(time.Minute)) {
		t.Fatalf("incorrect live session projection: %+v", rows)
	}
	q := identity.AdminFilter{ActorID: "viewer", Limit: 3}
	var totals identity.Dashboard
	for range 30 {
		tx = s.Begin(f.ctx)
		totals, q.Cursor, err = s.AdminDashboard(tx, q)
		f.ok(err)
		f.ok(tx.Commit())
		if q.Cursor == "" {
			break
		}
	}
	if q.Cursor != "" || totals.ActiveUsers != 1 || totals.SuspendedUsers != 1 || totals.ActiveSessions != 1 {
		t.Fatalf("wrong cumulative dashboard: %+v", totals)
	}
	tx = s.Begin(f.ctx)
	_, err = tx.Get(ownerKey, &account)
	f.ok(err)
	account.Epoch++
	f.ok(tx.Put(ownerKey, account, time.Time{}))
	f.ok(tx.Commit())
	if err = stale.Commit(); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("target rotation failed to invalidate stale session page: %v", err)
	}
}

func TestAuditPageFiltersAndExpiration(t *testing.T) {
	f := newLifecycle(t)
	tx := f.s.Begin(f.ctx)
	f.ok(tx.Audit("first", "a", "promote"))
	f.now = f.now.Add(time.Second)
	f.ok(tx.Audit("second", "a", "promote"))
	f.now = f.now.Add(time.Second)
	f.ok(tx.Audit("first", "b", "promote"))
	f.ok(tx.Commit())
	q := identity.AdminFilter{ActorID: "viewer", Actor: identity.AccountRef("first"), Target: identity.AccountRef("a"), Action: "promote", Limit: 1}
	for i := 0; i < 3; i++ {
		tx = f.s.Begin(f.ctx)
		rows, next, err := f.s.AdminAudit(tx, q)
		f.ok(err)
		if i < 2 {
			if len(rows) != 0 || next == "" {
				t.Fatal("filtered empty page lost its continuation")
			}
			f.ok(tx.Commit())
			q.Cursor = next
			f.now = f.now.Add(time.Second)
			continue
		}
		if len(rows) != 1 || rows[0].Actor != identity.AccountRef("first") || next != "" {
			t.Fatal("missing oldest retained match")
		}
		f.now = rows[0].Time.Add(f.s.AuditTTL)
		if err := tx.Commit(); !errors.Is(err, identity.ErrUnauthorized) {
			t.Fatal("released an expired audit page")
		}
	}
}

// Match the D4 visibility and redaction examples in Flint.AdminStorage.
// Read the production message shape only in a private test fixture.
type storedMail struct {
	identity.Job
	identity.Message
}

func adminMailFixture(t *testing.T, f *lifecycle) (string, storedMail) {
	t.Helper()
	f.ok(f.s.RequestLink(f.ctx, "signup", "private@example.test", "", ""))
	keys := f.jobKeys("mail")
	if len(keys) != 1 {
		t.Fatal("missing mail fixture")
	}
	var m storedMail
	tx := f.s.Begin(f.ctx)
	found, err := tx.Get(keys[0], &m)
	f.ok(err)
	f.ok(tx.Commit())
	if !found {
		t.Fatal("missing mail document")
	}
	return keys[0], m
}

func TestAdminMailProjectionAndGuards(t *testing.T) {
	f := newLifecycle(t)
	key, m := adminMailFixture(t, f)
	q := identity.AdminFilter{ActorID: "viewer"}
	read := func(tx *identity.Tx) []identity.AdminMessage {
		t.Helper()
		rows, _, err := f.s.AdminMail(tx, q)
		f.ok(err)
		return rows
	}
	stale := f.s.Begin(f.ctx)
	rows := read(stale)
	if len(rows) != 1 || rows[0].PublicationState != "pending" || rows[0].PublicationID != "" ||
		rows[0].Purpose != "signup" || rows[0].Topic != "mail.auth" || !rows[0].Deadline.Equal(m.Deadline) {
		t.Fatalf("unexpected pending projection: %+v", rows)
	}
	data, err := json.Marshal(rows[0])
	f.ok(err)
	var fields map[string]string
	f.ok(json.Unmarshal(data, &fields))
	if len(fields) != 4 || fields["topic"] != "mail.auth" || fields["publication_state"] != "pending" ||
		fields["purpose"] != "signup" || fields["deadline"] == "" {
		t.Fatal("unexpected public mail fields")
	}
	ref := f.admit(key)
	if !errors.Is(stale.Commit(), identity.ErrConflict) {
		t.Fatal("stale publication evidence released")
	}
	stale = f.s.Begin(f.ctx)
	rows = read(stale)
	if len(rows) != 1 || rows[0].PublicationState != "accepted" || rows[0].PublicationID != ref.PublicationID {
		t.Fatalf("missing admission evidence: %+v", rows)
	}
	expired := f.s.Begin(f.ctx)
	read(expired)
	live := f.now
	f.now = m.Deadline
	if !errors.Is(expired.Commit(), identity.ErrUnauthorized) {
		t.Fatal("released mail at its deadline")
	}
	tx := f.s.Begin(f.ctx)
	if len(read(tx)) != 0 {
		t.Fatal("expired mail visible")
	}
	f.ok(tx.Commit())
	f.now = live
	f.verify(m.Message)
	if !errors.Is(stale.Commit(), identity.ErrConflict) {
		t.Fatal("a consumed link did not invalidate the guarded page")
	}
	tx = f.s.Begin(f.ctx)
	if len(read(tx)) != 0 {
		t.Fatal("obsolete mail visible")
	}
	f.ok(tx.Commit())
}

func TestAdminMailHistoryAndCorruptReceipt(t *testing.T) {
	f := newLifecycle(t)
	key, m := adminMailFixture(t, f)
	write := func() {
		t.Helper()
		tx := f.s.Begin(f.ctx)
		_, err := tx.Get(key, nil)
		f.ok(err)
		f.ok(tx.Put(key, m, m.Deadline))
		f.ok(tx.Commit())
	}
	q := identity.AdminFilter{ActorID: "viewer"}
	m.History, m.JobHistory = "old", "old"
	write()
	tx := f.s.Begin(f.ctx)
	rows, _, err := f.s.AdminMail(tx, q)
	f.ok(err)
	f.ok(tx.Commit())
	if len(rows) != 0 || !f.exists(key) {
		t.Fatal("admin inventory exposed or changed a historical message")
	}
	m.History, m.JobHistory = f.s.History, f.s.History
	m.PublishState, m.FirstPublish, m.Publication = identity.PublishAccepted, f.now, m.Address
	write()
	if rows, _, err = f.s.AdminMail(f.s.Begin(f.ctx), q); !errors.Is(err, identity.ErrUnavailable) || len(rows) > 0 {
		t.Fatal("accepted a malformed publication ID")
	}
}

func TestAdminMailUnconfirmedStates(t *testing.T) {
	for state, label := range map[identity.PublishState]string{
		identity.PublishPending: "pending", identity.PublishLookupOnly: "lookup-only", identity.PublishQuarantined: "quarantined",
	} {
		t.Run(label, func(t *testing.T) {
			f := newLifecycle(t)
			key, _ := adminMailFixture(t, f)
			tx := f.s.Begin(f.ctx)
			job, ref, save, err := f.s.InspectJob(tx, key)
			f.ok(err)
			job.FirstPublish, job.PublishState = f.now, state
			f.ok(save(ref.Deadline))
			f.ok(tx.Commit())
			tx = f.s.Begin(f.ctx)
			rows, _, err := f.s.AdminMail(tx, identity.AdminFilter{ActorID: "viewer"})
			f.ok(err)
			f.ok(tx.Commit())
			if len(rows) != 1 || rows[0].PublicationState != label || rows[0].PublicationID != "" {
				t.Fatalf("invalid unconfirmed projection: %+v", rows)
			}
		})
	}
}

func TestAdminMailNotificationAuthority(t *testing.T) {
	f := newLifecycle(t)
	id := f.signup(address, "primary")
	f.s.LoginAlerts = true
	f.login(id, "primary")
	q := identity.AdminFilter{ActorID: "viewer"}
	stale := f.s.Begin(f.ctx)
	rows, _, err := f.s.AdminMail(stale, q)
	f.ok(err)
	if len(rows) != 1 || rows[0].Topic != "mail.notification" || rows[0].Purpose != "login" {
		t.Fatalf("missing login notification: %+v", rows)
	}
	f.operator("suspend", id)
	if !errors.Is(stale.Commit(), identity.ErrConflict) {
		t.Fatal("suspension did not invalidate the notification page")
	}
	tx := f.s.Begin(f.ctx)
	stats, _, err := f.s.AdminDashboard(tx, q)
	f.ok(err)
	f.ok(tx.Commit())
	if stats.MailPending != 0 {
		t.Fatal("counted a suspended account's login notification")
	}
}

func TestAdminMailPageBudget(t *testing.T) {
	f := newLifecycle(t)
	for i := range 8 {
		f.ok(f.s.RequestLink(f.ctx, "signup", fmt.Sprintf("mail%d@example.test", i), "", ""))
	}
	for _, view := range []string{"mail", "dashboard"} {
		q := identity.AdminFilter{ActorID: "viewer"}
		total := 0
		for range 30 {
			tx := f.s.Begin(f.ctx)
			before := total
			if view == "mail" {
				rows, next, err := f.s.AdminMail(tx, q)
				f.ok(err)
				total += len(rows)
				q.Cursor = next
			} else {
				stats, next, err := f.s.AdminDashboard(tx, q)
				f.ok(err)
				total = stats.MailPending
				q.Cursor = next
			}
			f.ok(tx.Commit())
			if total-before > 7 {
				t.Fatalf("%s exceeded the guarded mail budget", view)
			}
			if q.Cursor == "" {
				break
			}
		}
		if q.Cursor != "" || total != 8 {
			t.Fatalf("%s counted %d eligible messages", view, total)
		}
	}
}
