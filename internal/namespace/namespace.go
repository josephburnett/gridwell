// Package namespace is the node's in-process interface. One namespace, home,
// the files or a connection, is a Go value the router calls directly,
// and Server and FromClient here carry the same method set across the
// connection API, one side each. The four gRPC stream shapes become Go control
// flow, decided once so no implementation invents its own:
//
//   - unary:            (ctx, *Request) (*Response, error)
//   - server-streaming: (ctx, *Request, send func(*Chunk) error) error
//   - client-streaming: (ctx, recv func() (*Msg, error)) (*Response, error)
//   - bidirectional:    (ctx, recv func() (*Msg, error), send func(*Msg) error) error
//
// recv ends with io.EOF, as a gRPC server stream's Recv does; a send returning
// an error aborts the call with it; the caller's ctx ends a stream nobody is
// reading.
//
// # Errors
//
// Errors are gRPC status errors, always. The client classifies by code, so the
// code must read the same from a Go call, the web API, or two connection
// hops away.
//
// # Message ownership
//
// A caller and a Namespace share the proto messages they pass, which is why
// there is no copy layer:
//
//   - a Namespace must not retain or mutate a request after it returns; one
//     that rewrites ids copies first, as internal/connection does;
//   - a Namespace must not mutate a response after returning it;
//   - a caller must not mutate a response in place. The qualification layer
//     copies so two subscribers of one event never see each other's prefix.
package namespace

import (
	"context"

	pb "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
)

// Standing is a source that tells a new stream its standing health first:
// HealthNow is those events, what a Subscribe opened now would send after its
// header, read without opening one.
type Standing interface {
	HealthNow() []*pb.Event
}

// Namespace is the gridwell.v1 service's method set in Go.
type Namespace interface {
	// ── identity and capabilities ────────────────────────────────────────
	Info(ctx context.Context, req *pb.InfoRequest) (*pb.InfoResponse, error)
	Probe(ctx context.Context, req *pb.ProbeRequest) (*pb.ProbeResponse, error)
	Handshake(ctx context.Context, req *pb.HandshakeRequest) (*pb.HandshakeResponse, error)

	// ── reads ────────────────────────────────────────────────────────────
	GetGrid(ctx context.Context, req *pb.GetGridRequest) (*pb.GetGridResponse, error)
	GetTile(ctx context.Context, req *pb.GetTileRequest) (*pb.TileResponse, error)
	GetTilePreview(ctx context.Context, req *pb.GetTilePreviewRequest) (*pb.GetTilePreviewResponse, error)
	Find(ctx context.Context, req *pb.FindRequest) (*pb.FindResponse, error)

	// ── writes ───────────────────────────────────────────────────────────
	CreateTile(ctx context.Context, req *pb.CreateTileRequest) (*pb.TileResponse, error)
	SetTile(ctx context.Context, req *pb.SetTileRequest) (*pb.TileResponse, error)
	MoveTile(ctx context.Context, req *pb.MoveTileRequest) (*pb.TileResponse, error)
	CopyTile(ctx context.Context, req *pb.CopyTileRequest) (*pb.TileResponse, error)
	DeleteTile(ctx context.Context, req *pb.DeleteTileRequest) (*pb.DeleteTileResponse, error)
	SetFraming(ctx context.Context, req *pb.SetFramingRequest) (*pb.SetFramingResponse, error)
	SetSelection(ctx context.Context, req *pb.SetSelectionRequest) (*pb.SetSelectionResponse, error)

	// ── content ──────────────────────────────────────────────────────────

	// ReadContent's first chunk carries media_type and the row version.
	ReadContent(ctx context.Context, req *pb.ReadContentRequest, send func(*pb.ContentChunk) error) error
	// ServeContent is the /content/ API; the first chunk carries
	// media_type, and send keeps no chunk's data past its return.
	ServeContent(ctx context.Context, req *pb.ServeContentRequest, send func(*pb.ServeContentChunk) error) error
	// WriteContent commits once, at a clean io.EOF, so a recv that fails
	// leaves the old value byte-for-byte intact. The first message binds
	// tile_id and claims the version.
	WriteContent(ctx context.Context, recv func() (*pb.WriteContentRequest, error)) (*pb.TileResponse, error)

	// ── live ─────────────────────────────────────────────────────────────

	ShellTmuxAlive(ctx context.Context, req *pb.ShellTmuxAliveRequest) (*pb.ShellTmuxAliveResponse, error)
	PasteShell(ctx context.Context, req *pb.PasteShellRequest) (*pb.PasteShellResponse, error)
	// OpenShell's first recv binds the tile id and the initial size.
	OpenShell(ctx context.Context, recv func() (*pb.OpenShellRequest, error), send func(*pb.OpenShellResponse) error) error
	// Subscribe streams this namespace's change events until ctx ends. A
	// send(nil) is the stream's header, carrying no event: the namespace is
	// listening, so a read after it misses no change. Every namespace sends it
	// once attached, an API writes it as its transport's header, and Follow
	// takes it as established; a stream that never sends it never is.
	Subscribe(ctx context.Context, req *pb.SubscribeRequest, send func(*pb.Event) error) error
	// SetView says what someone is showing. At the node's API it is one
	// session's whole view (subscription.Book); from the node to one of its
	// namespaces it is that namespace's whole share of the union as
	// shown_grid_ids, with no session, and one it cannot take it tells on its
	// own stream as EventSourceHealth.live_updates_off, told false.
	SetView(ctx context.Context, req *pb.SetViewRequest) (*pb.SetViewResponse, error)
}
