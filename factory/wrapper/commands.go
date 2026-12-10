package wrapper

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
)

const pollRetry = time.Second

func (e *execution) pollCommands(ctx context.Context) {
	var after int64
	failing := false
	for ctx.Err() == nil {
		a, err := e.client.call(ctx, "commands", dispatcherapi.CommandsRequest{After: after})
		if ctx.Err() != nil {
			return
		}
		if err == nil && a.status == http.StatusConflict {
			return
		}
		var commands dispatcherapi.Commands
		if err == nil {
			err = a.err("commands")
		}
		if err == nil {
			err = json.Unmarshal(a.body, &commands)
		}
		if err != nil {
			if !failing {
				fmt.Fprintln(e.log, "wrapper: the commands call failed; the wrapper tries again:", err)
			}
			failing = true
			select {
			case <-ctx.Done():
				return
			case <-time.After(pollRetry):
			}
			continue
		}
		if failing {
			fmt.Fprintln(e.log, "wrapper: the commands call works again")
			failing = false
		}
		for _, c := range commands.Commands {
			after = max(after, c.Seq)
			switch c.Kind {
			case dispatcherapi.CommandStop:
				e.stopping.Store(true)
				e.beginEnd(dispatcherapi.EndStopped, "", true)
			case dispatcherapi.CommandTakeOver:
				e.beginEnd(dispatcherapi.EndTakenOver, "", true)
			case dispatcherapi.CommandHandBack:
				why := ""
				if c.IdleLimit {
					why = idleWhy(e.task.Limits.Idle())
				}
				e.handBack(why)
			case dispatcherapi.CommandMessage:
				if c.Message != nil {
					e.takeMessage(*c.Message, c.Seq)
				}
			case dispatcherapi.CommandInterrupt:
				e.takeInterrupt(c)
			default:
				fmt.Fprintf(e.log, "wrapper: the Dispatcher sent the command %q, which this wrapper does not know\n", c.Kind)
			}
		}
	}
}

func (e *execution) watchLimits(ctx context.Context, start time.Time) {
	idle, total := e.task.Limits.Idle(), e.task.Limits.Total()
	tick := time.NewTicker(e.cfg.limitEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		now := e.cfg.clock()
		if now.Sub(start) >= total {
			e.beginEnd(dispatcherapi.EndTimeout, fmt.Sprintf("the total limit of %s passed", total), true)
			return
		}
		if last := e.lastOutput.Load(); last != 0 && now.Sub(time.Unix(0, last)) >= idle {
			e.beginEnd(dispatcherapi.EndTimeout, fmt.Sprintf("no output event for %s (the idle limit)", idle), true)
			return
		}
	}
}
