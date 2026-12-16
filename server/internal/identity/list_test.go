package identity_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/server/internal/identity"
	"github.com/anaregdesign/flint/server/internal/teststore"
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
	f.ok(s.Bind(f.ctx))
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

func TestFailedMailRetryPreservesOriginalLinkAndLanguage(t *testing.T) {
	for _, language := range []string{"ja", "en", "es", "fr"} {
		t.Run(language, func(t *testing.T) {
			failedMailRetry(t, language)
		})
	}
}

func failedMailRetry(t *testing.T, language string) {
	t.Helper()
	f := newLifecycle(t)
	var outcomes []bool
	f.s.OnDelivery = func(ok bool) { outcomes = append(outcomes, ok) }
	f.ok(f.s.RequestLink(identity.WithLanguage(f.ctx, language), "signup", "private@example.test", "", ""))
	f.now = f.now.Add(time.Second)
	f.outage = true
	if err := f.s.Sweep(f.ctx, f); !errors.Is(err, identity.ErrUnavailable) {
		t.Fatal("missing sender failure")
	}
	q := identity.AdminFilter{ActorID: "viewer"}
	tx := f.s.Begin(f.ctx)
	mail, _, err := f.s.AdminMail(tx, q)
	f.ok(err)
	f.ok(tx.Commit())
	if len(mail) != 1 || mail[0].Attempts != 1 || !mail[0].Failed {
		t.Fatal("missing failed message")
	}
	msg := mail[0]
	body, err := json.Marshal(msg)
	f.ok(err)
	if strings.Contains(string(body), "private") || strings.Contains(string(body), "token") {
		t.Fatal("private mail in admin response")
	}
	f.now = msg.NextAttempt.Add(4 * time.Second)
	tx = f.s.Begin(f.ctx)
	totals, _, err := f.s.AdminDashboard(tx, q)
	f.ok(err)
	f.ok(tx.Commit())
	if totals.MailFailed != 1 || totals.MailPending != 1 || totals.OldestDueSeconds != 4 {
		t.Fatalf("queue totals: %+v", totals)
	}
	for _, bad := range []string{"deployment", identity.Key("session", "x"), "mail-bad"} {
		f.rejected(f.s.RetryMail(f.s.Begin(f.ctx), bad))
	}
	first, second := f.s.Begin(f.ctx), f.s.Begin(f.ctx)
	f.ok(f.s.RetryMail(first, msg.ID))
	f.ok(f.s.RetryMail(second, msg.ID))
	f.ok(first.Commit())
	if err := second.Commit(); !errors.Is(err, identity.ErrConflict) {
		t.Fatal("duplicate retry won a stale lease")
	}
	f.rejected(f.s.RetryMail(f.s.Begin(f.ctx), msg.ID))
	f.outage = false
	got := f.delivered("signup")
	if got.Language != language || !got.Deadline.Equal(msg.Deadline) || len(outcomes) != 2 || outcomes[0] || !outcomes[1] {
		t.Fatal("delivery changed language, expiry or outcome tracking")
	}
	_, err = f.s.Verify(f.ctx, "signup", got.Token)
	f.ok(err)
}

type deliveryFunc func(context.Context, identity.Message) error

func (fn deliveryFunc) Send(ctx context.Context, msg identity.Message) error {
	return fn(ctx, msg)
}

func TestSlowDeliveryCannotDiscardNewerFailure(t *testing.T) {
	f := newLifecycle(t)
	f.ok(f.s.RequestLink(f.ctx, "signup", "recipient@example.test", "", ""))
	f.now = f.now.Add(time.Second)
	filter := identity.AdminFilter{ActorID: "viewer"}
	inspect := func() identity.AdminMessage {
		t.Helper()
		tx := f.s.Begin(f.ctx)
		rows, _, err := f.s.AdminMail(tx, filter)
		f.ok(err)
		f.ok(tx.Commit())
		if len(rows) != 1 {
			t.Fatal("expected one queued message")
		}
		return rows[0]
	}
	f.ok(f.s.Sweep(f.ctx, deliveryFunc(func(context.Context, identity.Message) error {
		item := inspect()
		f.rejected(f.s.RetryMail(f.s.Begin(f.ctx), item.ID))
		f.now = item.NextAttempt.Add(time.Second)
		f.outage = true
		if err := f.s.Sweep(f.ctx, f); !errors.Is(err, identity.ErrUnavailable) {
			t.Fatalf("replacement lease returned %v", err)
		}
		return nil // late success for the superseded lease
	})))
	item := inspect()
	if item.Attempts != 2 || !item.Failed {
		t.Fatal("the older completion erased the newer failure")
	}
	stale := f.s.Begin(f.ctx)
	f.ok(f.s.RetryMail(stale, item.ID))
	f.now = item.Deadline
	f.rejected(stale.Commit())
	f.rejected(f.s.RetryMail(f.s.Begin(f.ctx), item.ID))
}

func TestRetryCannotReviveUsedLink(t *testing.T) {
	f := newLifecycle(t)
	f.ok(f.s.RequestLink(f.ctx, "signup", "recipient@example.test", "", ""))
	f.now = f.now.Add(time.Second)
	// SMTP could deliver a message and lose its acknowledgement.
	var token string
	err := f.s.Sweep(f.ctx, deliveryFunc(func(_ context.Context, m identity.Message) error {
		token = m.Token
		return identity.ErrUnavailable
	}))
	if !errors.Is(err, identity.ErrUnavailable) || token == "" {
		t.Fatal("expected a lost acknowledgement")
	}
	tx := f.s.Begin(f.ctx)
	items, _, err := f.s.AdminMail(tx, identity.AdminFilter{ActorID: "viewer"})
	f.ok(err)
	f.ok(tx.Commit())
	if len(items) != 1 {
		t.Fatal("expected one failed mail")
	}
	stale := f.s.Begin(f.ctx)
	f.ok(f.s.RetryMail(stale, items[0].ID))
	_, err = f.s.Verify(f.ctx, "signup", token)
	f.ok(err)
	if err = stale.Commit(); !errors.Is(err, identity.ErrConflict) {
		t.Fatal("the missing link did not invalidate the retry")
	}
	f.rejected(f.s.RetryMail(f.s.Begin(f.ctx), items[0].ID))
}
