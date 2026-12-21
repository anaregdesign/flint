// Package config validates Worker-only transport settings at startup.
package config

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	shared "github.com/anaregdesign/flint/core/config"
)

type Runtime struct {
	Base    shared.Runtime
	Listen  string
	TLS     *tls.Config
	Whistle Whistle
}

type Whistle struct {
	URL            string
	Roots          *x509.CertPool
	TrustedIngress bool
	Routes         map[string]Credentials
}

type Credentials struct {
	Publish, Push string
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
	c.Whistle.URL = value("WHISTLE_URL")
	u, err := url.Parse(c.Whistle.URL)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" ||
		strings.ContainsAny(c.Whistle.URL, "?#\\ \t\n\r") || strings.HasSuffix(u.Host, ":") ||
		!shared.ValidPort(u.Port(), true) || u.Scheme != "https" && !(u.Scheme == "http" && loopback(u.Hostname())) {
		return Runtime{}, errors.New("FLINT_WHISTLE_URL requires an HTTPS origin or literal loopback HTTP")
	}
	if path := value("WHISTLE_CA_FILE"); path != "" {
		body, err := read(path, 1<<20)
		c.Whistle.Roots = x509.NewCertPool()
		if err != nil || u.Scheme != "https" || !c.Whistle.Roots.AppendCertsFromPEM(body) {
			return Runtime{}, errors.New("invalid FLINT_WHISTLE_CA_FILE")
		}
	}
	dir := value("WHISTLE_CREDENTIAL_DIR")
	if dir == "" {
		return Runtime{}, errors.New("FLINT_WHISTLE_CREDENTIAL_DIR is required")
	}
	used := make(map[string]bool)
	token := func(file string) (string, error) {
		raw, err := read(filepath.Join(dir, file), 4098)
		v := strings.TrimSpace(string(raw))
		if err != nil || len(v) < 32 || len(v) > 4096 || !bearer.MatchString(v) || used[v] {
			return "", errors.New("missing, invalid or reused Whistle credential for " + file)
		}
		used[v] = true
		return v, nil
	}
	c.Whistle.Routes = make(map[string]Credentials)
	for _, name := range []string{"reconcile", "mail.auth", "mail.notification", "events", "purge"} {
		var cred Credentials
		cred.Publish, err = token(name + ".publish")
		if err != nil {
			return Runtime{}, err
		}
		if !c.Whistle.TrustedIngress {
			cred.Push, err = token(name + ".push")
			if err != nil {
				return Runtime{}, err
			}
		}
		c.Whistle.Routes[name] = cred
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
