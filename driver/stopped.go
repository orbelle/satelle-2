package driver

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/hub"
)

const (
	StoppedHubSilence   = 2 * time.Minute
	StoppedChurnWindow  = 10 * time.Minute
	StoppedChurnCount   = 3
	StoppedRequestAfter = 5 * time.Minute
	StoppedClearAfter   = 2 * time.Minute
	SlowHubWindow       = time.Minute
	SlowHubMedian       = 2 * time.Second
	StoppedFile         = "factory-stopped"
	HubLatencyFile      = "hub-latency"
)

type HubLatency struct {
	MedianMS int64  `json:"median_ms"`
	Samples  int    `json:"samples"`
	At       string `json:"at"`
}

func (l HubLatency) Slow() bool {
	return time.Duration(l.MedianMS)*time.Millisecond > SlowHubMedian
}

type latencySample struct {
	at   time.Time
	took time.Duration
}

type expiredSession struct {
	at time.Time
	id string
}

type spell struct {
	since, last time.Time
	causes      []string
	reason      string
	evidence    factory.StoppedEvidence
	stopped     factory.StoppedWork
	request     string
	asked       bool
	failed      string
}

type alarm struct {
	failing   time.Time
	probing   time.Time
	hubOK     time.Time
	answering bool
	latencies []latencySample
	reclaims  []time.Time
	expired   []expiredSession
	spell     *spell
	ended     []factory.StoppedSpell
	published string
	written   bool
	announced string
}

func StoppedSpellIn(runtime string) *factory.StoppedSpell {
	b, err := os.ReadFile(filepath.Join(runtime, StoppedFile))
	if err != nil {
		return nil
	}
	var sp factory.StoppedSpell
	if json.Unmarshal(b, &sp) != nil || sp.Since == "" {
		return nil
	}
	return &sp
}

func HubLatencyIn(runtime string) (HubLatency, bool) {
	b, err := os.ReadFile(filepath.Join(runtime, HubLatencyFile))
	if err != nil {
		return HubLatency{}, false
	}
	var l HubLatency
	if json.Unmarshal(b, &l) != nil || l.Samples == 0 {
		return HubLatency{}, false
	}
	return l, true
}

func (d *Driver) hubAnswered(took time.Duration) {
	now := d.now()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.alarm.hubOK, d.alarm.failing, d.alarm.probing, d.alarm.answering = now, time.Time{}, time.Time{}, true
	d.alarm.latencies = append(d.alarm.latencies, latencySample{now, took})
}

func (d *Driver) hubProbed(took time.Duration) {
	now := d.now()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.alarm.answering {
		d.alarm.probing = time.Time{}
		if !d.commandsProveHub() {
			d.alarm.failing = time.Time{}
		}
	}
	d.alarm.answering = true
	d.alarm.latencies = append(d.alarm.latencies, latencySample{now, took})
}

func (d *Driver) hubProbeTimedOut(took time.Duration) {
	now := d.now()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.alarm.latencies = append(d.alarm.latencies, latencySample{now, took})
	d.alarm.answering = false
	if d.alarm.probing.IsZero() {
		d.alarm.probing = now
	}
}

func (d *Driver) commandsProveHub() bool {
	return d.AtEpoch != nil && !d.Once
}

func (d *Driver) hubReplied(err error, took time.Duration) {
	switch {
	case err == nil || factory.DriverFenced(err) || factory.DriverHeld(err) || hub.Busy(err):
		// A busy hub shed the command: it answered, and is not silent.
		d.hubAnswered(took)
	case !hub.Unreachable(err) && !hub.Revoked(err):
		d.hubTimedOut(took)
	}
}

func (a *alarm) silentSince() time.Time {
	switch {
	case a.failing.IsZero():
		return a.probing
	case a.probing.IsZero() || a.failing.Before(a.probing):
		return a.failing
	}
	return a.probing
}

func (d *Driver) hubTimedOut(took time.Duration) {
	now := d.now()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.alarm.latencies = append(d.alarm.latencies, latencySample{now, took})
	d.failingLocked(now)
}

func (d *Driver) hubFailed() {
	now := d.now()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.failingLocked(now)
}

func (d *Driver) failingLocked(now time.Time) {
	d.alarm.answering = false
	if d.alarm.failing.IsZero() {
		d.alarm.failing = now
	}
}

func (d *Driver) noteReclaim() {
	now := d.now()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.alarm.reclaims = append(d.alarm.reclaims, now)
}

func (d *Driver) noteExpired(id string) {
	now := d.now()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.alarm.expired = append(d.alarm.expired, expiredSession{now, id})
}

func (d *Driver) currentSpell() *factory.StoppedSpell {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.alarm.spell == nil {
		return nil
	}
	sp := d.alarm.spell.public()
	return &sp
}

func (sp *spell) public() factory.StoppedSpell {
	return factory.StoppedSpell{Since: rfc3339(sp.since), Reason: sp.reason, Causes: slices.Clone(sp.causes),
		Stopped: sp.stopped, Evidence: sp.evidence, Request: sp.request}
}

func rfc3339(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func median(samples []latencySample) time.Duration {
	if len(samples) == 0 {
		return 0
	}
	took := make([]time.Duration, len(samples))
	for i, s := range samples {
		took[i] = s.took
	}
	slices.Sort(took)
	n := len(took)
	if n%2 == 1 {
		return took[n/2]
	}
	return (took[n/2-1] + took[n/2]) / 2
}

func (d *Driver) stoppedWork() factory.StoppedWork {
	d.mu.Lock()
	defer d.mu.Unlock()
	w := factory.StoppedWork{Sessions: len(d.own) + len(d.stranded), Reviews: len(d.held) + len(d.reviewing)}
	if d.training {
		w.Trains = 1
	}
	return w
}

func (d *Driver) watchStopped() {
	if d.Hub == nil && d.AtEpoch == nil {
		return
	}
	now := d.now()
	work := d.stoppedWork()
	d.mu.Lock()
	a := &d.alarm
	a.latencies = slices.DeleteFunc(a.latencies, func(s latencySample) bool { return now.Sub(s.at) > SlowHubWindow })
	a.reclaims = slices.DeleteFunc(a.reclaims, func(t time.Time) bool { return now.Sub(t) > StoppedChurnWindow })
	a.expired = slices.DeleteFunc(a.expired, func(e expiredSession) bool { return now.Sub(e.at) >= StoppedClearAfter })
	latency := HubLatency{MedianMS: median(a.latencies).Milliseconds(), Samples: len(a.latencies), At: rfc3339(now)}
	var causes, reasons []string
	var held time.Time
	var failing string
	if silent := a.silentSince(); !silent.IsZero() && now.Sub(silent) >= StoppedHubSilence {
		held = now
		failing = rfc3339(silent)
		causes = append(causes, factory.StoppedHubSilent)
		reasons = append(reasons, fmt.Sprintf("no hub command has succeeded for %s (failing since %s)", now.Sub(silent).Round(time.Second), rfc3339(silent)))
	}
	if len(a.reclaims) >= StoppedChurnCount {
		held = now
		causes = append(causes, factory.StoppedLeaseChurn)
		reasons = append(reasons, fmt.Sprintf("the driver lost and re-claimed its lease %d times in %s", len(a.reclaims), StoppedChurnWindow))
	}
	var expired []string
	for _, e := range a.expired {
		if !slices.Contains(expired, e.id) {
			expired = append(expired, e.id)
		}
		if e.at.After(held) {
			held = e.at
		}
	}
	if len(expired) > 0 {
		causes = append(causes, factory.StoppedSessionExpiry)
		reasons = append(reasons, "session(s) stopped at their cached lease expiry: "+strings.Join(expired, ", "))
	}
	evidence := factory.StoppedEvidence{HubMedianMS: latency.MedianMS, HubSamples: latency.Samples,
		LeaseReclaims: len(a.reclaims), StoppedSessions: expired, HubFailingSince: failing}
	if !a.hubOK.IsZero() {
		evidence.LastHubOK = rfc3339(a.hubOK)
	}
	var started, ended *factory.StoppedSpell
	switch {
	case len(causes) > 0 && a.spell == nil:
		a.spell = &spell{since: now}
		fallthrough
	case len(causes) > 0:
		sp := a.spell
		if held.After(sp.last) {
			sp.last = held
		}
		sessions := slices.Clone(sp.evidence.StoppedSessions)
		for _, id := range evidence.StoppedSessions {
			if !slices.Contains(sessions, id) {
				sessions = append(sessions, id)
			}
		}
		evidence.StoppedSessions = sessions
		evidence.LeaseReclaims = max(evidence.LeaseReclaims, sp.evidence.LeaseReclaims)
		sp.stopped, sp.evidence = work, evidence
		sp.reason = strings.Join(reasons, "; ")
		for _, c := range causes {
			if !slices.Contains(sp.causes, c) {
				sp.causes = append(sp.causes, c)
			}
		}
		if sp.since.Equal(now) {
			p := sp.public()
			started = &p
		}
	case a.spell != nil && now.Sub(a.spell.last) >= StoppedClearAfter:
		p := a.spell.public()
		p.Until = rfc3339(now)
		a.ended = append(a.ended, p)
		ended = &p
		a.spell = nil
	}
	var publish *factory.StoppedSpell
	if a.spell != nil {
		p := a.spell.public()
		publish = &p
	}
	d.mu.Unlock()
	d.writeRuntime(latency, publish)
	switch {
	case started != nil:
		d.logf("FACTORY STOPPED since %s: %s; stopped: %s", started.Since, started.Reason, started.Stopped)
	case ended != nil:
		d.logf("factory moving again: the stop since %s (%s) cleared at %s", ended.Since, strings.Join(ended.Causes, ", "), ended.Until)
	}
	d.askOwner(now)
	d.recordSpells()
}

func (d *Driver) writeRuntime(latency HubLatency, sp *factory.StoppedSpell) {
	dir := d.runtime()
	if latency.Samples > 0 {
		if b, err := json.Marshal(latency); err == nil {
			_ = os.WriteFile(filepath.Join(dir, HubLatencyFile), b, 0o600)
		}
	} else {
		_ = os.Remove(filepath.Join(dir, HubLatencyFile))
	}
	var b []byte
	if sp != nil {
		b, _ = json.Marshal(sp)
	}
	announce := spellIdentity(sp)
	d.mu.Lock()
	changed := !d.alarm.written || d.alarm.published != string(b)
	if d.alarm.written && d.alarm.announced != announce {
		d.reported = time.Time{}
	}
	d.alarm.published, d.alarm.written, d.alarm.announced = string(b), true, announce
	d.mu.Unlock()
	if !changed {
		return
	}
	if sp == nil {
		_ = os.Remove(filepath.Join(dir, StoppedFile))
		return
	}
	_ = os.WriteFile(filepath.Join(dir, StoppedFile), b, 0o600)
}

func spellIdentity(sp *factory.StoppedSpell) string {
	if sp == nil {
		return ""
	}
	return sp.Since + "\x00" + sp.Request
}

func (d *Driver) askOwner(now time.Time) {
	d.mu.Lock()
	sp := d.alarm.spell
	due := sp != nil && !sp.asked && now.Sub(sp.since) >= StoppedRequestAfter && d.Factory != nil
	var p factory.StoppedSpell
	if due {
		p = sp.public()
	}
	d.mu.Unlock()
	if !due {
		return
	}
	id, _, err := d.Factory.RaiseFactoryStopped(p)
	d.mu.Lock()
	repeated := err != nil && sp.failed == err.Error()
	if err != nil {
		sp.failed = err.Error()
	} else {
		sp.asked, sp.request = true, id
	}
	d.mu.Unlock()
	switch {
	case err == nil:
		d.logf("factory stopped since %s: raised %s to the owner", p.Since, id)
	case !repeated:
		d.logf("factory stopped since %s: the request to the owner is not raised yet: %v; asking again at the next sweep", p.Since, err)
	}
}

func (d *Driver) recordSpells() {
	d.mu.Lock()
	ended := slices.Clone(d.alarm.ended)
	d.mu.Unlock()
	if len(ended) == 0 || d.Factory == nil {
		return
	}
	var kept []factory.StoppedSpell
	for _, sp := range ended {
		if _, err := d.Factory.RecordFactorySpell(sp); err != nil {
			kept = append(kept, sp)
		}
	}
	d.mu.Lock()
	d.alarm.ended = append(kept, d.alarm.ended[len(ended):]...)
	d.mu.Unlock()
}
