package server

// A view crosses the router in two halves: a client's view arrives under its
// session and is booked (subscription.Book owns the views and the union), and each
// new union is cut by owner and handed to every namespace as its whole share.

import (
	"cmp"
	"context"
	"strconv"
	"strings"

	gcodes "google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/api/tracewire"
	"github.com/josephburnett/gridwell/internal/subscription"
	"github.com/josephburnett/gridwell/internal/trace"
)

// Session is one client's view as the node holds it; see subscription.Session.
type Session = subscription.Session

// Sessions is each session that has said what it shows, open or away; see
// subscription.Book.Sessions.
func (s *Server) Sessions() []Session { return s.subscription.Sessions() }

// Command sends one command to session's screen and waits for its page's
// answer; see subscription.Book.Command.
func (s *Server) Command(ctx context.Context, session, kind string, args []byte) (subscription.Answer, error) {
	return s.subscription.Command(ctx, session, kind, args)
}

// Answer is a page's answer to a command its session was sent. Only the web
// API serves it: no namespace has the verb, so the connection API answers it
// unimplemented.
func (rt *router) Answer(_ context.Context, req *pb.AnswerRequest) (*pb.AnswerResponse, error) {
	err := rt.srv.subscription.Answer(req.GetSession(), req.GetId(),
		subscription.Answer{Verdict: req.GetVerdict(), Sight: []byte(req.GetSight())})
	if err != nil {
		return nil, status.Error(gcodes.NotFound, err.Error())
	}
	return &pb.AnswerResponse{}, nil
}

// Take asks for session's screen for the agent name and waits for the
// user's press on its popup; see subscription.Book.Take.
func (s *Server) Take(ctx context.Context, session, name, shell string) (string, error) {
	return s.subscription.Take(ctx, session, name, shell)
}

// Act sends an agent's input to a screen it holds and waits for its page's
// answer; see subscription.Book.Act.
func (s *Server) Act(ctx context.Context, session, lease, kind string, args []byte) (subscription.Answer, error) {
	return s.subscription.Act(ctx, session, lease, kind, args)
}

// Release gives a taken screen back; see subscription.Book.Release.
func (s *Server) Release(session, lease string) error { return s.subscription.Release(session, lease) }

// SetControl is the user's press on the take-over popup or the box. Only a
// page reaches it: no namespace has the verb, and the web API refuses it
// to a bearer (connectHandler.SetControl).
func (rt *router) SetControl(_ context.Context, req *pb.SetControlRequest) (*pb.SetControlResponse, error) {
	if err := rt.srv.subscription.SetControl(req.GetSession(), req.GetAskId(), req.GetApprove(), req.GetTakeBack()); err != nil {
		return nil, status.Error(gcodes.NotFound, err.Error())
	}
	return &pb.SetControlResponse{}, nil
}

// SetView books one session's view. It has no id to route: every grid it shows
// is cut to its owner when the union moves.
func (rt *router) SetView(_ context.Context, req *pb.SetViewRequest) (*pb.SetViewResponse, error) {
	if req.GetSession() == "" {
		return nil, status.Error(gcodes.InvalidArgument, "SetView names no session")
	}
	trace.Emit("view", "set", viewLine(req), map[string]string{
		"session": req.GetSession(), "label": req.GetLabel(), "levels": strings.Join(req.GetWorkspaceTiles(), " "),
		"shown": strings.Join(req.GetShownGridIds(), " "),
	})
	rt.srv.subscription.Set(req.GetSession(), req)
	return &pb.SetViewResponse{}, nil
}

// viewLine is a view's panes for the trace, one word each: id=grid, then
// +content when inside one, ~tile when it holds that tile live, and * on the
// focused pane.
func viewLine(v *pb.SetViewRequest) string {
	words := make([]string, 0, len(v.GetPanes()))
	for _, p := range v.GetPanes() {
		w := p.GetId() + "=" + p.GetGridId()
		if c := p.GetContentId(); c != "" {
			w += "+" + c
		}
		if l := p.GetLiveTileId(); l != "" {
			w += "~" + l
		}
		if p.GetFocused() {
			w += "*"
		}
		words = append(words, w)
	}
	return strings.Join(words, " ")
}

// spreadSubscription hands every namespace its share of union, an empty one
// included, since a share that emptied must stop being watched. A share is
// keyed as namespaceRow keys it: the owner id, and the transport's under the
// node's own. A grid or a link target whose namespace this node does not
// declare is nobody's to watch.
func (s *Server) spreadSubscription(union *pb.SetViewRequest) {
	traceUnion(union.ShownGridIds)
	type owner struct {
		uuid    string
		transit bool
	}
	shares := map[owner]*pb.SetViewRequest{}
	cut := func(ids []string, field func(*pb.SetViewRequest) *[]string) {
		for _, id := range ids {
			if _, local, uuid, transit, ok := s.resolve(id); ok {
				if !transit {
					uuid = rpc.OwnerNamespaceOf(id, s.cfg.ID)
				}
				if shares[owner{uuid, transit}] == nil {
					shares[owner{uuid, transit}] = &pb.SetViewRequest{}
				}
				f := field(shares[owner{uuid, transit}])
				*f = append(*f, local)
			}
		}
	}
	cut(union.ShownGridIds, func(v *pb.SetViewRequest) *[]string { return &v.ShownGridIds })
	cut(union.ShownTileIds, func(v *pb.SetViewRequest) *[]string { return &v.ShownTileIds })
	cut(union.PreviewedGridIds, func(v *pb.SetViewRequest) *[]string { return &v.PreviewedGridIds })
	// A refusal is the namespace's own news, on its stream (namespace.Namespace).
	for _, n := range s.namespaces() {
		_, err := n.NS.SetView(context.Background(), cmp.Or(shares[owner{n.UUID, n.Transit}], &pb.SetViewRequest{}))
		if err != nil && status.Code(err) != gcodes.Unimplemented {
			trace.Emit("view", "refused", err.Error(), map[string]string{"ns": n.UUID})
		}
	}
}

// traceUnion records a union: its size, and as many whole ids as fit one
// record's msg (tracewire.MaxMsg), so a cut is said rather than silent.
func traceUnion(union []string) {
	var msg strings.Builder
	listed := 0
	for _, id := range union {
		if msg.Len()+1+len(id) > tracewire.MaxMsg {
			break
		}
		if listed > 0 {
			msg.WriteByte(' ')
		}
		msg.WriteString(id)
		listed++
	}
	trace.Emit("view", "union", msg.String(), map[string]string{
		"n": strconv.Itoa(len(union)), "listed": strconv.Itoa(listed)})
}
