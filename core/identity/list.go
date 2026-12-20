package identity

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// PageKeys returns only candidate IDs. A nonzero auditAfter selects the
// descending audit expiry index. Otherwise order is ascending document ID.
// The caller must follow continuations even when no keys were returned.
type keyPager interface {
	PageKeys(ctx context.Context, auditAfter time.Time, token string, limit int) ([]string, string, error)
}

func (s *sealed) PageKeys(ctx context.Context, auditAfter time.Time, token string, limit int) ([]string, string, error) {
	p, ok := s.Store.(keyPager)
	if !ok {
		return nil, "", ErrUnavailable
	}
	return p.PageKeys(ctx, auditAfter, token, limit)
}

// AdminFilter includes the authenticated viewer and their session digest.
// The caller verifies both on every request and commits the same Tx before
// exposing any results. Neither a cursor nor a target ID conveys authority.
type AdminFilter struct {
	ActorID, Current      string
	Status                string
	Admin                 *bool
	AccountID             string
	Actor, Target, Action string
	Cursor                string
	Limit                 int
	Personal              bool `json:",omitempty"`
}

type AdminAccount struct {
	Staff  string `json:"staff,omitempty"`
	ID     string `json:"id"`
	Email  string `json:"email"`
	Status string `json:"status"`
	Admin  bool   `json:"admin"`
}

type AdminSession struct {
	ID           string    `json:"id"`
	AuthTime     time.Time `json:"auth_time"`
	LastActivity time.Time `json:"last_activity"`
	Expires      time.Time `json:"expires"`
	Current      bool      `json:"current"`
}

type AdminMessage struct {
	ID          string    `json:"id"`
	Purpose     string    `json:"purpose"`
	Attempts    int       `json:"attempts"`
	Failed      bool      `json:"failed"`
	Retryable   bool      `json:"retryable"`
	NextAttempt time.Time `json:"next_attempt"`
	Deadline    time.Time `json:"deadline"`
}

type Dashboard struct {
	ActiveUsers      int   `json:"active_users"`
	SuspendedUsers   int   `json:"suspended_users"`
	ActiveSessions   int   `json:"active_sessions"`
	MailPending      int   `json:"mail_pending"`
	MailFailed       int   `json:"mail_failed"`
	OldestDueSeconds int64 `json:"oldest_due_seconds"`
}

type inventoryCursor struct {
	Token      string
	AuditAfter time.Time
	Totals     Dashboard
}

func (s *Service) cursorCipher() (cipher.AEAD, error) {
	if len(s.PrivacyKey) == 0 {
		return nil, ErrUnavailable
	}
	mac := hmac.New(sha256.New, s.PrivacyKey)
	mac.Write([]byte("flint\x00admin-cursor-v1"))
	block, err := aes.NewCipher(mac.Sum(nil))
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

const maxCursorBytes = 8192

// inventory visits at most 20 candidates, or 10 when every candidate may
// need a separate account guard. Unrelated IDs never trigger a payload read.
func (s *Service) inventory(tx *Tx, view string, f AdminFilter, visit func(string, *Dashboard) error) (Dashboard, string, error) {
	var empty Dashboard
	if f.ActorID == "" || f.Limit < 0 || f.Limit > 20 || len(f.Cursor) > maxCursorBytes {
		return empty, "", ErrInvalid
	}
	p, ok := s.Store.(keyPager)
	if !ok {
		return empty, "", ErrUnavailable
	}
	if f.Limit == 0 {
		f.Limit = 20
	}
	remaining := f.Limit
	if view == "dashboard" {
		remaining = min(10, remaining)
	}
	raw := f.Cursor
	f.Cursor = ""
	scope, err := json.Marshal([]any{s.Issuer, s.History, view, f})
	if err != nil {
		return empty, "", ErrInvalid
	}
	aead, err := s.cursorCipher()
	if err != nil {
		return empty, "", err
	}
	var page inventoryCursor
	if raw != "" {
		b, err := base64.RawURLEncoding.Strict().DecodeString(raw)
		if err != nil || base64.RawURLEncoding.EncodeToString(b) != raw {
			return empty, "", ErrInvalid
		}
		clear, err := aead.Open(nil, nil, b, scope)
		if err != nil || json.Unmarshal(clear, &page) != nil || page.Token == "" {
			return empty, "", ErrInvalid
		}
	} else if view == "audit" {
		page.AuditAfter = s.Now().UTC()
	}

	for calls := 0; calls < 8 && remaining > 0; calls++ {
		keys, next, err := p.PageKeys(tx.ctx, page.AuditAfter, page.Token, remaining)
		if err != nil {
			return empty, "", err
		}
		if len(keys) > remaining || (next != "" && next == page.Token) {
			return empty, "", ErrUnavailable
		}
		for _, key := range keys {
			kind, _, _ := strings.Cut(key, "-")
			if view == "dashboard" {
				if kind != "account" && kind != "session" && kind != "mail" {
					continue
				}
			} else if kind != view {
				// List is ordered by ID. Once past this family no later page
				// can contain a match. Audit always uses a dedicated index.
				if view == "audit" {
					return empty, "", ErrUnavailable
				}
				if key > view+"-" {
					return page.Totals, "", nil
				}
				continue
			}
			remaining--
			if err := visit(key, &page.Totals); err != nil {
				return empty, "", err
			}
		}
		if next == "" {
			return page.Totals, "", nil
		}
		page.Token = next
	}
	b, err := json.Marshal(page)
	if err != nil {
		return empty, "", ErrUnavailable
	}
	cursor := base64.RawURLEncoding.EncodeToString(aead.Seal(nil, nil, b, scope))
	if len(cursor) > maxCursorBytes {
		return empty, "", ErrUnavailable
	}
	return page.Totals, cursor, nil
}

func accountRow(tx *Tx, key string) (AdminAccount, bool, error) {
	var a Account
	found, err := tx.Get(key, &a)
	if err != nil || !found {
		return AdminAccount{}, false, err
	}
	if a.ID == "" || Key("account", a.ID) != key {
		return AdminAccount{}, false, ErrUnavailable
	}
	switch a.Status {
	case "active", "suspended":
		return AdminAccount{a.Staff, a.ID, a.Email, a.Status, a.Admin}, true, nil
	case "", "pending":
		return AdminAccount{}, false, nil
	default:
		return AdminAccount{}, false, ErrUnavailable
	}
}

func (s *Service) AdminAccounts(tx *Tx, f AdminFilter) ([]AdminAccount, string, error) {
	if f.Status != "" && f.Status != "active" && f.Status != "suspended" {
		return nil, "", ErrInvalid
	}
	rows := []AdminAccount{}
	_, cursor, err := s.inventory(tx, "account", f, func(key string, _ *Dashboard) error {
		a, found, err := accountRow(tx, key)
		if found && (f.Status == "" || f.Status == a.Status) && (f.Admin == nil || *f.Admin == a.Admin) {
			rows = append(rows, a)
		}
		return err
	})
	if err != nil {
		return nil, "", err
	}
	return rows, cursor, nil
}

// sessionRow is read-only. Calling Session would extend the target's idle deadline.
func (s *Service) sessionRow(tx *Tx, key, owner, current string) (AdminSession, bool, error) {
	var row Session
	found, err := tx.Get(key, &row)
	if err != nil || !found {
		return AdminSession{}, false, err
	}
	now := s.Now()
	if row.ID != key || row.AccountID == "" || owner != "" && row.AccountID != owner ||
		row.History != s.History || row.AuthTime.After(row.LastActivity) ||
		row.LastActivity.After(now) || !now.Before(row.deadline()) {
		return AdminSession{}, false, nil
	}
	if _, err := s.Account(tx, row.AccountID, row.Epoch); err != nil {
		if errors.Is(err, ErrUnauthorized) {
			return AdminSession{}, false, nil
		}
		return AdminSession{}, false, err
	}
	tx.Before(row.deadline())
	return AdminSession{key, row.AuthTime, row.LastActivity, row.deadline(), key == current}, true, nil
}

func (s *Service) AdminSessions(tx *Tx, f AdminFilter) ([]AdminSession, string, error) {
	if f.AccountID == "" {
		return nil, "", ErrInvalid
	}
	rows := []AdminSession{}
	_, cursor, err := s.inventory(tx, "session", f, func(key string, _ *Dashboard) error {
		row, found, err := s.sessionRow(tx, key, f.AccountID, f.Current)
		if found {
			rows = append(rows, row)
		}
		return err
	})
	if err != nil {
		return nil, "", err
	}
	return rows, cursor, nil
}

func (s *Service) AdminAudit(tx *Tx, f AdminFilter) ([]AuditEvent, string, error) {
	rows := []AuditEvent{}
	_, cursor, err := s.inventory(tx, "audit", f, func(key string, _ *Dashboard) error {
		var event AuditEvent
		found, err := tx.Get(key, &event)
		event = event.browserView()
		if found && s.Now().Before(tx.ops[key].Expires) && (f.Actor == "" || f.Actor == event.Actor) &&
			(f.Action == "" || f.Action == event.Action) && (f.Target == "" || f.Target == event.Target) {
			tx.Before(tx.ops[key].Expires)
			rows = append(rows, event)
		}
		return err
	})
	if err != nil {
		return nil, "", err
	}
	return rows, cursor, nil
}

func (s *Service) mailRow(tx *Tx, key string) (AdminMessage, bool, error) {
	var m queuedMessage
	found, err := tx.Get(key, &m)
	if err != nil || !found || m.History != s.History || !s.Now().Before(m.Deadline) {
		return AdminMessage{}, false, err
	}
	tx.Before(m.Deadline)
	if m.JobHistory != s.History || m.Generation == 0 || m.DueAt.IsZero() {
		return AdminMessage{}, false, ErrUnavailable
	}
	next := m.DueAt
	if m.Lease != "" {
		next = m.ClaimedAt.Add(s.RetryInterval)
	}
	return AdminMessage{key, m.Purpose, m.Attempts, m.Failed && m.Lease == "", m.canRetry(s.Now()), next, m.Deadline}, true, nil
}

func (s *Service) AdminMail(tx *Tx, f AdminFilter) ([]AdminMessage, string, error) {
	rows := []AdminMessage{}
	_, cursor, err := s.inventory(tx, "mail", f, func(key string, _ *Dashboard) error {
		row, found, err := s.mailRow(tx, key)
		if found {
			rows = append(rows, row)
		}
		return err
	})
	if err != nil {
		return nil, "", err
	}
	return rows, cursor, nil
}

func (s *Service) AdminDashboard(tx *Tx, f AdminFilter) (Dashboard, string, error) {
	return s.inventory(tx, "dashboard", f, func(key string, d *Dashboard) error {
		switch {
		case strings.HasPrefix(key, "account-"):
			row, found, err := accountRow(tx, key)
			if found {
				if row.Status == "active" {
					d.ActiveUsers++
				} else {
					d.SuspendedUsers++
				}
			}
			return err
		case strings.HasPrefix(key, "session-"):
			_, found, err := s.sessionRow(tx, key, "", "")
			if found {
				d.ActiveSessions++
			}
			return err
		default:
			row, found, err := s.mailRow(tx, key)
			if found {
				d.MailPending++
				if row.Failed {
					d.MailFailed++
				}
				d.OldestDueSeconds = max(d.OldestDueSeconds, int64(s.Now().Sub(row.NextAttempt)/time.Second))
			}
			return err
		}
	})
}

// InitAdminCount runs only during offline initialization. For an old
// database all pre-upgrade writers must be fenced during this one-time census.
// New writers require the marker before changing the roster. Racing starters
// may publish it only once, guarded by its absence and the deployment version.
func (s *Service) InitAdminCount(ctx context.Context) error {
	if !s.Initializing() {
		return ErrUnavailable
	}
	init := s.Begin(ctx)
	var state AdminState
	if found, err := init.Get(rosterKey, &state); err != nil {
		return err
	} else if found {
		if _, err := roster(init); err != nil {
			return err
		}
		return init.Commit()
	}
	p, ok := s.Store.(keyPager)
	if !ok {
		return ErrUnavailable
	}
	var token string
	for {
		next, err := s.censusPage(ctx, p, token, &state)
		if err != nil {
			return err
		}
		if next == "" {
			break
		}
		token = next
	}
	if err := init.Put(rosterKey, state, time.Time{}); err != nil {
		return err
	}
	err := init.Commit()
	if !errors.Is(err, ErrConflict) && !errors.Is(err, ErrUnknown) {
		return err
	}
	// Another starter may have won. A missing marker is inconclusive.
	check := s.Begin(ctx)
	if _, e := roster(check); e != nil {
		return err
	}
	return check.Commit()
}

// Budget each page independently so that a one-time scan can exceed the
// normal connection setup timeout. Shutdown still cancels the entire scan.
func (s *Service) censusPage(ctx context.Context, p keyPager, token string, state *AdminState) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	keys, next, err := p.PageKeys(ctx, time.Time{}, token, 20)
	if err != nil {
		return "", err
	}
	if len(keys) > 20 || (next != "" && next == token) {
		return "", ErrUnavailable
	}
	page := s.Begin(ctx)
	for _, key := range keys {
		if !strings.HasPrefix(key, "account-") {
			if key > "account-" {
				next = ""
				break
			}
			continue
		}
		row, found, err := accountRow(page, key)
		if err != nil {
			return "", err
		}
		if found && row.Admin {
			state.Initialized = true
			if row.Status == "active" {
				if state.Active == ^uint64(0) {
					return "", ErrUnavailable
				}
				state.Active++
			}
		}
	}
	if err := page.Commit(); err != nil {
		return "", err
	}
	return next, nil
}
