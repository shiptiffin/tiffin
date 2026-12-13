package cloud

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shiptiffin/tiffin/internal/sshkeys"
)

//go:embed schema.sql
var Schema string

//go:embed worker_views.sql
var workerViews string

//go:embed worker_grants.sql
var workerGrants string

// Lease is a worker's hold on a running job. Gen goes up at every claim, so
// a worker whose lease ran out (and whose job someone else may now run) can
// no longer write anything: every write about the job, and about its box,
// carries the lease and changes nothing once it is stale.
type Lease struct {
	JobID int64
	Gen   int64
}

// ErrLeaseLost: the job is no longer this worker's.
var ErrLeaseLost = errors.New("this worker no longer holds the job (its lease ran out)")

// Job is one piece of work.
type Job struct {
	Lease
	ID          int64
	BoxID       string
	Kind        string
	Args        json.RawMessage
	TokenSealed string
	TokenExpiry *time.Time
	Checkpoint  map[string]json.RawMessage
	Attempts    int
}

// Box is what the worker needs of a box row.
type Box struct {
	ID                             string
	Name                           string
	Status                         string
	PlanStatus                     string
	FirstPaid                      bool
	ExtrasPausedAt                 *time.Time
	ServerType                     string
	Location                       string
	IPv4, IPv6                     string
	AddrMAC                        string
	Generation                     int64
	ServerID                       int64
	VolumeID, FirewallID, SSHKeyID int64
	DNSState                       string
	Killed                         bool
	LastHeartbeatAt                *time.Time
	ReadyAt                        *time.Time
	// InstalledAt: Tiffin finished installing. From then on nothing deletes
	// the server or its volume.
	InstalledAt *time.Time
	Attention   string
	// Provider is "hetzner" (a server we made) or "own" (a server the
	// customer had, which enrolled itself from EnrollIP).
	Provider string
	EnrollIP string
}

// Challenge is an ACME DNS-01 answer a managed box asked to have published
// under its shiptiffin.app name (cloud_acme).
type Challenge struct {
	ID    int64
	BoxID string
	// Gen is the box's generation when it asked.
	Gen   int64
	Value string
	// State is "wanted" (publish it) or "remove".
	State string
}

// ServerInfo is what provisioning learned about the server.
type ServerInfo struct {
	ID         int64
	IPv4, IPv6 string
	Type       string
	Location   string
	VolumeGB   int
	MAC        string
}

// Access is what a setup left of the owner's way into the server.
type Access struct {
	// SSHKeys are the owner's keys as read back from the server.
	SSHKeys []sshkeys.Key
	// HostKeys are known_hosts lines (the box's name and IPv4) for the host
	// keys the setup saw.
	HostKeys string
	// SSHOpen: the firewall lets port 22 in from anywhere, for those keys.
	SSHOpen bool
}

// Resources are the IDs of what we made in the customer's project.
type Resources struct {
	Server, Volume, Firewall, SSHKey int64
}

// Store is the worker's database.
type Store interface {
	Readiness(ctx context.Context, service string, healthy bool) error
	Claim(ctx context.Context, lease time.Duration) (*Job, error)
	Extend(ctx context.Context, l Lease, lease time.Duration) error
	Step(ctx context.Context, l Lease, text string) error
	Checkpoint(ctx context.Context, l Lease, key string, value any) error
	// Finish ends a job and clears its token, whatever the outcome.
	Finish(ctx context.Context, l Lease, jobErr error) error
	// Retry puts a failed job back in the queue, with its token (while it
	// lasts) and checkpoints, to run again after delay.
	Retry(ctx context.Context, l Lease, jobErr error, delay time.Duration) error
	Box(ctx context.Context, id string) (*Box, error)
	NextGeneration(ctx context.Context, l Lease, boxID string) (int64, error)
	SetStatus(ctx context.Context, l Lease, boxID, status string) error
	// SetEnrollConfig keeps the managed settings an enroll job signed until
	// the customer's server has fetched them ("" forgets them).
	SetEnrollConfig(ctx context.Context, l Lease, boxID, config string) error
	SetServer(ctx context.Context, l Lease, boxID string, s ServerInfo) error
	SetResources(ctx context.Context, l Lease, boxID string, r Resources) error
	// SetDNS records the address's state; it never turns "killed" into anything else.
	SetDNS(ctx context.Context, l Lease, boxID, state string) error
	SetFingerprint(ctx context.Context, l Lease, boxID, fp string) error
	SetSignin(ctx context.Context, l Lease, boxID, code string, expires time.Time) error
	// SetAccess records the owner's way in as the setup left it.
	SetAccess(ctx context.Context, l Lease, boxID string, a Access) error
	// SetSSHOpen records whether the firewall lets port 22 in for the owner's keys.
	SetSSHOpen(ctx context.Context, l Lease, boxID string, open bool) error
	// Deleted marks a box deleted for good (its address, server and
	// firewall are gone; its data volume too when dataDeleted) and queues
	// the "deleted" email, keyed by the job, in the same transaction.
	Deleted(ctx context.Context, l Lease, boxID string, dataDeleted bool) error
	// QueueEmail puts an email in the outbox (sent by the website), once per (box, kind, key).
	QueueEmail(ctx context.Context, l Lease, boxID, kind, key string, params map[string]any) error
	RecordCall(ctx context.Context, boxID string, jobID int64, purpose string, c Call) error
	// EnqueueCleanup queues a clean-up job with the job's sealed token (until it expires).
	EnqueueCleanup(ctx context.Context, l Lease, boxID string, a CleanupArgs, sealed string, exp *time.Time) error
	// ClaimChallenges takes DNS-01 answers waiting to be published or
	// removed, oldest first; one older than stale comes back as "remove"
	// whatever its state. A claim lasts a minute.
	ClaimChallenges(ctx context.Context, stale time.Duration, limit int) ([]Challenge, error)
	// ChallengeResult records how publishing a wanted answer went ("live",
	// or "failed" with why); it changes nothing if the box asked meanwhile
	// to remove it.
	ChallengeResult(ctx context.Context, id int64, state, why string) error
	// ChallengeGone forgets an answer whose record is removed.
	ChallengeGone(ctx context.Context, id int64) error
	// CertPending lists boxes waiting for their dashboard's certificate.
	CertPending(ctx context.Context, olderThan time.Time, limit int) ([]Box, error)
	// MarkReady makes a cert_pending box active and queues its "ready" email.
	MarkReady(ctx context.Context, boxID string) (bool, error)
	// MarkInstalled records that Tiffin is installed: from then on the
	// server and its volume are never deleted by a clean-up.
	MarkInstalled(ctx context.Context, l Lease, boxID string) error
	// FailSetup turns a setup of generation gen into "failed" and says
	// whether its resources may be deleted: only when the box was never
	// installed nor ready (checked in the same statement).
	FailSetup(ctx context.Context, l Lease, boxID string, gen int64) (bool, error)
	// Attention records a problem that needs a person, keeping the server
	// and its data. A box still provisioning moves on to cert_pending (it is
	// installed), so the certificate check can make it active.
	Attention(ctx context.Context, l Lease, boxID, why string) error
	// ClearAttention clears the note if it still says why (a later job fixed it).
	ClearAttention(ctx context.Context, l Lease, boxID, why string) error
	CheckedHTTPS(ctx context.Context, boxID string) error
	// DropOffsite clears the off-site credentials of boxes that may not
	// have them (no longer active, or the subscription is not in good
	// standing) and of those past their expiry.
	DropOffsite(ctx context.Context) (int64, error)
	// OffsiteDue lists active boxes with a backup key whose off-site
	// credentials are missing or expire before before, soonest first.
	OffsiteDue(ctx context.Context, before time.Time, limit int) ([]OffsiteBox, error)
	// SetOffsite stores credentials sealed to key, if the box still has that
	// key and may have them.
	SetOffsite(ctx context.Context, boxID, key, sealed string, expires time.Time) (bool, error)
	// OffsitePurgeDue lists boxes whose off-site folder is due to be emptied.
	OffsitePurgeDue(ctx context.Context, now time.Time, limit int) ([]string, error)
	// PurgeOffsiteIfDue rechecks eligibility and serializes deletion with renewals.
	PurgeOffsiteIfDue(ctx context.Context, boxID string, now time.Time, empty func(context.Context) error) (bool, error)
	// Sweep recovers after workers that stopped (failing or retrying their
	// jobs), wipes tokens past their time and expired sign-in links, and
	// queues the clean-up a failed or deleted box still needs. It says what it did.
	Sweep(ctx context.Context, now time.Time) (string, error)
}

// PG is the Postgres store.
type PG struct{ Pool *pgxpool.Pool }

// OpenPG connects (simple protocol: the website's DATABASE_URL goes
// through PgBouncer) and applies the schema.
func OpenPG(ctx context.Context, url string) (*PG, error) {
	return openPG(ctx, url, false)
}

// OpenWorkerPG never runs DDL or falls back to owner mode.
func OpenWorkerPG(ctx context.Context, url string) (*PG, error) {
	return openPG(ctx, url, true)
}

func openPG(ctx context.Context, url string, restricted bool) (*PG, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	cfg.ConnConfig.RuntimeParams["client_encoding"] = "UTF8"
	cfg.MaxConns = 6
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	s := &PG{Pool: pool}
	if restricted {
		err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			var role string
			if err := tx.QueryRow(ctx, `select current_user`).Scan(&role); err != nil {
				return err
			}
			if err := checkWorkerRole(ctx, tx, role); err != nil {
				return err
			}
			// Resolve the actual relations and check access without reading customer rows.
			_, err := tx.Exec(ctx, `select j.lease_gen,b.addr_mac,b.offsite_purge_after,m.kind,r.service
          from cloud_jobs j,cloud_boxes b,cloud_worker_mail m,cloud_worker_readiness r,cloud_acme a where false`)
			if err != nil {
				return fmt.Errorf("worker schema or grants missing; run tiffin-provisioner migrate as owner: %w", err)
			}
			return nil
		})
	} else {
		err = s.Apply(ctx)
	}
	if err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

// Migrate applies the schema as owner and optionally grants an existing role
// the provisioner permissions. The running worker never needs this URL.
func Migrate(ctx context.Context, url, role string) error {
	s, err := OpenPG(ctx, url)
	if err != nil {
		return err
	}
	defer s.Pool.Close()
	if role == "" {
		return nil
	}
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := checkWorkerRole(ctx, tx, role); err != nil {
			return err
		}
		var database string
		if err := tx.QueryRow(ctx, `select current_database()`).Scan(&database); err != nil {
			return err
		}
		who := pgx.Identifier{role}.Sanitize()
		if _, err := tx.Exec(ctx, "grant connect on database "+pgx.Identifier{database}.Sanitize()+" to "+who); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, strings.ReplaceAll(workerGrants, `:"worker"`, who))
		return err
	})
}

// Refuse owner credentials, broad database access or direct billing access.
func checkWorkerRole(ctx context.Context, tx pgx.Tx, role string) error {
	var ok bool
	err := tx.QueryRow(ctx, `select exists(select 1 from pg_roles r where r.rolname::text=$1 and r.rolcanlogin
   and not (r.rolsuper or r.rolcreatedb or r.rolcreaterole or r.rolreplication or r.rolbypassrls)
   and not has_database_privilege(r.oid, current_database(), 'CREATE')
   and not has_schema_privilege(r.oid, 'public', 'CREATE')
   and not has_table_privilege(r.oid,'public.cloud_outbox','INSERT, UPDATE, DELETE')
   and not has_table_privilege(r.oid,'public.cloud_customers','SELECT, INSERT, UPDATE, DELETE')
   and not has_column_privilege(r.oid,'public.cloud_boxes','stripe_subscription_id','SELECT, UPDATE'))`, role).Scan(&ok)
	if err != nil {
		return fmt.Errorf("check dedicated worker login and owner migrations: %w", err)
	}
	if !ok {
		return errors.New("use an existing restricted provisioner login without owner, schema creation or billing privileges")
	}
	return nil
}

// Apply runs the schema under a lock, so two workers starting together do
// not trip over each other, then checks the tables are this build's.
func (s *PG) Apply(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(7316253)`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, Schema); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, workerViews); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `select count(*) from information_schema.columns where table_name = 'cloud_jobs' and column_name = 'lease_gen'
			union all select count(*) from information_schema.columns where table_name = 'cloud_boxes' and column_name = 'addr_mac' order by 1 limit 1`).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return errors.New("incompatible cloud schema; preserve the data and have the database owner review and apply the missing migrations")
		}
		return nil
	})
}

const fence = ` and exists (select 1 from cloud_jobs fj where fj.id = %d and fj.lease_gen = %d and fj.status = 'running')`

// fenced runs an update of cloud_boxes only while l is current.
func (s *PG) fenced(ctx context.Context, l Lease, q string, args ...any) error {
	tag, err := s.Pool.Exec(ctx, q+fmt.Sprintf(fence, l.JobID, l.Gen), args...)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		if s.held(ctx, l) {
			return nil // the row did not match for another reason (killed, say)
		}
		return ErrLeaseLost
	}
	return nil
}

func (s *PG) held(ctx context.Context, l Lease) bool {
	var ok bool
	_ = s.Pool.QueryRow(ctx, `select exists (select 1 from cloud_jobs where id = $1 and lease_gen = $2 and status = 'running')`, l.JobID, l.Gen).Scan(&ok)
	return ok
}

func interval(d time.Duration) string { return fmt.Sprintf("%d milliseconds", d.Milliseconds()) }

func (s *PG) Claim(ctx context.Context, lease time.Duration) (*Job, error) {
	var j Job
	var tok *string
	var cp []byte
	// The oldest waiting job of a box with nothing running; the unique index
	// on running jobs settles two workers claiming for one box at once.
	err := s.Pool.QueryRow(ctx, `
		update cloud_jobs set status = 'running', started_at = coalesce(started_at, now()), lease_until = now() + $1::interval,
			lease_gen = lease_gen + 1, attempts = attempts + 1
		where id = (
			select j.id from cloud_jobs j where j.status = 'queued' and coalesce(j.not_before, '-infinity') <= now()
			and not exists (select 1 from cloud_jobs r where r.box_id = j.box_id and r.status = 'running')
			and not exists (select 1 from cloud_jobs o where o.box_id = j.box_id and o.status = 'queued' and o.id < j.id)
			order by j.id limit 1 for update skip locked)
		returning id, lease_gen, box_id, kind, args, token_sealed, token_expires_at, checkpoint, attempts`, interval(lease)).
		Scan(&j.ID, &j.Gen, &j.BoxID, &j.Kind, &j.Args, &tok, &j.TokenExpiry, &cp, &j.Attempts)
	var pe *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || errors.As(err, &pe) && pe.Code == "23505" {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	j.JobID = j.ID
	if tok != nil && (j.TokenExpiry == nil || j.TokenExpiry.After(time.Now())) {
		j.TokenSealed = *tok
	}
	_ = json.Unmarshal(cp, &j.Checkpoint)
	return &j, nil
}

func (s *PG) Extend(ctx context.Context, l Lease, lease time.Duration) error {
	tag, err := s.Pool.Exec(ctx, `update cloud_jobs set lease_until = now() + $3::interval where id = $1 and lease_gen = $2 and status = 'running'`,
		l.JobID, l.Gen, interval(lease))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return nil
}

func (s *PG) Step(ctx context.Context, l Lease, text string) error {
	step, _ := json.Marshal([]map[string]string{{"at": time.Now().UTC().Format(time.RFC3339), "text": text}})
	_, err := s.Pool.Exec(ctx, `update cloud_jobs set steps = steps || $3::jsonb where id = $1 and lease_gen = $2 and status = 'running'`, l.JobID, l.Gen, string(step))
	return err
}

func (s *PG) Checkpoint(ctx context.Context, l Lease, key string, value any) error {
	raw, _ := json.Marshal(map[string]any{key: value})
	tag, err := s.Pool.Exec(ctx, `update cloud_jobs set checkpoint = checkpoint || $3::jsonb where id = $1 and lease_gen = $2 and status = 'running'`, l.JobID, l.Gen, string(raw))
	if err == nil && tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return err
}

func (s *PG) Finish(ctx context.Context, l Lease, jobErr error) error {
	status, msg := "done", (*string)(nil)
	if jobErr != nil {
		status = "failed"
		m := jobErr.Error()
		if len(m) > 2000 {
			m = m[:2000]
		}
		msg = &m
	}
	tag, err := s.Pool.Exec(ctx, `update cloud_jobs set status = $3, error = $4, token_sealed = null, finished_at = now(), lease_until = null
		where id = $1 and lease_gen = $2 and status = 'running'`, l.JobID, l.Gen, status, msg)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return err
}

func (s *PG) Retry(ctx context.Context, l Lease, jobErr error, delay time.Duration) error {
	m := jobErr.Error()
	if len(m) > 2000 {
		m = m[:2000]
	}
	tag, err := s.Pool.Exec(ctx, `update cloud_jobs set status = 'queued', error = $3, lease_until = null, not_before = now() + $4::interval
		where id = $1 and lease_gen = $2 and status = 'running'`, l.JobID, l.Gen, m, interval(delay))
	if err == nil && tag.RowsAffected() == 0 {
		return ErrLeaseLost
	}
	return err
}

func (s *PG) Box(ctx context.Context, id string) (*Box, error) {
	var b Box
	var name, st, loc, v4, v6, mac, att, eip *string
	var srv *int64
	err := s.Pool.QueryRow(ctx, `select id, name, status, plan_status, first_paid_at is not null, extras_paused_at, server_type, location, ipv4, ipv6,
		addr_mac, generation, hetzner_server_id, coalesce(hetzner_volume_id, 0), coalesce(hetzner_firewall_id, 0), coalesce(hetzner_ssh_key_id, 0), dns_state, killed_at is not null, last_heartbeat_at, ready_at, installed_at, attention, provider, enroll_ip
		from cloud_boxes where id = $1`, id).
		Scan(&b.ID, &name, &b.Status, &b.PlanStatus, &b.FirstPaid, &b.ExtrasPausedAt, &st, &loc, &v4, &v6, &mac, &b.Generation, &srv, &b.VolumeID, &b.FirewallID, &b.SSHKeyID, &b.DNSState, &b.Killed,
			&b.LastHeartbeatAt, &b.ReadyAt, &b.InstalledAt, &att, &b.Provider, &eip)
	if err != nil {
		return nil, err
	}
	deref := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	b.Name, b.ServerType, b.Location, b.IPv4, b.IPv6, b.AddrMAC, b.Attention = deref(name), deref(st), deref(loc), deref(v4), deref(v6), deref(mac), deref(att)
	b.EnrollIP = deref(eip)
	if srv != nil {
		b.ServerID = *srv
	}
	return &b, nil
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func nullID(n int64) *int64 {
	if n == 0 {
		return nil
	}
	return &n
}

func (s *PG) NextGeneration(ctx context.Context, l Lease, boxID string) (int64, error) {
	var g int64
	// A new setup starts with no owner access recorded: what an earlier one
	// left describes a server that is gone.
	err := s.Pool.QueryRow(ctx, `update cloud_boxes set generation = generation + 1, ssh_keys = '[]', host_keys = null, ssh_open = false, updated_at = now()
		where id = $1`+fmt.Sprintf(fence, l.JobID, l.Gen)+` returning generation`, boxID).Scan(&g)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrLeaseLost
	}
	return g, err
}

func (s *PG) SetStatus(ctx context.Context, l Lease, boxID, status string) error {
	return s.fenced(ctx, l, `update cloud_boxes set status = $2, updated_at = now() where id = $1`, boxID, status)
}

func (s *PG) SetEnrollConfig(ctx context.Context, l Lease, boxID, config string) error {
	return s.fenced(ctx, l, `update cloud_boxes set enroll_config = $2, updated_at = now() where id = $1`, boxID, nullable(config))
}

func (s *PG) SetServer(ctx context.Context, l Lease, boxID string, si ServerInfo) error {
	return s.fenced(ctx, l, `update cloud_boxes set hetzner_server_id = $2, ipv4 = $3, ipv6 = $4, server_type = nullif($5, ''), location = nullif($6, ''),
		volume_gb = coalesce(nullif($7, 0), volume_gb), addr_mac = coalesce(nullif($8, ''), addr_mac), updated_at = now() where id = $1`,
		boxID, nullID(si.ID), nullable(si.IPv4), nullable(si.IPv6), si.Type, si.Location, si.VolumeGB, si.MAC)
}

func (s *PG) SetResources(ctx context.Context, l Lease, boxID string, r Resources) error {
	return s.fenced(ctx, l, `update cloud_boxes set hetzner_server_id = coalesce($2, hetzner_server_id), hetzner_volume_id = coalesce($3, hetzner_volume_id),
		hetzner_firewall_id = coalesce($4, hetzner_firewall_id), hetzner_ssh_key_id = $5, updated_at = now() where id = $1`,
		boxID, nullID(r.Server), nullID(r.Volume), nullID(r.Firewall), nullID(r.SSHKey))
}

func (s *PG) SetDNS(ctx context.Context, l Lease, boxID, state string) error {
	return s.fenced(ctx, l, `update cloud_boxes set dns_state = case when killed_at is not null then 'killed' else $2 end,
		dns_changed_at = now(), updated_at = now() where id = $1`, boxID, state)
}

func (s *PG) SetFingerprint(ctx context.Context, l Lease, boxID, fp string) error {
	return s.fenced(ctx, l, `update cloud_boxes set token_fingerprint = $2, updated_at = now() where id = $1`, boxID, fp)
}

func (s *PG) SetSignin(ctx context.Context, l Lease, boxID, code string, expires time.Time) error {
	var exp *time.Time
	if code != "" {
		exp = &expires
	}
	return s.fenced(ctx, l, `update cloud_boxes set signin_code = $2, signin_expires_at = $3, updated_at = now() where id = $1`, boxID, nullable(code), exp)
}

func (s *PG) SetAccess(ctx context.Context, l Lease, boxID string, a Access) error {
	keys := a.SSHKeys
	if keys == nil {
		keys = []sshkeys.Key{}
	}
	raw, err := json.Marshal(keys)
	if err != nil {
		return err
	}
	return s.fenced(ctx, l, `update cloud_boxes set ssh_keys = $2::jsonb, host_keys = $3, ssh_open = $4, updated_at = now() where id = $1`,
		boxID, string(raw), nullable(a.HostKeys), a.SSHOpen)
}

func (s *PG) SetSSHOpen(ctx context.Context, l Lease, boxID string, open bool) error {
	return s.fenced(ctx, l, `update cloud_boxes set ssh_open = $2, updated_at = now() where id = $1`, boxID, open)
}

// runningKinds are the emails about a box that runs; a deleted box gets none
// (site/lib/cloud/outbox.ts RUNNING_ONLY, the same list).
var runningKinds = []string{"backup_overdue", "ready", "attention", "server_off", "extras_paused", "extras_resumed", "payment_failed", "dns_soon", "dns_removed", "parked", "silent", "down", "up"}

func (s *PG) Deleted(ctx context.Context, l Lease, boxID string, dataDeleted bool) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `update cloud_boxes set status = 'deleted', deleted_at = coalesce(deleted_at, now()), data_deleted = $2,
			signin_code = null, signin_expires_at = null, signin_requested_at = null, attention = null, attention_at = null,
			offsite_sealed = null, offsite_expires_at = null, offsite_purge_after = coalesce(offsite_purge_after, now() + make_interval(days => $3)),
			updated_at = now() where id = $1 and status = 'deleting'`+fmt.Sprintf(fence, l.JobID, l.Gen), boxID, dataDeleted, PurgeDays)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			if !s.held(ctx, l) {
				return ErrLeaseLost
			}
			return errors.New("the box is no longer being deleted")
		}
		// Emails about a running box still waiting (the subscription ended, the address goes, …) are wrong now.
		if _, err := tx.Exec(ctx, `update cloud_worker_mail set status = 'dropped', last_error = 'the box was deleted', done_at = now()
			where box_id = $1 and status = 'queued' and kind = any($2)`, boxID, runningKinds); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `insert into cloud_worker_mail (box_id, kind, key, params) values ($1, 'deleted', $2, $3::jsonb) on conflict do nothing`,
			boxID, fmt.Sprint(l.JobID), fmt.Sprintf(`{"dataDeleted": %t}`, dataDeleted))
		return err
	})
}

func (s *PG) QueueEmail(ctx context.Context, l Lease, boxID, kind, key string, params map[string]any) error {
	if params == nil {
		params = map[string]any{}
	}
	raw, _ := json.Marshal(params)
	_, err := s.Pool.Exec(ctx, `insert into cloud_worker_mail (box_id, kind, key, params) select $1, $2, $3, $4::jsonb
		where exists (select 1 from cloud_jobs fj where fj.id = $5 and fj.lease_gen = $6 and fj.status = 'running')
		on conflict (box_id, kind, key) do nothing`, boxID, kind, key, string(raw), l.JobID, l.Gen)
	return err
}

func (s *PG) RecordCall(ctx context.Context, boxID string, jobID int64, purpose string, c Call) error {
	var status *int
	if c.Status != 0 {
		status = &c.Status
	}
	_, err := s.Pool.Exec(ctx, `insert into cloud_hetzner_calls (box_id, job_id, purpose, at, method, path, status, ms, error) values ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		boxID, nullID(jobID), purpose, c.At, c.Method, c.Path, status, c.Ms, nullable(c.Error))
	return err
}

func (s *PG) EnqueueCleanup(ctx context.Context, l Lease, boxID string, a CleanupArgs, sealed string, exp *time.Time) error {
	raw, _ := json.Marshal(a)
	_, err := s.Pool.Exec(ctx, `insert into cloud_jobs (box_id, kind, args, token_sealed, token_expires_at) select $1, 'cleanup', $2::jsonb, $3, $4
		where exists (select 1 from cloud_jobs fj where fj.id = $5 and fj.lease_gen = $6 and fj.status = 'running')`, boxID, string(raw), nullable(sealed), exp, l.JobID, l.Gen)
	return err
}

func (s *PG) CertPending(ctx context.Context, olderThan time.Time, limit int) ([]Box, error) {
	rows, err := s.Pool.Query(ctx, `select id from cloud_boxes where status = 'cert_pending' and coalesce(https_checked_at, 'epoch') < $1 order by https_checked_at nulls first limit $2`, olderThan, limit)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	var out []Box
	for _, id := range ids {
		if b, err := s.Box(ctx, id); err == nil {
			out = append(out, *b)
		}
	}
	return out, nil
}

func (s *PG) CheckedHTTPS(ctx context.Context, boxID string) error {
	_, err := s.Pool.Exec(ctx, `update cloud_boxes set https_checked_at = now() where id = $1`, boxID)
	return err
}

func (s *PG) MarkReady(ctx context.Context, boxID string) (bool, error) {
	ok := false
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `update cloud_boxes set status = 'active', ready_at = coalesce(ready_at, now()), https_checked_at = now(), updated_at = now()
			where id = $1 and status = 'cert_pending'`, boxID)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		ok = true
		_, err = tx.Exec(ctx, `insert into cloud_worker_mail (box_id, kind, key) values ($1, 'ready', '') on conflict do nothing`, boxID)
		return err
	})
	return ok, err
}

func (s *PG) MarkInstalled(ctx context.Context, l Lease, boxID string) error {
	return s.fenced(ctx, l, `update cloud_boxes set installed_at = coalesce(installed_at, now()), updated_at = now() where id = $1`, boxID)
}

func (s *PG) FailSetup(ctx context.Context, l Lease, boxID string, gen int64) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `update cloud_boxes set status = 'failed', signin_code = null, signin_expires_at = null, updated_at = now()
		where id = $1 and generation = $2 and status in ('provisioning', 'failed') and installed_at is null and ready_at is null`+fmt.Sprintf(fence, l.JobID, l.Gen), boxID, gen)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		if !s.held(ctx, l) {
			return false, ErrLeaseLost
		}
		return false, nil
	}
	return true, nil
}

func (s *PG) Attention(ctx context.Context, l Lease, boxID, why string) error {
	if len(why) > 1000 {
		why = why[:1000]
	}
	return s.fenced(ctx, l, `update cloud_boxes set attention = $2, attention_at = now(),
		status = case when status = 'provisioning' then 'cert_pending' else status end, updated_at = now() where id = $1`, boxID, why)
}

func (s *PG) ClearAttention(ctx context.Context, l Lease, boxID, why string) error {
	return s.fenced(ctx, l, `update cloud_boxes set attention = null, attention_at = null, updated_at = now() where id = $1 and attention = $2`, boxID, why)
}

// MaxAttempts is how often a job is tried before it stays failed.
const MaxAttempts = 5

func (s *PG) Sweep(ctx context.Context, now time.Time) (string, error) {
	var out []string
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		// Jobs whose lease ran out: their worker stopped (a deploy, a crash)
		// or lost the database. That worker cancels itself before its lease
		// ends, and its writes are fenced by lease_gen from now on.
		rows, err := tx.Query(ctx, `select id, box_id, kind, attempts, token_sealed, token_expires_at from cloud_jobs where status = 'running' and lease_until < $1 for update`, now)
		if err != nil {
			return err
		}
		type stale struct {
			id       int64
			box      string
			kind     string
			attempts int
			tok      *string
			exp      *time.Time
		}
		var stales []stale
		for rows.Next() {
			var st stale
			if err := rows.Scan(&st.id, &st.box, &st.kind, &st.attempts, &st.tok, &st.exp); err != nil {
				rows.Close()
				return err
			}
			stales = append(stales, st)
		}
		rows.Close()
		for _, st := range stales {
			if st.kind == "provision" {
				// A setup is not resumed half way: it fails. Before Tiffin was
				// installed, a clean-up job (with the same key, while it lasts)
				// removes what it made; once installed (or ever ready) the server
				// and its volume stay and the box needs a person instead.
				if _, err := tx.Exec(ctx, `update cloud_jobs set status = 'failed', token_sealed = null, finished_at = $2, lease_until = null,
					error = 'the worker stopped while this ran' where id = $1`, st.id, now); err != nil {
					return err
				}
				var gen int64
				var installed bool
				err := tx.QueryRow(ctx, `select generation, installed_at is not null or ready_at is not null from cloud_boxes where id = $1 for update`, st.box).Scan(&gen, &installed)
				if err != nil {
					return err
				}
				if installed {
					if _, err := tx.Exec(ctx, `update cloud_boxes set attention = 'The setup worker stopped after Tiffin was installed. Your server and its data are kept; we check it by hand.',
						attention_at = now(), status = case when status = 'provisioning' then 'cert_pending' else status end, updated_at = now() where id = $1`, st.box); err != nil {
						return err
					}
					if _, err := tx.Exec(ctx, `insert into cloud_worker_mail (box_id, kind, key, params) values ($1, 'attention', $2, '{}'::jsonb) on conflict do nothing`, st.box, fmt.Sprintf("setup:%d", st.id)); err != nil {
						return err
					}
					out = append(out, "a setup of "+st.box+" stopped after the install: kept, needs attention")
					continue
				}
				if _, err := tx.Exec(ctx, `update cloud_boxes set status = 'failed', updated_at = now() where id = $1 and status = 'provisioning'`, st.box); err != nil {
					return err
				}
				args, _ := json.Marshal(CleanupArgs{Reason: "setup_failed", Gen: gen})
				if _, err := tx.Exec(ctx, `insert into cloud_jobs (box_id, kind, args, token_sealed, token_expires_at) values ($1, 'cleanup', $2::jsonb, $3, $4)`,
					st.box, string(args), st.tok, st.exp); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `insert into cloud_worker_mail (box_id, kind, key, params) values ($1, 'setup_failed', $2, '{}'::jsonb) on conflict do nothing`, st.box, fmt.Sprint(gen)); err != nil {
					return err
				}
				out = append(out, "failed a stale setup of "+st.box+" and queued its clean-up")
				continue
			}
			if st.kind == "enroll" {
				// Like a setup, an enrolment is not resumed half way: it fails, and
				// the customer runs the command again. Nothing of theirs is touched.
				if _, err := tx.Exec(ctx, `update cloud_jobs set status = 'failed', finished_at = $2, lease_until = null,
					error = 'the worker stopped while this ran' where id = $1`, st.id, now); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `update cloud_boxes set status = 'failed', enroll_config = null, updated_at = now()
					where id = $1 and status = 'provisioning' and ready_at is null`, st.box); err != nil {
					return err
				}
				out = append(out, "failed a stale enrolment of "+st.box)
				continue
			}
			if st.attempts >= MaxAttempts {
				if _, err := tx.Exec(ctx, `update cloud_jobs set status = 'failed', token_sealed = null, finished_at = $2, lease_until = null,
					error = 'the worker stopped while this ran, too many times' where id = $1`, st.id, now); err != nil {
					return err
				}
				if st.kind == "resize" {
					// A resize may have left the server off: never silently.
					if err := resizeGaveUp(ctx, tx, st.box, st.id); err != nil {
						return err
					}
				}
				out = append(out, "gave up on a "+st.kind+" job of "+st.box)
				continue
			}
			// Everything else picks up where it stopped (its checkpoints say how far it got).
			if _, err := tx.Exec(ctx, `update cloud_jobs set status = 'queued', lease_until = null where id = $1`, st.id); err != nil {
				return err
			}
			out = append(out, "retrying a stale "+st.kind+" job of "+st.box)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	tag, err := s.Pool.Exec(ctx, `update cloud_jobs set token_sealed = null where token_sealed is not null and (token_expires_at is null or token_expires_at < $1)`, now)
	if err != nil {
		return "", err
	}
	if n := tag.RowsAffected(); n > 0 {
		out = append(out, fmt.Sprintf("forgot %d job tokens", n))
	}
	// An expired sign-in link goes; its expiry stays, so the website knows
	// one was handed over (a new one is made only when the customer asks).
	tag, err = s.Pool.Exec(ctx, `update cloud_boxes set signin_code = null where signin_code is not null and signin_expires_at < $1`, now)
	if err != nil {
		return "", err
	}
	if n := tag.RowsAffected(); n > 0 {
		out = append(out, fmt.Sprintf("forgot %d sign-in links", n))
	}
	// An address live (or being published, or half published) on a box that failed, is being deleted, was
	// deleted or was released: remove it (again, if an earlier try failed), at most every
	// five minutes per box.
	tag, err = s.Pool.Exec(ctx, `insert into cloud_jobs (box_id, kind, args)
		select b.id, 'dns_remove', jsonb_build_object('reason', case b.status when 'failed' then 'setup_failed' else 'released' end, 'gen', b.generation)
		from cloud_boxes b where b.dns_state in ('live', 'pending') and b.status in ('failed', 'deleting', 'deleted', 'released')
		and not exists (select 1 from cloud_jobs j where j.box_id = b.id and (j.status in ('queued', 'running') or j.created_at > $1::timestamptz - interval '5 minutes'))`, now)
	if err != nil {
		return "", err
	}
	if n := tag.RowsAffected(); n > 0 {
		out = append(out, fmt.Sprintf("queued the removal of %d stray addresses", n))
	}
	if len(out) == 0 {
		return "", nil
	}
	return fmt.Sprint(out), nil
}

// ServerOffWhy is what the customer reads when a resize may have left their
// server off and we can't start it ourselves.
const ServerOffWhy = "A resize of your server stopped half way and we couldn't start the server again ourselves. If it is off, start it in the Hetzner console (Servers › your server › Power on), or paste your Hetzner key in your account to let us finish."

func resizeGaveUp(ctx context.Context, tx pgx.Tx, boxID string, jobID int64) error {
	var phase *string
	if err := tx.QueryRow(ctx, `select checkpoint->>'phase' from cloud_jobs where id = $1`, jobID).Scan(&phase); err != nil {
		return err
	}
	if phase == nil || *phase == "done" {
		return nil // it never got as far as touching the server
	}
	if _, err := tx.Exec(ctx, `update cloud_boxes set attention = $2, attention_at = now(), updated_at = now() where id = $1`, boxID, ServerOffWhy); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `insert into cloud_worker_mail (box_id, kind, key, params) values ($1, 'server_off', $2, '{}'::jsonb) on conflict do nothing`, boxID, fmt.Sprint(jobID))
	return err
}

// offsiteOK is when a box may have off-site credentials: it runs, and its
// subscription is in good standing (as extrasOn).
const offsiteOK = `status in ('active', 'cert_pending') and extras_paused_at is null and first_paid_at is not null
	and plan_status in ('active', 'trialing', 'past_due')`

func (s *PG) DropOffsite(ctx context.Context) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `update cloud_boxes set offsite_sealed = null, offsite_expires_at = null
		where offsite_sealed is not null and (not (`+offsiteOK+`) or backup_key is null or offsite_expires_at is null or offsite_expires_at < now())`)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func (s *PG) OffsiteDue(ctx context.Context, before time.Time, limit int) ([]OffsiteBox, error) {
	rows, err := s.Pool.Query(ctx, `select id, backup_key from cloud_boxes where backup_key is not null and `+offsiteOK+`
		and (offsite_sealed is null or offsite_expires_at is null or offsite_expires_at < $1) order by offsite_expires_at nulls first, id limit $2`, before, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (OffsiteBox, error) {
		var b OffsiteBox
		err := r.Scan(&b.ID, &b.BackupKey)
		return b, err
	})
}

func (s *PG) SetOffsite(ctx context.Context, boxID, key, sealed string, expires time.Time) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `update cloud_boxes set offsite_sealed = $3, offsite_expires_at = $4
		where id = $1 and backup_key = $2 and `+offsiteOK, boxID, key, sealed, expires)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// A purge receipt applies only to the retention period that produced it.
// In particular a lapse purge followed by a renewal and new backups cannot
// count as the final purge of a deleted or released box.
const offsitePurgeDue = `(
		(offsite_purge_after <= $1 and status in ('deleted', 'released')
			and (offsite_purged_at is null or offsite_purged_at < offsite_purge_after))
		or (status not in ('deleting', 'deleted', 'released') and plan_status in ('canceled', 'incomplete_expired') and plan_ended_at <= $1::timestamptz - make_interval(days => $3)
			and (offsite_purged_at is null or offsite_purged_at < plan_ended_at))
	)`

func (s *PG) OffsitePurgeDue(ctx context.Context, now time.Time, limit int) ([]string, error) {
	rows, err := s.Pool.Query(ctx, `select id from cloud_boxes where `+offsitePurgeDue+`
		order by coalesce(offsite_purge_after, plan_ended_at) limit $2`, now, limit, LapsePurgeDays)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (s *PG) PurgeOffsiteIfDue(ctx context.Context, boxID string, now time.Time, empty func(context.Context) error) (bool, error) {
	// The initial scan is just a candidate list. Don't touch storage if
	// billing or a lifecycle operation changed or locked the box meanwhile.
	// Keep the lock through the bounded object-store call and receipt. On
	// failure the next sweep can safely retry the remaining objects.
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	purged := false
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var id string
		err := tx.QueryRow(ctx, `select id from cloud_boxes where id = $2 and `+offsitePurgeDue+`
			for update skip locked`, now, boxID, LapsePurgeDays).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := empty(ctx); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `update cloud_boxes set offsite_purged_at = greatest(clock_timestamp(), $2::timestamptz) where id = $1`, id, now)
		purged = err == nil
		return err
	})
	return purged && err == nil, err
}

func (s *PG) ClaimChallenges(ctx context.Context, stale time.Duration, limit int) ([]Challenge, error) {
	rows, err := s.Pool.Query(ctx, `
		update cloud_acme set claimed_at = now(), updated_at = now(),
			state = case when created_at < now() - $1::interval then 'remove' else state end
		where id in (
			select id from cloud_acme where (state in ('wanted', 'remove') or created_at < now() - $1::interval)
			and (claimed_at is null or claimed_at < now() - interval '1 minute')
			order by id limit $2 for update skip locked)
		returning id, box_id, generation, value, state`, interval(stale), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Challenge
	for rows.Next() {
		var c Challenge
		if err := rows.Scan(&c.ID, &c.BoxID, &c.Gen, &c.Value, &c.State); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *PG) ChallengeResult(ctx context.Context, id int64, state, why string) error {
	if state != "live" && state != "failed" {
		return fmt.Errorf("challenge state %q", state)
	}
	var e *string
	if why != "" {
		e = &why
	}
	_, err := s.Pool.Exec(ctx, `update cloud_acme set state = $2, error = $3, claimed_at = null, updated_at = now() where id = $1 and state = 'wanted'`, id, state, e)
	return err
}

func (s *PG) ChallengeGone(ctx context.Context, id int64) error {
	_, err := s.Pool.Exec(ctx, `delete from cloud_acme where id = $1`, id)
	return err
}

func (s *PG) Readiness(ctx context.Context, service string, healthy bool) error {
	_, err := s.Pool.Exec(ctx, `insert into cloud_worker_readiness(service, healthy) values ($1, $2)
        on conflict (service) do update set healthy = excluded.healthy, checked_at = now()`, service, healthy)
	return err
}
