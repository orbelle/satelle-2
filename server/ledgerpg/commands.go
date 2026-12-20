package ledgerpg

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/orbelle/satelle/v2/factory"
)

const commandsMigration = `CREATE TABLE hub_commands (
		factory   text NOT NULL REFERENCES hub_factories (factory),
		actor     text NOT NULL,
		key       text NOT NULL,
		seq       bigint NOT NULL,
		hash      text NOT NULL,
		refusal   text NOT NULL,
		reply     bytea,
		committed timestamptz NOT NULL DEFAULT now(),
		PRIMARY KEY (factory, actor, key),
		FOREIGN KEY (factory, seq) REFERENCES hub_events (factory, seq)
	);
	CREATE INDEX hub_commands_committed ON hub_commands (factory, committed);`

func (s *Store) CommittedCommand(hub string, r factory.CommandRequest) (factory.CommandRequest, bool, error) {
	id, err := s.ready()
	if errors.Is(err, ErrNoLedger) {
		return r, false, nil
	}
	if err != nil {
		return r, false, err
	}
	c, cancel := ctx()
	defer cancel()
	done := factory.CommandRequest{Hub: r.Hub, Actor: r.Actor, Key: r.Key}
	var reply []byte
	err = s.db.pool.QueryRow(c, `SELECT seq, hash, refusal, reply, committed FROM hub_commands
		WHERE factory = $1 AND actor = $2 AND key = $3 AND committed > now() - make_interval(secs => $4)`,
		id, r.Actor, r.Key, factory.CommandWindow.Seconds()).Scan(&done.Committed.Seq, &done.Committed.Hash, &done.Refusal, &reply, &done.At)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, false, nil
	}
	if err != nil {
		return r, false, s.db.fail("read the command record of factory "+id, err)
	}
	done.Reply = reply
	return done, true, nil
}

func (s *Store) KeepReply(r factory.CommandRequest) error {
	id, err := s.ready()
	if err != nil {
		return err
	}
	c, cancel := ctx()
	defer cancel()
	if _, err := s.db.pool.Exec(c, `UPDATE hub_commands SET reply = $4 WHERE factory = $1 AND actor = $2 AND key = $3 AND seq = $5`,
		id, r.Actor, r.Key, []byte(r.Reply), r.Committed.Seq); err != nil {
		return s.db.fail("keep the reply of a command of factory "+id, err)
	}
	return nil
}

func (s *Store) CommitCommand(hub string, r factory.CommandRequest, first bool, expected factory.Head, events []factory.Event, state *factory.State) error {
	return s.commitThen(expected, events, state, func(c context.Context, tx pgx.Tx, id string) error {
		if _, err := tx.Exec(c, `DELETE FROM hub_commands WHERE factory = $1 AND committed < now() - make_interval(secs => $2)`,
			id, factory.CommandWindow.Seconds()); err != nil {
			return err
		}
		if first {
			_, err := tx.Exec(c, `INSERT INTO hub_commands (factory, actor, key, seq, hash, refusal) VALUES ($1, $2, $3, $4, $5, $6)`,
				id, r.Actor, r.Key, r.Committed.Seq, r.Committed.Hash, r.Refusal)
			return err
		}
		_, err := tx.Exec(c, `UPDATE hub_commands SET seq = $4, hash = $5, refusal = $6 WHERE factory = $1 AND actor = $2 AND key = $3`,
			id, r.Actor, r.Key, r.Committed.Seq, r.Committed.Hash, r.Refusal)
		return err
	})
}
