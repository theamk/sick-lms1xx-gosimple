package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestScanPage(t *testing.T) {
	response := httptest.NewRecorder()
	newScanView().handler().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("unexpected page response: %d %v", response.Code, response.Header())
	}
	if !strings.Contains(response.Body.String(), "new WebSocket") {
		t.Fatal("scan page does not open a WebSocket")
	}
}

func TestScanWebSocketPull(t *testing.T) {
	view := newScanView()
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
	if _, _, err := newScanView().next(ctx, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context cancellation, got %v", err)
	}
}

func TestScanWebSocketOrigin(t *testing.T) {
	server := httptest.NewServer(newScanView().handler())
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
