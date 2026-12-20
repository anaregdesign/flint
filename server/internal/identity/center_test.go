package identity_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/server/internal/identity"
)

func TestCenterEditionAndNotice(t *testing.T) {
	f := newLifecycle(t)
	actor, sid := f.administrator()
	id := f.signup(address, "ordinary")
	user := f.login(id, "ordinary")
	ref := identity.AccountRef(id)
	publish := func(body string) identity.TermsView {
		t.Helper()
		v := f.terms()
		v.Terms = identity.Terms{DefaultLanguage: "ja", Texts: map[string]string{"ja": body}}
		tx, admin := f.adminTx(sid, f.proof(sid, actor, "primary"))
		out, err := admin.SetTerms(v)
		f.ok(err)
		f.ok(tx.Commit())
		return out
	}
	checkNeed := func(want bool) {
		t.Helper()
		tx := f.s.Begin(f.ctx)
		got, err := tx.NeedsTerms(id)
		f.ok(err)
		f.ok(tx.Commit())
		if got != want {
			t.Fatalf("terms required %t, want %t", got, want)
		}
	}
	checkNeed(false)
	first := publish("利用規約")
	checkNeed(true)
	f.rejected(f.s.Begin(f.ctx).AcceptTerms(user, identity.AccountRef(actor), first.Version, "ja"))
	f.rejected(f.s.Begin(f.ctx).AcceptTerms(user, ref, first.Version, "fr"))
	stale := f.s.Begin(f.ctx)
	f.ok(stale.AcceptTerms(user, ref, first.Version, "ja"))
	next := publish("利用規約 2")
	if err := stale.Commit(); !errors.Is(err, identity.ErrConflict) {
		t.Fatalf("changed terms: %v", err)
	}
	f.rejected(f.s.Begin(f.ctx).AcceptTerms(user, ref, first.Version, "ja"))
	tx := f.s.Begin(f.ctx)
	f.ok(tx.AcceptTerms(user, ref, next.Version, "ja"))
	f.ok(tx.Commit())
	checkNeed(false)

	notice, err := f.s.Begin(f.ctx).Notice()
	f.ok(err)
	notice.DefaultLanguage = "en"
	notice.Texts["en"] = "Maintenance"
	_, noProof := f.adminTx(sid, "")
	if _, err = noProof.SetNotice(notice); !errors.Is(err, identity.ErrForbidden) {
		t.Fatal("posted without proof")
	}
	tx, admin := f.adminTx(sid, f.proof(sid, actor, "primary"))
	posted, err := admin.SetNotice(notice)
	f.ok(err)
	f.ok(tx.Commit())
	if posted.Version == notice.Version || posted.Texts["en"] != "Maintenance" {
		t.Fatal("notice publication lost")
	}
	_, admin = f.adminTx(sid, f.proof(sid, actor, "primary"))
	if _, err = admin.SetNotice(notice); !errors.Is(err, identity.ErrConflict) {
		t.Fatal("stale notice version accepted")
	}
	checked := f.s.Begin(f.ctx)
	center, err := checked.Center(user)
	f.ok(err)
	f.ok(checked.Commit())
	if center.Account != ref || center.Required || center.Notice.Texts["en"] != "Maintenance" || len(center.Accepted) != 1 || center.Accepted[0].Version != next.Version || center.Accepted[0].Language != "ja" || center.Accepted[0].Digest != identity.Digest([]byte(next.Texts["ja"])) {
		t.Fatalf("center %#v", center)
	}
	publish("利用規約 3")
	checkNeed(true)
	f.operator("delete", id)
	if f.exists(identity.Key("accepted", id)) {
		t.Fatal("acceptance retained after deletion")
	}
}

func TestCenterCaseAndExport(t *testing.T) {
	f := newLifecycle(t)
	actor, sid := f.administrator()
	id := f.signup(address, "private-credential-handle")
	user := f.login(id, "private-credential-handle")
	proof := func() string { return f.proof(user, id, "private-credential-handle") }
	ref := identity.AccountRef(id)
	ids := make([]string, 47)
	for i := range ids {
		ids[i] = fmt.Sprintf("app%d", i)
	}
	f.s.ClientIDsTx = func(*identity.Tx) ([]string, error) { return ids, nil }
	connect := func(client string, claims ...string) {
		t.Helper()
		tx := f.s.Begin(f.ctx)
		c, err := tx.Connection(id, client)
		f.ok(err)
		f.ok(tx.Connect(id, client, c.Generation(), claims, true))
		f.ok(tx.Commit())
	}
	connect("app0", "email", "nickname")
	connect("app45")
	tx := f.s.Begin(f.ctx)
	f.ok(tx.Disconnect(user, proof(), "app45"))
	f.ok(tx.Commit())
	f.rejected(f.s.WithdrawClaims(f.ctx, user, "app0", []string{"email", "email"}))
	f.rejected(f.s.WithdrawClaims(f.ctx, user, "app0", []string{"picture"}))
	f.ok(f.s.WithdrawClaims(f.ctx, user, "app0", []string{"email"}))
	c, err := f.s.Begin(f.ctx).Connection(id, "app0")
	f.ok(err)
	if !c.Connected || c.ConsentGeneration != 2 || c.GrantGeneration != 1 || !slices.Equal(c.Claims, []string{"nickname"}) {
		t.Fatalf("connection %+v", c)
	}
	if _, err = f.s.Begin(f.ctx).Export(user, ""); !errors.Is(err, identity.ErrUnauthorized) {
		t.Fatalf("missing proof: %v", err)
	}
	auth := proof()
	tx = f.s.Begin(f.ctx)
	data, err := tx.Export(user, auth)
	f.ok(err)
	f.ok(tx.Commit())
	b, err := json.Marshal(data)
	f.ok(err)
	if data.Email != address || len(data.Services) != 2 || data.Services[1].Connected || len(data.Keys) != 1 {
		t.Fatalf("missing data: %s", b)
	}
	for _, secret := range []string{"private-credential-handle", user, auth, id, "avatar_seed"} {
		if strings.Contains(string(b), secret) {
			t.Fatal("private credential in export")
		}
	}
	_, err = f.s.Begin(f.ctx).RequestDeletion(user, auth)
	f.rejected(err)
	auth = proof()
	stale := f.s.Begin(f.ctx)
	_, err = stale.RequestDeletion(user, auth)
	f.ok(err)
	connect("app46")
	if !errors.Is(stale.Commit(), identity.ErrConflict) {
		t.Fatal("stale inventory committed")
	}
	tx = f.s.Begin(f.ctx)
	pending, err := tx.RequestDeletion(user, auth)
	f.ok(err)
	f.ok(tx.Commit())
	if !f.exists(ref) || pending.Deleted || len(pending.Services) != 3 || pending.Services["app45"].Status != "pending" {
		t.Fatal("incomplete request")
	}
	_, err = f.s.Begin(f.ctx).RequestDeletion(user, proof())
	f.rejected(err)
	list := func() []identity.DeletionCase {
		t.Helper()
		var out []identity.DeletionCase
		cursor := ""
		for {
			read, a := f.adminTx(sid, "")
			rows, next, e := a.Cases(cursor)
			f.ok(e)
			f.ok(read.Commit())
			out = append(out, rows...)
			if next == "" {
				return out
			}
			cursor = next
		}
	}
	review := func(v, client, status string) (*identity.DeletionCase, error) {
		t.Helper()
		write, a := f.adminTx(sid, f.proof(sid, actor, "primary"))
		row, e := a.ReviewDeletion(identity.CaseChange{Account: ref, Version: v, ClientID: client, Status: status})
		if e != nil {
			return nil, e
		}
		return row, write.Commit()
	}
	if got := list(); len(got) != 1 || got[0].ID != pending.ID {
		t.Fatalf("cases %+v", got)
	}
	_, err = review(pending.Version, "", "close")
	f.rejected(err)
	_, err = review(pending.Version, "unregistered", "pending")
	f.rejected(err)
	updated, err := review(pending.Version, "app0", "confirmed")
	f.ok(err)
	_, err = review(pending.Version, "app0", "follow-up")
	f.rejected(err)
	connect("app0")
	_, err = review(updated.Version, "app0", "confirmed")
	f.rejected(err)
	check := list()[0]
	if check.Services["app0"].Status != "pending" {
		t.Fatal("new login didn't reopen review")
	}
	_, err = review(check.Version, "app45", "follow-up")
	f.ok(err)
	f.operator("delete", id)
	check = list()[0]
	if !check.Deleted || check.Services["app45"].Status != "follow-up" || f.exists(identity.Key("linkstate", id)) {
		t.Fatal("deletion lost outstanding follow-up")
	}
	_, err = review(check.Version, "", "close")
	f.rejected(err)
	v := check.Version
	for client := range check.Services {
		row, e := review(v, client, "confirmed")
		f.ok(e)
		v = row.Version
	}
	closed, err := review(v, "", "close")
	f.ok(err)
	if closed.Closed.IsZero() || len(list()) != 0 {
		t.Fatal("case remained open")
	}
	_, err = review(closed.Version, "app0", "pending")
	f.rejected(err)
	f.now = f.now.Add(f.s.AuditTTL + time.Second)
	for i := 0; i < 4 && f.exists(identity.Key("case", ref)); i++ {
		f.sweep()
	}
	if f.exists(identity.Key("case", ref)) {
		t.Fatal("closed case retained beyond expiry")
	}
}

func TestCenterAcceptedEditions(t *testing.T) {
	f := newLifecycle(t)
	f.s.ClientIDs = func() []string { return nil }
	actor, sid := f.administrator()
	id := f.signup(address, "ordinary")
	user := f.login(id, "ordinary")
	ref := identity.AccountRef(id)
	// Upgrade with a custom publication, with no archive from the old binary.
	tx := f.s.Begin(f.ctx)
	f.ok(tx.Create("terms", map[string]any{"Revision": "before-upgrade", "default_language": "ja", "texts": map[string]string{"ja": "旧版"}}, time.Time{}))
	f.ok(tx.Commit())
	legacy := f.terms()
	versions := []string{}
	for i := 0; i < 35; i++ {
		view := f.terms()
		if i == 0 {
			view.Terms = identity.Terms{DefaultLanguage: "", Texts: map[string]string{}}
		} else {
			view.Terms = identity.Terms{DefaultLanguage: "en", Texts: map[string]string{"en": fmt.Sprintf("Edition %d", i), "ja": "翻訳"}}
		}
		write, admin := f.adminTx(sid, f.proof(sid, actor, "primary"))
		next, err := admin.SetTerms(view)
		f.ok(err)
		f.ok(write.Commit())
		if i == 0 {
			var prior identity.Terms
			found, e := f.s.Begin(f.ctx).Get(identity.Key("edition", legacy.Version), &prior)
			f.ok(e)
			if !found || prior.Texts["ja"] != "旧版" {
				t.Fatal("upgrade lost previous custom edition")
			}
			continue
		}
		versions = append(versions, next.Version)
		action := f.s.Begin(f.ctx)
		f.ok(action.AcceptTerms(user, ref, next.Version, "en"))
		f.ok(action.Commit())
	}
	read := f.s.Begin(f.ctx)
	data, err := read.Center(user)
	f.ok(err)
	f.ok(read.Commit())
	if len(data.Accepted) != 32 {
		t.Fatal("unbounded recent decision list")
	}
	v := data.Accepted[len(data.Accepted)-1].Version
	for i := len(versions); i > 0; i-- {
		read = f.s.Begin(f.ctx)
		entry, e := read.AcceptedTerms(user, ref, v)
		f.ok(e)
		f.ok(read.Commit())
		if v != versions[i-1] || entry.Edition.Texts["en"] != fmt.Sprintf("Edition %d", i) || entry.Edition.Texts["ja"] != "翻訳" {
			t.Fatalf("wrong archived edition %d", i)
		}
		v = entry.Decision.Previous
	}
	if v != "" {
		t.Fatal("unexpected older decision")
	}
	for _, args := range [][3]string{{sid, identity.AccountRef(actor), versions[0]}, {sid, ref, versions[0]}, {user, ref, legacy.Version}} {
		_, e := f.s.Begin(f.ctx).AcceptedTerms(args[0], args[1], args[2])
		f.rejected(e)
	}
	f.operator("delete", id)
	_, err = f.s.Begin(f.ctx).AcceptedTerms(user, ref, versions[0])
	f.rejected(err)
	f.sweep()
	if !f.exists(identity.Key("termspurge", id)) {
		t.Fatal("unbounded purge")
	}
	f.sweep()
	if f.exists(identity.Key("termspurge", id)) {
		t.Fatal("unfinished purge")
	}
	for _, version := range versions {
		if f.exists(identity.Key("decision", id, version)) || !f.exists(identity.Key("edition", version)) {
			t.Fatal("invalid retirement")
		}
	}
}
