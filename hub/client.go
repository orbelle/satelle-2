package hub

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/pool"
)

type Client struct {
	url, token string
	http       *http.Client
}

func NewClient(endpoint, token string) (*Client, error) {
	return NewClientCA(endpoint, token, "")
}

func NewClientCA(endpoint, token, ca string) (*Client, error) {
	u, err := pool.Endpoint(endpoint)
	if err != nil {
		return nil, err
	}
	if token == "" {
		return nil, errors.New("hub token required")
	}
	client, err := httpClient(u.Scheme, ca)
	if err != nil {
		return nil, err
	}
	return &Client{strings.TrimRight(u.String(), "/"), token, client}, nil
}

// httpClient follows no redirects and, with ca, trusts only that PEM CA
// (HTTPS only).
func httpClient(scheme, ca string) (*http.Client, error) {
	client := &http.Client{Timeout: 35 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if ca != "" {
		if scheme != "https" {
			return nil, errors.New("--ca requires HTTPS")
		}
		data, err := os.ReadFile(ca)
		if err != nil {
			return nil, err
		}
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(data) {
			return nil, errors.New("expected a PEM CA certificate")
		}
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
		client.Transport = transport
	}
	return client, nil
}

func (c *Client) call(ctx context.Context, method, path string, body io.Reader, blob *[]byte) (Reply, error) {
	var rep Reply
	req, err := http.NewRequestWithContext(ctx, method, c.url+path, body)
	if err != nil {
		return rep, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Satelle-Protocol", strconv.Itoa(Protocol))
	if strings.HasPrefix(path, "/v1/seed/") {
		req.Header.Set("Content-Type", "application/x-tar")
	} else if method == "POST" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return rep, fmt.Errorf("hub unreachable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == 200 && blob != nil {
		if v := resp.Header.Get("Satelle-Protocol"); v != strconv.Itoa(Protocol) {
			return rep, fmt.Errorf("protocol mismatch: client %d, hub %s", Protocol, v)
		}
		*blob, err = io.ReadAll(io.LimitReader(resp.Body, MaxBlob+1))
		return rep, err
	}
	if err := json.NewDecoder(resp.Body).Decode(&rep); err != nil {
		return rep, fmt.Errorf("hub %s: invalid reply: %w", resp.Status, err)
	}
	if rep.Protocol != Protocol {
		return rep, fmt.Errorf("protocol mismatch: client %d, hub %d", Protocol, rep.Protocol)
	}
	if resp.StatusCode != 200 || rep.Error != "" {
		if rep.Error == ErrDiverged.Error() {
			return rep, ErrDiverged
		}
		return rep, pool.RemoteError{StatusCode: resp.StatusCode, Message: rep.Error}
	}
	return rep, nil
}

func (c *Client) Snapshot(ctx context.Context) (Reply, error) {
	return c.call(ctx, "GET", "/v1/snapshot", nil, nil)
}

func (c *Client) Events(ctx context.Context, after uint64, wait int) (Reply, error) {
	return c.call(ctx, "GET", fmt.Sprintf("/v1/events?after=%d&wait=%d&fold=1", after, wait), nil, nil)
}

func (c *Client) Command(ctx context.Context, cmd Command) (Reply, error) {
	b, err := json.Marshal(cmd)
	if err != nil {
		return Reply{}, err
	}
	return c.call(ctx, "POST", "/v1/command", bytes.NewReader(b), nil)
}

func (c *Client) PutBlob(ctx context.Context, data []byte) (string, error) {
	sum := factory.BlobDigest(data)
	_, err := c.call(ctx, "PUT", "/v1/blobs/"+sum, bytes.NewReader(data), nil)
	return sum, err
}

func (c *Client) Blob(ctx context.Context, sum string) ([]byte, error) {
	if !factory.ValidBlobDigest(sum) {
		return nil, errors.New("invalid blob digest")
	}
	var data []byte
	_, err := c.call(ctx, "GET", "/v1/blobs/"+sum, nil, &data)
	if err != nil {
		return nil, err
	}
	if len(data) > MaxBlob || factory.BlobDigest(data) != sum {
		return nil, errors.New("blob digest mismatch")
	}
	return data, nil
}

// Answers asks the hub at hubURL whether it answers: one HEAD request for
// /healthz, with no credential, following no redirect and trusting only ca
// when one is given, bounded by timeout. Any HTTP reply is an answer; it
// returns the reply's status line. It reads nothing from the ledger.
func Answers(ctx context.Context, hubURL, ca string, timeout time.Duration) (string, error) {
	u, err := pool.Endpoint(HubURL(hubURL))
	if err != nil {
		return "", err
	}
	client, err := httpClient(u.Scheme, ca)
	if err != nil {
		return "", err
	}
	client.Timeout = timeout
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, strings.TrimRight(u.String(), "/")+"/healthz", nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	return resp.Status, nil
}
