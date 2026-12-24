package api

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/shiptiffin/tiffin/internal/change"
	"github.com/shiptiffin/tiffin/internal/dnskit"
	"github.com/shiptiffin/tiffin/internal/manifest"
	"github.com/shiptiffin/tiffin/internal/page"
	"github.com/shiptiffin/tiffin/internal/platform"
	"github.com/shiptiffin/tiffin/internal/tokens"
)

// Problem is every error the API returns (RFC 9457 problem+json), with
// fields agents can act on: a stable code, field errors, the plan that needs
// confirming and a one-line hint for what to do next.
type Problem struct {
	Type   string       `json:"type,omitempty" doc:"URI identifying the problem type"`
	Title  string       `json:"title" doc:"Short summary"`
	Status int          `json:"status" doc:"HTTP status code"`
	Code   string       `json:"code" doc:"Stable machine-readable code" enum:"bad_request,validation,unauthenticated,forbidden,rate_limited,not_found,conflict,precondition,confirm_required,drift,reauth_required,plan_mismatch,internal"`
	Detail string       `json:"detail,omitempty" doc:"What went wrong"`
	Hint   string       `json:"hint,omitempty" doc:"What to do next"`
	Errors []FieldError `json:"errors,omitempty" doc:"Per-field problems"`
	Plan   *change.Plan `json:"plan,omitempty" doc:"The plan to review and confirm (confirm_required, plan_mismatch, drift), or the plan the key may not apply (forbidden)"`
	// Records: DNS records the planned change needs (domains add).
	Records []dnskit.Record `json:"records,omitempty" doc:"DNS records to add at your DNS host once the change is applied (domains add: the domain's, and www's with www)"`
	// DNS: what the planned change does to DNS records (domains remove,
	// projects destroy).
	DNS *platform.DNSCleanup `json:"dns,omitempty" doc:"What happens to the DNS records of the names the change stops serving (domains remove, projects destroy): records the box created that will be deleted, and ones to delete at your DNS host"`
	// Quote: what buying a domain costs now (domains buy without a matching price).
	Quote *dnskit.Quote `json:"quote,omitempty" doc:"The live price to confirm (domains buy, confirm_required): send its total back as price to buy"`
}

// FieldError points at one bad input field.
type FieldError struct {
	Path    string `json:"path" doc:"JSON pointer or parameter location"`
	Message string `json:"message"`
}

func (p *Problem) Error() string {
	if p.Detail != "" {
		return p.Detail
	}
	return p.Title
}

// GetStatus implements huma.StatusError.
func (p *Problem) GetStatus() int { return p.Status }

// ContentType implements huma.ContentTypeFilter.
func (p *Problem) ContentType(string) string { return "application/problem+json" }

func problem(status int, code, detail string) *Problem {
	return &Problem{Type: "https://shiptiffin.com/errors/" + code, Title: http.StatusText(status), Status: status, Code: code, Detail: detail}
}

func init() {
	// Route huma's own errors (bad params, body validation) through Problem
	// so every error has the same shape.
	huma.NewError = func(status int, msg string, errs ...error) huma.StatusError {
		code := "bad_request"
		switch status {
		case http.StatusUnprocessableEntity:
			code = "validation"
		case http.StatusUnauthorized:
			code = "unauthenticated"
		case http.StatusForbidden:
			code = "forbidden"
		case http.StatusNotFound:
			code = "not_found"
		case http.StatusTooManyRequests:
			code = "rate_limited"
		case http.StatusInternalServerError:
			code = "internal"
		}
		p := problem(status, code, msg)
		for i, e := range errs {
			if e == nil {
				continue
			}
			if len(p.Errors) == maxProblemErrors {
				p.Errors = append(p.Errors, FieldError{Message: fmt.Sprintf("and up to %d more", len(errs)-i)})
				break
			}
			var d *huma.ErrorDetail
			if errors.As(e, &d) {
				p.Errors = append(p.Errors, FieldError{Path: d.Location, Message: d.Message})
			} else {
				p.Errors = append(p.Errors, FieldError{Message: e.Error()})
			}
		}
		return p
	}
}

// authHint is what to do about a missing or unknown key: where keys come
// from, and how the CLI and MCP clients send one.
const authHint = "create a key in the dashboard (Settings › API keys) or with `tiffin tokens create`; the CLI reads it from TIFFIN_TOKEN, with TIFFIN_URL set to the box's dashboard address"

// keyHint is what to do about a key that cannot reach something.
const keyHint = "each API key reaches only its projects, at full or read access; ask the box owner to do it, or for a key that reaches it"

// AsProblem is the Problem the API answers for err (a handler that adds
// to it, such as the records a plan needs). Nil for a nil error; an error
// the API does not know becomes a 500.
func AsProblem(err error) *Problem {
	if err == nil {
		return nil
	}
	if p, ok := toProblem(err).(*Problem); ok {
		return p
	}
	return problem(500, "internal", "internal error")
}

// toProblem maps domain errors to API problems.
func toProblem(err error) error {
	if err == nil {
		return nil
	}
	var (
		p   *Problem
		ve  *manifest.ValidationError
		ee  *manifest.EvalError
		cr  *change.ConfirmRequiredError
		dr  *change.DriftError
		de  *change.DeniedError
		pe  *change.PreconditionError
		hse huma.StatusError
	)
	switch {
	case errors.As(err, &p):
		return p
	case errors.As(err, &ve):
		out := problem(422, "validation", "the manifest is invalid")
		for _, f := range ve.Errors {
			out.Errors = append(out.Errors, FieldError{Path: "/manifest" + f.Path, Message: f.Message})
		}
		out.Hint = "fix the listed fields; GET /v1/schema/manifest describes every field"
		return out
	case errors.As(err, &ee):
		return problem(422, "validation", ee.Message)
	case errors.As(err, &cr):
		code, hint := "confirm_required", fmt.Sprintf("review the plan, then repeat the call with confirm=%q", cr.Plan.Hash[:12])
		if cr.Mismatch {
			code, hint = "plan_mismatch", fmt.Sprintf("the plan changed since you reviewed it; review this plan and confirm %q", cr.Plan.Hash[:12])
		}
		out := problem(428, code, cr.Error())
		out.Plan, out.Hint = cr.Plan, hint
		return out
	case errors.As(err, &dr):
		out := problem(428, "drift", dr.Error())
		out.Plan = dr.Plan
		out.Hint = "run `tiffin pull` (GET /v1/projects/" + dr.Plan.Project + "/manifest) to keep those changes in your config, then plan again; " +
			"or repeat with discardDrift: true (tiffin apply --confirm " + dr.Plan.Hash[:12] + " --discard-drift) to remove them"
		return out
	case errors.As(err, &de):
		out := problem(403, "forbidden", de.Reason)
		out.Plan = de.Plan
		out.Hint = keyHint
		return out
	case errors.Is(err, platform.ErrDatabaseStarting):
		out := problem(503, "precondition", platform.ErrDatabaseStarting.Error())
		out.Hint = "right after an update it may still be moving data in: try again in a few minutes; tiffin doctor says whether Postgres is up"
		return out
	case errors.Is(err, change.ErrConflict):
		out := problem(409, "conflict", err.Error())
		out.Hint = "plan again and confirm the new hash"
		return out
	case errors.As(err, &pe):
		return problem(409, "precondition", pe.Error())
	case errors.Is(err, change.ErrNotFound), errors.Is(err, tokens.ErrNotFound):
		return problem(404, "not_found", err.Error())
	case errors.Is(err, tokens.ErrUnauthenticated):
		out := problem(401, "unauthenticated", err.Error())
		out.Hint = "send Authorization: Bearer <token> (TIFFIN_TOKEN for the CLI)"
		return out
	case errors.Is(err, tokens.ErrReauthPasskey), errors.Is(err, tokens.ErrReauthEmail), errors.Is(err, tokens.ErrReauthSSH):
		out := problem(403, "reauth_required", err.Error())
		out.Hint = "confirm with one of your passkeys (POST /v1/session/confirm), or sign in again with a passkey, Google, GitHub or an emailed link, then repeat the call"
		return out
	case errors.Is(err, tokens.ErrReauth):
		out := problem(403, "reauth_required", err.Error())
		out.Hint = "confirm with a passkey (POST /v1/session/confirm), or sign in again with a passkey, Google, GitHub or an emailed link, then repeat the call; or make a read-only key that lasts a day"
		return out
	case errors.Is(err, tokens.ErrAttributionByKey):
		out := problem(403, "forbidden", err.Error())
		out.Hint = "a person turns it on in the dashboard (the project's Settings, Tracking & privacy), or with the owner token; an API key can still plan it, and turn it off"
		return out
	case errors.Is(err, tokens.ErrEmailByKey):
		out := problem(403, "forbidden", err.Error())
		out.Hint = "change it in the dashboard (Settings › People), or with the owner token (tiffin people email)"
		return out
	case errors.Is(err, tokens.ErrOwnerEmail):
		out := problem(403, "forbidden", err.Error())
		out.Hint = "ask the owner to change it"
		return out
	case errors.Is(err, tokens.ErrForbidden):
		out := problem(403, "forbidden", err.Error())
		out.Hint = keyHint
		return out
	case errors.Is(err, tokens.ErrInvalid):
		return problem(422, "validation", err.Error())
	case errors.Is(err, page.ErrBadCursor):
		out := problem(422, "validation", err.Error())
		out.Errors = []FieldError{{Path: "query.cursor", Message: "not a cursor this list returned"}}
		return out
	case errors.As(err, &hse):
		return hse
	}
	slog.Error("internal error", "err", err)
	return problem(500, "internal", "internal error")
}
