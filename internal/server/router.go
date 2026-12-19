package server

import (
	"cmp"
	"context"
	"errors"
	"log"
	"slices"
	"strings"
	"sync"
	"time"

	gcodes "google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	pb "github.com/josephburnett/gridwell/api/gen/gridwell/v1"
	"github.com/josephburnett/gridwell/api/gwerr"
	"github.com/josephburnett/gridwell/api/panelayout"
	"github.com/josephburnett/gridwell/api/rpc"
	"github.com/josephburnett/gridwell/internal/namespace"
	"github.com/josephburnett/gridwell/internal/trace"
)

// router is a namespace.Namespace of qualified ids: every verb resolves one
// segment, strips it, forwards, and re-applies it on the way out. It holds no
// state; both APIs (Connect and the connection export) decode onto it.
type router struct {
	srv *Server
	// farAsked is the connection API's router: a far node asking. Only the
	// all-clear reads it (SetSelection).
	farAsked bool
}

var _ namespace.Namespace = (*router)(nil)

func newRouter(srv *Server) *router { return &router{srv: srv} }

// refuseUnclaimed is both APIs' refusal of a user write that names no claim
// (rpc.UnclaimedWrite). It lives on the router because the router serves only
// the APIs; the node's own writers call their namespace directly.
func refuseUnclaimed(req proto.Message) error {
	if why := rpc.UnclaimedWrite(req); why != "" {
		return status.Error(gcodes.InvalidArgument, why)
	}
	return nil
}

// hop is the inbound peel for a request routed on the qualified id routed.
func (rt *router) hop(routed string, transit bool) rpc.Hop {
	return rpc.InboundHop(routed, rt.srv.cfg.ID, transit)
}

// tileResp applies the transit rule when the owning source is a connection.
func tileResp(uuid string, transit bool, resp *pb.TileResponse, err error) (*pb.TileResponse, error) {
	if err != nil {
		return nil, err
	}
	return &pb.TileResponse{Tile: qualifyTileFor(transit, uuid, resp.GetTile())}, nil
}

// qualifyEvent re-applies a source's prefix to a change event's ids, each row
// as qualifyTilesFor leaves it; the walk is rpc.QualifyEventIDs.
func qualifyEvent(uuid string, transit bool, ev *pb.Event) *pb.Event {
	return rpc.QualifyEventIDs(uuid, ev, func(t *pb.Tile) *pb.Tile {
		return qualifyTilesFor(transit, uuid, []*pb.Tile{t})[0]
	})
}

func (rt *router) GetGrid(ctx context.Context, req *pb.GetGridRequest) (*pb.GetGridResponse, error) {
	c, local, uuid, transit, err := rt.srv.route(req.GridId)
	if err != nil {
		return nil, err
	}
	resp, err := c.GetGrid(ctx, &pb.GetGridRequest{GridId: local})
	if err != nil {
		return nil, err
	}
	// source_grids is the owning source's fact, from its Info; scratch_grid_id
	// is the node's, from home's. In transit both are the remote node's stamp.
	var g *pb.Grid
	if transit {
		g = rpc.TransitQualifyGrid(uuid, resp.Grid)
	} else {
		g = qualifyGrid(uuid, resp.Grid)
		if g != nil {
			// The declared facts have no other source, so a handshake that does
			// not answer fails the read rather than present wrong ones.
			owner := rpc.OwnerNamespaceOf(req.GridId, rt.srv.cfg.ID)
			info, ierr := rt.srv.sourceInfo(ctx, owner)
			if ierr != nil {
				return nil, infoDeclarationError(req.GridId, owner, ierr)
			}
			g.SourceGrids = rpc.QualifySourceGrids(uuid, info.SourceGrids)
			if g.ScratchGridId, ierr = rt.srv.homeScratch(ctx); ierr != nil {
				return nil, infoDeclarationError(req.GridId, rt.srv.cfg.ID, ierr)
			}
		}
	}
	tiles := qualifyTilesFor(transit, uuid, resp.Tiles)
	rt.srv.stampDisabled(req.GridId, g, tiles)
	return &pb.GetGridResponse{Grid: g, Tiles: tiles}, nil
}

// infoDeclarationError says which grid could not be answered and why, transport-class
// unless the source gave a code, so the client re-asks rather than latching.
func infoDeclarationError(gridID, uuid string, err error) error {
	code := status.Code(err)
	if code == gcodes.Unknown {
		code = gcodes.Unavailable
	}
	return status.Errorf(code, "grid %s: source %s handshake failed, so the grid's declarations are unknown: %v", gridID, uuid, err)
}

func (rt *router) GetTilePreview(ctx context.Context, req *pb.GetTilePreviewRequest) (*pb.GetTilePreviewResponse, error) {
	// A leaf link's preview is its target's, resolved at the serving node.
	c, local, _, err := rt.srv.contentRoute(ctx, req.TileId)
	if err != nil {
		return nil, err
	}
	return c.GetTilePreview(ctx, &pb.GetTilePreviewRequest{TileId: local})
}

// sourceInfoTimeout bounds each source's Info handshake so one hung source
// cannot stall the menu.
const sourceInfoTimeout = 3 * time.Second

// Handshake enumerates home, the files and the connections for the + menu.
func (rt *router) Handshake(ctx context.Context, req *pb.HandshakeRequest) (*pb.HandshakeResponse, error) {
	// A namespaced request routes like every other read; "" stays local.
	if ns := req.GetNamespace(); ns != "" {
		hop, rest, ok := rpc.SplitID(ns)
		if !ok {
			hop, rest = ns, ""
		}
		var c namespace.Namespace
		switch {
		case hop != rt.srv.cfg.ID:
		case rest == "":
			c = rt.srv.src.Home
		case ns == rpc.FilesOwner(hop):
			c = rt.srv.src.Files
		default:
			// "<id>/<conn>/…": the transport answers for the connection.
			c = rt.srv.src.Transport
		}
		if c == nil {
			return nil, gwerr.DeadLink(hop, "no source %q", hop)
		}
		resp, err := c.Handshake(ctx, &pb.HandshakeRequest{Namespace: rest})
		if err != nil {
			return nil, err
		}
		return rpc.TransitQualifySourceList(hop, resp), nil
	}
	resp := &pb.HandshakeResponse{
		ShellsDisabled: rt.srv.cfg.DisableShells,
		// The /content/ API's capability, handed out only here, on the
		// cookie-authenticated mux.
		ContentToken: ContentToken(rt.srv.cfg.Password),
		Build:        rt.srv.build,
	}
	for _, n := range rt.srv.namespaces() {
		if n.Transit {
			// One row per connection, from the transport's own handshake
			// (connection.Server.Rows), re-qualified one hop.
			tr, err := n.NS.Handshake(ctx, &pb.HandshakeRequest{})
			if err != nil {
				return nil, err
			}
			resp.Sources = append(resp.Sources, rpc.TransitQualifySourceList(n.UUID, tr).Sources...)
			continue
		}
		// A failed Info leaves info nil and the error rides along.
		info, err := rt.srv.sourceInfo(ctx, n.UUID)
		row := buildSourceInfo(n.UUID, n.Label, info, err)
		resp.Sources = append(resp.Sources, row)
		if n.UUID == rt.srv.cfg.ID {
			// Home is the node's own store, where "/" lands.
			resp.HomeGridId = row.RootGridId
			resp.TemplatesGridId = rpc.QualifyOptionalID(rt.srv.cfg.ID, info.GetTemplatesGridId())
		}
	}
	return resp, nil
}

// buildSourceInfo assembles a menu SourceInfo from the row's label and the
// source's Info, nil when Info failed with infoErr the reason: the source is
// still listed, and InfoError tells broken from healthy-but-rootless. uuid is
// the row's owner id; its grids are qualified as its answers are
// (rpc.QualifierOf).
func buildSourceInfo(uuid, label string, info *pb.InfoResponse, infoErr error) *pb.SourceInfo {
	out := &pb.SourceInfo{Uuid: uuid, Label: label}
	if info != nil {
		prefix := rpc.QualifierOf(uuid)
		out.RootGridId, out.SourceGrids = rpc.QualifyOptionalID(prefix, info.RootGridId), rpc.QualifySourceGrids(prefix, info.SourceGrids)
		out.Glyph = info.Glyph
		out.RootViewCx, out.RootViewCy, out.RootViewZoom = info.RootViewCx, info.RootViewCy, info.RootViewZoom
	} else if infoErr != nil {
		out.InfoError = infoRefusal(infoErr)
	}
	// An error alongside a live Info still rides the row.
	if out.InfoError == "" && infoErr != nil {
		out.InfoError = infoErr.Error()
	}
	return out
}

// infoRefusal is the sentence a broken row carries: the source's own words,
// or "not responding" when it never spoke.
func infoRefusal(err error) string {
	msg := status.Convert(err).Message()
	if gwerr.IsTransport(err) {
		return "not responding: " + msg
	}
	return msg
}

func (rt *router) GetTile(ctx context.Context, req *pb.GetTileRequest) (*pb.TileResponse, error) {
	c, local, uuid, transit, err := rt.srv.route(req.TileId)
	if err != nil {
		return nil, err
	}
	resp, err := c.GetTile(ctx, &pb.GetTileRequest{TileId: local})
	out, err := tileResp(uuid, transit, resp, err)
	if err == nil {
		rt.srv.stampDisabledTile(out.GetTile())
	}
	return out, err
}

// Find routes a grid_id or a scope to its owner, and an id: lookup is its
// own scope; free text with no scope fans out to every namespace, each bounded
// by rpc.FindHopTimeout, and names each it went without by its owner id.
// Every hop carries the filters (rpc.PeelRequest).
func (rt *router) Find(ctx context.Context, req *pb.FindRequest) (*pb.FindResponse, error) {
	m := req
	if err := rpc.CheckFind(m); err != nil {
		return nil, status.Error(gcodes.InvalidArgument, err.Error())
	}
	scope := cmp.Or(m.GridId, m.Scope, rpc.ParseFindQuery(m.Query).ID)
	if scope != "" {
		c, _, uuid, transit, err := rt.srv.route(scope)
		if err != nil {
			return nil, err
		}
		peeled := rpc.PeelRequest(rt.hop(scope, transit), m)
		resp, err := rt.find(ctx, c, peeled)
		if err != nil {
			return nil, err
		}
		out := qualifyFind(transit, rpc.OwnerNamespaceOf(scope, rt.srv.cfg.ID), uuid, resp)
		// A directory's grid holds home's rows beside the files'.
		if !transit && rpc.IsFilesID(m.GridId) && rt.srv.src.Home != nil {
			over, err := rt.find(ctx, rt.srv.src.Home, peeled)
			if err != nil {
				return nil, err
			}
			addFound(out, qualifyFind(false, rt.srv.cfg.ID, uuid, over))
		}
		return out, nil
	}
	out := &pb.FindResponse{}
	for _, n := range rt.srv.namespaces() {
		pctx, cancel := context.WithTimeout(ctx, rpc.FindHopTimeout)
		// No routed id narrows a fan-out, so the hop is the namespace's own.
		hop := rpc.Hop{Seg: n.prefix(), Via: n.UUID, Transit: n.Transit}
		resp, err := rt.find(pctx, n.NS, rpc.PeelRequest(hop, m))
		cancel()
		addFound(out, qualifyFind(n.Transit, n.UUID, n.prefix(), rpc.FindHop(resp, err)))
	}
	return out, nil
}

// addFound adds one source's answer uncut: each caps itself (FindRequest.limit).
func addFound(out, q *pb.FindResponse) {
	out.Results = append(out.Results, q.Results...)
	out.Skipped = append(out.Skipped, q.Skipped...)
}

// find asks ns, and a home result over a directory is placed on the
// directory's path from its root, the files' doors before home's: home
// holds no row of a directory's door.
func (rt *router) find(ctx context.Context, ns namespace.Namespace, req *pb.FindRequest) (*pb.FindResponse, error) {
	resp, err := ns.Find(ctx, req)
	if err != nil || ns != rt.srv.src.Home || rt.srv.src.Files == nil {
		return resp, err
	}
	above := map[string][]*pb.Tile{}
	for _, r := range resp.GetResults() {
		dir := r.GetTile().GetGridId()
		if len(r.Path) > 0 {
			dir = r.Path[0].GetGridId()
		}
		if !rpc.OnDisk(dir) {
			continue
		}
		chain, ok := above[dir]
		if !ok {
			at, err := rt.srv.src.Files.Find(ctx, &pb.FindRequest{Query: "id:" + dir})
			if err != nil {
				return nil, err
			}
			if hit := at.GetResults(); len(hit) == 1 {
				chain = append(slices.Clone(hit[0].Path), hit[0].Tile)
			}
			above[dir] = chain
		}
		r.Path = append(slices.Clone(chain), r.Path...)
	}
	return resp, nil
}

func qualifyFind(transit bool, owner, uuid string, resp *pb.FindResponse) *pb.FindResponse {
	return rpc.QualifyFindResponse(owner, resp, func(ts []*pb.Tile) []*pb.Tile {
		return qualifyTilesFor(transit, uuid, ts)
	})
}

// CreateTile forwards to the side of the destination grid the tile is made
// on (CreateTileRequest.file, placeRoute), links spelled for that node
// (spellLinks).
func (rt *router) CreateTile(ctx context.Context, req *pb.CreateTileRequest) (*pb.TileResponse, error) {
	m := req
	// The node-wide shell refusal is the authority; the menu only hides.
	if rt.srv.cfg.DisableShells && rpc.KindOf(m.Tile.GetKind()).Tmux {
		return nil, status.Error(gcodes.PermissionDenied,
			"shell tiles are disabled on this node (server.yaml disable_shells)")
	}
	c, uuid, transit, taken, err := rt.placeRoute(ctx, m.GridId, m.File)
	if err != nil {
		return nil, err
	}
	if err := cellFree(taken, "", m.Tile.GetX(), m.Tile.GetY(), m.Tile.GetW(), m.Tile.GetH()); err != nil {
		return nil, err
	}
	if err := rt.refuseDisabled(m.GridId); err != nil {
		return nil, err
	}
	if err := rt.spellLinks(ctx, m.GridId, m.Tile); err != nil {
		return nil, err
	}
	resp, err := c.CreateTile(ctx, rpc.PeelRequest(rt.hop(m.GridId, transit), m))
	return tileResp(uuid, transit, resp, err)
}

// CopyTile runs at the nearest node that sees both ends (rpc.SharedOwner),
// a Gridwell tile onto any grid of its node in home's store, since the
// Gridwell layer is one space over home and every directory; where the ends
// part, and for a file or a directory, the copy is made here (deepcopy.go).
// The link gesture is a plain CreateTile, never a copy.
func (rt *router) CopyTile(ctx context.Context, req *pb.CopyTileRequest) (*pb.TileResponse, error) {
	m := req
	c, local, uuid, transit, err := rt.srv.route(m.TileId)
	if err != nil {
		return nil, err
	}
	// The source is only read; the destination is written.
	if err := rt.refuseDisabled(m.DestGridId); err != nil {
		return nil, err
	}
	shared := rpc.SharedOwner(m.TileId, m.DestGridId, rt.srv.cfg.ID) != ""
	if transit && shared || !transit && rpc.SameNode(m.TileId, m.DestGridId) && !rpc.OnDisk(m.TileId) {
		if _, _, _, taken, err := rt.placeRoute(ctx, m.DestGridId, false); err != nil {
			return nil, err
		} else if len(taken) > 0 {
			src, err := c.GetTile(ctx, &pb.GetTileRequest{TileId: local})
			if err != nil {
				return nil, err
			}
			if err := cellFree(taken, "", m.X, m.Y, src.GetTile().GetW(), src.GetTile().GetH()); err != nil {
				return nil, err
			}
		}
		resp, err := c.CopyTile(ctx, rpc.PeelRequest(rt.hop(m.TileId, transit), m))
		return tileResp(uuid, transit, resp, err)
	}
	return rt.copyAcrossSources(ctx, m, c, local, uuid, transit)
}

// copyAcrossSources lands a copy at the dropped cell; the per-kind copy is
// deepCopyTile's, and this level owns the partial-copy wording.
func (rt *router) copyAcrossSources(ctx context.Context, m *pb.CopyTileRequest, src namespace.Namespace, srcLocal, srcUUID string, srcTransit bool) (*pb.TileResponse, error) {
	resp, err := src.GetTile(ctx, &pb.GetTileRequest{TileId: srcLocal})
	if err != nil {
		return nil, err
	}
	srcLocalTile := resp.GetTile()
	// No version claim: a copy is layout and the source row is untouched.
	dst, dstUUID, dstTransit, taken, err := rt.placeRoute(ctx, m.DestGridId, false)
	if err != nil {
		return nil, err
	}
	if err := cellFree(taken, "", m.X, m.Y, srcLocalTile.GetW(), srcLocalTile.GetH()); err != nil {
		return nil, err
	}
	dstLocal := rt.hop(m.DestGridId, dstTransit).PeelID(m.DestGridId)
	out, err := rt.deepCopyTile(ctx, src, srcTransit, srcUUID, srcLocalTile, copyDst{Namespace: dst, hop: rt.hop(m.DestGridId, dstTransit), holder: m.DestGridId}, dstLocal, m.X, m.Y)
	if err != nil && out != nil {
		// The partial is visible, so say what stopped the walk.
		return nil, status.Errorf(gcodes.Aborted,
			"deep copy incomplete (the partial copy remains, delete it if unwanted): %v", err)
	}
	return tileResp(dstUUID, dstTransit, out, err)
}

// placeRoute is the namespace a tile placed on grid is written to: home for a
// Gridwell tile on a directory of this node, whose Gridwell layer is home's
// rows, and grid's owner for every other grid, a file's tile among them.
// Home is asked only once the files have read the directory, so a path they
// do not list is refused as they refuse it, and taken is what the grid
// shows, a file's derived placement among it, which home's own overlap check
// cannot see; nil for every other route.
func (rt *router) placeRoute(ctx context.Context, grid string, file bool) (ns namespace.Namespace, uuid string, transit bool, taken []*pb.Tile, err error) {
	c, local, uuid, transit, err := rt.srv.route(grid)
	if err != nil || transit || file || !rpc.IsFilesID(grid) || rt.srv.src.Home == nil {
		return c, uuid, transit, nil, err
	}
	g, err := c.GetGrid(ctx, &pb.GetGridRequest{GridId: local})
	if err != nil {
		return nil, "", false, nil, err
	}
	return rt.srv.src.Home, uuid, false, g.GetTiles(), nil
}

// cellFree refuses a w×h tile at (x, y) over any of taken but the tile
// named except, as home's overlap check refuses one over a row.
func cellFree(taken []*pb.Tile, except string, x, y, w, h int64) error {
	for _, t := range taken {
		if t.GetId() != except && x < t.GetX()+t.GetW() && t.GetX() < x+max(w, 1) && y < t.GetY()+t.GetH() && t.GetY() < y+max(h, 1) {
			return gwerr.ToStatus(gwerr.ErrOverlap)
		}
	}
	return nil
}

// readAllContent drains a namespace's ReadContent stream into one value.
func readAllContent(ctx context.Context, c namespace.Namespace, tileID string) ([]byte, error) {
	var data []byte
	err := c.ReadContent(ctx, &pb.ReadContentRequest{TileId: tileID}, func(chunk *pb.ContentChunk) error {
		data = append(data, chunk.Data...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

func (rt *router) SetTile(ctx context.Context, req *pb.SetTileRequest) (*pb.TileResponse, error) {
	if err := refuseUnclaimed(req); err != nil {
		return nil, err
	}
	req, err := rt.named(ctx, req)
	if err != nil {
		return nil, err
	}
	c, _, uuid, transit, err := rt.writeRoute(req.TileId)
	if err != nil {
		return nil, err
	}
	resp, err := c.SetTile(ctx, rpc.PeelRequest(rt.hop(req.TileId, transit), req))
	return tileResp(uuid, transit, resp, err)
}

// named is req aimed at the row whose name a rename writes (rpc.NamedID),
// the one owner of a link's rename on every API: a leaf link has no name of
// its own, so its rename is its target's, claiming the target's version. A
// link a far node holds is that node's router's to resolve.
func (rt *router) named(ctx context.Context, req *pb.SetTileRequest) (*pb.SetTileRequest, error) {
	if req.GetRename() == "" || rpc.OnDisk(req.TileId) {
		return req, nil
	}
	if _, _, _, transit, err := rt.srv.route(req.TileId); err != nil || transit {
		return req, nil
	}
	r, err := rt.GetTile(ctx, &pb.GetTileRequest{TileId: req.TileId})
	if err != nil {
		return nil, err
	}
	id := rpc.NamedID(r.GetTile())
	if id == req.TileId {
		return req, nil
	}
	out := proto.CloneOf(req)
	out.TileId = id
	return out, nil
}

func (rt *router) DeleteTile(ctx context.Context, req *pb.DeleteTileRequest) (*pb.DeleteTileResponse, error) {
	if err := refuseUnclaimed(req); err != nil {
		return nil, err
	}
	qualifiedID := req.TileId
	c, local, _, transit, err := rt.writeRoute(req.TileId)
	if err != nil {
		return nil, err
	}
	// The layout blob is the only record of a workspace tile's ephemerals: capture
	// before the row dies, reap after only if it is really gone (trash keeps
	// them for a restore). Transit skips this; the owning node's router reaps.
	var candidates []string
	if !transit {
		candidates = rt.workspaceEphemeralCandidates(ctx, c, local, qualifiedID)
	}
	m := rpc.PeelRequest(rt.hop(req.TileId, transit), req)
	m.TileId = local
	resp, err := c.DeleteTile(ctx, m)
	if err != nil {
		return nil, err
	}
	if len(candidates) > 0 {
		// Reap only on an explicit NotFound: a missed reap is closed by the
		// boot sweep, and a wrong one leaves a visit in the trash.
		if _, err := c.GetTile(ctx, &pb.GetTileRequest{TileId: local}); status.Code(err) == gcodes.NotFound {
			left := append([]string{resp.GetTmuxLeft()}, rt.reapWorkspaceEphemerals(ctx, candidates, qualifiedID)...)
			resp = &pb.DeleteTileResponse{TmuxLeft: strings.Join(slices.DeleteFunc(left, func(s string) bool { return s == "" }), "; ")}
		}
	}
	return resp, nil
}

// workspaceEphemeralCandidates reads the rows a workspace tile's layout blob
// holds, which might be its ephemerals, nothing when unreadable. The
// derivation is panelayout.HeldIDs, the same one the boot sweep protects by.
func (rt *router) workspaceEphemeralCandidates(ctx context.Context, owner namespace.Namespace, localID, qualifiedID string) []string {
	tr, err := owner.GetTile(ctx, &pb.GetTileRequest{TileId: localID})
	if err != nil || tr.GetTile() == nil || rpc.KindOf(tr.GetTile().Kind).Content != rpc.ContentLayout || tr.GetTile().BlobId == 0 {
		return nil
	}
	body, err := readAllContent(ctx, owner, localID)
	if err != nil || len(body) == 0 {
		return nil
	}
	// Blob ids are already in this node's terms: the encoder strips the
	// reader's transit prefix, empty for a locally-owned workspace tile.
	ids, err := panelayout.HeldIDs(body)
	if err != nil {
		log.Printf("gridwell: delete %s: layout blob unreadable, reaping nothing: %v", qualifiedID, err)
		return nil
	}
	return ids
}

// reapWorkspaceEphemerals closes the scratch-grid tiles among a destroyed
// workspace tile's captured leaves, into the trash as every closed visit goes,
// best-effort: it must not block the user's delete. It answers why each
// shell it could not close was left.
func (rt *router) reapWorkspaceEphemerals(ctx context.Context, candidates []string, qualifiedID string) (left []string) {
	scratch, err := rt.srv.homeScratch(ctx)
	if err != nil {
		log.Printf("gridwell: delete %s: not reaping ephemeral candidates: home handshake failed: %v", qualifiedID, err)
		return nil
	}
	for _, id := range candidates {
		ec, elocal, euuid, transit, err := rt.srv.route(id)
		if err != nil {
			continue
		}
		if transit {
			// A remote's scratch-grid fact is invisible through the raw
			// transit client, so its own boot sweep reclaims this.
			log.Printf("gridwell: delete %s: not reaping remote ephemeral candidate %s (transit)", qualifiedID, id)
			continue
		}
		et, err := ec.GetTile(ctx, &pb.GetTileRequest{TileId: elocal})
		if err != nil || et.GetTile() == nil || !rpc.Ephemeral(scratch, rpc.QualifyID(euuid, et.GetTile().GridId)) {
			continue // not an ephemeral: viewed content, never touched
		}
		dr, err := ec.DeleteTile(ctx, &pb.DeleteTileRequest{TileId: elocal})
		switch {
		case err != nil && rpc.KindOf(et.GetTile().Kind).Tmux:
			left = append(left, "the shell "+id+" was not removed: "+status.Convert(err).Message())
		case err != nil:
			log.Printf("gridwell: delete %s: reaping ephemeral %s failed: %v", qualifiedID, id, err)
		default:
			left = append(left, dr.GetTmuxLeft())
		}
	}
	return left
}

// SetFraming is the one framing write. Unimplemented (a source that keeps no
// framing) is not an error.
func (rt *router) SetFraming(ctx context.Context, req *pb.SetFramingRequest) (*pb.SetFramingResponse, error) {
	f, err := rpc.FramingOf(req)
	if err != nil {
		return nil, status.Error(gcodes.InvalidArgument, err.Error())
	}
	m := req
	root := m.RootGridId != ""
	ref := m.TileId
	if root {
		ref = m.RootGridId
	}
	c, _, uuid, transit, err := rt.writeRoute(ref)
	if err != nil {
		return nil, err
	}
	out := &pb.SetFramingRequest{Cx: f.Cx(), Cy: f.Cy(), Zoom: f.Zoom()}
	if root {
		out.RootGridId = ref
	} else {
		out.TileId = ref
	}
	resp, err := c.SetFraming(ctx, rpc.PeelRequest(rt.hop(ref, transit), out))
	if err != nil {
		if status.Code(err) == gcodes.Unimplemented { // a namespace that keeps no framing
			return &pb.SetFramingResponse{}, nil
		}
		return nil, err
	}
	if root {
		return &pb.SetFramingResponse{}, nil
	}
	return &pb.SetFramingResponse{Tile: qualifyTileFor(transit, uuid, resp.GetTile())}, nil
}

// clearAllSelections is the all-clear: every namespace this node declares
// clears its own grids, each in its own write, and the transport forwards it
// to each live far node. A far node's sets are its rows, so one asked over
// the connection API clears its home and files and forwards nothing,
// which is what keeps a cycle of connections from echoing it. A disabled
// source is read-only and skipped. Every namespace is tried, and every
// refusal is in the answer, since each is a set left uncleared.
func (rt *router) clearAllSelections(ctx context.Context, req *pb.SetSelectionRequest) (*pb.SetSelectionResponse, error) {
	var errs []error
	for _, n := range rt.srv.namespaces() {
		verdict := "ok"
		switch {
		case n.Transit && rt.farAsked:
			verdict = "skipped: asked by a far node"
		case rt.srv.nsDisabledReason(n.UUID) != "":
			verdict = "skipped: disabled"
		default:
			if _, err := n.NS.SetSelection(ctx, req); err != nil {
				errs = append(errs, err)
				verdict = "refused: " + err.Error()
			}
		}
		trace.Emit("selection", "clear", verdict, map[string]string{"ns": n.UUID})
	}
	return &pb.SetSelectionResponse{}, errors.Join(errs...)
}

// SetSelection routes a selection write to the namespace owning the grid,
// every id it names peeled for that hop.
func (rt *router) SetSelection(ctx context.Context, req *pb.SetSelectionRequest) (*pb.SetSelectionResponse, error) {
	if why := rpc.SelectRefusal(req); why != "" {
		return nil, status.Error(gcodes.InvalidArgument, why)
	}
	if req.All {
		return rt.clearAllSelections(ctx, req)
	}
	c, _, _, transit, err := rt.writeRoute(req.GridId)
	if err != nil {
		return nil, err
	}
	m := rpc.PeelRequest(rt.hop(req.GridId, transit), req)
	if !transit && rpc.IsFilesID(req.GridId) {
		// A directory's set holds home's rows over it, named by their digits.
		m = rpc.PeelRequest(rpc.Hop{Seg: rt.srv.cfg.ID, Via: rt.srv.cfg.ID}, m)
	}
	if _, err := c.SetSelection(ctx, m); err != nil {
		return nil, err
	}
	return &pb.SetSelectionResponse{}, nil
}

// ShellTmuxAlive routes the per-descent probe to the namespace holding the
// PTY. With disable_shells every tmux is dead by design, a verdict; any
// other failure is the owner's to answer and the client's to report.
func (rt *router) ShellTmuxAlive(ctx context.Context, req *pb.ShellTmuxAliveRequest) (*pb.ShellTmuxAliveResponse, error) {
	if rt.srv.cfg.DisableShells {
		return &pb.ShellTmuxAliveResponse{Alive: false}, nil
	}
	c, local, _, _, err := rt.srv.route(req.TileId)
	if err != nil {
		return nil, err
	}
	return c.ShellTmuxAlive(ctx, &pb.ShellTmuxAliveRequest{TileId: local})
}

// Subscribe fans every watching namespace's events (Info.watch) into the
// client's, re-qualified. Failures heal through namespace.Refollow and are
// told as EventSourceHealth; a disabled source is told so first, and only so
// after (asSwitched). Once every namespace's stream has settled the node is
// listening, and only then: the header goes out, which is what a client's
// Subscribe returns on and its resync waits for (retry.Events), and its
// session's view is counted (subscription.Book.Open), since the subscription
// is what starts a source watching and a change it reports before this stream hears
// it would reach no one.
func (rt *router) Subscribe(ctx context.Context, req *pb.SubscribeRequest, send func(*pb.Event) error) error {
	subCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Attached before the record is read, so a disable racing this open is
	// told at least once. Nothing is sent before the header: the first word
	// flushes the response, and a client takes that for listening.
	off, detach := rt.srv.switchedOff.Subscribe()
	defer detach()
	disabled := rt.srv.disabledNow()

	events := make(chan *pb.Event, 64)
	var settling sync.WaitGroup
	for _, n := range rt.srv.namespaces() {
		settling.Add(1)
		go rt.watchSource(subCtx, n, events, sync.OnceFunc(settling.Done))
	}
	listening := make(chan struct{})
	go func() { settling.Wait(); close(listening) }()

	select {
	case <-listening:
	case <-ctx.Done():
		return nil
	}
	// A session counts once the node listens, and its newest stream carries
	// the commands an agent sends its screen (subscription.Book.Command).
	var commands <-chan *pb.Event
	if s := req.GetSession(); s != "" {
		var end func()
		commands, end = rt.srv.subscription.OpenStream(s)
		defer func() { cancel(); end() }()
	}
	if err := send(nil); err != nil {
		return err
	}
	trace.Emit("router", "rpc", "Subscribe listening", map[string]string{"session": req.GetSession()})
	for _, ns := range disabled {
		if err := send(rpc.DisabledEvent(ns)); err != nil {
			return err
		}
	}
	for {
		select {
		case ev := <-events:
			if err := send(rt.srv.asSwitched(ev)); err != nil {
				return err
			}
		case ev := <-off:
			if err := send(ev); err != nil {
				return err
			}
		case ev := <-commands:
			if err := send(ev); err != nil {
				return err
			}
		case <-ctx.Done():
			return nil
		}
	}
}

// asSwitched is the one place a disabled source's events are told: whatever
// a layer under the router says of its health, its process dying or its
// fan-in failing, it is disabled, and a row it changes takes no edits
// (stampDisabled).
func (s *Server) asSwitched(ev *pb.Event) *pb.Event {
	if h := ev.GetSourceHealth(); h != nil && s.nsDisabledReason(h.GetUuid()) != "" {
		return rpc.DisabledEvent(h.GetUuid())
	}
	if t := ev.GetTileChanged().GetTile(); t != nil {
		if _, reason := s.disabledReason(t.GetId()); reason != "" {
			ev = proto.Clone(ev).(*pb.Event)
			s.stampDisabledTile(ev.GetTileChanged().GetTile())
		}
	}
	return ev
}

// DisableSource switches off a connection this node declares until the node
// exits (Sources.Switches), and tells every open stream, and every view
// showing one of its grids (announceDisabled). Home, the files and anything a
// far node declares are not this node's to stop.
func (rt *router) DisableSource(_ context.Context, req *pb.DisableSourceRequest) (*pb.DisableSourceResponse, error) {
	ns := req.GetNamespace()
	switch ns {
	case rt.srv.cfg.ID:
		return nil, status.Errorf(gcodes.InvalidArgument, "disable: %q is home, and home is never disabled: only a connection is", ns)
	case rpc.FilesOwner(rt.srv.cfg.ID):
		return nil, status.Errorf(gcodes.InvalidArgument, "disable: %q is the files, and the files are never disabled: they are dark or told", ns)
	}
	name, ok := rt.srv.connectionOf(ns)
	if !ok {
		return nil, status.Errorf(gcodes.InvalidArgument, "disable: %q is not a connection this node declares", ns)
	}
	if err := rt.srv.src.Switches.Disable(name); err != nil {
		return nil, status.Error(gcodes.InvalidArgument, "disable: "+err.Error())
	}
	rt.srv.switchedOff.Publish(rpc.DisabledEvent(ns))
	rt.srv.announceDisabled(ns)
	return &pb.DisableSourceResponse{}, nil
}

// watchSource fans namespace n's events into the client's stream until ctx
// ends, qualified with n.prefix(); the health it reports itself is keyed by
// n.UUID, as a health event n sends names itself under its prefix. The Info
// fetch, which the transport has no handshake for, rides namespace.Refollow's
// loop, so a source slow to start is not excluded for good. settled is called
// once the first attempt is established or has failed, or ctx has ended.
func (rt *router) watchSource(ctx context.Context, n namespaceRow, events chan<- *pb.Event, settled func()) {
	defer settled()
	namespace.Refollow{
		Label: "subscribe: source " + n.UUID,
		// Settled first: until every source has, nothing drains events.
		Down: func(detail string) { settled(); reportHealth(ctx, events, n.UUID, false, detail) },
		Up:   func() { reportHealth(ctx, events, n.UUID, true, "") },
		Attempt: func(ctx context.Context, established func()) error {
			if !n.Transit {
				if _, err := rt.srv.sourceInfo(ctx, n.UUID); err != nil {
					return err
				}
			}
			return namespace.Follow(ctx, n.NS, &pb.SubscribeRequest{},
				func(ev *pb.Event) error {
					q := qualifyEvent(n.prefix(), n.Transit, ev)
					// The hubs below key by the namespace's own id; this is
					// the one record holding both keys.
					trace.Emit("router", "event", "qualify", map[string]string{
						"key": rpc.EventKey(q), "local": rpc.EventKey(ev), "ns": n.UUID})
					if n.Transit {
						rt.srv.labelLinks(ctx, q)
					}
					select {
					case events <- q:
						return nil
					case <-ctx.Done():
						return ctx.Err()
					}
				}, func() { established(); settled() })
		},
	}.Run(ctx)
}

// labelLinks records the name a far row's source told onto home's links to
// it (store.LabelLinks), as home's own writes do in their transaction, so a
// dead link keeps the last name it was told. Each open stream tells it; the
// second finds nothing to write.
func (s *Server) labelLinks(ctx context.Context, ev *pb.Event) {
	t := ev.GetTileChanged().GetTile()
	home, ok := s.src.Home.(interface {
		LabelLinks(ctx context.Context, target, name string) error
	})
	if t == nil || rpc.LeafLink(t) || !ok {
		return
	}
	if err := home.LabelLinks(ctx, t.GetId(), t.GetAltText()); err != nil {
		trace.Emit("router", "event", "label links: "+err.Error(), map[string]string{"id": t.GetId()})
	}
}

// reportHealth pushes an EventSourceHealth down the path a namespace's own
// events take. Best-effort against ctx ending mid-send.
func reportHealth(ctx context.Context, events chan<- *pb.Event, uuid string, healthy bool, detail string) {
	select {
	case events <- rpc.HealthEvent(uuid, healthy, detail):
	case <-ctx.Done():
	}
}

// Info describes this node to a connecting node, on the connection API only:
// its home's root and framing, where a direct client lands, read from home
// alone, since the roster would ask this node's own connections.
func (rt *router) Info(ctx context.Context, _ *pb.InfoRequest) (*pb.InfoResponse, error) {
	if rt.srv.src.Home == nil {
		return &pb.InfoResponse{}, nil
	}
	info, err := rt.srv.sourceInfo(ctx, rt.srv.cfg.ID)
	if err != nil {
		return nil, err
	}
	home := buildSourceInfo(rt.srv.cfg.ID, "", info, nil)
	return &pb.InfoResponse{RootGridId: home.RootGridId,
		RootViewCx: home.RootViewCx, RootViewCy: home.RootViewCy, RootViewZoom: home.RootViewZoom}, nil
}

// Probe routes by tile id: presence is the owning namespace's verdict, never
// inferred from reachability.
func (rt *router) Probe(ctx context.Context, req *pb.ProbeRequest) (*pb.ProbeResponse, error) {
	c, local, ok := rt.srv.clientForID(req.TileId)
	if !ok {
		return nil, rt.srv.undeclared(req.TileId)
	}
	return c.Probe(ctx, &pb.ProbeRequest{TileId: local})
}

// OpenShell attaches a tile's PTY through the one shell route, the same one
// the browser's /shell WebSocket enters by (shell_api.go).
func (rt *router) OpenShell(ctx context.Context, recv func() (*pb.OpenShellRequest, error), send func(*pb.OpenShellResponse) error) error {
	first, err := recv()
	if err != nil {
		return err
	}
	return rt.srv.openShellRoute(ctx, first, recv, send)
}
