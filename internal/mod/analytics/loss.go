package analytics

import (
	"context"
	"encoding/json"
	"time"

	"github.com/shiptiffin/tiffin/internal/change"
	"github.com/shiptiffin/tiffin/internal/platform"
)

// EstimateLoss says how many events go when analytics' retention is
// shortened: those older than the new limit.
func (m *Module) EstimateLoss(ctx context.Context, _ *platform.Platform, project string, op change.Op) (*change.Loss, error) {
	if op.Address != change.KindService+"/analytics" || m.wait(ctx) != nil {
		return nil, nil
	}
	if op.Action != change.Update {
		return nil, nil
	}
	var sp serviceSpec
	if err := json.Unmarshal(op.After, &sp); err != nil || sp.RetentionDays <= 0 {
		return nil, err
	}
	before := time.Now().AddDate(0, 0, -sp.RetentionDays)
	n, b, err := m.store.Footprint(ctx, project, before)
	if err != nil {
		return nil, err
	}
	return &change.Loss{Bytes: b, Counts: []change.LossCount{{N: n, Unit: "event"}}}, nil
}
