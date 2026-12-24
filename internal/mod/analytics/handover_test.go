package analytics

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
)

// Stripe events that waited in the old file go back to the inbox once; if
// that fails they stay for the next start.
func TestHandOver(t *testing.T) {
	ctx := context.Background()
	s, err := openAttrStore(filepath.Join(t.TempDir(), "attribution.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	for _, q := range []string{`CREATE TABLE stripe_events (project TEXT, id TEXT, done INTEGER)`,
		`INSERT INTO stripe_events VALUES ('shop', 'evt_1', 1), ('shop', 'evt_2', 0), ('blog', 'evt_3', 0)`} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.handOver(ctx, func(context.Context, string, string, string) error { return errors.New("closed") }); err == nil {
		t.Fatal("no error")
	}
	var got []string
	again := func(_ context.Context, consumer, project, id string) error {
		got = append(got, consumer+" "+project+" "+id)
		return nil
	}
	for range 2 {
		if err := s.handOver(ctx, again); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"analytics shop evt_2", "analytics blog evt_3"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("handed over %v", got)
	}
}
