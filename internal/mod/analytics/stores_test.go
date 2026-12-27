package analytics

import (
	"context"
	"crypto/sha256"
	"fmt"
	"maps"
	"os"
	"sync"
	"testing"

	"github.com/shiptiffin/tiffin/internal/mod/platdb/pgtest"
)

// Every test here runs twice: on SQLite, and on Postgres.
var onPostgres bool

func TestMain(m *testing.M) {
	if code := m.Run(); code != 0 {
		fmt.Fprintln(os.Stderr, "on SQLite")
		os.Exit(code)
	}
	onPostgres = true
	code := pgtest.Main(m)
	if code != 0 {
		fmt.Fprintln(os.Stderr, "on Postgres")
	}
	os.Exit(code)
}

// openTestStore is the store under test; path is for SQLite.
func openTestStore(t testing.TB, path string) (Store, error) {
	if !onPostgres {
		return OpenSQLite(path)
	}
	st := &testState{kv: map[string]map[string][]byte{}}
	return newPGStore(pgtest.Open(t, st), st), nil
}

// openTestRecords is the customer records that belong to st.
func openTestRecords(t testing.TB, st Store) records {
	t.Helper()
	if pg, ok := st.(*pgStore); ok {
		return newPGRecords(pg.db, nil)
	}
	s, err := openAttrStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	return s // open: the module, which the tests share, still holds it
}

// testState is a platform state in which every project exists.
type testState struct {
	mu sync.Mutex
	kv map[string]map[string][]byte
}

func (s *testState) ProjectUID(_ context.Context, project string) (string, error) {
	h := sha256.Sum256([]byte(project))
	return fmt.Sprintf("%x-%x-%x-%x-%x", h[:4], h[4:6], h[6:8], h[8:10], h[10:16]), nil
}
func (s *testState) ListProjects(context.Context) ([]string, error)        { return nil, nil }
func (s *testState) AdoptProjectUID(context.Context, string, string) error { return nil }
func (s *testState) RetireProject(context.Context, string) error           { return nil }
func (s *testState) GoneProjects(context.Context) ([]string, error)        { return nil, nil }
func (s *testState) ForgetGone(context.Context, string) error              { return nil }
func (s *testState) KVGet(_ context.Context, ns, k string) ([]byte, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.kv[ns][k]
	return v, ok, nil
}
func (s *testState) KVPut(_ context.Context, ns, k string, v []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.kv[ns] == nil {
		s.kv[ns] = map[string][]byte{}
	}
	s.kv[ns][k] = v
	return nil
}
func (s *testState) KVDelete(_ context.Context, ns, k string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.kv[ns], k)
	return nil
}
func (s *testState) KVList(_ context.Context, ns string) (map[string][]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.kv[ns]), nil
}
