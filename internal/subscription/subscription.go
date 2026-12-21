// Package subscription owns what the node's clients are showing: each session's
// view (SetView), counted while that session's event stream is open and
// listed away for AwayFor after its last stream closes, and the union of every
// counted view's shown grids and link targets, which is what the node's
// sources are asked to watch, and which live tiles another screen needs the
// preview of (needOf). It lives in memory only; nothing here is a node fact.
package subscription

import (
	"slices"
	"sort"
	"strconv"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/internal/trace"
)

// maxIdle bounds the sessions kept with no stream open. A view is sent and a
// stream opened as two calls, and the node sees them in either order, so a
// view whose stream is not open is kept uncounted rather than dropped. A
// client that went away never comes back for its view, so only the newest few
// are kept.
const maxIdle = 16

// Book is the node's one record of what its clients show.
type Book struct {
	mu       sync.Mutex
	sessions map[string]*session
	idle     []string // sessions with no stream open, oldest first
	union    *pb.SetViewRequest
	spread   func(union *pb.SetViewRequest)
	now      func() time.Time
	seq      uint64             // the last command id minted
	pending  map[string]pending // commands waiting on an answer, by id
}

type session struct {
	streams int
	view    *pb.SetViewRequest
	changed time.Time
	away    time.Time // when its last stream closed; zero while one is open or before any
	expired bool      // its expiry is recorded
	open    []*stream // its streams that take commands, oldest first
	ctl     *control  // an agent's ask or take of its screen; nil is free
	needed  []string  // its live tiles another screen shows, as last derived (needOf)
	toldOn  *stream   // the stream last told needed; nil when none was
}

// Session is one session's view as the node holds it: read-only, and its
// label is View.Label.
type Session struct {
	ID      string
	View    *pb.SetViewRequest
	Changed time.Time // when the view last differed from the one before
	Open    bool      // a stream carrying the session is open
	Away    time.Time // when its last stream closed; zero while Open
}

// AwayFor is how long a session whose last stream closed is still listed, as
// a phone's browser closes its stream whenever it goes to the background.
// Away, it watches nothing: only an open stream counts toward the union.
const AwayFor = 10 * time.Minute

// New builds an empty book. spread hears each new union, its shown grids and
// link targets each sorted and each once, in order, under the book's lock, so
// it must not block.
func New(spread func(union *pb.SetViewRequest)) *Book {
	return &Book{sessions: map[string]*session{}, union: &pb.SetViewRequest{}, spread: spread, now: time.Now}
}

// Open counts one event stream under id until close. A session counts only
// while one of its streams is open, so a client that went away cannot keep a
// source watched.
func (b *Book) Open(id string) (close func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.at(id)
	s.streams++
	s.away, s.expired = time.Time{}, false
	b.idle = slices.DeleteFunc(b.idle, func(x string) bool { return x == id })
	traced(id, s, "open")
	b.recount()
	var once sync.Once
	return func() {
		once.Do(func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			state := "open"
			if s.streams--; s.streams == 0 {
				s.away, state = b.now(), "away"
			}
			traced(id, s, state)
			if s.streams == 0 {
				b.rest(id)
			}
			b.recount()
		})
	}
}

// Set replaces id's view. Saying the same view again, as a client does after
// every re-open, is not a change.
func (b *Book) Set(id string, v *pb.SetViewRequest) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.at(id)
	if s.view == nil || !proto.Equal(s.view, v) {
		s.view = proto.CloneOf(v)
		s.changed = b.now()
	}
	b.recount()
}

// Union is everything a counted session shows.
func (b *Book) Union() *pb.SetViewRequest {
	b.mu.Lock()
	defer b.mu.Unlock()
	return proto.CloneOf(b.union)
}

// Sessions is every session that has said what it shows, open or away for no
// longer than AwayFor, by id.
func (b *Book) Sessions() []Session {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	var out []Session
	for id, s := range b.sessions {
		open := s.streams > 0
		if !open && !s.away.IsZero() && now.Sub(s.away) > AwayFor && !s.expired {
			s.expired = true
			traced(id, s, "expired")
		}
		if s.view == nil || !open && (s.away.IsZero() || now.Sub(s.away) > AwayFor) {
			continue
		}
		out = append(out, Session{ID: id, View: proto.CloneOf(s.view), Changed: s.changed, Open: open, Away: s.away})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Streams is the event streams open now and the sessions the book holds,
// open, away or idle, for the node's stats record.
func (b *Book) Streams() (streams, sessions int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, s := range b.sessions {
		streams += s.streams
	}
	return streams, len(b.sessions)
}

func (b *Book) at(id string) *session {
	s, ok := b.sessions[id]
	if !ok {
		s = &session{}
		b.sessions[id] = s
		b.rest(id)
	}
	return s
}

// rest records id as idle, forgetting the oldest idle session past maxIdle.
func (b *Book) rest(id string) {
	b.idle = append(b.idle, id)
	if len(b.idle) > maxIdle {
		if gone, ok := b.sessions[b.idle[0]]; ok {
			traced(b.idle[0], gone, "forgotten")
		}
		delete(b.sessions, b.idle[0])
		b.idle = b.idle[1:]
	}
}

// traced is a session's state change for the trace. An expiry is recorded
// when a listing first leaves the session out, since nothing runs on a clock
// to notice it sooner.
func traced(id string, s *session, state string) {
	trace.Emit("view", "session", state, map[string]string{
		"session": id, "streams": strconv.Itoa(s.streams), "state": state})
}

func (b *Book) recount() {
	u := &pb.SetViewRequest{}
	counted := map[string]*pb.SetViewRequest{}
	for id, s := range b.sessions {
		if s.streams > 0 {
			counted[id] = s.view
			u.ShownGridIds = append(u.ShownGridIds, s.view.GetShownGridIds()...)
			u.ShownTileIds = append(u.ShownTileIds, s.view.GetShownTileIds()...)
			u.PreviewedGridIds = append(u.PreviewedGridIds, s.view.GetPreviewedGridIds()...)
		}
	}
	slices.Sort(u.ShownGridIds)
	slices.Sort(u.ShownTileIds)
	slices.Sort(u.PreviewedGridIds)
	u.PreviewedGridIds = slices.Compact(u.PreviewedGridIds)
	u.ShownGridIds, u.ShownTileIds = slices.Compact(u.ShownGridIds), slices.Compact(u.ShownTileIds)
	b.tellNeedLocked(counted)
	if proto.Equal(u, b.union) {
		return
	}
	b.union = u
	if b.spread != nil {
		b.spread(proto.CloneOf(u))
	}
}
