package main

import (
	"bytes"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestObjdirSocketRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "objdir")
	sender, err := newObjdirSender(path)
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	var logs bytes.Buffer
	sender.logger = log.New(&logs, "", 0)
	sender.send(nil, 0)
	sender.send(nil, 0)
	if sender.status != "not found" || strings.Count(logs.String(), "\n") != 1 {
		t.Fatalf("unexpected missing receiver status/logs: %q, %q", sender.status, logs.String())
	}
	receiver, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: "@" + path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { receiver.Close() }()
	read := func(want string) {
		t.Helper()
		if err := receiver.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		buffer := make([]byte, 256)
		count, _, err := receiver.ReadFromUnix(buffer)
		if err != nil || string(buffer[:count]) != want {
			t.Fatalf("datagram = %q, error %v; want %q", buffer[:count], err, want)
		}
	}
	sender.send(nil, 0)
	read("{\"objdir\":null,\"offset\":0}\n")
	angle := -7.5
	sender.send(&angle, 2.5)
	read("{\"objdir\":-7.5,\"offset\":2.5}\n")
	if sender.status != "ok" || strings.Count(logs.String(), "\n") != 2 {
		t.Fatalf("unexpected recovery status/logs: %q, %q", sender.status, logs.String())
	}
	if err := receiver.Close(); err != nil {
		t.Fatal(err)
	}
	sender.send(nil, 0)
	sender.send(nil, 0)
	if sender.status != "not found" || strings.Count(logs.String(), "\n") != 3 {
		t.Fatalf("unexpected receiver-loss status/logs: %q, %q", sender.status, logs.String())
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("abstract socket created a filesystem entry: %v", err)
	}
	receiver, err = net.ListenUnixgram("unixgram", &net.UnixAddr{Name: "@" + path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	angle = 0
	sender.send(&angle, 0)
	read("{\"objdir\":0,\"offset\":0}\n")
	if sender.status != "ok" || strings.Count(logs.String(), "\n") != 4 {
		t.Fatalf("unexpected restart status/logs: %q, %q", sender.status, logs.String())
	}
}

func TestObjdirSocketFullQueue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "objdir")
	receiver, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: "@" + path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Close()
	sender, err := newObjdirSender(path)
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	var logs bytes.Buffer
	sender.logger = log.New(&logs, "", 0)
	for index := 0; index < 4096 && sender.status != "receiver busy"; index++ {
		sender.send(nil, 0)
	}
	if sender.status != "receiver busy" {
		t.Fatalf("expected a full receiver queue, got %q", sender.status)
	}
	before := logs.String()
	for index := 0; index < 10; index++ {
		sender.send(nil, 0)
	}
	if logs.String() != before {
		t.Fatal("repeated queue-full errors produced repeated logs")
	}
	if err := receiver.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, 256)
	if _, _, err := receiver.ReadFromUnix(buffer); err != nil {
		t.Fatal(err)
	}
	sender.send(nil, 0)
	if sender.status != "ok" {
		t.Fatalf("did not recover after queue drained: %q", sender.status)
	}
}

func TestStreamSendsObjdirEveryFrame(t *testing.T) {
	path := filepath.Join(t.TempDir(), "objdir")
	receiver, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: "@" + path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Close()
	source := &appInfoTestSource{read: func(frame int) (*ScanData, error) {
		data := []uint16{1000, 1000, 1000}
		if frame == 2 {
			data = data[:2]
		}
		return &ScanData{DIST1: ScanChannel{ScaleFactor: 1, StartAngleDegrees: 89, AngularStepDegrees: 1, Data: data}}, nil
	}}
	view := newScanView(ROI{Theta: 90, R0: 0.5, R1: 2, W: 1})
	view.offset = -3.5
	if err := streamScans(source, view, 3, false, "", path); err != nil {
		t.Fatal(err)
	}
	if err := receiver.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"{\"objdir\":0,\"offset\":-3.5}\n", "{\"objdir\":null,\"offset\":-3.5}\n", "{\"objdir\":0,\"offset\":-3.5}\n"} {
		buffer := make([]byte, 256)
		count, _, err := receiver.ReadFromUnix(buffer)
		if err != nil || string(buffer[:count]) != want {
			t.Fatalf("datagram = %q, error %v; want %q", buffer[:count], err, want)
		}
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if err := streamScans(source, view, 3, false, "", missing); err != nil {
		t.Fatalf("missing receiver stopped scan stream: %v", err)
	}
	disabled, err := newObjdirSender("")
	if err != nil || disabled != nil {
		t.Fatalf("disabled sender = %v, error %v", disabled, err)
	}
	disabled.send(nil, 0)
	if err := disabled.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestObjdirAbstractName(t *testing.T) {
	for _, name := range []string{"/lms1xx/objdir", "@/lms1xx/objdir", "\x00/lms1xx/objdir"} {
		sender, err := newObjdirSender(name)
		if err != nil {
			t.Fatal(err)
		}
		want := name
		if name == "/lms1xx/objdir" {
			want = "@" + name
		}
		if sender.address.Name != want {
			t.Errorf("name %q became %q, want %q", name, sender.address.Name, want)
		}
		if err := sender.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
