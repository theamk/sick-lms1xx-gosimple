package main

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestWriteAppInfo(t *testing.T) {
	angle := -7.5
	cases := []struct {
		name       string
		scan       *scanMessage
		err        error
		noReceiver bool
		want       string
	}{
		{"healthy direction", &scanMessage{ScanData: &ScanData{Meta: ScanDataMeta{ScanCounter: 123}}, ObjDir: &angle}, nil, false, "Scan:123 OK\nDir:-7.5deg     -7.5\n"},
		{"healthy none", &scanMessage{ScanData: &ScanData{Meta: ScanDataMeta{ScanCounter: 42}}}, nil, false, "Scan:42 OK\nDir: none\n"},
		{"device error", &scanMessage{ScanData: &ScanData{Meta: ScanDataMeta{DeviceStatus: [2]uint8{1, 2}}}, ObjDir: &angle}, nil, false, "Err:0102\nDir: none\n"},
		{"read error", nil, errors.New("connection lost\nretry\rfailed"), false, "Error           connection lost retry failed\nDir: none\n"},
		{"no data", nil, nil, false, "No scan\nDir: none\n"},
		{"no receiver", &scanMessage{ScanData: &ScanData{Meta: ScanDataMeta{ScanCounter: 65535}}, ObjDir: &angle}, nil, true, "S:65535 no-recv\nDir:-7.5deg     -7.5\n"},
		{"device and receiver errors", &scanMessage{ScanData: &ScanData{Meta: ScanDataMeta{DeviceStatus: [2]uint8{1, 255}}}}, nil, true, "Err:01FF no-recv\nDir: none\n"},
		{"read and receiver errors", nil, errors.New("LiDAR disconnected"), true, "Error no-recv   LiDAR disconnected\nDir: none\n"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "app-info")
			if err := os.WriteFile(path, []byte("old status with a long trailing message\n123456789\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := writeAppInfo(path, test.scan, test.err, test.noReceiver); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(path)
			if err != nil || string(got) != test.want {
				t.Fatalf("app-info = %q, error %v; want %q", got, err, test.want)
			}
		})
	}
	if err := writeAppInfo("", nil, errors.New("disabled"), true); err != nil {
		t.Fatalf("disabled app-info returned error: %v", err)
	}
	if err := writeAppInfo(filepath.Join(t.TempDir(), "missing", "app-info"), nil, nil, false); err == nil {
		t.Fatal("expected failure for an inaccessible app-info path")
	}
}

func TestAppInfoLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app-info")
	if err := os.WriteFile(path, []byte("old\nnone\n"), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_SH); err != nil {
		t.Fatal(err)
	}
	defer syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	result := make(chan error, 1)
	go func() { result <- writeAppInfo(path, nil, errors.New("new status"), false) }()
	select {
	case err := <-result:
		t.Fatalf("writer did not wait for reader lock: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "old\nnone\n" {
		t.Fatalf("writer modified file before acquiring lock: %q, %v", data, err)
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("writer did not proceed after reader released lock")
	}
}

type appInfoTestSource struct {
	reads int
	read  func(int) (*ScanData, error)
}

func (source *appInfoTestSource) readScanData() (*ScanData, error) {
	source.reads++
	return source.read(source.reads)
}

func (source *appInfoTestSource) Close() error { return nil }

func TestAppInfoEveryTenthScan(t *testing.T) {
	for _, count := range []int{9, 10, 19, 20, 21} {
		t.Run(strconv.Itoa(count), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "app-info")
			source := &appInfoTestSource{read: func(frame int) (*ScanData, error) {
				data, err := os.ReadFile(path)
				previous := (frame - 1) / 10 * 10
				if previous == 0 {
					if !os.IsNotExist(err) {
						t.Fatalf("app-info created before tenth scan: %q, %v", data, err)
					}
				} else if want := "Scan:" + strconv.Itoa(100+previous) + " OK\nDir:+0.0deg     0\n"; err != nil || string(data) != want {
					t.Fatalf("unexpected update before frame %d: %q, %v; want %q", frame, data, err, want)
				}
				return &ScanData{
					Meta:  ScanDataMeta{ScanCounter: uint16(100 + frame)},
					DIST1: ScanChannel{ScaleFactor: 1, StartAngleDegrees: 89, AngularStepDegrees: 1, Data: []uint16{1000, 1000, 1000}},
				}, nil
			}}
			view := newScanView(ROI{Theta: 90, R0: 0.5, R1: 2, W: 1})
			if err := streamScans(source, view, count, false, path, ""); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if count < 10 {
				if !os.IsNotExist(err) {
					t.Fatalf("unexpected file after %d frames: %q, %v", count, data, err)
				}
			} else if want := "Scan:" + strconv.Itoa(100+count/10*10) + " OK\nDir:+0.0deg     0\n"; err != nil || string(data) != want {
				t.Fatalf("app-info = %q, error %v; want %q", data, err, want)
			}
		})
	}
}

func TestAppInfoReadFailure(t *testing.T) {
	for _, sourceErr := range []error{errors.New("LiDAR disconnected"), context.Canceled} {
		path := filepath.Join(t.TempDir(), "app-info")
		source := &appInfoTestSource{read: func(int) (*ScanData, error) { return nil, sourceErr }}
		err := streamScans(source, newScanView(ROI{}), -1, false, path, "")
		if !errors.Is(err, sourceErr) {
			t.Fatalf("lost source error: %v", err)
		}
		data, readErr := os.ReadFile(path)
		if errors.Is(sourceErr, context.Canceled) {
			if !os.IsNotExist(readErr) {
				t.Fatalf("normal cancellation created an error entry: %q, %v", data, readErr)
			}
		} else if readErr != nil || string(data) != "Error           LiDAR disconnected\nDir: none\n" {
			t.Fatalf("read error was not reported immediately: %q, %v", data, readErr)
		}
	}
}

func TestAppInfoSocketFailureRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app-info")
	socket := filepath.Join(t.TempDir(), "objdir")
	source := &appInfoTestSource{read: func(frame int) (*ScanData, error) {
		return &ScanData{Meta: ScanDataMeta{ScanCounter: uint16(frame)}}, nil
	}}
	view := newScanView(ROI{})
	if err := streamScans(source, view, 10, false, path, socket); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "S:10 no-recv\nDir: none\n" {
		t.Fatalf("failed send was not reflected in app-info: %q, %v", data, err)
	}
	receiver, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: "@" + socket, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Close()
	if err := streamScans(source, view, 10, false, path, socket); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(path)
	if err != nil || string(data) != "Scan:20 OK\nDir: none\n" {
		t.Fatalf("successful send did not clear no-recv: %q, %v", data, err)
	}
}

func TestAppInfoDisplayPrecision(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app-info")
	angle := 17.23456789
	scan := &scanMessage{ScanData: &ScanData{Meta: ScanDataMeta{ScanCounter: 65535}}, ObjDir: &angle}
	if err := writeAppInfo(path, scan, nil, true); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(lines) != 2 || len(lines[0]) > 16 || lines[1][:16] != "Dir:+17.2deg    " || lines[1][16:] != "17.23456789" {
		t.Fatalf("compact display or full precision lost: %q", data)
	}
}
