package api

import "net/http"

// ws.go — api.md §13 (v1): the three WebSocket routes, declared here so the route table is complete
// and the upgrade path has one home.
//
// They are the only routes in the table that are not request/response, which is why they are a file of
// their own rather than folded into sessions.go or config.go: each one answers 101 and then owns a
// bidirectional protocol with frame schemas the spec defines in x-asyncapi blocks, and none of that
// protocol is expressible through response.go's writeBody.
//
// All three answer 501 in M2. The upgrade itself is one call — gorilla/websocket is already in the
// module graph, currently as an indirect dependency via client-go, and promoting it to a direct
// require is the kind of go.mod change the contract asks me to declare rather than slip in. Behind the
// upgrade sits work that does not exist yet: a per-resource snapshot/delta encoder and the resume ring
// buffer for /ws/live, the 200-line/250 ms batching and the mid-stream container switch for /ws/logs,
// and the tty=true merged-stream pump plus the read-only stdin drop for /ws/exec. Each handler names
// the dependency it is waiting on so M3 fills a body instead of redesigning a route.

// handleWSLive is GET /api/v1/ws/live (api.md §13.1, read-only): the multiplexed live-state stream the
// SPA reads instead of polling the session list (OQ-5: one connection, all subscribed resources,
// debounced at 2 s, hello → snapshot → deltas, protocol ping every 30 s, resume via resumeToken +
// since over a ring buffer of the last 500 frames or 5 minutes, stale buffer → snapshots flagged
// resynced: true, malformed token → close 4402).
//
// Awaits: the frame encoders for WsHelloFrame / WsSnapshotFrame / WsDeltaFrame / WsErrorFrame and the
// ring buffer the resume token indexes into. The snapshot source itself exists (kube's indexers are
// the read path); what is missing is the debounce-and-diff layer between them and a socket.
func (r *Router) handleWSLive(w http.ResponseWriter, req *http.Request) { notImplemented(w, req) }

// handleWSLogs is GET /api/v1/ws/logs (api.md §13.2, read-only): the pods/log follow=true bridge,
// batched at max 200 lines or 250 ms, with the container switchable mid-stream through a WsSwitchFrame
// so the client never re-dials, and a stream-end frame carrying the reason (on pod_replaced the SPA
// reconnects with since=<last ts>).
//
// Awaits: the batching pump. kube.Client.PodLogs already returns a streaming io.ReadCloser for a
// container, so the read side is built; what is missing is the read → batch → frame loop and the
// container-switch control frame that swaps the upstream reader without dropping the socket.
func (r *Router) handleWSLogs(w http.ResponseWriter, req *http.Request) { notImplemented(w, req) }

// handleWSExec is GET /api/v1/ws/exec (api.md §13.3, member): xterm.js over a socket bridged to the
// Kubernetes pods/exec SPDY stream with tty=true — the load-bearing parameter, because without it
// Kubernetes gives four multiplexed streams where xterm expects one merged byte stream. Binary frames
// are raw terminal bytes both ways, resizes queue until attach, and inbound stdin is dropped
// server-side for read-only subjects (OQ-1). Every attach/detach writes an audit row.
//
// Awaits: the two-way pump and the audit write. kube.Client.Exec already dials the SPDY stream with
// tty=true, so the upstream side is built; what is missing is the copy loop in both directions, the
// resize queue, and the attach/detach audit rows §13.3 requires.
func (r *Router) handleWSExec(w http.ResponseWriter, req *http.Request) { notImplemented(w, req) }
