package logtransform

import (
	"bytes"
	"container/list"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/solidtrace/event_store/ingest/normalise"
	"github.com/solidtrace/event_store/models"
	"github.com/solidtrace/event_store/storage"
)

const (
	arrivalsPerService = 100
	arrivalsBytes      = 4 << 20
)

type arrivals struct {
	mu       sync.Mutex
	projects map[uint32]*projectArrivals
}

type projectArrivals struct {
	order    *list.List
	services map[string][]*list.Element
	bytes    int
	last     uuid.UUID
}

type arrival struct {
	log        models.Log
	receivedAt time.Time
	bytes      int
}

func (a *arrivals) freshFrom(projectID uint32, batches []storage.LogBatch) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	p := a.projects[projectID]
	for i, batch := range batches {
		if p == nil || bytes.Compare(batch.ID[:], p.last[:]) > 0 {
			return i
		}
	}
	return len(batches)
}

func (a *arrivals) add(projectID uint32, batches []storage.LogBatch) {
	if len(batches) == 0 {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.projects == nil {
		a.projects = make(map[uint32]*projectArrivals)
	}
	p := a.projects[projectID]
	if p == nil {
		p = &projectArrivals{order: list.New(), services: make(map[string][]*list.Element)}
		a.projects[projectID] = p
	}
	for _, batch := range batches {
		at := receivedAt(batch.ID)
		for _, log := range batch.Logs {
			p.push(arrival{log: log, receivedAt: at, bytes: normalise.Size(log)})
		}
		p.last = batch.ID
	}
}

func (a *arrivals) newest(projectID uint32) []arrival {
	a.mu.Lock()
	defer a.mu.Unlock()
	p := a.projects[projectID]
	if p == nil {
		return nil
	}
	out := make([]arrival, 0, p.order.Len())
	for e := p.order.Back(); e != nil; e = e.Prev() {
		out = append(out, e.Value.(arrival))
	}
	return out
}

func (p *projectArrivals) push(a arrival) {
	service := a.log.Service
	p.services[service] = append(p.services[service], p.order.PushBack(a))
	p.bytes += a.bytes
	if len(p.services[service]) > arrivalsPerService {
		p.dropOldest(service)
	}
	for p.bytes > arrivalsBytes {
		p.dropOldest(p.order.Front().Value.(arrival).log.Service)
	}
}

func (p *projectArrivals) dropOldest(service string) {
	queue := p.services[service]
	p.bytes -= p.order.Remove(queue[0]).(arrival).bytes
	if len(queue) == 1 {
		delete(p.services, service)
	} else {
		p.services[service] = queue[1:]
	}
}
