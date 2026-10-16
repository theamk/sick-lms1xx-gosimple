package main

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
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

func TestLoadROI(t *testing.T) {
	validPath := filepath.Join(t.TempDir(), "roi.json")
	if err := os.WriteFile(validPath, []byte(`{"center_angle":90,"r0":0.5,"r1":2,"w":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	roi, err := loadROI(validPath)
	if err != nil {
		t.Fatal(err)
	}
	if roi != (ROI{CenterAngle: 90, R0: 0.5, R1: 2, W: 1}) {
		t.Fatalf("unexpected ROI: %+v", roi)
	}
	if _, err := loadROI(filepath.Join(t.TempDir(), "missing.json")); err == nil {
		t.Fatal("accepted missing ROI configuration")
	}
	for _, content := range []string{
		`{}`, `null`, `{"center_angle":0,"r0":0,"r1":2}`, `{"center_angle":0,"r0":-1,"r1":2,"w":1}`,
		`{"center_angle":0,"r0":2,"r1":2,"w":1}`, `{"center_angle":0,"r0":0,"r1":2,"w":0}`,
		`{"center_angle":0,"r0":0,"r1":2,"w":1,"unknown":1}`, `{"center_angle":0,"r0":0,"r1":2,"w":1} {}`,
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

func TestScanWebSocketROI(t *testing.T) {
	roi := ROI{CenterAngle: 90, R0: 0.5, R1: 2, W: 1}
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
