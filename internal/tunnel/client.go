// Package tunnel talks to the cindertunnel running on this computer, if
// there is one, through its local app API (cinder D030, D031, D036).
// persona uses it to carry records between the owner's own devices
// (D006) and works fully without it. No cinder code is imported.
package tunnel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultURL is where cindertunnel listens (its -ui-addr default).
const DefaultURL = "http://127.0.0.1:8089"

// AppName is how persona appears in cindertunnel's Apps.
const AppName = "persona"

// Name is the hosted name persona's channel belongs to; Channel is the
// channel under it.
const (
	Name    = "persona"
	Channel = "records"
)

// MaxItem is the largest item a channel carries.
const MaxItem = 256 << 10

var (
	// ErrNotRunning: nothing answers at the address.
	ErrNotRunning = errors.New("cindertunnel isn't running on this computer")
	// ErrNotAllowed: the token is missing, revoked, or lacks a scope.
	ErrNotAllowed = errors.New("cindertunnel doesn't allow persona (any more)")
	// ErrDenied: the user said no in cindertunnel.
	ErrDenied = errors.New("the request was denied in cindertunnel")
	// ErrExpired: nobody answered the request in time.
	ErrExpired = errors.New("the request wasn't answered in cindertunnel in time")
)

// APIError is cindertunnel's refusal of a call.
type APIError struct {
	Code   int
	Detail string
}

func (e *APIError) Error() string {
	if e.Detail == "" {
		return fmt.Sprintf("cindertunnel answered HTTP %d", e.Code)
	}
	return "cindertunnel: " + e.Detail
}

// Code is the HTTP status of cindertunnel's refusal in err, or 0.
func Code(err error) int {
	var e *APIError
	if errors.As(err, &e) {
		return e.Code
	}
	return 0
}

// Scopes is what persona asks for: only the device that hosts asks to
// host the name and to attach devices to it.
func Scopes(host bool) []string {
	s := []string{"devices:read", "use:" + Name}
	if host {
		s = append(s, "host:"+Name, "attach:"+Name)
	}
	return s
}

// Client is a connection to the local cindertunnel.
type Client struct {
	URL   string // "" means DefaultURL
	Token string
}

// Longer than cindertunnel's 30 second wait for the user's answer. No
// proxy: the address is this computer's. No redirects: the token must
// not follow one.
var httpClient = &http.Client{Timeout: 45 * time.Second, Transport: &http.Transport{Proxy: nil, MaxIdleConns: 2, IdleConnTimeout: 30 * time.Second},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (c Client) do(ctx context.Context, method, path string, in, out any) error {
	base := c.URL
	if base == "" {
		base = DefaultURL
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base, "/")+path, body)
	if err != nil {
		return errors.New("cindertunnel's address isn't usable")
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	res, err := httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var ue *url.Error
		if errors.As(err, &ue) && ue.Timeout() {
			return errors.New("cindertunnel didn't answer in time")
		}
		return ErrNotRunning
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNoContent:
		return nil
	case strings.HasPrefix(path, "/v1/app/") && (res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden):
		return ErrNotAllowed
	case res.StatusCode != http.StatusOK:
		var a struct {
			Detail string `json:"detail"`
		}
		_ = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&a)
		return &APIError{res.StatusCode, Clean(a.Detail)}
	}
	// 50 items of 256 KiB in base64 is the largest answer.
	if err := json.NewDecoder(io.LimitReader(res.Body, 24<<20)).Decode(out); err != nil {
		return errors.New("what answers at cindertunnel's address isn't cindertunnel")
	}
	return nil
}

// Clean keeps an answer's text to one short printable line.
func Clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200]) + "…"
	}
	return s
}

// RequestAccess asks for scopes and waits for the user's answer in
// cindertunnel's Apps. The token is shown once: keep it.
func (c Client) RequestAccess(ctx context.Context, scopes []string) (string, error) {
	c.Token = ""
	var a struct{ ID, State, Token string }
	if err := c.do(ctx, http.MethodPost, "/v1/apps/request", map[string]any{"name": AppName, "scopes": scopes}, &a); err != nil {
		return "", err
	}
	id := a.ID
	for {
		a.State, a.Token = "", ""
		err := c.do(ctx, http.MethodPost, "/v1/apps/request/wait", map[string]string{"id": id}, &a)
		switch {
		case Code(err) == http.StatusNotFound || errors.Is(err, context.DeadlineExceeded):
			return "", ErrExpired
		case err != nil:
			return "", err
		case a.State == "approved" && a.Token != "":
			return a.Token, nil
		case a.State == "denied":
			return "", ErrDenied
		case a.State != "pending":
			return "", errors.New("cindertunnel gave an unexpected answer")
		}
		select { // an answer that comes at once must not make this spin
		case <-ctx.Done():
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// Granted lists the token's scopes.
func (c Client) Granted(ctx context.Context) ([]string, error) {
	var a struct{ Scopes []string }
	err := c.do(ctx, http.MethodGet, "/v1/app/whoami", nil, &a)
	return a.Scopes, err
}

// Devices is My devices: the checked group, this device, and the
// friends that reach each other device.
type Devices struct {
	Group Group
	Self  string
	// Friend is the friend to send to, by device; missing when none
	// reaches it now.
	Friend map[string]string
	// Device is the reverse, for every friend id a device is known by.
	Device map[string]string
}

// ErrNoGroup: this computer isn't in a My devices group.
var ErrNoGroup = errors.New("this computer isn't in cindertunnel's My devices: add it there first")

// Devices reads My devices and checks its signed chain. Which friend
// reaches which device is cindertunnel's word.
func (c Client) Devices(ctx context.Context) (Devices, error) {
	var a struct {
		SelfID  string `json:"self_id"`
		Members []struct {
			ID        string   `json:"id"`
			FriendID  string   `json:"friend_id"`
			FriendIDs []string `json:"friend_ids"`
		} `json:"members"`
		Chain []ChainEntry `json:"chain"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/app/devices", nil, &a); err != nil {
		return Devices{}, err
	}
	if len(a.Chain) == 0 {
		return Devices{}, ErrNoGroup
	}
	g, err := CheckChain(a.Chain)
	if err != nil {
		return Devices{}, err
	}
	if _, ok := g.Members[a.SelfID]; !ok {
		return Devices{}, ErrNoGroup
	}
	d := Devices{Group: g, Self: a.SelfID, Friend: map[string]string{}, Device: map[string]string{}}
	for _, m := range a.Members {
		if _, ok := g.Members[m.ID]; !ok || m.ID == a.SelfID {
			continue
		}
		for _, f := range append(m.FriendIDs, m.FriendID) {
			if f == "" {
				continue
			}
			if was, ok := d.Device[f]; ok && was != m.ID {
				return Devices{}, errors.New("cindertunnel names two devices for one friend")
			}
			d.Device[f] = m.ID
		}
		if m.FriendID != "" {
			d.Friend[m.ID] = m.FriendID
		}
	}
	return d, nil
}

// Attached is a friend a hosted name is open to; Device is set for one
// of the owner's own devices.
type Attached struct {
	ID     string `json:"id"`
	Device string `json:"device"`
}

func (c Client) dir(ctx context.Context, action string, in any) ([]Attached, error) {
	var a struct {
		Directories []struct {
			Name    string     `json:"name"`
			Friends []Attached `json:"friends"`
		} `json:"directories"`
	}
	err := c.do(ctx, http.MethodPost, "/v1/app/directories/"+Name+"/"+action, in, &a)
	for _, d := range a.Directories {
		if d.Name == Name {
			return d.Friends, err
		}
	}
	return nil, err
}

// Host hosts persona's name on this device (again) and says who it's
// open to. Without a license here the error's Code is 402.
func (c Client) Host(ctx context.Context) ([]Attached, error) {
	return c.dir(ctx, "host", map[string]any{})
}

// Unhost stops hosting it.
func (c Client) Unhost(ctx context.Context) error {
	_, err := c.dir(ctx, "unhost", map[string]any{})
	return err
}

// Attach opens the name to a friend.
func (c Client) Attach(ctx context.Context, friend string) error {
	_, err := c.dir(ctx, "attach", map[string]any{"friend_id": friend})
	return err
}

// Detach closes it to a friend; one that wasn't attached is no error.
func (c Client) Detach(ctx context.Context, friend string) error {
	_, err := c.dir(ctx, "detach", map[string]any{"friend_id": friend})
	if Code(err) == http.StatusNotFound {
		return nil
	}
	return err
}

const channelPath = "/v1/app/channels/" + Name + "/" + Channel + "/"

// Item is a received item, kept by cindertunnel until acknowledged.
type Item struct {
	ID         string    `json:"id"`
	From       string    `json:"from"` // a friend id
	ReceivedAt time.Time `json:"received_at"`
	Data       []byte    `json:"data"`
}

// Inbox lists up to 50 received items, oldest first. withheld counts
// those held back because the hosting device's license has lapsed.
func (c Client) Inbox(ctx context.Context) (items []Item, withheld int, err error) {
	var a struct {
		Items    []Item
		Withheld int
	}
	err = c.do(ctx, http.MethodGet, channelPath+"inbox?limit=50", nil, &a)
	return a.Items, a.Withheld, err
}

// Ack removes received items.
func (c Client) Ack(ctx context.Context, ids []string) error {
	return c.do(ctx, http.MethodPost, channelPath+"ack", map[string]any{"ids": ids}, nil)
}

// Send queues data for a friend; cindertunnel delivers it when that
// device is online.
func (c Client) Send(ctx context.Context, friend string, data []byte) (string, error) {
	var a struct{ ID string }
	err := c.do(ctx, http.MethodPost, channelPath+"send", map[string]any{"to": friend, "data": data}, &a)
	if err == nil && a.ID == "" {
		err = errors.New("cindertunnel gave an unexpected answer")
	}
	return a.ID, err
}

// The states of a sent item.
const (
	Queued    = "queued"
	Delivered = "delivered"
	Failed    = "failed"
)

// Sent is a sent item's state. cindertunnel lists it for a week.
type Sent struct {
	ID    string `json:"id"`
	To    string `json:"to"`
	State string `json:"state"`
	Error string `json:"error"`
}

// Outgoing lists sent items by id.
func (c Client) Outgoing(ctx context.Context) (map[string]Sent, error) {
	var a struct{ Outgoing []Sent }
	err := c.do(ctx, http.MethodGet, channelPath+"outgoing", nil, &a)
	out := map[string]Sent{}
	for _, s := range a.Outgoing {
		s.Error = Clean(s.Error)
		out[s.ID] = s
	}
	return out, err
}
