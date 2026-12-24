package platdb

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// An unreachable Postgres reads as "try again"; a real fault stays one.
func TestAway(t *testing.T) {
	_, down := pgx.Connect(context.Background(), "postgres://x@127.0.0.1:1/x")
	for _, c := range []struct {
		err  error
		away bool
	}{
		{nil, false}, {down, true}, {fmt.Errorf("x: %w", &pgconn.PgError{Code: "57P01"}), true}, {&pgconn.PgError{Code: "57P03"}, true},
		{&pgconn.PgError{Code: "23505"}, false}, {pgx.ErrNoRows, false}, {context.Canceled, false}, {&pgconn.PgError{Code: "57014"}, false},
	} {
		got := away(c.err)
		if errors.Is(got, ErrNotReady) != c.away || (c.err != nil && !errors.Is(got, c.err)) {
			t.Errorf("%v: %v", c.err, got)
		}
	}
}
