package main

import (
	"context"
	_ "embed"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

//go:embed web.html
var scanPage []byte

type scanMessage struct {
	*ScanData
	ROI        ROI
	ROIIndices []int
	ObjDir     *float64 `json:"objdir"`
	ObjDirMode string   `json:"objdir_mode"`
	Offset     float64  `json:"offset"`
}

func makeScanMessage(scan *ScanData, roi ROI, mode string, offset float64) *scanMessage {
	indices := roi.indices(scan.DIST1)
	return &scanMessage{
		ScanData: scan, ROI: roi, ROIIndices: indices,
		ObjDir: roi.directionForMode(mode, scan.DIST1, indices), ObjDirMode: mode,
		Offset: offset,
	}
}

type roiSaveResult struct {
	Type  string `json:"type"`
	Error string `json:"error,omitempty"`
}

type scanView struct {
	mu         sync.Mutex
	roi        ROI
	roiPath    string
	objdirMode string
	offset     float64
	latest     *scanMessage
	version    uint64
	changed    chan struct{}
}

func newScanView(roi ROI) *scanView {
	return &scanView{roi: roi, roiPath: "roi.json", objdirMode: "auto", changed: make(chan struct{})}
}

func (view *scanView) saveROI() error {
	view.mu.Lock()
	defer view.mu.Unlock()
	return saveROISettings(view.roiPath, roiSettings{ROI: view.roi, Offset: view.offset})
}

func (view *scanView) publish(scan *ScanData) *scanMessage {
	view.mu.Lock()
	defer view.mu.Unlock()
	view.latest = makeScanMessage(scan, view.roi, view.objdirMode, view.offset)
	view.version++
	close(view.changed)
	view.changed = make(chan struct{})
	return view.latest
}

func (view *scanView) adjustROI(command string) bool {
	view.mu.Lock()
	defer view.mu.Unlock()
	roi := view.roi
	offset := view.offset
	shiftDistance := func(value, step float64) float64 {
		return math.Round((value+step)*1e9) / 1e9
	}
	switch command {
	case "theta+":
		roi.Theta++
	case "theta-":
		roi.Theta--
	case "r0+":
		roi.R0 = shiftDistance(roi.R0, 0.05)
	case "r0-":
		roi.R0 = shiftDistance(roi.R0, -0.05)
	case "r1+":
		roi.R1 = shiftDistance(roi.R1, 0.05)
	case "r1-":
		roi.R1 = shiftDistance(roi.R1, -0.05)
	case "w+":
		roi.W = shiftDistance(roi.W, 0.05)
	case "w-":
		roi.W = shiftDistance(roi.W, -0.05)
	case "offset+":
		offset++
	case "offset-":
		offset--
	default:
		return false
	}
	if roi.R0 < 0 || roi.R1 <= roi.R0 || roi.W <= 0 {
		return true
	}
	view.roi = roi
	view.offset = offset
	if view.latest != nil {
		scan := view.latest.ScanData
		view.latest = makeScanMessage(scan, roi, view.objdirMode, view.offset)
		view.version++
		close(view.changed)
		view.changed = make(chan struct{})
	}
	return true
}

func (view *scanView) setObjdirMode(mode string) bool {
	if mode != "auto" && mode != "none" && mode != "min" && mode != "max" {
		return false
	}
	view.mu.Lock()
	defer view.mu.Unlock()
	if mode == view.objdirMode {
		return true
	}
	view.objdirMode = mode
	if view.latest != nil {
		view.latest = makeScanMessage(view.latest.ScanData, view.roi, mode, view.offset)
		view.version++
		close(view.changed)
		view.changed = make(chan struct{})
	}
	return true
}

func (view *scanView) next(ctx context.Context, after uint64) (*scanMessage, uint64, error) {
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
	ctx, cancel := context.WithCancel(request.Context())
	defer cancel()
	requests := make(chan struct{}, 1)
	saveResults := make(chan roiSaveResult, 1)
	go func() {
		defer cancel()
		for {
			if err := conn.SetReadDeadline(time.Now().Add(30 * time.Second)); err != nil {
				return
			}
			kind, message, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if kind == websocket.TextMessage {
				if string(message) == "scan" {
					select {
					case requests <- struct{}{}:
						continue
					case <-ctx.Done():
						return
					default:
					}
				} else if string(message) == "save" {
					result := roiSaveResult{Type: "roi-saved"}
					if err := view.saveROI(); err != nil {
						result.Error = err.Error()
					}
					select {
					case saveResults <- result:
					case <-ctx.Done():
						return
					}
					continue
				} else if mode, ok := strings.CutPrefix(string(message), "objdir:"); ok && view.setObjdirMode(mode) {
					continue
				} else if view.adjustROI(string(message)) {
					continue
				}
			}
			conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "invalid scan, ROI, save, or objdir command"), time.Now().Add(time.Second))
			return
		}
	}()
	scans := make(chan *scanMessage)
	go func() {
		defer cancel()
		var version uint64
		for {
			select {
			case <-ctx.Done():
				return
			case <-requests:
			}
			waitCtx, stopWaiting := context.WithTimeout(ctx, 10*time.Second)
			scan, nextVersion, err := view.next(waitCtx, version)
			stopWaiting()
			if err != nil {
				return
			}
			select {
			case scans <- scan:
				version = nextVersion
			case <-ctx.Done():
				return
			}
		}
	}()
	for {
		var message any
		select {
		case <-ctx.Done():
			return
		case message = <-saveResults:
		case message = <-scans:
		}
		if err := conn.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
			return
		}
		if err := conn.WriteJSON(message); err != nil {
			return
		}
	}
}
