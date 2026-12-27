// Package pgtest runs a throwaway Postgres for tests of what lives in the
// platform database.
package pgtest

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	embeddedpostgres "github.com/fergusstrange/embedded-postgres"
	"github.com/jackc/pgx/v5"

	"github.com/shiptiffin/tiffin/internal/mod/platdb"
	"github.com/shiptiffin/tiffin/internal/state"
)

var (
	base string // postgres://...@127.0.0.1:port/
	seq  atomic.Int64
)

// Main runs a package's tests with a Postgres beside them:
//
//	func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }
func Main(m *testing.M) int {
	if v := os.Getenv("TIFFIN_TEST_PG"); v != "" {
		base = v
		return m.Run()
	}
	dir, err := os.MkdirTemp("", "tiffin-platdb-pg-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(dir)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	pg := embeddedpostgres.NewDatabase(embeddedpostgres.DefaultConfig().
		Version(embeddedpostgres.V18).Port(uint32(port)).
		RuntimePath(filepath.Join(dir, "run")).DataPath(filepath.Join(dir, "data")).
		Username("tiffin").Password("tiffin").Database("postgres").
		StartParameters(map[string]string{"max_connections": "300", "fsync": "off"}).
		StartTimeout(60 * time.Second).Logger(io.Discard))
	if err := pg.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "embedded postgres:", err)
		return 1
	}
	defer pg.Stop()
	base = fmt.Sprintf("postgres://tiffin:tiffin@127.0.0.1:%d/", port)
	return m.Run()
}

// DSN makes an empty database owned by an ordinary role, as SystemDatabase
// does on a box: a superuser would walk past row-level security.
func DSN(t testing.TB) string {
	t.Helper()
	name := fmt.Sprintf("t%d_%d", os.Getpid(), seq.Add(1))
	ctx := context.Background()
	c, err := pgx.Connect(ctx, base+"postgres")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	for _, q := range []string{"CREATE ROLE " + name + " LOGIN PASSWORD 'x'", "CREATE DATABASE " + name + " OWNER " + name} {
		if _, err := c.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	cfg := c.Config()
	return fmt.Sprintf("postgres://%s:x@127.0.0.1:%d/%s", name, cfg.Port, name)
}

// template is a migrated database that Open copies: far quicker than running
// every migration for every test.
var template struct {
	sync.Once
	dsn string
	err error
}

// Open is a connected platform database for st's projects.
func Open(t testing.TB, st platdb.State) *platdb.DB {
	t.Helper()
	ctx := context.Background()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	template.Do(func() {
		dsn := DSN(t)
		d := platdb.New(nobody{}, quiet)
		template.err = d.Open(ctx, dsn)
		d.Close()
		template.dsn = dsn
	})
	if template.err != nil {
		t.Fatal(template.err)
	}
	from, err := pgx.ParseConfig(template.dsn)
	if err != nil {
		t.Fatal(err)
	}
	c, err := pgx.Connect(ctx, base+"postgres")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	name := fmt.Sprintf("t%d_%d", os.Getpid(), seq.Add(1))
	if _, err := c.Exec(ctx, "CREATE DATABASE "+name+" TEMPLATE "+from.Database+" OWNER "+from.User); err != nil {
		t.Fatal(err)
	}
	d := platdb.New(st, quiet)
	if err := d.Open(ctx, fmt.Sprintf("postgres://%s:x@127.0.0.1:%d/%s", from.User, c.Config().Port, name)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

// nobody is a platform state without projects.
type nobody struct{}

func (nobody) ListProjects(context.Context) ([]string, error)              { return nil, nil }
func (nobody) ProjectUID(context.Context, string) (string, error)          { return "", state.ErrNoProject }
func (nobody) AdoptProjectUID(context.Context, string, string) error       { return nil }
func (nobody) RetireProject(context.Context, string) error                 { return nil }
func (nobody) GoneProjects(context.Context) ([]string, error)              { return nil, nil }
func (nobody) ForgetGone(context.Context, string) error                    { return nil }
func (nobody) KVGet(context.Context, string, string) ([]byte, bool, error) { return nil, false, nil }
func (nobody) KVPut(context.Context, string, string, []byte) error         { return nil }
func (nobody) KVList(context.Context, string) (map[string][]byte, error)   { return nil, nil }
