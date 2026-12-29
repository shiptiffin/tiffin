package backup

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/change"
	"github.com/shiptiffin/tiffin/internal/platform"
	"github.com/shiptiffin/tiffin/internal/state"
	"github.com/shiptiffin/tiffin/internal/tokens"
)

func TestNormalizeOffsite(t *testing.T) {
	in := OffsiteInput{Endpoint: "acct.r2.cloudflarestorage.com", Bucket: "backups", AccessKeyID: "AK"}
	c, err := normalize(in, nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.Endpoint != "https://acct.r2.cloudflarestorage.com" || c.Region != "auto" || c.Prefix != "tiffin" || c.URIStyle != "path" || c.RetentionDays != 30 {
		t.Fatalf("defaults: %+v", c)
	}
	for _, bad := range []OffsiteInput{
		{Endpoint: "http://minio.local:9000", Bucket: "b", AccessKeyID: "k"},
		{Endpoint: "https://s3.example.com/bucket", Bucket: "b", AccessKeyID: "k"},
		{Endpoint: "https://s3.example.com", AccessKeyID: "k"},
		{Endpoint: "https://s3.example.com", Bucket: "b", AccessKeyID: "k", Prefix: "../up"},
		{Endpoint: "https://s3.example.com", Bucket: "b", AccessKeyID: "k", Prefix: "a b"},
		{Endpoint: "", Bucket: "b", AccessKeyID: "k"},
	} {
		if _, err := normalize(bad, nil); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	c, _ = normalize(OffsiteInput{Endpoint: "https://fsn1.your-objectstorage.com:8443/", Bucket: "b", AccessKeyID: "k", Prefix: "/boxes/shop/", Region: "fsn1"}, &OffsiteConfig{RetentionDays: 90})
	if c.Endpoint != "https://fsn1.your-objectstorage.com:8443" || c.Prefix != "boxes/shop" || c.RetentionDays != 90 || c.Region != "fsn1" {
		t.Fatalf("normalized: %+v", c)
	}
	// Region: R2 signs for "auto" (an EU jurisdiction endpoint too), others default to us-east-1.
	for ep, want := range map[string]string{"https://acct.eu.r2.cloudflarestorage.com": "auto", "https://s3.example.com": "us-east-1", "https://r2.cloudflarestorage.com.example.com": "us-east-1"} {
		if c, _ := normalize(OffsiteInput{Endpoint: ep, Bucket: "b", AccessKeyID: "k"}, nil); c.Region != want {
			t.Errorf("%s: region %q, want %q", ep, c.Region, want)
		}
	}
}

func TestRepo2Settings(t *testing.T) {
	c := &OffsiteConfig{Endpoint: "https://host.lima.internal:9443", Region: "us-east-1", Bucket: "offsite", Prefix: "boxes/a",
		AccessKeyID: "AKID", URIStyle: "path", CACert: "-----BEGIN CERTIFICATE-----", RetentionDays: 30}
	s := &offsiteSecrets{SecretAccessKey: "s3cret", Passphrase: "pass-phrase"}
	conf := offConf(c, s)
	for _, want := range []string{"[global]\n", "repo2-type=s3\n", "repo2-path=/boxes/a/pgbackrest\n", "repo2-s3-endpoint=host.lima.internal\n",
		"repo2-storage-port=9443\n", "repo2-s3-key-secret=s3cret\n", "repo2-cipher-type=aes-256-cbc\n", "repo2-cipher-pass=pass-phrase\n",
		"repo2-retention-full-type=time\n", "repo2-retention-full=30\n", "repo2-storage-ca-file=" + offsiteCAPath + "\n", "repo2-s3-uri-style=path\n",
		"repo2-bundle-size=2MiB\n", "[global:restore]\nprocess-max=8\n\n", "[tiffin]\npg1-path=/var/lib/tiffin/postgres/"} {
		if !strings.Contains(conf, want) {
			t.Errorf("conf lacks %q:\n%s", want, conf)
		}
	}
	// Only repo2: the local repository and archiving stay in pgbackrest.conf.
	if strings.Contains(conf, "repo1-") || strings.Contains(conf, "archive-async") {
		t.Fatalf("the off-box config must hold repo2 only:\n%s", conf)
	}
	c.Endpoint, c.CACert = "https://acct.r2.cloudflarestorage.com", ""
	if conf = offConf(c, s); strings.Contains(conf, "storage-port") || strings.Contains(conf, "ca-file") {
		t.Fatalf("default port and CA must not be set:\n%s", conf)
	}
	for in, want := range map[string]string{
		"000000010000000000000009-2108165b4da099ffb3a974911d2aad5e89de8f8a.zst": "000000010000000000000009",
		"00000002.history": "00000002.history", "000000010000000000000008.00000028.backup": "",
		"000000010000000000000005.partial-abc.zst": "", "archive.info": "", "00000002000000000000000A": "00000002000000000000000A",
	} {
		if got, _ := walName(in); got != want {
			t.Errorf("walName(%s) = %q, want %q", in, got, want)
		}
	}
	if !stanzaMismatch(errString("ERROR: [028]: backup and archive info files exist but do not match the database")) || stanzaMismatch(errString("ERROR: [039]: HTTP request failed")) {
		t.Fatal("stanzaMismatch")
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func TestNextDrillSource(t *testing.T) {
	passed := func(src string) *BackupDrill { return &BackupDrill{Status: DrillPassed, Source: src} }
	failed := func(src string) *BackupDrill { return &BackupDrill{Status: DrillFailed, Source: src} }
	cases := []struct {
		last    *BackupDrill
		offsite bool
		want    string
	}{
		{nil, true, SourceLocal},
		{passed(SourceLocal), false, SourceLocal},
		{passed(SourceLocal), true, SourceOffsite},
		{passed(""), true, SourceOffsite}, // drills from before off-box copies
		{passed(SourceOffsite), true, SourceLocal},
		{failed(SourceOffsite), true, SourceOffsite},
		{failed(SourceLocal), true, SourceLocal},
		{failed(SourceOffsite), false, SourceLocal},
	}
	for i, c := range cases {
		if got := nextDrillSource(c.last, c.offsite); got != c.want {
			t.Errorf("case %d: %s, want %s", i, got, c.want)
		}
	}
}

func sealedPlatform(t *testing.T) *platform.Platform {
	t.Helper()
	home := t.TempDir()
	db, err := state.Open(filepath.Join(home, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	sec, err := platform.OpenSecrets(db, home)
	if err != nil {
		t.Fatal(err)
	}
	return &platform.Platform{DB: db, Secrets: sec, Home: home, Log: slog.New(slog.DiscardHandler)}
}

func TestOffsiteStatusAndCheck(t *testing.T) {
	ctx := context.Background()
	p := sealedPlatform(t)
	t.Cleanup(func() { remember(nil, nil) })
	remember(nil, nil)
	now := time.Now()
	if c := offsiteCheck(ctx, p, now); !c.OK || !strings.Contains(c.Detail, "only on this server") {
		t.Fatalf("off: %+v", c)
	}
	if v := offsiteView(ctx, p); v.Enabled || v.State != OffsiteOff {
		t.Fatalf("view off: %+v", v)
	}
	if _, on, _ := OffsiteAge(ctx, p); on {
		t.Fatal("age while off")
	}

	c := &OffsiteConfig{Endpoint: "https://acct.r2.cloudflarestorage.com", Bucket: "bk", Prefix: "tiffin", AccessKeyID: "AK", URIStyle: "path",
		RetentionDays: 30, State: OffsiteActive, SetAt: now.Add(-time.Hour)}
	s := &offsiteSecrets{SecretAccessKey: "never-shown", Passphrase: "never-shown-either"}
	if err := saveOffsite(ctx, p, c, s); err != nil {
		t.Fatal(err)
	}
	raw, _, _ := p.DB.KVGet(ctx, nsOffsite, "config")
	if strings.Contains(string(raw), "never-shown") {
		t.Fatal("secrets stored in the clear")
	}
	if c2, s2, err := loadOffsite(ctx, p); err != nil || c2.Bucket != "bk" || s2.Passphrase != "never-shown-either" {
		t.Fatalf("load: %v", err)
	}
	if ch := offsiteCheck(ctx, p, now); !ch.OK || !strings.Contains(ch.Detail, "first copy runs") {
		t.Fatalf("set, no copy yet: %+v", ch)
	}
	if ch := offsiteCheck(ctx, p, now.Add(30*time.Hour)); ch.OK {
		t.Fatalf("no copy 30 h after setting it: %+v", ch)
	}
	ok := &BackupOffsiteCopy{Backup: "bk_1", Status: "ok", StartedAt: now.Add(-3 * time.Hour), FinishedAt: now.Add(-2 * time.Hour), SentBytes: 5 << 20}
	putStatus(ctx, p, offsiteStatus{Last: ok, LastOK: ok})
	if ch := offsiteCheck(ctx, p, now); !ch.OK || !strings.Contains(ch.Detail, "2 hours ago (5.0 MB sent)") {
		t.Fatalf("copied: %+v", ch)
	}
	bad := &BackupOffsiteCopy{Backup: "bk_2", Status: "failed", Error: "postgres: HTTP 403", StartedAt: now.Add(-time.Hour), FinishedAt: now}
	putStatus(ctx, p, offsiteStatus{Last: bad, LastOK: ok})
	if ch := offsiteCheck(ctx, p, now); !ch.OK || !strings.Contains(ch.Detail, "latest copy failed: postgres: HTTP 403") {
		t.Fatalf("failing but recent: %+v", ch)
	}
	if ch := offsiteCheck(ctx, p, now.Add(25*time.Hour)); ch.OK || !strings.Contains(ch.Detail, "more than 7 hours") {
		t.Fatalf("stale: %+v", ch)
	}
	if h, on, sum := OffsiteAge(ctx, p); !on || h < 1.9 || h > 2.1 || sum == "" {
		t.Fatalf("age: %v %v %q", h, on, sum)
	}
	v := offsiteView(ctx, p)
	body, _ := json.Marshal(v)
	if strings.Contains(string(body), "never-shown") || !v.Enabled || v.LastOKAt == nil || v.LastCopy.Status != "failed" {
		t.Fatalf("view: %s", body)
	}
	c.State = OffsiteForeign
	remember(c, s)
	if ch := offsiteCheck(ctx, p, now); ch.OK || !strings.Contains(ch.Detail, "another Postgres cluster") {
		t.Fatalf("foreign: %+v", ch)
	}
}

func TestUncopyable(t *testing.T) {
	ctx := context.Background()
	p := sealedPlatform(t)
	now := time.Now()
	set := func(trigger string, age time.Duration) *Backup {
		return &Backup{ID: "bk_x", Trigger: trigger, Status: "ok", StartedAt: now.Add(-age)}
	}
	if why := uncopyable(ctx, p, set("schedule", time.Hour), now); why != "" {
		t.Fatalf("a fresh set: %s", why)
	}
	if why := uncopyable(ctx, p, set("schedule", 7*time.Hour), now); !strings.Contains(why, "only sets of the last 6 hours") {
		t.Fatalf("an old set: %q", why)
	}
	if why := uncopyable(ctx, p, set("pre-restore", time.Minute), now); !strings.Contains(why, "safety backup") {
		t.Fatalf("a safety set: %q", why)
	}
	_ = p.DB.KVPut(ctx, nsOffsite, "notBefore", []byte(now.Add(-30*time.Minute).UTC().Format(time.RFC3339Nano)))
	if why := uncopyable(ctx, p, set("schedule", time.Hour), now); !strings.Contains(why, "before the last restore") {
		t.Fatalf("a set from before a restore: %q", why)
	}
	if why := uncopyable(ctx, p, set("manual", 10*time.Minute), now); why != "" {
		t.Fatalf("a set after the restore: %s", why)
	}
}

func TestAdoptState(t *testing.T) {
	ctx := context.Background()
	p := sealedPlatform(t) // the live box
	t.Cleanup(func() { remember(nil, nil) })
	live := p.DB
	exec := func(db *state.DB, q string, args ...any) {
		t.Helper()
		if _, err := db.SQL().ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	at := time.Now().UTC().Format(time.RFC3339Nano)
	exec(live, `INSERT INTO tokens(id, name, kind, hash, scopes, projects, created_at) VALUES ('tok_live', 'owner', 'owner', X'01', '[]', '[]', ?)`, at)
	_ = live.KVPut(ctx, nsSets, "bk_live", []byte(`{"id":"bk_live"}`))
	_ = live.KVPut(ctx, "box", "domain", []byte(`{"domain":"new.example"}`))
	_ = live.KVPut(ctx, "tokens", "handoff_done", []byte("tok_s1")) // the owner has signed in
	managedKey, err := p.Secrets.Seal([]byte("replacement box check-in key"))
	if err != nil {
		t.Fatal(err)
	}
	_ = live.KVPut(ctx, "managed", "offsite-key", managedKey)
	c := &OffsiteConfig{Endpoint: "https://e", Bucket: "b", Prefix: "tiffin", AccessKeyID: "AK", State: OffsiteForeign, SetAt: time.Now()}
	if err := saveOffsite(ctx, p, c, &offsiteSecrets{SecretAccessKey: "sk", Passphrase: "pp"}); err != nil {
		t.Fatal(err)
	}

	// The backup's state, from another box with its own key.
	dir := t.TempDir()
	in, err := state.Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	exec(in, `INSERT INTO tokens(id, name, kind, hash, scopes, projects, created_at) VALUES ('tok_old', 'agent', 'agent', X'02', '[]', '[]', ?)`, at)
	_ = in.KVPut(ctx, nsSets, "bk_old", []byte(`{"id":"bk_old"}`))
	_ = in.KVPut(ctx, "box", "domain", []byte(`{"domain":"old.example"}`))
	_ = in.KVPut(ctx, "postgres.password", "shop", []byte("sealed-old"))
	_ = in.KVPut(ctx, "managed", "offsite-key", []byte("original box check-in key"))
	_ = in.KVPut(ctx, "mailroom", "secret", []byte("x"))
	_ = in.KVPut(ctx, "runtime/state", "shop/web", []byte(`{"instances":[{"id":"c1"}],"hash":"abc","live":"dep_1"}`))
	_ = in.SetResourceStatus(ctx, "shop", "service/postgres", "ready", "ok")
	_ = in.SetResourceStatus(ctx, "shop", "secret/API_KEY", "ready", "")
	in.Close()
	id, _ := age.GenerateX25519Identity()
	keyPath := filepath.Join(dir, "secrets.key")
	_ = os.WriteFile(keyPath, []byte(id.String()+"\n"), 0o600)

	if err := adoptState(ctx, p, filepath.Join(dir, "state.db"), keyPath, false); err != nil {
		t.Fatal(err)
	}
	got, err := state.Open(filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer got.Close()
	var n int
	_ = got.SQL().QueryRowContext(ctx, `SELECT count(*) FROM tokens WHERE id IN ('tok_live', 'tok_old')`).Scan(&n)
	if n != 2 {
		t.Fatalf("tokens: %d of 2", n)
	}
	if done, err := tokens.NewManager(got).HandoffDone(ctx); err != nil || !done {
		t.Fatalf("a backup from before the owner signed in reopened the hand-off: %v %v", done, err)
	}
	if sets, _ := got.KVList(ctx, nsSets); len(sets) != 1 || sets["bk_live"] == nil {
		t.Fatalf("this box's backups must stay: %v", sets)
	}
	if d, _, _ := got.KVGet(ctx, "box", "domain"); !strings.Contains(string(d), "new.example") {
		t.Fatalf("domain: %s", d)
	}
	if pw, _, _ := got.KVGet(ctx, "postgres.password", "shop"); string(pw) != "sealed-old" {
		t.Fatalf("the backup's own data must come along: %s", pw)
	}
	if _, held, _ := got.KVGet(ctx, "mailroom", "restored"); !held {
		t.Fatal("the mailroom would send again what went out since the backup")
	}
	rt, _, _ := got.KVGet(ctx, "runtime/state", "shop/web")
	if strings.Contains(string(rt), "c1") || strings.Contains(string(rt), "abc") || !strings.Contains(string(rt), "dep_1") {
		t.Fatalf("runtime state: %s", rt)
	}
	st, _ := got.ResourceStatuses(ctx, "shop")
	if st["service/postgres"].State != platform.StatePending || st["secret/API_KEY"].State != "" {
		t.Fatalf("statuses: %+v", st)
	}
	// The destination's secrets now open with the incoming key.
	raw, _, _ := got.KVGet(ctx, nsOffsite, "config")
	var gc OffsiteConfig
	_ = json.Unmarshal(raw, &gc)
	r, err := age.Decrypt(strings.NewReader(string(gc.Sealed)), id)
	if err != nil {
		t.Fatalf("resealed config: %v", err)
	}
	var sec offsiteSecrets
	_ = json.NewDecoder(r).Decode(&sec)
	if sec.SecretAccessKey != "sk" || sec.Passphrase != "pp" || gc.Bucket != "b" {
		t.Fatalf("resealed: %+v %+v", gc, sec)
	}
	kept, _, _ := got.KVGet(ctx, "managed", "offsite-key")
	r, err = age.Decrypt(strings.NewReader(string(kept)), id)
	if err != nil {
		t.Fatalf("resealed managed check-in key: %v", err)
	}
	if plain, err := io.ReadAll(r); err != nil || string(plain) != "replacement box check-in key" {
		t.Fatal("did not preserve this box's managed check-in key")
	}
}

// A copy counts only at the destination it went to: after the destination
// changes, the set is copied again (by hand and by the loop), and drills
// and pruning do not take the old copy for one in the new bucket.
func TestCopyBoundToDestination(t *testing.T) {
	a := &OffsiteConfig{Endpoint: "https://s3.a.test", Bucket: "one", Prefix: "tiffin"}
	b := &OffsiteConfig{Endpoint: "https://s3.b.test", Bucket: "two", Prefix: "tiffin"}
	now := time.Now()
	ok := &BackupOffsiteCopy{Backup: "bk_1", Destination: a.where(), Status: "ok", PostgresLabel: "20261001-000000F", FinishedAt: now}
	if !ok.copiedTo(a) || ok.copiedTo(b) || ok.copiedTo(nil) || (*BackupOffsiteCopy)(nil).copiedTo(a) {
		t.Fatal("copiedTo")
	}
	if copyDue(ok, a, now) || !copyDue(ok, b, now) || !copyDue(nil, a, now) {
		t.Fatal("copyDue: a set copied to A is due at B, not at A")
	}
	failed := &BackupOffsiteCopy{Destination: a.where(), Status: "failed", FinishedAt: now}
	if copyDue(failed, a, now) || !copyDue(failed, a, now.Add(retryAfter)) || !copyDue(failed, b, now) {
		t.Fatal("copyDue: a failed copy is retried after 15 minutes, at once elsewhere")
	}
	list := []Backup{{ID: "bk_1", Status: "ok", Offsite: ok}}
	list[0].Postgres.Label = "x"
	if lastCopied(list, a) == nil || lastCopied(list, b) != nil {
		t.Fatal("lastCopied: the copy at A is not one at B")
	}
	if drillable(&list[0], SourceOffsite, a) != "" || drillable(&list[0], SourceOffsite, b) == "" {
		t.Fatal("drillable: an off-box drill at B of a set only copied to A")
	}
}

// Backups cover every project: listing them, the drills (every database's
// tables and rows) and the off-box copies needs a key for all projects.
func TestReadsNeedAllProjects(t *testing.T) {
	ctx := context.Background()
	db, err := state.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tm := tokens.NewManager(db)
	owner, _, _ := tm.Bootstrap(ctx)
	admin, err := tm.Authenticate(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	key := func(projects tokens.Projects) string {
		secret, _, err := tm.CreateKey(ctx, admin, tokens.KeyRequest{Name: "k", Projects: projects, Access: tokens.LevelRead})
		if err != nil {
			t.Fatal(err)
		}
		return secret
	}
	shop, all := key(tokens.Projects{"shop"}), key(tokens.Projects{tokens.AllProjects})
	srv := httptest.NewServer(api.New(api.Deps{DB: db, Engine: change.NewEngine(db), Tokens: tm}).Handler())
	defer srv.Close()
	status := func(tok, path string) int {
		req, _ := http.NewRequest("GET", srv.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	for _, path := range []string{"/v1/backups", "/v1/backups/drills", "/v1/backups/drills/dr_01K000000000000000000000AA", "/v1/backups/offsite", "/v1/backups/offsite/sets"} {
		if got := status(shop, path); got != http.StatusForbidden {
			t.Errorf("%s with a key for shop: %d, want 403", path, got)
		}
		if got := status(all, path); got == http.StatusForbidden {
			t.Errorf("%s with a read key for all projects: 403", path)
		}
	}
}
