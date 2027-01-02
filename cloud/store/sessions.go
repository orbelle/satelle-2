package store

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/orbelle/satelle/v2/cloud"
)

var ErrNoPlace = cloud.Refuse(http.StatusBadRequest, "the place in the list of sessions cannot be read")

const (
	keepsSessions = `INSERT INTO cloud.session_records AS r (factory, key, unnamed, started, last, until, machine, record)
		SELECT $1, sha256(n.part || convert_to(c.machine, 'UTF8')), n.unnamed, n.started, n.last, n.until, c.machine, n.record::json
		FROM unnest($3::bytea[], $4::boolean[], $5::timestamptz[], $6::timestamptz[], $7::timestamptz[], $8::text[]) n (part, unnamed, started, last, until, record), cloud.credentials c WHERE c.id = $2
		ON CONFLICT (factory, key) DO UPDATE SET (unnamed, started, last, until, record) = (excluded.unnamed, excluded.started, excluded.last, excluded.until, excluded.record) WHERE r.last <= excluded.last`
	readsSessions = `SELECT unnamed, started, key, machine, record FROM cloud.session_records
		WHERE factory = $1 AND until > clock_timestamp() AND (unnamed, started, key) < ($2, $3, $4) ORDER BY unnamed DESC, started DESC, key DESC LIMIT $5`
	dropsSessions = "DELETE FROM cloud.session_records WHERE ctid = ANY(ARRAY(SELECT ctid FROM cloud.session_records WHERE until <= now() FOR UPDATE SKIP LOCKED))"
)

type sessionKey struct{ program, id string }

func sessionsOf(given []json.RawMessage) (good map[sessionKey]cloud.SessionRecord, answers []cloud.SessionAnswer) {
	good = map[sessionKey]cloud.SessionRecord{}
	for n, raw := range given {
		s, err := cloud.ReadSession(raw)
		if err != nil {
			answers = append(answers, cloud.SessionAnswer{N: n, ID: s.ID, Why: err.Error()})
			continue
		}
		answers = append(answers, cloud.SessionAnswer{N: n, ID: s.ID, Kept: true})
		key := sessionKey{s.Program, s.ID}
		if was, twice := good[key]; !twice || !s.Last.Before(was.Last) {
			good[key] = s
		}
	}
	return good, answers
}

type keptSession struct {
	cloud.SessionRecord
	Person string `json:"person"`
}

func (f *factory) keepSessions(given map[sessionKey]cloud.SessionRecord) error {
	if len(given) == 0 {
		return nil
	}
	var parts [][]byte
	var unnamed []bool
	var started, last, until []time.Time
	var records []string
	for key, s := range given {
		part, err := json.Marshal([]any{f.who.Account, key.program, key.id})
		if err != nil {
			return err
		}
		record, err := json.Marshal(keptSession{s, f.in.Name})
		if err != nil {
			return err
		}
		sum := sha256.Sum256(part)
		parts, unnamed, records = append(parts, sum[:]), append(unnamed, s.Unnamed()), append(records, string(record))
		started, last, until = append(started, s.Started), append(last, s.Last), append(until, s.Until)
	}
	f.out.Queue(keepsSessions, f.id, f.who.Host, parts, unnamed, started, last, until, records)
	return nil
}

type sessionPlace struct {
	unnamed bool
	started pgtype.Timestamptz
	key     []byte
}

func (p sessionPlace) String() string {
	return strings.Join([]string{strconv.FormatBool(p.unnamed), strconv.FormatInt(p.started.Time.UnixMicro(), 10), base64.RawURLEncoding.EncodeToString(p.key)}, ".")
}

func placeIn(after string) (p sessionPlace, err error) {
	if after == "" {
		return sessionPlace{true, pgtype.Timestamptz{InfinityModifier: pgtype.Infinity, Valid: true}, []byte{}}, nil
	}
	said := strings.Split(after, ".")
	if len(said) != 3 {
		return p, ErrNoPlace
	}
	unnamed, noPart := strconv.ParseBool(said[0])
	at, noTime := strconv.ParseInt(said[1], 10, 64)
	key, noKey := base64.RawURLEncoding.DecodeString(said[2])
	started := time.UnixMicro(at)
	if errors.Join(noPart, noTime, noKey) != nil || started.Year() < 1969 || started.Year() > 10000 {
		return p, ErrNoPlace
	}
	return sessionPlace{unnamed, pgtype.Timestamptz{Time: started, Valid: true}, key}, nil
}

func sessionsIn(ctx context.Context, q querier, factory int64, after string) (list cloud.SessionList, err error) {
	from, err := placeIn(after)
	if err != nil {
		return list, err
	}
	rows, err := q.Query(ctx, readsSessions, factory, from.unnamed, from.started, from.key, cloud.SessionsPage+1)
	if err != nil {
		return list, err
	}
	list.Sessions = []cloud.Session{}
	var at, last sessionPlace
	var machine string
	var record []byte
	_, err = pgx.ForEachRow(rows, []any{&at.unnamed, &at.started, &at.key, &machine, &record}, func() error {
		if len(list.Sessions) == cloud.SessionsPage {
			list.Next = last.String()
			return nil
		}
		s := cloud.Session{Machine: machine}
		if err := json.Unmarshal(record, &s); err != nil {
			return err
		}
		list.Sessions, last = append(list.Sessions, s), at
		return nil
	})
	return list, err
}

func (l *Live) Sessions(after string) (cloud.SessionList, error) {
	return sessionsIn(l.ctx, l.tx, l.factory, after)
}

func (h *Hub) Sessions(ctx context.Context, who Machine, name, after string) (list cloud.SessionList, err error) {
	in, err := machineIn(ctx, h.pool, who.Account, name)
	if err != nil {
		return list, err
	}
	if err := joinedStill(ctx, h.pool, in.id, who.Host); err != nil {
		return list, err
	}
	return sessionsIn(ctx, h.pool, in.id, after)
}

func (s *Server) ForgetSessions(ctx context.Context) error {
	_, err := s.lives.Exec(ctx, dropsSessions)
	return err
}
