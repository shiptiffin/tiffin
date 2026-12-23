package observe

import "context"

// Notify implements platform.Notifier: a one-off notice from another
// module (a failed Postgres update) goes through the alert channels and
// into the alert history, under subject as the rule name.
func (m *Module) Notify(ctx context.Context, subject, summary string) {
	m.notice(ctx, "notice", subject, summary)
}

func (m *Module) notice(ctx context.Context, kind, subject, summary string) {
	if !m.started.Load() || m.alerter == nil {
		return
	}
	m.alerter.notify(ctx, Rule{Name: subject, Kind: kind, Enabled: true}, finding{Subject: subject, Summary: summary, Bad: true}, "firing")
}
