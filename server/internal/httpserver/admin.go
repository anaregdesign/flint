package httpserver

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/core/oidc"
	"github.com/anaregdesign/flint/server/internal/metrics"
)

// The OIDC service uses the caller's authorized Tx. In particular, no secret
// or updated registration can escape before proof, policy and audit commit.
type clientManager interface {
	OwnClients(*identity.Tx, string) ([]oidc.ClientView, error)
	OwnClient(*identity.Tx, string, oidc.OwnClientCommand) (oidc.ClientResult, error)
	AdminClients(*identity.Tx) (oidc.ClientOverview, error)
	AdminClient(*identity.Tx, oidc.ClientCommand) (oidc.ClientResult, error)
}
type adminRead struct {
	View, Account, Email, Status, Actor, Target, Action, Cursor string
	Admin                                                       *bool
}

func (h *server) registerAdmin(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/admin/read", h.admin)
	mux.HandleFunc("POST /api/admin/change", h.admin)
	mux.HandleFunc("GET /api/admin/clients", h.admin)
	mux.HandleFunc("POST /api/admin/clients", h.admin)
	mux.HandleFunc("POST /api/admin/appearance", h.admin)
	mux.HandleFunc("GET /api/admin/terms", h.admin)
	mux.HandleFunc("POST /api/admin/terms", h.admin)
	mux.HandleFunc("GET /api/admin/smtp", h.admin)
	mux.HandleFunc("POST /api/admin/smtp", h.admin)
}

func (h *server) recordFailure(ctx context.Context, actor, target, action string, err error) {
	outcome := "denied"
	if errors.Is(err, identity.ErrUnknown) {
		outcome = "unknown"
	} else if !errors.Is(err, identity.ErrUnauthorized) && !errors.Is(err, identity.ErrForbidden) && !errors.Is(err, identity.ErrInvalid) {
		outcome = "failed"
	}
	// Do not copy an unverified target or a user-controlled string into audit.
	if actor == "" {
		actor = "unverified"
	}
	if e := h.s.AuditFailure(ctx, actor, target, action, outcome); e != nil {
		h.stats.AuditFailure()
	}
}

func auditAction(action string, client bool) string {
	if client {
		switch action {
		case "create", "edit", "enable", "disable", "rotate", "revoke":
			return "client-" + action
		}
		return "client-change"
	}
	switch action {
	case "set-staff", "promote", "demote", "suspend", "reinstate", "delete", "revoke-session", "revoke-all", "remove-key", "withdraw", "cancel-recovery", "retry-mail":
		return action
	}
	return "admin-change"
}

func (h *server) admin(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	clients := r.URL.Path == "/api/admin/clients"
	appearance := r.URL.Path == "/api/admin/appearance"
	write := r.Method == http.MethodPost && r.URL.Path != "/api/admin/read"
	var read adminRead
	var change identity.AdminCommand
	var client oidc.ClientCommand
	smtp := r.URL.Path == "/api/admin/smtp"
	terms := r.URL.Path == "/api/admin/terms"
	var publication struct {
		DefaultLanguage *string           `json:"default_language"`
		Texts           map[string]string `json:"texts"`
		Version         string            `json:"version"`
		Proof           string            `json:"proof"`
	}
	var mailSetting struct {
		identity.SMTPChange
		Proof string `json:"proof"`
	}
	var settings struct {
		identity.Appearance
		Proof string `json:"proof"`
	}
	var action, proof string
	var input any = &read
	switch {
	case terms:
		input = &publication
	case smtp:
		input = &mailSetting
	case appearance:
		input = &settings
	case clients:
		input = &client
	case write:
		input = &change
	}
	if r.Method == http.MethodPost {
		body, err := io.ReadAll(r.Body)
		if err != nil || !oidc.StrictJSON(body, input) || !strings.HasPrefix(strings.TrimSpace(string(body)), "{") {
			fail(w, identity.ErrInvalid)
			return
		}
	}
	var actor, target string
	switch {
	case terms:
		proof, action, target = publication.Proof, "terms", "terms"
	case smtp:
		proof, action, target = mailSetting.Proof, "smtp", "smtp"
	case appearance:
		proof, action, target = settings.Proof, "appearance", "appearance"
	case clients:
		proof, action = client.Proof, auditAction(client.Action, true)
	case write:
		proof, action = change.Proof, auditAction(change.Action, false)
	}
	ctx := r.Context()
	// Parallel page loaders can race the session activity write. Only restart
	// reads on known conflicts. Never automatically replay a command.
	var err error
	if write {
		ip, _, _ := net.SplitHostPort(r.RemoteAddr)
		if err = h.s.Limit(ctx, "admin-change", ip); err != nil {
			fail(w, err)
			return
		}
	}
	for range 4 {
		tx := h.s.Begin(ctx)
		var admin *identity.Admin
		permission := ""
		switch {
		case clients:
			permission = "clients"
		case !write && r.URL.Path == "/api/admin/read":
			switch read.View {
			case "users", "user", "sessions", "consents":
				permission = "support"
			case "audit":
				permission = "audit"
			}
		}
		admin, err = h.s.AdminFor(tx, cookie(r), permission)
		if err != nil {
			var denied *identity.RoleDenied
			if errors.As(err, &denied) {
				actor = denied.Actor
			}
			break
		}
		actor = admin.Actor()
		if write {
			if err = admin.AuthorizeChange(proof); err != nil {
				break
			}
		}
		var result any = struct{}{}
		switch {
		case terms && write:
			if publication.DefaultLanguage == nil {
				err = identity.ErrInvalid
				break
			}
			result, err = admin.SetTerms(identity.TermsView{
				Terms:   identity.Terms{DefaultLanguage: *publication.DefaultLanguage, Texts: publication.Texts},
				Version: publication.Version,
			})
		case terms:
			result, err = h.s.Terms(tx)
		case smtp && write:
			result, err = admin.SetSMTP(mailSetting.SMTPChange)
		case smtp:
			result, err = admin.SMTP()
		case appearance:
			result, err = admin.SetAppearance(settings.Appearance)
		case clients && h.clients == nil:
			err = identity.ErrUnavailable
		case clients && write:
			result, err = h.clients.AdminClient(tx, client)
			if err == nil {
				target = client.ClientID
				err = tx.Audit(actor, target, action)
			}
		case clients:
			result, err = h.clients.AdminClients(tx)
		case write:
			if change.Account != "" {
				change.Account, err = admin.Resolve(change.Account)
				if err == nil && change.Account == "" {
					err = identity.ErrInvalid
				}
			}
			if err == nil {
				err = admin.Change(change)
			}
			target = admin.ResolvedTarget()
		default:
			result, err = h.adminRead(tx, admin, read)
		}
		if err != nil {
			break
		}
		err = tx.Commit()
		if !write && errors.Is(err, identity.ErrConflict) {
			continue
		}
		if err != nil {
			break
		}
		reply(w, http.StatusOK, result)
		return
	}
	if write && errors.Is(err, identity.ErrLate) {
		fail(w, identity.ErrUnavailable)
		return
	}
	if write {
		h.recordFailure(ctx, actor, target, action, err)
	}
	fail(w, err)
}

type page struct {
	Items  any    `json:"items"`
	Cursor string `json:"cursor,omitempty"`
}
type dashboard struct {
	identity.Dashboard
	metrics.Snapshot
	Clients         int    `json:"clients"`
	EnabledClients  int    `json:"enabled_clients"`
	FlashlightReady bool   `json:"flashlight_ready"`
	Partial         bool   `json:"partial"`
	Cursor          string `json:"cursor,omitempty"`
}

func (h *server) adminRead(tx *identity.Tx, a *identity.Admin, q adminRead) (any, error) {
	f := identity.AdminFilter{ActorID: a.Actor(), Current: a.SessionID(), AccountID: q.Account, Status: q.Status, Admin: q.Admin, Actor: q.Actor, Target: q.Target, Action: q.Action, Cursor: q.Cursor}
	if q.Account != "" {
		if q.View == "users" && (q.Email != "" || q.Cursor != "") {
			return nil, identity.ErrInvalid
		}
		id, err := a.Resolve(q.Account)
		if err != nil {
			return nil, err
		}
		if id == "" {
			if q.View == "users" {
				return page{Items: []identity.AdminAccount{}}, nil
			}
			return nil, identity.ErrInvalid
		}
		q.Account, f.AccountID = id, id
	}
	switch q.View {
	case "overview":
		if h.clients == nil {
			return nil, identity.ErrUnavailable
		}
		registry, err := h.clients.AdminClients(tx)
		if err != nil {
			return nil, err
		}
		totals, cursor, err := h.s.AdminDashboard(tx, f)
		if err != nil {
			return nil, err
		}
		active := 0
		for _, c := range registry.Clients {
			if c.Enabled {
				active++
			}
		}
		return dashboard{totals, h.stats.Snapshot(), len(registry.Clients), active, true, cursor != "", cursor}, nil
	case "users":
		items, next, err := a.Users(f, q.Email)
		for i := range items {
			items[i].ID = identity.AccountRef(items[i].ID)
		}
		return page{items, next}, err
	case "user":
		detail, err := a.Detail(q.Account)
		detail.ID = identity.AccountRef(detail.ID)
		return detail, err
	case "sessions":
		items, next, err := h.s.AdminSessions(tx, f)
		return page{items, next}, err
	case "consents":
		items, next, err := a.Consents(q.Account, q.Cursor)
		return page{items, next}, err
	case "audit":
		events, next, err := h.s.AdminAudit(tx, f)
		items := make([]map[string]any, 0, len(events))
		for _, e := range events {
			items = append(items, map[string]any{"actor": e.Actor, "target": e.Target, "action": e.Action, "outcome": e.Outcome, "time": e.Time})
		}
		return page{items, next}, err
	case "mail":
		items, next, err := h.s.AdminMail(tx, f)
		return page{items, next}, err
	case "system":
		// Success is released only after Flashlight validates the deployment,
		// session and authority. An outage returns 503 rather than stale health.
		last, err := h.s.SMTPObservation(tx)
		if err != nil {
			return nil, err
		}
		info := map[string]any{"settings": safeSettings(h.s), "flashlight_ready": true, "smtp_status": "unknown"}
		if last != nil {
			info["smtp_observed_at"] = last.At.UTC()
			info["smtp_status"] = "failed"
			if last.OK {
				info["smtp_status"] = "ok"
			}
		}
		return info, nil
	}
	return nil, identity.ErrInvalid
}

func safeSettings(s *identity.Service) map[string]string {
	u, _ := url.Parse(s.Issuer)
	version := "(devel)"
	if info, ok := debug.ReadBuildInfo(); ok {
		if info.Main.Version != "" {
			version = info.Main.Version
		}
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" {
				version = setting.Value
				break
			}
		}
	}
	settings := map[string]string{"issuer": s.Issuer, "rp_id": u.Hostname(), "version": version,
		"max_keys": strconv.Itoa(s.MaxKeys), "rate_limit": strconv.Itoa(s.RateLimit),
		"signup_paused": strconv.FormatBool(s.SignupPaused), "send_limit": strconv.Itoa(s.SendLimit),
		"recovery_reserve": strconv.Itoa(s.RecoveryReserve), "send_cooldown": s.SendCooldown.String()}
	for k, d := range map[string]time.Duration{
		"session_idle_timeout": s.Idle, "session_max_lifetime": s.Lifetime, "code_ttl": s.CodeTTL, "flow_ttl": s.FlowTTL,
		"id_token_ttl": s.IDTokenTTL, "access_token_ttl": s.AccessTokenTTL, "link_ttl": s.LinkTTL, "grant_ttl": s.GrantTTL,
		"challenge_ttl": s.ChallengeTTL, "proof_ttl": s.ProofTTL, "audit_ttl": s.AuditTTL, "receipt_ttl": s.ReceiptTTL,
		"notification_ttl": s.NotificationTTL, "retry_interval": s.RetryInterval, "rate_window": s.RateWindow,
	} {
		settings[k] = d.String()
	}
	return settings
}
