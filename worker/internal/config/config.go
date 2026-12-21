// Package config validates Worker-only transport settings at startup.
package config

import (
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	shared "github.com/anaregdesign/flint/core/config"
)

type Runtime struct {
	WakeToken string
	Base      shared.Runtime
	Document  shared.ClientIdentity
	Listen    string
	TLS       *tls.Config
	Whistle   Whistle
}

type Whistle struct {
	Namespace      string
	URL            string
	TLS            *tls.Config
	TrustedIngress bool
	Routes         map[string]string
}

func Load() (Runtime, error) {
	base, err := shared.LoadWorkerBase()
	if err != nil {
		return Runtime{}, err
	}
	return load(base, os.LookupEnv)
}

func load(base shared.Runtime, lookup shared.Lookup) (Runtime, error) {
	value := func(key string) string {
		v, _ := lookup("FLINT_" + key)
		return v
	}
	c := Runtime{Base: base, Listen: value("LISTEN")}
	host, port, err := net.SplitHostPort(c.Listen)
	if err != nil || !shared.ValidPort(port, false) {
		return Runtime{}, errors.New("FLINT_LISTEN requires host:port")
	}
	mode, set := lookup("FLINT_PUSH_AUTH")
	if set && mode != "ingress" && mode != "bearer" {
		return Runtime{}, errors.New("FLINT_PUSH_AUTH must be bearer or ingress")
	}
	c.Whistle.TrustedIngress = mode == "ingress"
	cert, key := value("TLS_CERT_FILE"), value("TLS_KEY_FILE")
	if cert != "" || key != "" {
		pair, err := tls.LoadX509KeyPair(cert, key)
		if err != nil || pair.Leaf == nil || time.Now().Before(pair.Leaf.NotBefore) || !time.Now().Before(pair.Leaf.NotAfter) {
			return Runtime{}, errors.New("invalid Worker TLS certificate or key")
		}
		c.TLS = &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}
	} else if !c.Whistle.TrustedIngress && !loopback(host) {
		return Runtime{}, errors.New("Worker requires TLS outside loopback or private authenticated ingress")
	}
	c.Document, err = shared.LoadClientIdentity(base.CAFile, base.CertFile, base.KeyFile)
	if err != nil {
		return Runtime{}, errors.New("invalid Flashlight client identity")
	}
	publisher, err := shared.LoadClientIdentity(base.CAFile, value("WHISTLE_CERT_FILE"), value("WHISTLE_KEY_FILE"))
	if err != nil || c.Document.URI() == publisher.URI() {
		return Runtime{}, errors.New("FLINT_WHISTLE_CERT_FILE and FLINT_WHISTLE_KEY_FILE require a distinct publisher identity")
	}
	c.Whistle.Namespace = base.Namespace
	c.Whistle.URL, c.Whistle.TLS = base.CarabinerURL, publisher.TLS()
	dir := value("WHISTLE_CREDENTIAL_DIR")
	if !c.Whistle.TrustedIngress && dir == "" {
		return Runtime{}, errors.New("FLINT_WHISTLE_CREDENTIAL_DIR is required for Push bearer authentication")
	}
	c.WakeToken, err = shared.WakeToken(lookup, base.DataKey)
	if err != nil {
		return Runtime{}, err
	}
	used := map[string]bool{c.WakeToken: true}
	token := func(file string) (string, error) {
		raw, err := read(filepath.Join(dir, file), 4098)
		v := strings.TrimSpace(string(raw))
		if err != nil || len(v) < 32 || len(v) > 4096 || !bearer.MatchString(v) || used[v] {
			return "", errors.New("missing, invalid or reused Whistle credential for " + file)
		}
		used[v] = true
		return v, nil
	}
	c.Whistle.Routes = make(map[string]string)
	for _, name := range []string{"reconcile", "mail.auth", "mail.notification", "events", "purge"} {
		var credential string
		if !c.Whistle.TrustedIngress {
			credential, err = token(name + ".push")
			if err != nil {
				return Runtime{}, err
			}
		}
		c.Whistle.Routes[name] = credential
	}
	return c, nil
}

var bearer = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)

func read(path string, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, errors.New("invalid file")
	}
	return b, nil
}

func loopback(host string) bool {
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}
