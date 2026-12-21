package whistle

import (
	"context"
	"errors"
	"net/http"

	"connectrpc.com/connect"
	"github.com/anaregdesign/flint/core/identity"
	"github.com/anaregdesign/flint/worker/internal/config"
	"github.com/anaregdesign/whistle/sdks/go"
)

type Client struct {
	codec
	config    config.Whistle
	service   *sdk.Client
	transport *http.Transport
}

func New(c config.Whistle, dataKey []byte, issuer, history string) (*Client, error) {
	if c.TLS == nil || len(c.TLS.Certificates) != 1 {
		return nil, errors.New("Whistle requires a publisher certificate")
	}
	tr := &http.Transport{TLSClientConfig: c.TLS, ForceAttemptHTTP2: true}
	service, err := sdk.NewClient(&http.Client{Transport: tr}, c.URL, c.Namespace)
	if err != nil {
		return nil, err
	}
	return &Client{codec: newCodec(dataKey, issuer, history), config: c, service: service, transport: tr}, nil
}

func (c *Client) Close() { c.transport.CloseIdleConnections() }

// With non-nil messages, the pinned SDK returns Connect errors for failed
// calls and local validation errors for contradictory success receipts.
// Transport errors must never turn an uncertain outcome into a new Publish.
func admissionError(err error) error {
	var rpc *connect.Error
	if errors.As(err, &rpc) {
		if rpc.Code() == connect.CodeAlreadyExists {
			return identity.ErrInvalid
		}
		return identity.ErrUnavailable
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return identity.ErrUnavailable
	}
	return identity.ErrInvalid
}

func (c *Client) publish(ctx context.Context, m *sdk.Message) (string, error) {
	res, err := c.service.Publish(ctx, m)
	if err != nil {
		return "", admissionError(err)
	}
	return res.PublicationId, nil
}

func (c *Client) Publish(ctx context.Context, ref identity.JobRef) (string, error) {
	m, err := c.message(ref)
	if err != nil {
		return "", err
	}
	return c.publish(ctx, m)
}

func (c *Client) Lookup(ctx context.Context, ref identity.JobRef) (string, error) {
	m, err := c.message(ref)
	if err != nil {
		return "", err
	}
	res, err := c.service.LookupPublish(ctx, m.Topic, m.Id)
	if err != nil {
		if connect.CodeOf(err) == connect.CodeNotFound {
			return "", nil
		}
		return "", admissionError(err)
	}
	return res.PublicationId, nil
}
