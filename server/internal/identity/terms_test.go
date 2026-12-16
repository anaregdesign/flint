package identity_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/anaregdesign/flint/server/internal/identity"
)

func (f *lifecycle) terms() identity.TermsView {
	f.t.Helper()
	tx := f.s.Begin(f.ctx)
	v, err := f.s.Terms(tx)
	f.ok(err)
	f.ok(tx.Commit())
	return v
}

func TestTermsPublishAndReset(t *testing.T) {
	f := newLifecycle(t)
	actor, sid := f.administrator()
	first := f.terms()
	if first.Version == "" || first.Texts == nil || len(first.Texts) != 0 || first.DefaultLanguage != "" || f.exists("terms") {
		t.Fatal("initial read must select built-in translations without writing")
	}
	publication := identity.TermsView{Version: first.Version, Terms: identity.Terms{
		DefaultLanguage: "ja", Texts: map[string]string{"ja": "利用規約\n第1条", "fr": "Conditions", "en": strings.Repeat("x", 16<<10)},
	}}
	_, read := f.adminTx(sid, "")
	if _, err := read.SetTerms(publication); !errors.Is(err, identity.ErrForbidden) {
		t.Fatal("changed terms without proof")
	}
	// A second proof from one actor would advance its account revision.
	second := f.signup(address, "second")
	f.ok(f.execute(sid, f.proof(sid, actor, "primary"), identity.AdminCommand{Action: "promote", Account: second}))
	sid2 := f.login(second, "second")
	a, b := f.proof(sid, actor, "primary"), f.proof(sid2, second, "second")
	winner, admin := f.adminTx(sid, a)
	loser, other := f.adminTx(sid2, b)
	updated, err := admin.SetTerms(publication)
	f.ok(err)
	if _, err = admin.SetTerms(updated); !errors.Is(err, identity.ErrForbidden) {
		t.Fatal("reused grant")
	}
	_, err = other.SetTerms(first)
	f.ok(err)
	f.ok(winner.Commit())
	if !errors.Is(loser.Commit(), identity.ErrConflict) || f.exists(identity.Key("proof", a)) || !f.exists(identity.Key("proof", b)) {
		t.Fatal("commit failed to guard proof and publication together")
	}
	if actual := f.terms(); actual.Version == first.Version || actual.Version != updated.Version || actual.DefaultLanguage != "ja" || len(actual.Texts) != 3 || actual.Texts["ja"] != "利用規約\n第1条" {
		t.Fatal("lost translations")
	}
	reset, admin := f.adminTx(sid2, b)
	defaults, err := admin.SetTerms(identity.TermsView{Terms: first.Terms, Version: updated.Version})
	f.ok(err)
	f.ok(reset.Commit())
	if actual := f.terms(); actual.Version != defaults.Version || actual.Version == first.Version || actual.Version == updated.Version || len(actual.Texts) != 0 || actual.DefaultLanguage != "" {
		t.Fatal("reset lost version guard")
	}
	_, admin = f.adminTx(sid, f.proof(sid, actor, "primary"))
	if _, err = admin.SetTerms(publication); !errors.Is(err, identity.ErrConflict) {
		t.Fatal("stale first edition accepted after reset")
	}
}

func TestInvalidTerms(t *testing.T) {
	f := newLifecycle(t)
	id, sid := f.administrator()
	proof := f.proof(sid, id, "primary")
	v := f.terms()
	for _, terms := range []identity.Terms{
		{}, {DefaultLanguage: "en", Texts: map[string]string{}},
		{Texts: map[string]string{"ja": "No fallback"}},
		{DefaultLanguage: "en", Texts: map[string]string{"ja": "Missing fallback"}},
		{DefaultLanguage: "de", Texts: map[string]string{"de": "Test"}},
		{DefaultLanguage: "en", Texts: map[string]string{"en": "OK", "es": "  \n\t"}},
		{DefaultLanguage: "ja", Texts: map[string]string{"ja": strings.Repeat("文", 5462)}},
		{DefaultLanguage: "ja", Texts: map[string]string{"ja": "\u200b"}},
		{DefaultLanguage: "ja", Texts: map[string]string{"ja": "text\x00"}},
		{DefaultLanguage: "ja", Texts: map[string]string{"ja": "text\u202e"}},
	} {
		_, admin := f.adminTx(sid, proof)
		if _, err := admin.SetTerms(identity.TermsView{Terms: terms, Version: v.Version}); !errors.Is(err, identity.ErrInvalid) {
			t.Fatal("malformed terms accepted")
		}
	}
	if f.exists("terms") {
		t.Fatal("validation wrote a publication")
	}
	tx := f.s.Begin(f.ctx)
	f.ok(tx.Create("terms", map[string]any{"Revision": "1", "default_language": "fr", "texts": map[string]string{"en": "Terms"}}, time.Time{}))
	f.ok(tx.Commit())
	if _, err := f.s.Terms(f.s.Begin(f.ctx)); !errors.Is(err, identity.ErrUnavailable) {
		t.Fatal("corrupt publication fell back to built-in terms")
	}
}
