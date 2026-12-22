package commandwire_test

import (
	"bytes"
	"github.com/anaregdesign/flint/core/commandwire"
	"github.com/anaregdesign/flint/core/identity"
	"reflect"
	"testing"
	"time"
)

func TestCommandEnvelope(t *testing.T) {
	key := bytes.Repeat([]byte{5}, 32)
	c := identity.Command{ID: identity.Key("operation", "abc"), Issuer: "https://issuer", History: "history-1", Issued: time.Now().UTC(), Changes: []identity.Change{{Key: "proof", Data: []byte("opaque-value")}}}
	codec, err := commandwire.New(key, c.Issuer, c.History, "demo")
	if err != nil {
		t.Fatal(err)
	}
	b, err := codec.Seal(c)
	if err != nil || bytes.Contains(b, []byte("proof")) {
		t.Fatal(err)
	}
	got, err := codec.Open(c.Route(), c.ID, b)
	if err != nil || !reflect.DeepEqual(got, c) {
		t.Fatal("round trip", err)
	}
	for _, scope := range [][]string{{c.Issuer, c.History, "test"}, {c.Issuer, "history-2", "demo"}, {"https://other", c.History, "demo"}} {
		peer, _ := commandwire.New(key, scope[0], scope[1], scope[2])
		if _, err = peer.Open(c.Route(), c.ID, b); err == nil {
			t.Fatal("wrong scope")
		}
	}
	if _, err = codec.Open(c.Route(), c.ID+"1", b); err == nil {
		t.Fatal("wrong ID")
	}
	if _, err = codec.Open("mail.auth", c.ID, b); err == nil {
		t.Fatal("wrong route")
	}
	b[0] ^= 1
	if _, err = codec.Open(c.Route(), c.ID, b); err == nil {
		t.Fatal("tampering")
	}
	c.Changes[0].Data = make([]byte, commandwire.MaxData)
	if _, err = codec.Seal(c); err == nil {
		t.Fatal("oversize")
	}
}
