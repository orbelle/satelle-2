package cloud

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/ledger"
)

const (
	ServerName = "satelle-server"
	HubName    = "satelle-hub"

	HealthPath    = "/healthz"
	DevicePath    = "/v1/device"
	TokenPath     = "/v1/token"
	RevokePath    = "/v1/revoke"
	FactoriesPath = "/v1/factories"
	HeadPath      = "/v1/head"
	EventsPath    = "/v1/events"
)

var ErrNotFound = errors.New("not found")

type Factory struct {
	Name   string
	Events uint64
	Last   time.Time
}

type Reader interface {
	Factories(ctx context.Context, account int64) ([]Factory, error)
	Events(ctx context.Context, account int64, factory string, after uint64) ([]ledger.Event, error)
}

type Health struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	Commit   string `json:"commit"`
	Machine  string `json:"machine"`
	Database bool   `json:"database"`
	Schema   int    `json:"schema"`
}

type Fault struct {
	Status int    `json:"-"`
	Text   string `json:"fault"`
}

func (f Fault) Error() string { return f.Text }

func Refuse(status int, format string, args ...any) error {
	return Fault{status, fmt.Sprintf(format, args...)}
}

type Asked struct {
	Machine string `json:"machine"`
}

type Device struct {
	Code    string `json:"device_code"`
	Word    string `json:"user_code"`
	Address string `json:"address"`
	Every   int    `json:"every_seconds"`
}

type Redeem struct {
	Code     string `json:"device_code"`
	Replaces string `json:"replaces"`
}

type Credential struct {
	Token     string `json:"token"`
	Principal string `json:"principal"`
	Hub       string `json:"hub"`
}

type Join struct {
	Name  string       `json:"name"`
	First ledger.Event `json:"first"`
}

type Head struct {
	Sequence uint64 `json:"sequence"`
	Hash     string `json:"hash"`
}

func Origin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
	if err != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", errors.New("it is not the address of a server, such as https://HOST")
	}
	ip := net.ParseIP(u.Hostname())
	loopback := strings.EqualFold(u.Hostname(), "localhost") || ip != nil && ip.IsLoopback()
	if u.Scheme != "https" && !(u.Scheme == "http" && loopback) {
		return "", errors.New("it must be https, or http on a loopback address")
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}
