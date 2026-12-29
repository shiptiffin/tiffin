package platform

import "context"

// VisitNote is something a visitor of a project's site did that the box
// itself saw, not their browser: a question to the front desk, a checkout.
// An Event that begins with $ is the box's own; others count like the site's.
type VisitNote struct {
	Project, App string
	URL          string // the page they were on
	IP, UA       string // who; dropped once the visit is found
	Event        string
	Props        map[string]any
}

// VisitRecorder keeps what visits do (the analytics module).
type VisitRecorder interface {
	// CurrentVisit is the id of the visit going on now, or "" when there is
	// none or the visitor asked not to be tracked.
	CurrentVisit(ctx context.Context, project, ip, ua string) string
	NoteVisit(ctx context.Context, n VisitNote)
}

// Visits is the module that keeps visits, or nil on a box without one.
func (p *Platform) Visits() VisitRecorder {
	for _, m := range Modules() {
		if r, ok := m.(VisitRecorder); ok {
			return r
		}
	}
	return nil
}
