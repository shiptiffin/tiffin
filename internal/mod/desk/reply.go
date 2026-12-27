package desk

import (
	"context"
	"errors"
	"net/mail"
	"strings"
	"time"

	"github.com/shiptiffin/tiffin/internal/api"
	"github.com/shiptiffin/tiffin/internal/mod/email"
)

// mailSide adds what replying needs to know: which address a reply comes
// from, where the visitor's answer arrives, and how far earlier ones got.
func (m *Module) mailSide(ctx context.Context, c *Chat) error {
	s, err := m.settings(ctx, c.Project)
	if err != nil {
		return err
	}
	from, err := email.Sender(ctx, m.p, c.Project)
	if err != nil {
		return err
	}
	c.From, c.AnswersTo = from, s.ReplyTo
	if a, err := mail.ParseAddress(from); err == nil {
		c.From = a.Address
		// Nobody reads mail sent to the box's own domain.
		if _, domain, _ := strings.Cut(a.Address, "@"); c.AnswersTo == "" && !strings.EqualFold(domain, m.p.Domain) {
			c.AnswersTo = a.Address
		}
	}
	for i, r := range c.Replies {
		c.Replies[i].Status = email.StatusOf(ctx, m.p, c.Project, r.Message)
	}
	return nil
}

// write emails a visitor and keeps the email with the conversation.
func (m *Module) write(ctx context.Context, c *Chat, subject, text string) error {
	if err := m.mailSide(ctx, c); err != nil {
		return err
	}
	text = strings.TrimSpace(text)
	refuse := func(why, hint string) error {
		pb := api.NewProblem(409, "precondition", why)
		pb.Hint = hint
		return pb
	}
	switch {
	case text == "":
		return api.NewProblem(422, "validation", "write something first")
	case c.Email == "":
		return refuse("this visitor left no address to reply to", "")
	case c.From == "":
		return refuse(c.Project+" has no email set up", "it is with the project's next deploy or apply")
	case c.AnswersTo == "":
		return refuse("say which mailbox the visitor's answer goes to first", "tiffin desk set "+c.Project+" --reply-to hello@your-domain")
	}
	s, err := m.settings(ctx, c.Project)
	if err != nil {
		return err
	}
	s = m.filled(ctx, c.Project, s)
	if subject = strings.TrimSpace(subject); subject == "" {
		subject = "Re: your question to " + s.Site
	}
	msg := email.Message{From: (&mail.Address{Name: s.Site, Address: c.From}).String(), To: []string{c.Email}, ReplyTo: c.AnswersTo, Subject: subject, Text: text + quoted(c)}
	if n := len(c.Replies); n > 0 {
		// Mail programs show it below the one before.
		id := "<" + c.Replies[n-1].Message + "@" + m.p.Domain + ">"
		msg.Headers = map[string]string{"In-Reply-To": id, "References": id}
	}
	// Sent and kept even when the browser is closed meanwhile.
	ctx = context.WithoutCancel(ctx)
	res, err := email.Send(ctx, m.p, c.Project, msg)
	if err != nil {
		var ve *email.ValidationError
		if errors.As(err, &ve) {
			return api.NewProblem(422, "validation", ve.Error())
		}
		return refuse("the email could not be sent: "+err.Error(), "")
	}
	if res.Delivery == "suppressed" {
		return refuse(c.Email+" is on the list of addresses not to write to, after a bounce or a complaint. Nothing was sent.", "tiffin email suppressions list "+c.Project)
	}
	by := "The team"
	if p := api.PrincipalFrom(ctx); p != nil && p.PersonName != "" {
		by = p.PersonName
	}
	if err := m.store.addReply(ctx, c, Reply{At: time.Now().UTC(), By: by, To: c.Email, Subject: subject, Text: text, Message: res.ID}); err != nil {
		m.p.Log.Error("front desk: keep a reply", "project", c.Project, "chat", c.ID, "err", err)
		return api.NewProblem(500, "internal", "The email was sent, but it could not be kept with the conversation. Don't send it again.")
	}
	return nil
}

// quoted is the visitor's last message, the way mail programs quote.
func quoted(c *Chat) string {
	for i := len(c.Messages) - 1; i >= 0; i-- {
		if q := strings.TrimSpace(c.Messages[i].Question); q != "" {
			return "\n\nYou wrote on " + c.Host + " on " + c.Messages[i].At.Format("2 January 2006") + ":\n> " + strings.ReplaceAll(q, "\n", "\n> ") + "\n"
		}
	}
	return ""
}
