package email

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"
	"time"

	"github.com/emersion/go-message/mail"
	"github.com/shiptiffin/tiffin/internal/letter"
	"github.com/shiptiffin/tiffin/internal/mod/observe/edgelog"
	"github.com/shiptiffin/tiffin/internal/mod/sitepage"
	"github.com/shiptiffin/tiffin/internal/platform"
)

// SourceMailroom marks mail a person can say no to. It is taken once per id,
// asked about again right before it leaves, never tried twice when it may
// have arrived, and waits behind everything else.
const SourceMailroom = "mailroom"

// Mailroom is what the mailroom module answers about its own mail.
type Mailroom interface {
	// MayLeave is asked before every attempt. why says what is against it
	// now, "" nothing; an error holds the message back.
	MayLeave(ctx context.Context, project, id string) (why string, err error)
	// Heard passes on that a person complained about a message or used
	// their mail service's unsubscribe.
	Heard(ctx context.Context, project, id, address, event string) error
}

// SetMailroom makes m answer for SourceMailroom messages.
func SetMailroom(m Mailroom) {
	mod.mu.Lock()
	mod.letters = m
	mod.mu.Unlock()
}

func (m *Module) mailroom() Mailroom {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.letters
}

// SendOnce sends the mailroom's message id. Sending the same id again sends
// nothing and answers how the first one stands.
func SendOnce(ctx context.Context, p *platform.Platform, project, id string, msg Message) (*Result, error) {
	return mod.sendOnce(ctx, p, project, id, msg)
}

func (m *Module) sendOnce(ctx context.Context, p *platform.Platform, project, id string, msg Message) (*Result, error) {
	if err := ensureSchema(ctx, p.DB.SQL()); err != nil {
		return nil, err
	}
	switch r, err := getRecord(ctx, p.DB.SQL(), project, id); {
	case err == nil:
		return &Result{ID: id, Delivery: r.Delivery, Status: r.Status, Reason: r.Reason, Recipients: r.Rcpt, Suppressed: r.Summary.Suppressed}, nil
	case !errors.Is(err, errNotFound):
		return nil, err
	}
	r, err := getRelay(ctx, p)
	if err != nil {
		return nil, err
	}
	h := map[string]string{}
	if r != nil {
		h = asWritten(r.provider())
	}
	maps.Copy(h, msg.Headers)
	msg.Headers = h
	return m.sendAs(ctx, p, project, SourceMailroom, id, msg)
}

// Standing is how far a message got, and what was in its way. "": it is not
// kept any more.
func Standing(ctx context.Context, p *platform.Platform, project, id string) (status, why string) {
	r, err := getRecord(ctx, p.DB.SQL(), project, id)
	if errors.Is(err, errNotFound) {
		return "", ""
	}
	if err != nil {
		return StatusQueued, "" // not known right now
	}
	if why = r.Reason; r.Status == StatusBounced || r.Status == StatusFailed && r.LastError != "" {
		why = r.LastError
	}
	return r.Status, why
}

// RatePerHour is how many messages a project may send an hour; 0: any number.
func RatePerHour(ctx context.Context, p *platform.Platform, project string) (int, error) {
	return ratePerHour(ctx, p, project)
}

// asWritten are the headers that keep a mail service from rewriting links,
// adding an open pixel or an unsubscribe line of its own.
func asWritten(provider string) map[string]string {
	switch provider {
	case ProviderSendGrid:
		return map[string]string{"X-SMTPAPI": `{"filters":{"clicktrack":{"settings":{"enable":0}},"opentrack":{"settings":{"enable":0}},` +
			`"ganalytics":{"settings":{"enable":0}},"subscriptiontrack":{"settings":{"enable":0}}}}`}
	case ProviderPostmark:
		return map[string]string{"X-PM-TrackOpens": "false", "X-PM-TrackLinks": "None"}
	case ProviderMailgun:
		return map[string]string{"X-Mailgun-Track": "no"}
	}
	return map[string]string{}
}

// trying marks a mailroom message that is being handed over. One that still
// has it later was cut short, and nobody knows how far it got.
const trying = "being handed over"

func markTrying(ctx context.Context, db *sql.DB, id string) error {
	_, err := db.ExecContext(ctx, `UPDATE email_messages SET last_error = ? WHERE id = ?`, trying, id)
	return err
}

// gate asks whether a mailroom message may still leave. on false: not now,
// or not any more.
func (m *Module) gate(ctx context.Context, p *platform.Platform, rec *record) (next time.Time, on bool, err error) {
	db := p.DB.SQL()
	end := func(status, reason string) (time.Time, bool, error) {
		_, err := db.ExecContext(ctx, `UPDATE email_messages SET status = ?, reason = ?, last_error = '', next_at = '' WHERE id = ? AND status = ?`, status, reason, rec.ID, StatusQueued)
		if s, ok := m.summary(ctx, p, rec.Project, rec.ID); ok {
			_, h := m.state()
			h.publish(rec.Project, s)
		}
		return time.Time{}, false, err
	}
	if rec.LastError == trying {
		return end(StatusFailed, "the server stopped while it was being handed over, so it may have arrived; it is not sent twice")
	}
	why, room := "", m.mailroom()
	if room == nil {
		err = errors.New("the mailroom is not running")
	} else {
		why, err = room.MayLeave(ctx, rec.Project, rec.ID)
	}
	if err != nil {
		next = time.Now().Add(time.Minute)
		_, _ = db.ExecContext(ctx, `UPDATE email_messages SET next_at = ? WHERE id = ?`, ts(next), rec.ID)
		return next, false, fmt.Errorf("held back: %w", err)
	}
	if why != "" {
		return end(StatusSuppressed, why)
	}
	return time.Time{}, true, nil
}

// wordsHeader marks mail from an app whose text is words to lay out, with the
// values that fill them in as base64 of JSON (send({ words, values }) of the
// SDK).
const wordsHeader = "X-Tiffin-Words"

// dress lays out such a message and puts the result where its text was.
func (m *Module) dress(ctx context.Context, p *platform.Platform, project string, raw []byte) ([]byte, error) {
	r, err := mail.CreateReader(bytes.NewReader(raw))
	if r == nil {
		return nil, invalid("message could not be parsed: %v", err)
	}
	defer r.Close()
	v := strings.Join(strings.Fields(r.Header.Get(wordsHeader)), "")
	if v == "" {
		return raw, nil
	}
	msg := Message{}
	b, err := base64.StdEncoding.DecodeString(v)
	if err == nil {
		err = json.Unmarshal(b, &msg.Values)
	}
	if err != nil {
		return nil, invalid("%s: %v", wordsHeader, err)
	}
	if msg.Subject, err = r.Header.Subject(); err != nil {
		return nil, invalid("subject: %v", err)
	}
	type file struct {
		h    mail.AttachmentHeader
		body []byte
	}
	var files []file
	for {
		part, err := r.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, invalid("message could not be parsed: %v", err)
		}
		body, err := io.ReadAll(part.Body)
		if err != nil {
			return nil, invalid("message could not be parsed: %v", err)
		}
		switch h := part.Header.(type) {
		case *mail.AttachmentHeader:
			files = append(files, file{*h, body})
		case *mail.InlineHeader:
			msg.Words += strings.ReplaceAll(string(body), "\r\n", "\n")
		}
	}
	if err := m.layOut(ctx, p, project, &msg); err != nil {
		return nil, err
	}
	h := r.Header
	for _, k := range []string{wordsHeader, "Content-Type", "Content-Transfer-Encoding", "Mime-Version"} {
		h.Del(k)
	}
	h.SetSubject(msg.Subject)
	var out bytes.Buffer
	bodies := func(w *mail.InlineWriter) error { return writeBodies(w, msg.Text, msg.HTML) }
	if len(files) == 0 {
		w, err := mail.CreateInlineWriter(&out, h)
		if err == nil {
			err = bodies(w)
		}
		return out.Bytes(), err
	}
	w, err := mail.CreateWriter(&out, h)
	if err != nil {
		return nil, err
	}
	in, err := w.CreateInline()
	if err == nil {
		err = bodies(in)
	}
	for _, f := range files {
		if err != nil {
			return nil, err
		}
		var a io.WriteCloser
		if a, err = w.CreateAttachment(f.h); err == nil {
			_, _ = a.Write(f.body)
			err = a.Close()
		}
	}
	if err == nil {
		err = w.Close()
	}
	return out.Bytes(), err
}

// layOut makes the text and HTML of a message given in words.
func (m *Module) layOut(ctx context.Context, p *platform.Platform, project string, msg *Message) error {
	l := msg.Letter
	if l == nil && msg.Words == "" {
		if len(msg.Values) > 0 {
			return invalid("values: they fill in words, and there are none")
		}
		return nil
	}
	if msg.Text != "" || msg.HTML != "" {
		return invalid("send words, or text and html, not both")
	}
	if l == nil {
		m.mu.Lock()
		if m.sites == nil || m.sites.DB != p.DB {
			m.sites = &edgelog.Sites{DB: p.DB, Domain: p.AppsDomain()}
		}
		sites := m.sites
		m.mu.Unlock()
		l = &letter.Letter{Brand: sitepage.BrandOf(ctx, p, sites, project).Letter(), Words: msg.Words, Values: msg.Values}
		var err error
		if msg.Subject, err = letter.Fill(msg.Subject, msg.Values); err != nil {
			return invalid("subject: %v", err)
		}
	}
	var err error
	if msg.HTML, msg.Text, err = l.Render(); err != nil {
		return invalid("words: %v", err)
	}
	return nil
}
