package factory

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

const sortedTime = "2006-01-02T15:04:05.000000000Z"

func sorted(down []bool, fill func(add func(id int64, by []any) error) error, see func(id int64) (more bool, err error)) (err error) {
	db, err := sql.Open("sqlite", "")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	db.SetMaxOpenConns(1)
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var columns, order []string
	for i, down := range down {
		name := fmt.Sprintf("by%d", i)
		columns = append(columns, name)
		if down {
			name += " DESC"
		}
		order = append(order, name)
	}
	if _, err := tx.Exec("CREATE TABLE sorted (id INTEGER PRIMARY KEY, " + strings.Join(columns, ", ") + ")"); err != nil {
		return err
	}
	insert, err := tx.Prepare("INSERT INTO sorted VALUES (?" + strings.Repeat(", ?", len(columns)) + ")")
	if err != nil {
		return err
	}
	defer insert.Close()
	err = fill(func(id int64, by []any) error {
		values := []any{id}
		for _, value := range by {
			if at, is := value.(time.Time); is {
				value = at.UTC().Format(sortedTime)
			}
			values = append(values, value)
		}
		_, err := insert.Exec(values...)
		return err
	})
	if err != nil {
		return err
	}
	rows, err := tx.Query("SELECT id FROM sorted ORDER BY " + strings.Join(order, ", ") + ", id")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return err
		}
		if more, err := see(id); err != nil || !more {
			return err
		}
	}
	return rows.Err()
}
