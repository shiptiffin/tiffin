package email

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"strings"

	"github.com/shiptiffin/tiffin/internal/change"
	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/platform"
)

// Mail that does not go out is reported as a problem of the project
// (platform.Report), so it shows up next to its errors: a sign-in email
// nobody gets otherwise looks like a customer who changed their mind.

// senderProblem groups everything about a sender the project may not use,
// so verifying its domain resolves it.
const senderProblem = "sender"

var reAddress = regexp.MustCompile(`[^\s<>@"',;:()]+(@[^\s<>"',;:()]+)`)

// hideAddresses keeps only the domains of the addresses in s: issues are
// read by more people than a project's mail is.
func hideAddresses(s string) string { return reAddress.ReplaceAllString(s, "…$1") }

// reportRefused reports a message the box would not take from an app.
func (m *Module) reportRefused(ctx context.Context, p *platform.Platform, project string, cause error) {
	if project == boxProject {
		return
	}
	pr := platform.Problem{Project: project, Source: "email", Where: "sending email", Title: "The box refused an email: " + hideAddresses(cause.Error())}
	var ve *ValidationError
	var rl *RateLimitError
	switch {
	case errors.As(cause, &ve) && ve.sender:
		pr.Title, pr.Group = "No email goes out: "+ve.Error(), senderProblem
	case errors.As(cause, &rl):
		pr.Title, pr.Group = "Emails were refused: the project sent more than its limit an hour", "rate"
	}
	p.Report(ctx, pr)
}

// reportFailed reports a message the relay did not deliver. A mailbox that
// does not exist is the recipient's typo more often than a fault: a warning.
func (m *Module) reportFailed(ctx context.Context, p *platform.Platform, project, why string, recipient bool) {
	if project == boxProject {
		return
	}
	pr := platform.Problem{Project: project, Source: "email", Where: "delivering email", Title: "An email could not be delivered", Group: "failed", Detail: hideAddresses(why)}
	if recipient {
		pr.Title, pr.Group, pr.Level = "The recipient's mail server refused an email", "bounced", "warning"
	}
	p.Report(ctx, pr)
}

// senderFault says why a project's configured sender can't be used, or "".
func (m *Module) senderFault(ctx context.Context, p *platform.Platform, project, from string) string {
	a, err := mail.ParseAddress(from)
	if err != nil {
		return ""
	}
	if sends, err := m.willSend(ctx, p, project); err != nil || !sends {
		return "" // the dev inbox takes any sender
	}
	ok, err := m.senderRule(ctx, p, project)
	if err != nil || ok(a.Address) {
		return ""
	}
	_, domain, _ := strings.Cut(a.Address, "@")
	if strings.EqualFold(domain, p.Domain) {
		return fmt.Sprintf("services.email.from is %s, which is kept for the box's own mail, so every email it sends is refused, sign-in links included. "+
			"Set it to %s, or leave it out", a.Address, defaultFrom(p, project))
	}
	return fmt.Sprintf("services.email.from is %s, but %s is not verified for this project, so every email it sends is refused, sign-in links included. "+
		"Run `tiffin email sending-domain set %s --domain %s` and add the records it lists", a.Address, domain, project, domain)
}

// checkSenders reports every project whose configured sender would be
// refused, before a customer finds out.
func (m *Module) checkSenders(ctx context.Context, p *platform.Platform) {
	projects, err := p.DB.ListProjects(ctx)
	if err != nil {
		return
	}
	for _, name := range projects {
		s, err := m.settings(ctx, p, name)
		if err != nil || s == nil {
			continue
		}
		problem := platform.Problem{Project: name, Source: "email", Group: senderProblem, Where: "sending email"}
		if why := m.senderFault(ctx, p, name, s.From); why != "" {
			problem.Title = "No email goes out: " + why
			p.Report(ctx, problem)
		} else {
			p.Solved(ctx, problem)
		}
	}
}

// PlanWarnings implements platform.PlanWarner: a sender the box will refuse.
func (m *Module) PlanWarnings(ctx context.Context, p *platform.Platform, project string, _ *change.Plan, desired map[string]change.Resource) []string {
	r, ok := desired[change.KindService+"/email"]
	if !ok || p.DB == nil {
		return nil
	}
	from := emailFrom(r)
	if from == "" {
		return nil
	}
	if why := m.senderFault(ctx, p, project, from); why != "" {
		return []string{why}
	}
	return nil
}

func emailFrom(r change.Resource) string {
	var e manifest.Email
	if err := json.Unmarshal(r.Spec, &e); err != nil {
		return ""
	}
	return e.From
}
