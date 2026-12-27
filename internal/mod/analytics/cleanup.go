package analytics

import (
	"context"

	"github.com/shiptiffin/tiffin/internal/change"
	"github.com/shiptiffin/tiffin/internal/platform"
)

// Committed drops the host map once a change commits, so pageviews of an
// app's new routes count from the first request.
func (m *Module) Committed(context.Context, *platform.Platform, *change.Change) {
	if m.sites != nil {
		m.sites.Invalidate()
	}
	m.sweepSoon() // a project gone or with attribution off loses its Stripe connection
}

// ProjectDeleted forgets everything analytics keeps about a destroyed
// project: events, daily rollups, vitals and its apps' collector keys.
// Removing services.analytics does the same, but a key is made for any app
// that asks for its snippet, and a failed delete must not leave data
// behind once the project is gone.
func (m *Module) ProjectDeleted(ctx context.Context, _ *platform.Platform, project string) error {
	if m.p == nil && !m.started.Load() {
		return nil
	}
	if err := m.wait(ctx); err != nil {
		return err
	}
	if m.sites != nil {
		m.sites.Invalidate()
	}
	return m.deleteProject(ctx, project)
}
