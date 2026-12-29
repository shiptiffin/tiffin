package payments

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"

	"github.com/shiptiffin/tiffin/internal/change"
	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/mod/email"
	"github.com/shiptiffin/tiffin/internal/platform"
	"github.com/shiptiffin/tiffin/internal/state"
)

// maxTries is how often a notice is sent before the owner has to look.
const maxTries = 12

// deliverer is the queue module: it signs a job, tries it again and keeps it
// when the site never takes it.
type deliverer interface {
	DeliverHook(ctx context.Context, p *platform.Platform, project, app, path string, payload json.RawMessage) (string, error)
}

func (m *Module) tellApp(ctx context.Context, project, app, path string, body json.RawMessage) error {
	for _, x := range platform.Modules() {
		if d, ok := x.(deliverer); ok {
			_, err := d.DeliverHook(ctx, m.p, project, app, path, body)
			return err
		}
	}
	return errors.New("this box has no queue")
}

func (m *Module) wake() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

// upkeep sends what waits, asks Stripe about orders whose time has come, and
// tidies up.
func (m *Module) upkeep(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-m.store.db.Ready():
	}
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	var tidied time.Time
	for {
		m.sendAll(ctx)
		m.checkAll(ctx)
		if now := m.now(); now.Sub(tidied) > 6*time.Hour {
			tidied = now
			if err := m.store.purge(ctx, now); err != nil {
				m.p.Log.Error("payments: tidying", "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-m.kick:
		case <-tick.C:
		}
	}
}

func (m *Module) checkAll(ctx context.Context) {
	l, err := m.store.toCheck(ctx, m.now(), 50)
	if err != nil {
		if !errors.Is(err, platform.ErrDatabaseStarting) {
			m.p.Log.Error("payments: orders to check", "err", err)
		}
		return
	}
	for _, d := range l {
		cctx, cancel := context.WithTimeout(ctx, time.Minute)
		_, err := m.settle(cctx, d.project, d.uid)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			continue
		}
		m.p.Log.Error("payments: check an order", "project", d.project, "order", d.uid, "err", err)
		if errors.Is(err, state.ErrNoProject) {
			continue
		}
		if err := m.store.later(ctx, d.project, d.uid, m.now().Add(30*time.Minute)); err != nil {
			return
		}
		m.failed(ctx, d.project, "settle", "A sale could not be checked with Stripe", err)
	}
}

func (m *Module) sendAll(ctx context.Context) {
	for {
		l, err := m.store.toSend(ctx, m.now(), 50)
		if err != nil && !errors.Is(err, platform.ErrDatabaseStarting) {
			m.p.Log.Error("payments: notices to send", "err", err)
		}
		if len(l) == 0 {
			return
		}
		for _, n := range l {
			sctx, cancel := context.WithTimeout(ctx, time.Minute)
			err := m.send(sctx, n)
			cancel()
			if ctx.Err() != nil {
				return
			}
			now, group := m.now().UTC(), "notice-"+n.Kind
			if err == nil {
				err = m.store.sent(ctx, n.project, n.id, &now, "", now)
				m.p.Solved(ctx, m.problem(n.project, group, "", ""))
			} else {
				next := now.Add(min(time.Duration(1<<n.tries)*30*time.Second, 6*time.Hour))
				if n.tries+1 >= maxTries {
					next = time.Time{}
				}
				if n.tries >= 4 { // about ten minutes
					title := "A buyer's email could not be sent"
					if n.Kind == "app" {
						title = "The site was not told about a sale"
					}
					m.p.Report(ctx, m.problem(n.project, group, title, n.uid+": "+err.Error()))
				}
				err = m.store.sent(ctx, n.project, n.id, nil, err.Error(), next)
			}
			if err != nil {
				m.p.Log.Error("payments: save a notice", "err", err)
				return
			}
		}
		if len(l) < 50 {
			return
		}
	}
}

func (m *Module) send(ctx context.Context, n waitingNotice) error {
	s, err := m.spec(ctx, n.project)
	if err != nil {
		return err
	}
	if s == nil {
		return nil // it no longer sells
	}
	if n.Kind == "app" {
		if s.Notify == "" {
			return nil
		}
		app, err := m.notifyApp(ctx, n.project)
		if err != nil {
			return err
		}
		n.Body.ID = "sale_" + strconv.FormatInt(n.id, 10)
		b, err := json.Marshal(n.Body)
		if err != nil {
			return err
		}
		return m.tell(ctx, n.project, app, s.Notify, b)
	}
	o, err := m.store.order(ctx, n.project, n.uid)
	if errors.Is(err, errNoOrder) {
		return nil
	}
	if err != nil {
		return err
	}
	return m.mailBuyer(ctx, n.project, s, o)
}

// notifyApp is the app that serves the site.
func (m *Module) notifyApp(ctx context.Context, project string) (string, error) {
	if site, ok := m.sites.Lookup(ctx, m.mainHost(ctx, project), "/"); ok {
		return site.App, nil
	}
	_, res, err := m.p.DB.Load(ctx, project)
	if err != nil {
		return "", err
	}
	for addr := range res {
		if change.Kind(addr) == change.KindApp {
			return change.Name(addr), nil
		}
	}
	return "", errors.New("the project has no app")
}

// ---- email ----

// mailBuyer thanks a buyer. Who has no account gets a link that opens the
// purchase on another device.
func (m *Module) mailBuyer(ctx context.Context, project string, s *manifest.Payments, o *Order) error {
	host := o.Host
	if host == "" {
		host = m.mainHost(ctx, project)
	}
	b := m.brand(ctx, project, s)
	lines := []string{"Thank you for your purchase! Here is what you bought:", o.Name + paidText(o)}
	if u := o.until(); u != nil && o.Subscription == "" {
		lines = append(lines, "It is open until "+u.Format("January 2, 2006")+".")
	}
	button, link := "Go to "+b.Name, "https://"+host+localPath(o.back)
	if o.For == "" {
		key := secret()
		if err := m.store.addLink(ctx, project, key, o.Email, m.now().Add(mailGood), m.now()); err != nil {
			return err
		}
		lines = append(lines, "It is already open in the browser you paid in. To open it on another device, use the button below there. The link works once, for 7 days.")
		button, link = "Open it on this device", "https://"+host+basePath+"/open?key="+key
	} else {
		lines = append(lines, "Sign in to your account to use it.")
	}
	foot := []string{}
	if o.For == "" {
		foot = append(foot, "Need another link later? Get one at https://"+host+basePath+"/restore")
	}
	if o.Subscription != "" {
		foot = append(foot, "Change your card, see invoices or cancel at https://"+host+basePath+"/manage")
	}
	return m.mail(ctx, project, message(o.Email, "Your purchase from "+b.Name, b, lines, button, link, foot))
}

func paidText(o *Order) string {
	if o.Total == 0 {
		return ""
	}
	t := ", " + money(o.Total, o.Currency)
	if o.Every != "" {
		t += " (renews every " + o.Every + ")"
	}
	return t
}

// money is an amount as people write it: $29, $19.50, 500 JPY.
func money(n int64, currency string) string {
	cur := strings.ToUpper(currency)
	num := strconv.FormatInt(n, 10)
	if !manifest.ZeroDecimal(currency) {
		num = strconv.FormatInt(n/100, 10)
		if n%100 != 0 {
			num += fmt.Sprintf(".%02d", n%100)
		}
	}
	if sign, ok := map[string]string{"USD": "$", "EUR": "€", "GBP": "£"}[cur]; ok {
		return sign + num
	}
	return num + " " + cur
}

// sendLink answers the restore page.
func (m *Module) sendLink(ctx context.Context, project string, s *manifest.Payments, host, to string) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	l, err := m.store.find(ctx, project, `o.status = 'paid' AND o.email = $2`, to)
	guest, account := false, false
	for _, o := range l {
		if o.open(m.now(), s.GraceOn()) {
			guest, account = guest || o.For == "", account || o.For != ""
		}
	}
	b := m.brand(ctx, project, s)
	switch {
	case err != nil:
	case guest:
		key := secret()
		if err = m.store.addLink(ctx, project, key, to, m.now().Add(restoreGood), m.now()); err == nil {
			err = m.mail(ctx, project, message(to, "Your link to "+b.Name, b, []string{"Here is the link you asked for. Use it on the device you want to open your purchase on. It works once, for 30 minutes."},
				"Open it on this device", "https://"+host+basePath+"/open?key="+key, []string{"Didn't ask for this? You can ignore this email."}))
		}
	case account:
		err = m.mail(ctx, project, message(to, "Your purchase from "+b.Name, b, []string{"You asked for a link to your purchase. It belongs to your account with us, so all you need to do is sign in."},
			"Go to "+b.Name, "https://"+host+"/", []string{"Didn't ask for this? You can ignore this email."}))
	}
	if err != nil {
		m.p.Log.Error("payments: send a link", "project", project, "err", err)
		m.failed(ctx, project, "notice-email", "A buyer's email could not be sent", err)
	}
}

func message(to, subject string, b brand, lines []string, button, link string, foot []string) email.Message {
	color, on := "#1a1a1a", "#ffffff"
	if b.Color != "" {
		if color = b.Color; light(color) {
			on = "#111111"
		}
	}
	esc := html.EscapeString
	var h strings.Builder
	h.WriteString(`<!doctype html><html><body style="margin:0;padding:24px;background:#f6f6f4;font:16px/1.55 -apple-system,Segoe UI,Arial,sans-serif;color:#1a1a1a"><div style="max-width:480px;margin:0 auto;background:#fff;border:1px solid #e4e4e0;border-radius:12px;padding:28px">`)
	h.WriteString(`<p style="margin:0 0 18px;color:#55554f;font-size:14px">` + esc(b.Name) + `</p>`)
	for _, l := range lines {
		h.WriteString(`<p style="margin:0 0 14px">` + esc(l) + `</p>`)
	}
	h.WriteString(`<p style="margin:20px 0"><a href="` + esc(link) + `" style="display:inline-block;padding:12px 20px;border-radius:8px;background:` + color + `;color:` + on + `;text-decoration:none;font-weight:600">` + esc(button) + `</a></p>`)
	for _, l := range foot {
		h.WriteString(`<p style="margin:0 0 8px;color:#55554f;font-size:14px">` + esc(l) + `</p>`)
	}
	h.WriteString(`</div></body></html>`)
	text := strings.Join(lines, "\n\n") + "\n\n" + button + ":\n" + link + "\n"
	if len(foot) > 0 {
		text += "\n" + strings.Join(foot, "\n") + "\n"
	}
	return email.Message{To: []string{to}, Subject: subject, Text: text, HTML: h.String()}
}
