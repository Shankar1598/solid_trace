package dispatcher

import (
	"context"
	"time"
)

func (d *Dispatcher) outcomeLoop(ctx context.Context) {
	for {
		now := d.now()
		if d.outcomesChecked != nil {
			d.outcomesChecked(now)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(d.closeEvery):
		}
	}
}
