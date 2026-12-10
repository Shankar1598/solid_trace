package faketracker

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/solidtrace/cli/dispatcherapi"
	"github.com/solidtrace/factory/dispatcher"
	"github.com/solidtrace/factory/internal/fakesource"
)

const Kind = "faketracker"

const (
	ReadyStatus  = "Ready for agent"
	RoutingField = "Project"
)

const Backstop = 5 * time.Minute

const URL = "https://tracker.example.com"

type Body struct {
	Ticket string `json:"ticket"`
}

type User struct {
	ID, Name string
	Bot      bool
}

type Ticket struct {
	ID, Title, Body, Status string
	Route                   string
}

type Comment struct{ Ticket, Body string }

type ticket struct {
	Ticket
	edit     int
	statusBy User
	said     []*said
}

type said struct {
	id, text string
	edits    int
	by       User
	at       time.Time
	own      bool
}

type Tracker struct {
	Now func() time.Time

	mu       sync.Mutex
	saids    int
	tickets  map[string]map[string]*ticket
	comments map[string][]Comment
	refused  map[string]bool
	statuses map[string][]string
	edits    int
}

func New() *Tracker {
	return &Tracker{tickets: map[string]map[string]*ticket{}, comments: map[string][]Comment{},
		refused: map[string]bool{}, statuses: map[string][]string{}}
}

func (t *Tracker) Put(connection string, tk Ticket, by User) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.tickets[connection] == nil {
		t.tickets[connection] = map[string]*ticket{}
	}
	t.edits++
	t.tickets[connection][tk.ID] = &ticket{Ticket: tk, edit: t.edits, statusBy: by}
}

func (t *Tracker) Delete(connection, id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.tickets[connection], id)
}

func (t *Tracker) SetStatus(connection, id, status string, by User) {
	t.change(connection, id, func(tk *ticket) { tk.Status, tk.statusBy = status, by })
}

func (t *Tracker) SetRoute(connection, id, value string) {
	t.change(connection, id, func(tk *ticket) { tk.Route = value })
}

func (t *Tracker) change(connection, id string, f func(*ticket)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	tk := t.tickets[connection][id]
	if tk == nil {
		panic("faketracker: no ticket " + id + " in " + connection)
	}
	f(tk)
	t.edits++
	tk.edit = t.edits
}

func (t *Tracker) Status(connection, id string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if tk := t.tickets[connection][id]; tk != nil {
		return tk.Status
	}
	return ""
}

func (t *Tracker) RefuseComments(connection, id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.refused[connection+"/"+id] = true
}

func (t *Tracker) AcceptComments(connection, id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.refused, connection+"/"+id)
}

func (t *Tracker) Statuses(connection, id string) []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.statuses[connection+"/"+id])
}

func (t *Tracker) Comments(connection string) []Comment {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Clone(t.comments[connection])
}

func (t *Tracker) now() time.Time {
	if t.Now != nil {
		return t.Now().UTC()
	}
	return time.Now().UTC()
}

func (t *Tracker) AddComment(connection, ticketID, text string, by User) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	tk := t.tickets[connection][ticketID]
	if tk == nil {
		panic("faketracker: no ticket " + ticketID + " in " + connection)
	}
	t.saids++
	c := &said{id: "c-" + strconv.Itoa(t.saids), text: text, by: by, at: t.now()}
	tk.said = append(tk.said, c)
	return c.id
}

func (t *Tracker) EditComment(connection, id, text string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, tk := range t.tickets[connection] {
		for _, c := range tk.said {
			if c.id == id {
				c.text = text
				c.edits++
				return
			}
		}
	}
	panic("faketracker: no comment " + id + " in " + connection)
}

func TicketURL(connection, id string) string { return URL + "/" + connection + "/" + id }

func Delivery(secret, delivery, ticketID string) (http.Header, []byte) {
	body, _ := json.Marshal(Body{Ticket: ticketID})
	h := http.Header{}
	h.Set(fakesource.SignatureHeader, fakesource.Sign(secret, body))
	h.Set(fakesource.DeliveryHeader, delivery)
	h.Set("Content-Type", "application/json")
	return h, body
}

func (t *Tracker) Tracker() dispatcher.Tracker { return kind{t} }

type kind struct{ t *Tracker }

func (kind) Kind() string { return Kind }

func (kind) Signature(header http.Header, body []byte) ([]byte, []byte, error) {
	return fakesource.New().WebhookKind().Signature(header, body)
}

func (kind) Delivery(header http.Header, body []byte, _ time.Time) (dispatcher.Delivery, error) {
	var b Body
	if err := json.Unmarshal(body, &b); err != nil {
		return dispatcher.Delivery{}, err
	}
	return dispatcher.Delivery{ID: header.Get(fakesource.DeliveryHeader), Entity: b.Ticket}, nil
}

func (kind) Backstop(dispatcher.WebhookSource) time.Duration { return Backstop }

func (kind) Defaults() dispatcherapi.TrackerSettings {
	return dispatcherapi.TrackerSettings{ReadyStatus: ReadyStatus, RoutingField: RoutingField}
}

func token(c dispatcher.TrackerConnection) error {
	if c.Token != "fake-token-"+c.Name {
		return errors.New("faketracker: the token of " + c.Name + " is " + strconv.Quote(c.Token))
	}
	return nil
}

func (k kind) Ticket(_ context.Context, c dispatcher.TrackerConnection, id string) (dispatcher.Ticket, error) {
	if err := token(c); err != nil {
		return dispatcher.Ticket{}, err
	}
	k.t.mu.Lock()
	defer k.t.mu.Unlock()
	tk := k.t.tickets[c.Name][id]
	if tk == nil {
		return dispatcher.Ticket{}, dispatcher.ErrNoTicket
	}
	return tk.public(c.Name), nil
}

func (k kind) ReadyTickets(_ context.Context, c dispatcher.TrackerConnection) ([]dispatcher.Ticket, error) {
	if err := token(c); err != nil {
		return nil, err
	}
	k.t.mu.Lock()
	defer k.t.mu.Unlock()
	var ready []dispatcher.Ticket
	for _, tk := range k.t.tickets[c.Name] {
		if tk.Status == c.Settings.ReadyStatus {
			ready = append(ready, tk.public(c.Name))
		}
	}
	slices.SortFunc(ready, func(a, b dispatcher.Ticket) int { return strings.Compare(a.ID, b.ID) })
	return ready, nil
}

func (k kind) SetStatus(_ context.Context, c dispatcher.TrackerConnection, id, status string) error {
	if err := token(c); err != nil {
		return err
	}
	k.t.mu.Lock()
	defer k.t.mu.Unlock()
	tk := k.t.tickets[c.Name][id]
	if tk == nil {
		return dispatcher.ErrNoTicket
	}
	tk.Status = status
	k.t.edits++
	tk.edit = k.t.edits
	k.t.statuses[c.Name+"/"+id] = append(k.t.statuses[c.Name+"/"+id], status)
	return nil
}

func (k kind) Comment(_ context.Context, c dispatcher.TrackerConnection, id, body string) error {
	if err := token(c); err != nil {
		return err
	}
	k.t.mu.Lock()
	defer k.t.mu.Unlock()
	if k.t.tickets[c.Name][id] == nil {
		return dispatcher.ErrNoTicket
	}
	if k.t.refused[c.Name+"/"+id] {
		return errors.New("faketracker: the token of " + c.Name + " cannot comment")
	}
	k.t.comments[c.Name] = append(k.t.comments[c.Name], Comment{Ticket: id, Body: body})
	k.t.saids++
	tk := k.t.tickets[c.Name][id]
	tk.said = append(tk.said, &said{id: "c-" + strconv.Itoa(k.t.saids), text: body, at: k.t.now(), own: true})
	return nil
}

func (k kind) Comments(_ context.Context, c dispatcher.TrackerConnection, id string) ([]dispatcher.TicketComment, error) {
	if err := token(c); err != nil {
		return nil, err
	}
	k.t.mu.Lock()
	defer k.t.mu.Unlock()
	tk := k.t.tickets[c.Name][id]
	if tk == nil {
		return nil, dispatcher.ErrNoTicket
	}
	list := make([]dispatcher.TicketComment, 0, len(tk.said))
	for _, s := range tk.said {
		comment := dispatcher.TicketComment{ID: s.id, Edit: strconv.Itoa(s.edits), Text: s.text, CreatedAt: s.at,
			By: dispatcher.TrackerUser{ID: s.by.ID, Name: s.by.Name}, Insider: !s.own && !s.by.Bot}
		switch {
		case s.own:
			comment.Refusal = "the connection's own identity wrote it"
		case s.by.Bot:
			comment.Refusal = "a bot wrote it"
		}
		list = append(list, comment)
	}
	return list, nil
}

func (tk *ticket) public(connection string) dispatcher.Ticket {
	return dispatcher.Ticket{ID: tk.ID, URL: TicketURL(connection, tk.ID), Title: tk.Title, Body: tk.Body,
		Status: tk.Status, Route: tk.Route, Edit: strconv.Itoa(tk.edit),
		StatusBy: dispatcher.TrackerUser{ID: tk.statusBy.ID, Name: tk.statusBy.Name}}
}
