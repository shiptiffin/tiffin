// Package mailroom keeps the people who gave a project's site their address
// and sends the emails they can say no to: a welcome, a reminder before a
// date, a nudge about a checkout left unpaid, an announcement. (Mail that a
// person must get, such as sign-in links and receipts, is the email module's
// alone.)
//
// The project says which emails go out and when (services.mailroom). Nothing
// is remembered about "flows": plan (plan.go) works out from the people, the
// dates they gave and the orders which emails are due to whom and writes each
// down once, so events may be missed and the box restarted. work (work.go)
// writes what is due and hands it to email, which asks MayLeave once more
// right before a message goes.
//
// Everything is in the platform database (sql/010_mailroom.sql), out of the
// app's reach. Who said no is also in the state database: restoring one of
// the two undoes nobody's no.
package mailroom

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/shiptiffin/tiffin/internal/change"
	"github.com/shiptiffin/tiffin/internal/edge"
	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/mod/email"
	"github.com/shiptiffin/tiffin/internal/mod/observe"
	"github.com/shiptiffin/tiffin/internal/mod/observe/edgelog"
	"github.com/shiptiffin/tiffin/internal/mod/platdb"
	"github.com/shiptiffin/tiffin/internal/mod/sitepage"
	"github.com/shiptiffin/tiffin/internal/platform"
	"github.com/shiptiffin/tiffin/internal/state"
)

const (
	port = "7095"
	addr = "127.0.0.1:" + port

	// basePath is the visitors' side, on every app host.
	basePath = "/_tiffin/mail"
	kvNS     = "mailroom"
)

var mod = &Module{}

func init() { platform.Register(mod) }

// Module implements the mailroom.
type Module struct {
	p       *platform.Platform
	db      *platdb.DB
	sites   *edgelog.Sites
	now     func() time.Time
	limit   sitepage.Limiter
	kick    chan struct{}
	listErr atomic.Value
	secMu   sync.Mutex
	secret  atomic.Value // []byte: what links and app keys are made with
	planMu  sync.Mutex
	going   bool // something went out since the mark was changed; only round's
	marked  bool // there is a mark; only round's
	markMu  sync.Mutex

	// Replaced in tests.
	once   func(ctx context.Context, project, id string, msg email.Message) (*email.Result, error)
	send   func(ctx context.Context, project string, msg email.Message) error
	status func(ctx context.Context, project, id string) (state, why string)
	write  func(ctx context.Context, project, path string, body []byte) ([]byte, error)
	home   func() string
	visits func() platform.VisitRecorder
}

func (*Module) Name() string { return "mailroom" }
func (*Module) Order() int   { return 39 } // after payments: it reads the orders

func (m *Module) setup(p *platform.Platform, db *platdb.DB) {
	m.p, m.db, m.now = p, db, time.Now
	m.sites = &edgelog.Sites{DB: p.DB, Domain: p.AppsDomain()}
	m.kick = make(chan struct{}, 1)
	m.visits = m.p.Visits
	m.once = func(ctx context.Context, project, id string, msg email.Message) (*email.Result, error) {
		return email.SendOnce(ctx, p, project, id, msg)
	}
	m.send = func(ctx context.Context, project string, msg email.Message) error {
		_, err := email.Send(ctx, p, project, msg)
		return err
	}
	m.status = func(ctx context.Context, project, id string) (string, string) {
		return email.Standing(ctx, p, project, id)
	}
	m.write = m.askApp
	m.home = func() string {
		b, _ := os.ReadFile("/etc/machine-id")
		return strings.TrimSpace(string(b))
	}
	m.limit.Reset(m.now())
}

// Start serves visitors and apps, and sends what is due.
func (m *Module) Start(ctx context.Context, p *platform.Platform) error {
	m.setup(p, platdb.Of())
	email.SetMailroom(m)
	m.listErr.Store("")
	for _, a := range observe.ListenAddrs(ctx, p, port) {
		ln, err := net.Listen("tcp", a)
		if err != nil {
			m.listErr.Store(err.Error())
			p.Log.Error("mailroom listen", "addr", a, "err", err)
			continue
		}
		srv := &http.Server{Handler: m.handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
		go func() { _ = srv.Serve(ln) }()
		go func() { <-ctx.Done(); _ = srv.Close() }()
	}
	go m.run(ctx)
	return nil
}

// Routes puts the visitors' side on every app host.
func (m *Module) Routes(context.Context, *platform.Platform) ([]edge.Route, error) {
	return []edge.Route{{PathPrefix: basePath, Upstream: addr}}, nil
}

// Checks reports whether visitors can reach the forms and links.
func (m *Module) Checks(context.Context, *platform.Platform) []platform.Check {
	if m.p == nil {
		return nil
	}
	e, _ := m.listErr.Load().(string)
	return []platform.Check{{Name: "mailroom", OK: e == "", Detail: e}}
}

// shop is what a project's config says about its mail and what it sells.
type shop struct {
	project string
	room    *manifest.Mailroom
	pay     *manifest.Payments // nil: it sells nothing
	brand   sitepage.Brand
	box     string // the box's postal address
}

// live: the orders that count.
func (s *shop) live() bool { return s.pay != nil && !s.pay.Test }

func (s *shop) address() string {
	if s.room.Address != "" {
		return s.room.Address
	}
	return s.box
}

// offerName is what buyers see.
func (s *shop) offerName(key string) string {
	if s.pay != nil && s.pay.Offers[key].Name != "" {
		return s.pay.Offers[key].Name
	}
	return sitepage.Words(key)
}

// spec reads a project's config (nil: it has no mailroom).
func (m *Module) spec(ctx context.Context, project string) (*shop, error) {
	_, res, err := m.p.DB.Load(ctx, project)
	if err != nil {
		return nil, err
	}
	r, ok := res[change.KindService+"/mailroom"]
	if !ok {
		return nil, nil
	}
	s := &shop{project: project, room: &manifest.Mailroom{}}
	if err := json.Unmarshal(r.Spec, s.room); err != nil {
		return nil, err
	}
	if r, ok := res[change.KindService+"/payments"]; ok {
		s.pay = &manifest.Payments{}
		if err := json.Unmarshal(r.Spec, s.pay); err != nil {
			return nil, err
		}
	}
	s.brand = sitepage.BrandOf(ctx, m.p, m.sites, project)
	s.box, err = m.boxAddress(ctx)
	return s, err
}

func (m *Module) boxAddress(ctx context.Context) (string, error) {
	b, _, err := m.p.DB.KVGet(ctx, kvNS, "address")
	return string(b), err
}

// Kinds: the mailroom section is a service.
func (*Module) Kinds() []string { return []string{change.KindService + "/mailroom"} }

// Reconcile notes when each email begins, so that nothing from before sets it
// off. Without a mailroom nothing is planned any more, and one that comes
// back begins anew; the people and what they agreed to stay.
func (m *Module) Reconcile(ctx context.Context, _ *platform.Platform, project, address string, spec json.RawMessage) error {
	if address != change.KindService+"/mailroom" || m.p == nil {
		return nil
	}
	var room manifest.Mailroom
	if spec != nil {
		if err := json.Unmarshal(spec, &room); err != nil {
			return err
		}
	}
	m.planMu.Lock()
	defer m.planMu.Unlock()
	err := m.db.In(ctx, project, func(tx platdb.Tx) error {
		if spec == nil {
			now := platdb.MS(m.now())
			if _, err := tx.Exec(ctx, `UPDATE mail.sends SET state = 'skipped', why = 'The mailroom was taken out of the project.', done_at = $2 WHERE project_id = $1 AND email = '' AND state = 'planned'`, tx.Project, now); err != nil {
				return err
			}
			// What was being handed over when the box stopped.
			if _, err := tx.Exec(ctx, `UPDATE mail.sends SET state = 'skipped', why = 'The mailroom was taken out of the project.', done_at = $2 WHERE project_id = $1 AND state = 'handed' AND NOT taken`, tx.Project, now); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE mail.announcements SET state = CASE state WHEN 'scheduled' THEN 'draft' ELSE 'stopped' END, done_at = CASE state WHEN 'sending' THEN $2::timestamptz END,
				at = CASE state WHEN 'sending' THEN at END WHERE project_id = $1 AND state IN ('scheduled', 'sending')`, tx.Project, now); err != nil {
				return err
			}
		}
		return m.begin(ctx, tx, &room)
	})
	if errors.Is(err, state.ErrNoProject) && spec == nil { // it goes as a whole
		return nil
	}
	if errors.Is(err, platform.ErrDatabaseStarting) && spec != nil {
		err = nil // plan does it too
	}
	m.wake()
	return err
}

// PlanWarnings say what will not work yet.
func (m *Module) PlanWarnings(ctx context.Context, p *platform.Platform, project string, plan *change.Plan, desired map[string]change.Resource) (out []string) {
	r, ok := desired[change.KindService+"/mailroom"]
	if !ok || plan == nil || m.p == nil {
		return nil
	}
	touched := false
	for _, o := range plan.Ops {
		touched = touched || o.Address == change.KindService+"/mailroom"
	}
	var s manifest.Mailroom
	if !touched || json.Unmarshal(r.Spec, &s) != nil {
		return nil
	}
	if _, ok := desired[change.KindService+"/email"]; !ok {
		out = append(out, "mailroom: nothing can be sent without services.email")
	} else if leaves, err := email.Leaves(ctx, p, project); err == nil && !leaves {
		out = append(out, "mailroom: the project's email does not leave the box yet, so emails are only captured in its dev inbox")
	}
	if box, err := m.boxAddress(ctx); err == nil && s.Address == "" && box == "" {
		out = append(out, "mailroom: "+noAddress)
	}
	return out
}

const noAddress = "US law asks for a postal address at the end of emails like these; a PO box will do: tiffin mailroom address-set, or mailroom.address for this project alone"

// EstimateLoss says what deleting a project means for its people.
func (m *Module) EstimateLoss(ctx context.Context, _ *platform.Platform, project string, op change.Op) (*change.Loss, error) {
	if op.Address != change.KindProject || op.Action != change.Delete || m.db == nil {
		return nil, nil
	}
	var n int64
	err := m.db.In(ctx, project, func(tx platdb.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(DISTINCT person_id) FROM mail.joins WHERE project_id = $1 AND joined_at IS NOT NULL AND left_at IS NULL`, tx.Project).Scan(&n)
	})
	if errors.Is(err, platform.ErrDatabaseStarting) {
		return nil, nil
	}
	if err != nil || n == 0 {
		return nil, err
	}
	return &change.Loss{Summary: fmt.Sprintf("%d people who signed up for emails", n)}, nil
}

func (m *Module) wake() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

func (m *Module) problem(project, group, title, detail string) platform.Problem {
	return platform.Problem{Project: project, Source: "webhook", Group: "mailroom/" + group, Title: title, Where: "mailroom", Detail: detail}
}

// ---- keys ----

func (m *Module) boxSecret(ctx context.Context) ([]byte, error) {
	if b, ok := m.secret.Load().([]byte); ok {
		return b, nil
	}
	m.secMu.Lock()
	defer m.secMu.Unlock()
	sealed, ok, err := m.p.DB.KVGet(ctx, kvNS, "secret")
	if err != nil {
		return nil, err
	}
	var plain []byte
	if ok {
		plain, err = m.p.Secrets.Unseal(sealed)
	} else {
		plain = make([]byte, 32)
		_, _ = rand.Read(plain)
		if sealed, err = m.p.Secrets.Seal(plain); err == nil {
			err = m.p.DB.KVPut(ctx, kvNS, "secret", sealed)
		}
	}
	if err != nil {
		return nil, err
	}
	m.secret.Store(plain)
	return plain, nil
}

func (m *Module) mac(ctx context.Context, what string, n int) (string, error) {
	secret, err := m.boxSecret(ctx)
	if err != nil {
		return "", err
	}
	h := hmac.New(sha256.New, secret)
	h.Write([]byte(what))
	return hex.EncodeToString(h.Sum(nil))[:n], nil
}

// Env gives the project's apps the address and key of the mailroom.
func (m *Module) Env(ctx context.Context, p *platform.Platform, project, _ string) (map[string]string, error) {
	if m.p == nil {
		return nil, nil
	}
	_, res, err := p.DB.Load(ctx, project)
	if err != nil {
		return nil, err
	}
	if _, ok := res[change.KindService+"/mailroom"]; !ok {
		return nil, nil
	}
	key, err := m.appKey(ctx, project)
	if err != nil {
		return nil, err
	}
	return map[string]string{"TIFFIN_MAILROOM_URL": "http://" + net.JoinHostPort(observe.AppHost(ctx, p), port) + "/v1", "TIFFIN_MAILROOM_KEY": key}, nil
}

// appKey is "tmk_<project>_<mac>": whoever has it is that project's app.
func (m *Module) appKey(ctx context.Context, project string) (string, error) {
	uid, err := m.p.DB.ProjectUID(ctx, project)
	if err != nil {
		return "", err
	}
	mac, err := m.mac(ctx, "mailroom app key:"+uid, 48)
	return "tmk_" + project + "_" + mac, err
}

// projectOf is the project whose key a request from an app carries.
func (m *Module) projectOf(r *http.Request) (string, bool) {
	key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	rest, ok := strings.CutPrefix(key, "tmk_")
	i := strings.LastIndexByte(rest, '_')
	if !ok || i <= 0 {
		return "", false
	}
	want, err := m.appKey(r.Context(), rest[:i])
	return rest[:i], err == nil && hmac.Equal([]byte(want), []byte(key))
}

// ---- who said no, kept twice ----

func noKey(projectUID, address, topic string) string {
	h := sha256.Sum256([]byte("no:" + address))
	return "no/" + projectUID + "/" + hex.EncodeToString(h[:16]) + "/" + topic
}

// saidNo asks the state database.
func (m *Module) saidNo(ctx context.Context, projectUID, address, topic string) (bool, error) {
	for _, t := range []string{"", topic} {
		_, no, err := m.p.DB.KVGet(ctx, kvNS, noKey(projectUID, address, t))
		if err != nil || no {
			return no, err
		}
	}
	return false, nil
}

// noSince is when they said no to a topic or to everything; zero: they didn't.
func (m *Module) noSince(ctx context.Context, projectUID, address, topic string) (last time.Time, err error) {
	for _, t := range []string{"", topic} {
		b, no, err := m.p.DB.KVGet(ctx, kvNS, noKey(projectUID, address, t))
		if err != nil {
			return last, err
		}
		if at, _ := time.Parse(time.RFC3339Nano, string(b)); no && !at.Before(last) {
			last = at
		}
	}
	return last, nil
}

func (m *Module) keepNo(ctx context.Context, projectUID, address, topic string, no bool) error {
	if !no {
		return m.p.DB.KVDelete(ctx, kvNS, noKey(projectUID, address, topic))
	}
	return m.p.DB.KVPut(ctx, kvNS, noKey(projectUID, address, topic), []byte(m.now().UTC().Format(time.RFC3339Nano)))
}
