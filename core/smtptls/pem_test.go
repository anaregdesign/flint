package smtptls

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"strings"
	"testing"
	"time"
)

func TestSMTPMaterial(t *testing.T) {
	now := time.Now()
	issue := func(isCA bool, usage x509.ExtKeyUsage, issuer *x509.Certificate, signer ed25519.PrivateKey) (string, string, *x509.Certificate, ed25519.PrivateKey) {
		t.Helper()
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		cert := &x509.Certificate{
			SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
			BasicConstraintsValid: true, IsCA: isCA, ExtKeyUsage: []x509.ExtKeyUsage{usage},
			KeyUsage: x509.KeyUsageDigitalSignature,
		}
		if isCA {
			cert.KeyUsage = x509.KeyUsageCertSign
		}
		if issuer == nil {
			issuer, signer = cert, priv
		}
		der, err := x509.CreateCertificate(rand.Reader, cert, issuer, pub, signer)
		if err != nil {
			t.Fatal(err)
		}
		cert, err = x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		key, err := x509.MarshalPKCS8PrivateKey(priv)
		if err != nil {
			t.Fatal(err)
		}
		return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
			string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key})), cert, priv
	}
	ca, caKey, root, signer := issue(true, x509.ExtKeyUsageAny, nil, nil)
	other, _, _, _ := issue(true, x509.ExtKeyUsageAny, nil, nil)
	leaf, key, _, _ := issue(false, x509.ExtKeyUsageClientAuth, root, signer)
	server, serverKey, _, _ := issue(false, x509.ExtKeyUsageServerAuth, root, signer)
	if _, err := Roots(ca+other, now); err != nil {
		t.Fatal(err)
	}
	if pair, err := Client(leaf+ca, key, now); err != nil || len(pair.Certificate) != 2 {
		t.Fatal("valid client chain rejected")
	}
	for _, bad := range []string{"", " ", "junk" + ca, ca + "unexpected", ca + key, "-----BEGIN CERTIFICATE-----\nx\n" + ca, leaf,
		strings.Repeat(" ", maxPEM) + ca, ca + leaf} {
		if _, err := Roots(bad, now); err != errInvalid {
			t.Fatal("accepted malformed or non-CA trust input")
		}
	}
	for _, bad := range [][2]string{{"", key}, {leaf, ""}, {ca, caKey}, {leaf, caKey}, {leaf + other, key},
		{leaf, key + key}, {leaf + key, key}, {server, serverKey}, {leaf, key + "junk"}, {leaf, strings.Repeat(" ", maxPEM) + key}} {
		if _, err := Client(bad[0], bad[1], now); err != errInvalid {
			t.Fatal("accepted invalid client identity")
		}
	}
	for _, at := range []time.Time{root.NotBefore.Add(-time.Second), root.NotAfter} {
		if _, err := Roots(ca, at); err != errInvalid {
			t.Fatal("accepted CA outside validity window")
		}
		if _, err := Client(leaf, key, at); err != errInvalid {
			t.Fatal("accepted client outside validity window")
		}
	}
}
