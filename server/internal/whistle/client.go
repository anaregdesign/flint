// Package whistle publishes a complete, sealed operation to Carabiner.
package whistle

import (
	"connectrpc.com/connect"
	"context"
	"crypto/tls"
	"github.com/anaregdesign/flint/core/commandwire"
	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/whistle/sdks/go"
	"net/http"
	"time"
)

type Client struct {
	codec     *commandwire.Codec
	transport *http.Transport
	service   *sdk.Client
}

func New(url, namespace string, transport *tls.Config, dataKey []byte, issuer, history string) (*Client, error) {
	if transport == nil || len(transport.Certificates) != 1 {
		return nil, identity.ErrInvalid
	}
	codec, err := commandwire.New(dataKey, issuer, history, namespace)
	if err != nil {
		return nil, err
	}
	tr := &http.Transport{TLSClientConfig: transport, ForceAttemptHTTP2: true}
	service, err := sdk.NewClient(&http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, url, namespace)
	if err != nil {
		return nil, err
	}
	return &Client{codec, tr, service}, nil
}
func (c *Client) Close() { c.transport.CloseIdleConnections() }

func (c *Client) lookup(ctx context.Context, job identity.Command) (string, error) {
	res, err := c.service.LookupPublish(ctx, "flint."+job.Route(), job.ID)
	if connect.CodeOf(err) == connect.CodeNotFound {
		return "", nil
	}
	if err != nil {
		return "", identity.ErrUnknown
	}
	return res.PublicationId, nil
}

const rpcBudget = 3 * time.Second

func resend(first, now time.Time) bool {
	return !now.Before(first) && now.Add(rpcBudget).Before(first.Add(7*24*time.Hour))
}

func (c *Client) PublishCommand(ctx context.Context, job identity.Command) (string, error) {
	data, err := c.codec.Seal(job)
	if err != nil {
		return "", err
	}
	m := &sdk.Message{Topic: "flint." + job.Route(), Id: job.ID, Data: data, Source: "flint", Type: "flint.command.v1", ContentType: "application/octet-stream"}
	for i := 0; i < 2; i++ {
		if !resend(job.Issued, time.Now().UTC()) {
			return "", identity.ErrUnknown
		}
		call, cancel := context.WithTimeout(ctx, rpcBudget)
		res, err := c.service.Publish(call, m)
		cancel()
		if err == nil {
			return res.PublicationId, nil
		}
		switch connect.CodeOf(err) {
		case connect.CodeAlreadyExists:
			return "", identity.ErrConflict
		case connect.CodeInvalidArgument:
			return "", identity.ErrInvalid
		}
		lookup, stop := context.WithTimeout(ctx, rpcBudget)
		existing, e := c.lookup(lookup, job)
		stop()
		if e != nil || existing != "" || ctx.Err() != nil {
			// An ID hit provides no evidence of the original bytes. The caller
			// cannot use a lookup result alone to obtain a session or code.
			return "", identity.ErrUnknown
		}
	}
	return "", identity.ErrUnknown
}
