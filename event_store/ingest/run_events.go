package ingest

import (
	"encoding/json"
	"regexp"

	"github.com/solidtrace/event_store/ingest/normalise"
	"github.com/solidtrace/event_store/models"
)

const RunEventsFile = "runs/"

const DispatcherFile = "dispatcher"

var runIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func (s *Service) IngestRunEvents(projectID uint32, body Body) (LogCounts, error) {
	if !s.enterGate() {
		s.counts.count(projectID, s.clock.Now(), models.IngestCount{RequestsOverloaded: 1})
		return LogCounts{}, ErrOverloaded
	}
	defer s.leaveGate()

	raw, err := body.Read()
	if err != nil {
		return LogCounts{}, err
	}
	objects, dropped := logObjects(raw, false)
	request := models.IngestCount{BytesReceived: int64(len(raw)), BytesOnWire: int64(body.Wire)}
	return s.storeLogs(projectID, objects, dropped, request, normaliseRunEvent)
}

func normaliseRunEvent(object map[string]json.RawMessage, r normalise.Receipt) (models.Log, normalise.Outcome) {
	log, outcome := normalise.JSON(object, r)
	if outcome == normalise.Dropped {
		return log, outcome
	}
	if log.Attributes.String == nil {
		log.Attributes.String = map[string]string{}
	}
	delete(log.Attributes.Number, "file")
	delete(log.Attributes.Bool, "file")
	delete(log.Attributes.JSON, "file")
	runID, isRun := log.Attributes.String["run.id"]
	if !isRun && !hasAttribute(log.Attributes, "run.id") {
		log.Attributes.String["file"] = DispatcherFile
		return log, outcome
	}
	if _, ok := log.Attributes.Number["run.seq"]; !ok || !runIDPattern.MatchString(runID) {
		return log, normalise.Dropped
	}
	log.Service = log.Attributes.String["repository"]
	log.Attributes.String["file"] = RunEventsFile + runID
	return log, outcome
}

func hasAttribute(a models.Attributes, name string) bool {
	_, number := a.Number[name]
	_, boolean := a.Bool[name]
	_, object := a.JSON[name]
	return number || boolean || object
}
