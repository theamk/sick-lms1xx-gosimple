package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestScanPage(t *testing.T) {
	response := httptest.NewRecorder()
	newScanView(ROI{}).handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("unexpected page response: %d %v", response.Code, response.Header())
	}
	if !strings.Contains(response.Body.String(), "new WebSocket") {
		t.Fatal("scan page does not open a WebSocket")
	}
}

func TestScanWebSocketPull(t *testing.T) {
	view := newScanView(ROI{})
	server := httptest.NewServer(view.handler())
	defer server.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	type result struct {
		scan ScanData
		err  error
	}
	received := make(chan result, 1)
	read := func() {
		var scan ScanData
		err := conn.ReadJSON(&scan)
		received <- result{scan: scan, err: err}
	}
	assertWaiting := func() {
		t.Helper()
		select {
		case message := <-received:
			t.Fatalf("unsolicited or repeated scan: %+v, error: %v", message.scan, message.err)
		case <-time.After(30 * time.Millisecond):
		}
	}
	request := func() {
		t.Helper()
		if err := conn.WriteMessage(websocket.TextMessage, []byte("scan")); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(counter uint16) {
		t.Helper()
		select {
		case message := <-received:
			if message.err != nil || message.scan.Meta.ScanCounter != counter {
				t.Fatalf("expected scan %d, got %+v, error: %v", counter, message.scan, message.err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for scan response")
		}
	}

	view.publish(&ScanData{Meta: ScanDataMeta{ScanCounter: 1}})
	go read()
	assertWaiting()
	request()
	expect(1)

	view.publish(&ScanData{Meta: ScanDataMeta{ScanCounter: 2}})
	view.publish(&ScanData{Meta: ScanDataMeta{ScanCounter: 3}})
	go read()
	assertWaiting()
	request()
	expect(3)

	go read()
	request()
	assertWaiting()
	view.publish(&ScanData{Meta: ScanDataMeta{ScanCounter: 4}})
	expect(4)
}

func TestScanViewCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := newScanView(ROI{}).next(ctx, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context cancellation, got %v", err)
	}
}

func TestScanWebSocketOrigin(t *testing.T) {
	server := httptest.NewServer(newScanView(ROI{}).handler())
	defer server.Close()
	header := http.Header{"Origin": []string{"https://other.example"}}
	conn, response, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws", header)
	if conn != nil {
		conn.Close()
	}
	if response != nil {
		defer response.Body.Close()
		io.Copy(io.Discard, response.Body)
	}
	if err == nil || response == nil || response.StatusCode != http.StatusForbidden {
		t.Fatalf("expected cross-origin request to be rejected, got response %v, error %v", response, err)
	}
}

func TestROIIndices(t *testing.T) {
	cases := []struct {
		name    string
		roi     ROI
		channel ScanChannel
		want    []int
	}{
		{"rotated", ROI{90, 0.5, 2, 1}, ScanChannel{ScaleFactor: 1, AngularStepDegrees: 90, Data: []uint16{1000, 1000, 1000, 1000}}, []int{1}},
		{"negative angle", ROI{-90, 0.5, 2, 1}, ScanChannel{ScaleFactor: 1, AngularStepDegrees: 90, Data: []uint16{1000, 1000, 1000, 1000}}, []int{3}},
		{"radius edges", ROI{0, 0.5, 2, 1}, ScanChannel{ScaleFactor: 1, Data: []uint16{500, 2000, 499, 2001}}, []int{0, 1}},
		{"width edge", ROI{0, 0, 3, 2}, ScanChannel{ScaleFactor: 1, StartAngleDegrees: 90, Data: []uint16{1000, 1001}}, []int{0}},
		{"rectangle not sector", ROI{0, 0.5, 2, 4}, ScanChannel{ScaleFactor: 1, StartAngleDegrees: 45, Data: []uint16{2500}}, []int{0}},
		{"scaling and reserved values", ROI{0, 1, 2, 1}, ScanChannel{ScaleFactor: 2, ScaleOffset: 500, Data: []uint16{0, 3, 15, 250, 750, 751}}, []int{3, 4}},
		{"no hits", ROI{0, 2, 3, 1}, ScanChannel{ScaleFactor: 1, Data: []uint16{1000}}, []int{}},
		{"missing channel", ROI{0, 1, 2, 1}, ScanChannel{}, []int{}},
		{"nonfinite scale", ROI{0, 1, 2, 1}, ScanChannel{ScaleFactor: float32(math.NaN()), Data: []uint16{1000}}, []int{}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := test.roi.indices(test.channel); !reflect.DeepEqual(got, test.want) {
				t.Fatalf("indices = %v, want %v", got, test.want)
			}
		})
	}
}

func TestObjectDirection(t *testing.T) {
	cases := []struct {
		name    string
		theta   float64
		start   float32
		indices []int
		want    float64
	}{
		{"no readings", 90, 89, nil, 0},
		{"one reading", 90, 89, []int{0}, 0},
		{"two readings", 90, 89, []int{0, 1}, 0},
		{"centered", 90, 89, []int{0, 1, 2}, 0},
		{"median not mean", 90, 87, []int{0, 1, 23}, -2},
		{"even and unsorted", 90, 80, []int{8, 0, 4, 1}, -7.5},
		{"positive offset", 90, 91, []int{0, 1, 2}, 2},
		{"wraparound", 0, 359, []int{0, 1, 2}, 0},
		{"negative angle", -1, 358, []int{0, 1, 2}, 0},
		{"multiple turns", 720, 359, []int{0, 1, 2}, 0},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			roi := ROI{Theta: test.theta}
			got := roi.objectDirection(ScanChannel{StartAngleDegrees: test.start, AngularStepDegrees: 1}, test.indices)
			if len(test.indices) <= 2 {
				if got != nil {
					t.Fatalf("expected no direction, got %v", *got)
				}
			} else if got == nil || math.Abs(*got-test.want) > 1e-9 {
				t.Fatalf("direction = %v, want %v", got, test.want)
			}
		})
	}
}

func TestManualObjectDirection(t *testing.T) {
	channel := ScanChannel{StartAngleDegrees: 89, AngularStepDegrees: 1}
	indices := []int{0, 1, 2}
	roi := ROI{Theta: 90, R0: 1, R1: 3, W: 2}
	for _, test := range []struct {
		mode string
		want float64
	}{{"auto", 0}, {"min", -45}, {"max", 45}} {
		got := roi.directionForMode(test.mode, channel, indices)
		if got == nil || math.Abs(*got-test.want) > 1e-9 {
			t.Fatalf("%s direction = %v, want %v", test.mode, got, test.want)
		}
	}
	if roi.directionForMode("none", channel, indices) != nil {
		t.Fatal("none mode returned an object direction")
	}
	if roi.directionForMode("auto", channel, indices[:2]) != nil {
		t.Fatal("auto mode bypassed the reading-count threshold")
	}
	if got := roi.directionForMode("max", channel, nil); got == nil || math.Abs(*got-45) > 1e-9 {
		t.Fatal("manual mode incorrectly depends on ROI readings")
	}
	roi.R0 = 0
	if got := roi.directionForMode("max", channel, nil); got == nil || *got != 90 {
		t.Fatalf("ROI starting at origin should have a 90-degree limit, got %v", got)
	}
}

func TestObjdirModeRefresh(t *testing.T) {
	view := newScanView(ROI{Theta: 90, R0: 1, R1: 3, W: 2})
	scan := &ScanData{DIST1: ScanChannel{ScaleFactor: 1, StartAngleDegrees: 89, AngularStepDegrees: 1, Data: []uint16{1500, 1500, 1500}}}
	original := view.publish(scan)
	if original.ObjDirMode != "auto" || original.ObjDir == nil || *original.ObjDir != 0 {
		t.Fatal("auto was not the default mode")
	}
	if !view.setObjdirMode("none") || view.latest.ObjDir != nil {
		t.Fatal("none mode did not refresh cached direction")
	}
	if !view.setObjdirMode("max") || view.latest.ObjDir == nil || math.Abs(*view.latest.ObjDir-45) > 1e-9 {
		t.Fatal("max mode did not refresh cached direction")
	}
	view.adjustROI("w+")
	want := math.Atan2(2.05/2, 1) * 180 / math.Pi
	if view.latest.ObjDirMode != "max" || view.latest.ObjDir == nil || math.Abs(*view.latest.ObjDir-want) > 1e-9 {
		t.Fatal("manual angle did not follow ROI edits")
	}
	if got := view.publish(scan); got.ObjDirMode != "max" || got.ObjDir == nil || math.Abs(*got.ObjDir-want) > 1e-9 {
		t.Fatal("new scan lost the selected mode")
	}
	if view.setObjdirMode("invalid") || view.objdirMode != "max" {
		t.Fatal("invalid mode changed server state")
	}
	view.setObjdirMode("auto")
	if view.latest.ObjDir == nil || *view.latest.ObjDir != 0 || original.ObjDirMode != "auto" || *original.ObjDir != 0 {
		t.Fatal("auto mode was not restored or an old message was mutated")
	}
}

func TestWebSocketObjdirModes(t *testing.T) {
	view := newScanView(ROI{Theta: 90, R0: 1, R1: 3, W: 2})
	view.publish(&ScanData{DIST1: ScanChannel{ScaleFactor: 1, StartAngleDegrees: 89, AngularStepDegrees: 1, Data: []uint16{1500, 1500, 1500}}})
	server := httptest.NewServer(view.handler())
	defer server.Close()
	url := "ws" + strings.TrimPrefix(server.URL, "http") + "/ws"
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	request := func(mode string, direction *float64) {
		t.Helper()
		if err := conn.WriteMessage(websocket.TextMessage, []byte("scan")); err != nil {
			t.Fatal(err)
		}
		if err := conn.WriteMessage(websocket.TextMessage, []byte("objdir:"+mode)); err != nil {
			t.Fatal(err)
		}
		var message scanMessage
		if err := conn.ReadJSON(&message); err != nil {
			t.Fatal(err)
		}
		if message.ObjDirMode != mode || (message.ObjDir == nil) != (direction == nil) {
			t.Fatalf("unexpected %s response: %+v", mode, message)
		}
		if direction != nil && math.Abs(*message.ObjDir-*direction) > 1e-9 {
			t.Fatalf("mode %s direction = %v, want %v", mode, *message.ObjDir, *direction)
		}
	}
	zero, minimum, maximum := 0.0, -45.0, 45.0
	request("auto", &zero)
	request("none", nil)
	request("min", &minimum)
	request("max", &maximum)
	request("auto", &zero)
	request("max", &maximum)
	peer, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	if err := peer.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := peer.WriteMessage(websocket.TextMessage, []byte("scan")); err != nil {
		t.Fatal(err)
	}
	var shared scanMessage
	if err := peer.ReadJSON(&shared); err != nil || shared.ObjDirMode != "max" || shared.ObjDir == nil || math.Abs(*shared.ObjDir-45) > 1e-9 {
		t.Fatalf("selected mode was not shared with second client: %+v, %v", shared, err)
	}
}

func TestScanMessageObjectDirection(t *testing.T) {
	view := newScanView(ROI{Theta: 90, R0: 0.5, R1: 2, W: 1})
	view.publish(&ScanData{DIST1: ScanChannel{ScaleFactor: 1, StartAngleDegrees: 89, AngularStepDegrees: 1, Data: []uint16{1000, 1000, 1000, 0}}})
	message, version, err := view.next(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if message.ObjDir == nil || *message.ObjDir != 0 {
		t.Fatalf("expected centered direction, got %v", message.ObjDir)
	}
	view.adjustROI("theta+")
	updated, _, err := view.next(context.Background(), version)
	if err != nil || updated.ObjDir == nil || *updated.ObjDir != -1 {
		t.Fatalf("ROI edit did not update object direction: %+v, %v", updated, err)
	}
	if *message.ObjDir != 0 {
		t.Fatal("ROI edit mutated the previously published direction")
	}
	view.publish(&ScanData{DIST1: ScanChannel{ScaleFactor: 1, StartAngleDegrees: 90, Data: []uint16{1000, 1000, 3}}})
	message, _, err = view.next(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	if message.ObjDir != nil || !strings.Contains(string(data), `"objdir":null`) {
		t.Fatalf("expected explicit null direction for two valid ROI points: %s", data)
	}
}

func TestLoadROI(t *testing.T) {
	validPath := filepath.Join(t.TempDir(), "roi.json")
	if err := os.WriteFile(validPath, []byte(`{"theta":90,"r0":0.5,"r1":2,"w":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	roi, err := loadROI(validPath)
	if err != nil {
		t.Fatal(err)
	}
	if roi != (ROI{Theta: 90, R0: 0.5, R1: 2, W: 1}) {
		t.Fatalf("unexpected ROI: %+v", roi)
	}
	if _, err := loadROI(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("accepted missing ROI configuration")
	}
	for _, content := range []string{
		`{}`, `null`, `{"theta":0,"r0":0,"r1":2}`, `{"theta":0,"r0":-1,"r1":2,"w":1}`,
		`{"theta":0,"r0":2,"r1":2,"w":1}`, `{"theta":0,"r0":0,"r1":2,"w":0}`,
		`{"theta":0,"r0":0,"r1":2,"w":1,"unknown":1}`, `{"theta":0,"r0":0,"r1":2,"w":1} {}`,
	} {
		path := filepath.Join(t.TempDir(), "roi.json")
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadROI(path); err == nil {
			t.Errorf("accepted invalid ROI configuration: %s", content)
		}
	}
}

func TestCalibrationSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "roi.json")
	settings := roiSettings{ROI: ROI{Theta: 90, R0: 0.5, R1: 2, W: 1}, Offset: -3.5}
	if err := saveROISettings(path, settings); err != nil {
		t.Fatal(err)
	}
	loaded, err := loadROISettings(path)
	if err != nil || loaded != settings {
		t.Fatalf("calibration did not round-trip: %+v, %v", loaded, err)
	}
	if err := os.WriteFile(path, []byte(`{"theta":90,"r0":0.5,"r1":2,"w":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	loaded, err = loadROISettings(path)
	if err != nil || loaded.Offset != 0 {
		t.Fatalf("old configuration did not default offset to zero: %+v, %v", loaded, err)
	}
	view := newScanView(settings.ROI)
	view.roiPath = path
	view.offset = settings.Offset
	scan := &ScanData{DIST1: ScanChannel{ScaleFactor: 1, StartAngleDegrees: 89, AngularStepDegrees: 1, Data: []uint16{1000, 1000, 1000}}}
	before := view.publish(scan)
	view.adjustROI("offset+")
	after, _, err := view.next(context.Background(), 0)
	if err != nil || after.Offset != -2.5 || after.ObjDir == nil || *after.ObjDir != 0 || after.ROI != before.ROI {
		t.Fatalf("offset changed objdir/ROI instead of calibration: %+v, %v", after, err)
	}
	if before.Offset != -3.5 {
		t.Fatal("offset edit mutated old scan message")
	}
	view.setObjdirMode("none")
	after = view.publish(scan)
	if after.ObjDir != nil || after.Offset != -2.5 {
		t.Fatal("null objdir lost calibration")
	}
	if err := view.saveROI(); err != nil {
		t.Fatal(err)
	}
	loaded, err = loadROISettings(path)
	if err != nil || loaded.Offset != -2.5 {
		t.Fatalf("Save did not persist edited offset: %+v, %v", loaded, err)
	}
}

func TestScanWebSocketROI(t *testing.T) {
	roi := ROI{Theta: 90, R0: 0.5, R1: 2, W: 1}
	view := newScanView(roi)
	server := httptest.NewServer(view.handler())
	defer server.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]uint16{{1000, 1000, 1000, 1000}, {0, 0, 0, 0}} {
		view.publish(&ScanData{DIST1: ScanChannel{ScaleFactor: 1, AngularStepDegrees: 90, Data: data}})
		if err := conn.WriteMessage(websocket.TextMessage, []byte("scan")); err != nil {
			t.Fatal(err)
		}
		var message scanMessage
		if err := conn.ReadJSON(&message); err != nil {
			t.Fatal(err)
		}
		want := []int{}
		if data[0] != 0 {
			want = []int{1}
		}
		if message.ROI != roi || !reflect.DeepEqual(message.ROIIndices, want) || message.ScanData == nil || !reflect.DeepEqual(message.DIST1.Data, data) {
			t.Fatalf("unexpected ROI WebSocket response: %+v", message)
		}
	}
}

func TestAdjustROI(t *testing.T) {
	initial := ROI{Theta: 90, R0: 0.5, R1: 2, W: 1}
	cases := []struct {
		command string
		want    ROI
	}{
		{"theta+", ROI{91, 0.5, 2, 1}},
		{"theta-", ROI{89, 0.5, 2, 1}},
		{"r0+", ROI{90, 0.55, 2, 1}},
		{"r0-", ROI{90, 0.45, 2, 1}},
		{"r1+", ROI{90, 0.5, 2.05, 1}},
		{"r1-", ROI{90, 0.5, 1.95, 1}},
		{"w+", ROI{90, 0.5, 2, 1.05}},
		{"w-", ROI{90, 0.5, 2, 0.95}},
	}
	for _, test := range cases {
		t.Run(test.command, func(t *testing.T) {
			view := newScanView(initial)
			if !view.adjustROI(test.command) || view.roi != test.want {
				t.Fatalf("ROI = %+v, want %+v", view.roi, test.want)
			}
		})
	}
	for _, command := range []string{"r0-", "r0+", "r1-", "w-"} {
		view := newScanView(ROI{Theta: 90, R0: 0, R1: 0.05, W: 0.05})
		before := view.roi
		if !view.adjustROI(command) || view.roi != before {
			t.Errorf("invalid adjustment %q changed ROI to %+v", command, view.roi)
		}
	}
	if newScanView(initial).adjustROI("theta=100") {
		t.Fatal("accepted unknown ROI command")
	}
	for _, field := range []string{"theta", "r0", "r1", "w"} {
		view := newScanView(initial)
		for index := 0; index < 100; index++ {
			view.adjustROI(field + "+")
			view.adjustROI(field + "-")
		}
		if view.roi != initial {
			t.Fatalf("round-trip %s adjustment drifted: %+v", field, view.roi)
		}
	}
	view := newScanView(ROI{Theta: 0, R0: 0.15, R1: 1, W: 1})
	for index := 0; index < 3; index++ {
		view.adjustROI("r0-")
	}
	if view.roi.R0 != 0 {
		t.Fatalf("expected zero inner radius after three decrements, got %v", view.roi.R0)
	}
}

func TestScanWebSocketAdjustPendingROI(t *testing.T) {
	view := newScanView(ROI{Theta: 0, R0: 0.5, R1: 2, W: 0.05})
	view.publish(&ScanData{DIST1: ScanChannel{ScaleFactor: 1, StartAngleDegrees: 1.5, Data: []uint16{1000}}})
	server := httptest.NewServer(view.handler())
	defer server.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteMessage(websocket.TextMessage, []byte("scan")); err != nil {
		t.Fatal(err)
	}
	var initial scanMessage
	if err := conn.ReadJSON(&initial); err != nil {
		t.Fatal(err)
	}
	if len(initial.ROIIndices) != 0 {
		t.Fatal("point unexpectedly in initial ROI")
	}
	for _, command := range []string{"scan", "theta+"} {
		if err := conn.WriteMessage(websocket.TextMessage, []byte(command)); err != nil {
			t.Fatal(err)
		}
	}
	var updated scanMessage
	if err := conn.ReadJSON(&updated); err != nil {
		t.Fatal(err)
	}
	if updated.ROI.Theta != 1 || !reflect.DeepEqual(updated.ROIIndices, []int{0}) {
		t.Fatalf("ROI adjustment did not refresh pending scan and indices: %+v", updated)
	}
}

func TestConcurrentROIUpdates(t *testing.T) {
	view := newScanView(ROI{Theta: 90, R0: 0.5, R1: 2, W: 1})
	scan := &ScanData{DIST1: ScanChannel{ScaleFactor: 1, AngularStepDegrees: 90, Data: []uint16{1000, 1000, 1000, 1000}}}
	var workers sync.WaitGroup
	workers.Add(2)
	go func() {
		defer workers.Done()
		for index := 0; index < 100; index++ {
			view.publish(scan)
		}
	}()
	go func() {
		defer workers.Done()
		for index := 0; index < 100; index++ {
			view.adjustROI("theta+")
		}
	}()
	workers.Wait()
	message, _, err := view.next(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if message.ROI.Theta != 190 || !reflect.DeepEqual(message.ROIIndices, message.ROI.indices(scan.DIST1)) {
		t.Fatalf("inconsistent ROI update: %+v", message)
	}
}

func TestSaveROI(t *testing.T) {
	path := filepath.Join(t.TempDir(), "roi.json")
	initial := ROI{Theta: 90, R0: 0.5, R1: 2, W: 1}
	if err := saveROI(path, initial); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	want := ROI{Theta: 91, R0: 0.55, R1: 2.05, W: 1.05}
	if err := saveROI(path, want); err != nil {
		t.Fatal(err)
	}
	got, err := loadROI(path)
	if err != nil || got != want {
		t.Fatalf("saved ROI = %+v, error %v; want %+v", got, err, want)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("save changed configuration permissions to %v", info.Mode().Perm())
	}
	if err := saveROI(path, ROI{Theta: math.NaN()}); err == nil {
		t.Fatal("accepted unencodable ROI")
	}
	got, err = loadROI(path)
	if err != nil || got != want {
		t.Fatalf("failed save changed existing configuration: %+v, %v", got, err)
	}
	files, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".roi-*.json"))
	if err != nil || len(files) != 0 {
		t.Fatalf("save left temporary files: %v, %v", files, err)
	}
}

func TestScanWebSocketSaveROI(t *testing.T) {
	for _, fail := range []bool{false, true} {
		name := "success"
		if fail {
			name = "failure"
		}
		t.Run(name, func(t *testing.T) {
			view := newScanView(ROI{Theta: 90, R0: 0.5, R1: 2, W: 1})
			view.roiPath = filepath.Join(t.TempDir(), "roi.json")
			if fail {
				view.roiPath = filepath.Join(view.roiPath, "missing", "roi.json")
			} else if err := saveROI(view.roiPath, view.roi); err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(view.handler())
			defer server.Close()
			conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws", nil)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatal(err)
			}
			for _, command := range []string{"theta+", "r0+", "save"} {
				if err := conn.WriteMessage(websocket.TextMessage, []byte(command)); err != nil {
					t.Fatal(err)
				}
			}
			var result roiSaveResult
			if err := conn.ReadJSON(&result); err != nil {
				t.Fatal(err)
			}
			if result.Type != "roi-saved" || (result.Error != "") != fail {
				t.Fatalf("unexpected save response: %+v", result)
			}
			want := ROI{Theta: 91, R0: 0.55, R1: 2, W: 1}
			if !fail {
				got, err := loadROI(view.roiPath)
				if err != nil || got != want {
					t.Fatalf("save did not persist preceding adjustments: %+v, %v", got, err)
				}
			}
			view.publish(&ScanData{})
			if err := conn.WriteMessage(websocket.TextMessage, []byte("scan")); err != nil {
				t.Fatal(err)
			}
			var scan scanMessage
			if err := conn.ReadJSON(&scan); err != nil || scan.ROI != want {
				t.Fatalf("scan flow did not continue after save: %+v, %v", scan, err)
			}
		})
	}
}

func TestScanWebSocketSaveWhileScanPending(t *testing.T) {
	view := newScanView(ROI{Theta: 90, R0: 0.5, R1: 2, W: 1})
	view.roiPath = filepath.Join(t.TempDir(), "roi.json")
	view.publish(&ScanData{})
	server := httptest.NewServer(view.handler())
	defer server.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteMessage(websocket.TextMessage, []byte("scan")); err != nil {
		t.Fatal(err)
	}
	var scan scanMessage
	if err := conn.ReadJSON(&scan); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"scan", "save"} {
		if err := conn.WriteMessage(websocket.TextMessage, []byte(command)); err != nil {
			t.Fatal(err)
		}
	}
	var result roiSaveResult
	if err := conn.ReadJSON(&result); err != nil || result.Type != "roi-saved" || result.Error != "" {
		t.Fatalf("save did not complete while scan pending: %+v, %v", result, err)
	}
	view.publish(&ScanData{Meta: ScanDataMeta{ScanCounter: 2}})
	if err := conn.ReadJSON(&scan); err != nil || scan.Meta.ScanCounter != 2 {
		t.Fatalf("pending scan was lost after saving: %+v, %v", scan, err)
	}
}
