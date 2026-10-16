package main

import (
	"context"
	_ "embed"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

//go:embed web.html
var scanPage []byte

type scanView struct {
	mu      sync.Mutex
	latest  *ScanData
	version uint64
	changed chan struct{}
}

func newScanView() *scanView {
	return &scanView{changed: make(chan struct{})}
}

func (view *scanView) publish(scan *ScanData) {
	view.mu.Lock()
	defer view.mu.Unlock()
	view.latest = scan
	view.version++
	close(view.changed)
	view.changed = make(chan struct{})
}

func (view *scanView) next(ctx context.Context, after uint64) (*ScanData, uint64, error) {
	for {
		view.mu.Lock()
		latest, version, changed := view.latest, view.version, view.changed
		view.mu.Unlock()
		if latest != nil && version > after {
			return latest, version, nil
		}
		select {
		case <-ctx.Done():
			return nil, 0, ctx.Err()
		case <-changed:
		}
	}
}

func (view *scanView) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(response http.ResponseWriter, request *http.Request) {
		response.Header().Set("Content-Type", "text/html; charset=utf-8")
		response.Write(scanPage)
	})
	mux.HandleFunc("GET /ws", view.serveWebSocket)
	return mux
}

func (view *scanView) serveWebSocket(response http.ResponseWriter, request *http.Request) {
	upgrader := websocket.Upgrader{HandshakeTimeout: 5 * time.Second}
	conn, err := upgrader.Upgrade(response, request, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	conn.SetReadLimit(64)
	var version uint64
	for {
		if err := conn.SetReadDeadline(time.Now().Add(30 * time.Second)); err != nil {
			return
		}
		kind, message, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if kind != websocket.TextMessage || string(message) != "scan" {
			conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "expected scan request"), time.Now().Add(time.Second))
			return
		}
		ctx, cancel := context.WithTimeout(request.Context(), 10*time.Second)
		scan, nextVersion, err := view.next(ctx, version)
		cancel()
		if err != nil {
			return
		}
		if err := conn.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
			return
		}
		if err := conn.WriteJSON(scan); err != nil {
			return
		}
		version = nextVersion
	}
}
