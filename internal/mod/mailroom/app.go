package mailroom

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/mod/platdb"
	"github.com/shiptiffin/tiffin/internal/mod/queue"
	"github.com/shiptiffin/tiffin/internal/mod/sitepage"
	"github.com/shiptiffin/tiffin/internal/platform"
)

var emptyRoom manifest.Mailroom

// The site's side: what @shiptiffin/sdk/mailroom asks, with the project's key.

type appRequest struct {
	Email     string         `json:"email"`
	Name      string         `json:"name"`
	Topic     string         `json:"topic"`
	About     map[string]any `json:"about"`
	Confirmed bool           `json:"confirmed"`
	Page      string         `json:"page"`
	// The browser that asked, left out when it asked not to be counted.
	Visitor *struct {
		IP string `json:"ip"`
		UA string `json:"ua"`
	} `json:"visitor"`

	Send string         `json:"send"` // which email
	Key  string         `json:"key"`
	At   *time.Time     `json:"at"`
	Data map[string]any `json:"data"`
}

// refusal is the app's to mend.
type refusal struct {
	status int
	msg    string
}

func (e *refusal) Error() string { return e.msg }

func bad(msg string) error { return &refusal{http.StatusBadRequest, msg} }

func (m *Module) app(h func(context.Context, *shop, appRequest) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		project, ok := m.projectOf(r)
		if !ok {
			reply(w, http.StatusUnauthorized, map[string]string{"error": "the key in TIFFIN_MAILROOM_KEY is not a project's"})
			return
		}
		s, err := m.spec(r.Context(), project)
		if err == nil && s == nil {
			reply(w, http.StatusNotFound, map[string]string{"error": "the project has no mailroom: add services.mailroom to tiffin.config.ts"})
			return
		}
		var in appRequest
		var out any
		if err == nil {
			if jerr := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); jerr != nil {
				err = bad("the request is not the JSON expected: " + jerr.Error())
			}
		}
		if err == nil {
			out, err = h(context.WithoutCancel(r.Context()), s, in)
		}
		var no *refusal
		switch {
		case errors.As(err, &no):
			reply(w, no.status, map[string]string{"error": no.msg})
		case errors.Is(err, platform.ErrDatabaseStarting):
			reply(w, http.StatusServiceUnavailable, map[string]string{"error": "the database is starting; try again in a moment"})
		case err != nil:
			m.p.Log.Error("mailroom: an app's request", "project", project, "path", r.URL.Path, "err", err)
			reply(w, http.StatusInternalServerError, map[string]string{"error": "something went wrong on the box; try again"})
		default:
			reply(w, http.StatusOK, out)
		}
	}
}

func (s *shop) topic(name string) (string, manifest.MailTopic, error) {
	if name == "" && len(s.room.Topics) == 1 {
		for k := range s.room.Topics {
			name = k
		}
	}
	t, ok := s.room.Topics[name]
	if !ok {
		return "", t, bad("there is no topic " + quote(name) + " in mailroom.topics")
	}
	return name, t, nil
}

func quote(s string) string { return `"` + oneLine(s, 60) + `"` }

func (m *Module) appSubscribe(ctx context.Context, s *shop, in appRequest) (any, error) {
	key, t, err := s.topic(in.Topic)
	if err != nil {
		return nil, err
	}
	address, ok := cleanAddress(in.Email)
	if !ok {
		return nil, bad(quote(in.Email) + " is not an email address")
	}
	for k := range in.About {
		if _, ok := t.Asks[k]; !ok {
			return nil, bad("the topic does not ask for " + quote(k) + ": add it to mailroom.topics." + key + ".asks")
		}
	}
	got, err := facts(t, func(k string) string {
		switch v := in.About[k].(type) {
		case nil:
			return ""
		case string:
			return v
		default:
			b, _ := json.Marshal(v) // 1000000, not 1e+06
			return string(b)
		}
	})
	if err != nil {
		return nil, bad(err.Error())
	}
	words := "Get " + t.Name
	if t.About != "" {
		words += ". " + t.About
	}
	su := signup{Email: address, Name: oneLine(in.Name, 100), Facts: got, Page: strings.SplitN(sitepage.Path(orRoot(in.Page), basePath), "?", 2)[0], How: "app", Words: words}
	counted := func() {
		if in.Visitor == nil || in.Visitor.IP == "" || in.Visitor.UA == "" {
			return
		}
		v := visit{shop: s, host: s.brand.Host}
		if site, ok := m.sites.Lookup(ctx, v.host, "/"); ok && site.Project == s.project {
			v.app = site.App
		}
		m.noteVisit(ctx, v, key, su.Page, in.Visitor.IP, in.Visitor.UA)
	}
	if in.Confirmed {
		p, _, _, err := m.join(ctx, s.project, key, func(tx platdb.Tx, now time.Time) (*person, error) { return personFor(ctx, tx, address, now) }, &su, time.Time{})
		if err != nil {
			return nil, err
		}
		counted()
		return map[string]any{"person": p.uid, "state": "joined"}, nil
	}
	x, err := m.ask(ctx, s.project, key, su)
	if err != nil {
		return nil, err
	}
	if x.send {
		go m.mailConfirm(ctx, visit{shop: s, host: s.brand.Host}, key, address, x)
		counted()
	}
	return map[string]any{"person": x.uid, "state": "confirm"}, nil
}

func (m *Module) personAt(ctx context.Context, project, address string) (p *person, err error) {
	err = m.db.In(ctx, project, func(tx platdb.Tx) error {
		p, err = onePerson(ctx, tx, `p.email = $2`, address)
		return err
	})
	return p, err
}

func (m *Module) appUnsubscribe(ctx context.Context, s *shop, in appRequest) (any, error) {
	var topics []string
	if in.Topic != "" {
		if _, _, err := s.topic(in.Topic); err != nil {
			return nil, err
		}
		topics = []string{in.Topic}
	}
	address, ok := cleanAddress(in.Email)
	if !ok {
		return nil, bad(quote(in.Email) + " is not an email address")
	}
	p, err := m.personAt(ctx, s.project, address)
	if err == nil {
		_, err = m.leave(ctx, s.project, p.uid, topics, "app", "stopped")
	}
	if errors.Is(err, errNobody) { // not known yet: the no holds all the same
		var uid string
		if uid, err = m.p.DB.ProjectUID(ctx, s.project); err == nil {
			err = m.keepNo(ctx, uid, address, in.Topic, true)
		}
	}
	return map[string]any{"ok": true}, err
}

// appForget is for a site whose visitor deletes their account.
func (m *Module) appForget(ctx context.Context, s *shop, in appRequest) (any, error) {
	address, ok := cleanAddress(in.Email)
	if !ok {
		return nil, bad(quote(in.Email) + " is not an email address")
	}
	p, err := m.personAt(ctx, s.project, address)
	if err == nil {
		err = m.forget(ctx, s.project, p.uid)
	}
	if errors.Is(err, errNobody) {
		err = nil
	}
	return map[string]any{"ok": true}, err
}

// appSchedule plans an email of the app's own, or moves it.
func (m *Module) appSchedule(ctx context.Context, s *shop, in appRequest) (any, error) {
	spec, ok := s.room.Emails[in.Send]
	if !ok || !spec.App {
		return nil, bad(quote(in.Send) + " is not an email with app: true in mailroom.emails")
	}
	address, ok := cleanAddress(in.Email)
	if !ok {
		return nil, bad(quote(in.Email) + " is not an email address")
	}
	if in.Key == "" || len(in.Key) > 200 {
		return nil, bad("give a key: what the email is about, such as booking-42. The same key moves the email instead of adding one")
	}
	now := platdb.MS(m.now())
	at := now
	if in.At != nil {
		at = platdb.MS(*in.At)
	}
	if at.After(now.AddDate(2, 0, 0)) {
		return nil, bad("at most two years ahead")
	}
	b, err := json.Marshal(in.Data)
	if err != nil || len(b) > 32<<10 {
		return nil, bad("data: at most 32 KB of JSON")
	}
	state := "planned"
	err = m.db.In(ctx, s.project, func(tx platdb.Tx) error {
		p, err := personFor(ctx, tx, address, now)
		if err != nil {
			return err
		}
		if name := oneLine(in.Name, 100); name != "" && p.Name == "" {
			if _, err := tx.Exec(ctx, `UPDATE mail.people SET name = $3 WHERE project_id = $1 AND id = $2`, tx.Project, p.id, name); err != nil {
				return err
			}
		}
		x := about{Data: in.Data, AtOnce: true}
		if err := put(ctx, tx, in.Send, []planned{{person: p.id, email: p.Email, cause: "app:" + in.Key, about: x, at: at}}, now); err != nil {
			return err
		}
		ab, err := json.Marshal(x)
		if err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT state FROM mail.sends WHERE project_id = $1 AND person_id = $2 AND email = $3 AND cause = $4 FOR UPDATE`, tx.Project, p.id, in.Send, "app:"+in.Key).Scan(&state); err != nil || state != "planned" {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE mail.sends SET at = $5, next_try = $5, about = $6, version = version + 1, tries = 0, error = '' WHERE project_id = $1 AND person_id = $2 AND email = $3 AND cause = $4`, tx.Project, p.id, in.Send, "app:"+in.Key, at, ab)
		return err
	})
	m.wake()
	return map[string]any{"state": state, "at": at}, err
}

func (m *Module) appCancel(ctx context.Context, s *shop, in appRequest) (any, error) {
	address, ok := cleanAddress(in.Email)
	if !ok {
		return nil, bad(quote(in.Email) + " is not an email address")
	}
	n := int64(0)
	err := m.db.In(ctx, s.project, func(tx platdb.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM mail.sends d USING mail.people p WHERE d.project_id = $1 AND p.project_id = $1 AND p.id = d.person_id AND p.email = $2 AND d.email = $3 AND d.cause = $4 AND d.state = 'planned'`,
			tx.Project, address, in.Send, "app:"+in.Key)
		n = tag.RowsAffected()
		return err
	})
	return map[string]any{"canceled": n > 0}, err
}

// asker is the queue module: it reaches an app and signs what it asks.
type asker interface {
	Ask(ctx context.Context, project, app, path string, body []byte) ([]byte, error)
}

var _ asker = (*queue.Module)(nil)

// askApp has the site's write path answer.
func (m *Module) askApp(ctx context.Context, project, path string, body []byte) ([]byte, error) {
	app, err := m.appOf(ctx, project, sitepage.MainHost(ctx, m.p, m.sites, project))
	if err != nil {
		return nil, err
	}
	for _, x := range platform.Modules() {
		if a, ok := x.(asker); ok {
			ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			return a.Ask(ctx, project, app, path, body)
		}
	}
	return nil, errors.New("this box has no queue")
}
