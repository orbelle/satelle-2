package auth

import (
	"errors"
	"time"
)

// Device requests (RFC 8628) and the wrong-code counts of /device are kept
// by the Store, so a request made on one machine is polled and approved on
// any: in memory beside a file store (as before Postgres), in Postgres
// otherwise. Each operation runs with them held exclusively.

type deviceState int

const (
	devicePending deviceState = iota
	deviceApproved
	deviceDenied
)

// deviceRequest is one pending device authorization, named by the SHA-256
// of its device code.
type deviceRequest struct {
	Factory   string // the hub ID of the factory the device asks to act on
	UserCode  string // normalised: 8 characters, no dash
	Principal string // asked for; "" asks for the approving person's own
	Host      string
	Expires   time.Time
	Interval  time.Duration
	LastPoll  time.Time
	State     deviceState
	Account   string // the approving account
	Granted   string // the principal approved
	SignedIn  time.Time
	Approved  time.Time
}

// failures counts wrong or unknown codes of one browser session or account.
type failures struct {
	Count  int
	First  time.Time
	Locked time.Time // locked out until
}

// deviceTx is a backend's device requests and wrong-code counts, held
// exclusively for one operation.
type deviceTx interface {
	// purge drops requests a minute past their expiry and lapsed counts.
	purge(now time.Time) error
	count() (int, error)
	get(key string) (deviceRequest, bool, error)
	// byUserCode finds the live pending request of a normalised user code.
	byUserCode(code string, now time.Time) (string, deviceRequest, bool, error)
	put(key string, d deviceRequest) error
	remove(key string) error
	failures(key string) (failures, bool, error)
	putFailures(key string, f failures) error
}

// lapsed reports whether a wrong-code count no longer matters at now.
func (f failures) lapsed(now time.Time) bool {
	if f.Locked.IsZero() {
		return !now.Before(f.First.Add(DeviceLockout))
	}
	return !now.Before(f.Locked)
}

var errTooManyDevices = errors.New("too many pending device requests")

// addDevice stores d under key (the SHA-256 of its device code) with a
// fresh user code, unique among the live pending requests, and returns the
// code normalised. It refuses with errTooManyDevices at maxPendingDevices.
func (s *Store) addDevice(key string, d deviceRequest, now time.Time) (string, error) {
	err := s.b.devices(func(tx deviceTx) error {
		if err := tx.purge(now); err != nil {
			return err
		}
		n, err := tx.count()
		if err != nil {
			return err
		}
		if n >= maxPendingDevices {
			return errTooManyDevices
		}
		for {
			code, err := newUserCode()
			if err != nil {
				return err
			}
			code = normalUserCode(code)
			_, _, taken, err := tx.byUserCode(code, now)
			if err != nil {
				return err
			}
			if !taken {
				d.UserCode = code
				break
			}
		}
		return tx.put(key, d)
	})
	return d.UserCode, err
}

// pollOutcome is what a device code's poll finds.
type pollOutcome int

const (
	pollUnknown pollOutcome = iota
	pollExpired
	pollDenied
	pollPending
	pollSlowDown
	pollApproved
)

// pollDevice is one poll of the request under key (RFC 8628 section 3.5):
// unknown; expired or denied (the request is dropped); pending, or slow
// down when polled faster than its interval (which grows by 5 seconds);
// or approved, returning the request, which is dropped so that it grants
// once.
func (s *Store) pollDevice(key string, now time.Time) (deviceRequest, pollOutcome, error) {
	var d deviceRequest
	out := pollUnknown
	err := s.b.devices(func(tx deviceTx) error {
		var ok bool
		var err error
		if d, ok, err = tx.get(key); err != nil || !ok {
			return err
		}
		switch {
		case !now.Before(d.Expires):
			out = pollExpired
			return tx.remove(key)
		case d.State == deviceDenied:
			out = pollDenied
			return tx.remove(key)
		case d.State == devicePending:
			out = pollPending
			if !d.LastPoll.IsZero() && now.Sub(d.LastPoll) < d.Interval {
				out = pollSlowDown
				d.Interval += 5 * time.Second
			}
			d.LastPoll = now
			return tx.put(key, d)
		}
		out = pollApproved
		return tx.remove(key)
	})
	if err != nil {
		return deviceRequest{}, pollUnknown, err
	}
	return d, out, nil
}

// tryUserCode is a code entered at /device by a browser session or account
// (keys). While any key is locked out it returns when the lock ends. A code
// that matches no live pending request ("" never does) counts against every
// key, and DeviceMaxFailures of them lock a key out for DeviceLockout. A
// matching request is passed to decide, and kept as decide leaves it when
// decide reports a change.
func (s *Store) tryUserCode(keys []string, code string, now time.Time, decide func(d *deviceRequest) bool) (locked time.Time, d deviceRequest, found bool, err error) {
	err = s.b.devices(func(tx deviceTx) error {
		if err := tx.purge(now); err != nil {
			return err
		}
		for _, k := range keys {
			f, ok, err := tx.failures(k)
			if err != nil {
				return err
			}
			if ok && !f.Locked.IsZero() && now.Before(f.Locked) {
				locked = f.Locked
				return nil
			}
		}
		var key string
		if code != "" {
			var err error
			if key, d, found, err = tx.byUserCode(code, now); err != nil {
				return err
			}
		}
		if !found {
			for _, k := range keys {
				f, ok, err := tx.failures(k)
				if err != nil {
					return err
				}
				if !ok {
					f = failures{First: now}
				}
				if f.Count++; f.Count >= DeviceMaxFailures {
					f.Locked = now.Add(DeviceLockout)
				}
				if err := tx.putFailures(k, f); err != nil {
					return err
				}
			}
			return nil
		}
		if decide(&d) {
			return tx.put(key, d)
		}
		return nil
	})
	if err != nil {
		return time.Time{}, deviceRequest{}, false, err
	}
	return locked, d, found, nil
}
