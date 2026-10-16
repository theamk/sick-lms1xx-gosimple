package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

func TestWriteAppInfo(t *testing.T) {
	angle := -7.5
	cases := []struct {
		name string
		scan *scanMessage
		err  error
		want string
	}{
		{"healthy direction", &scanMessage{ScanData: &ScanData{Meta: ScanDataMeta{ScanCounter: 123}}, ObjDir: &angle}, nil, "123\n-7.5\n"},
		{"healthy none", &scanMessage{ScanData: &ScanData{Meta: ScanDataMeta{ScanCounter: 42}}}, nil, "42\nnone\n"},
		{"device error", &scanMessage{ScanData: &ScanData{Meta: ScanDataMeta{DeviceStatus: [2]uint8{1, 2}}}, ObjDir: &angle}, nil, "devicestatus: 01 02\nnone\n"},
		{"read error", nil, errors.New("connection lost\nretry\rfailed"), "error: connection lost retry failed\nnone\n"},
		{"no data", nil, nil, "error: no scan data\nnone\n"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "app-info")
			if err := os.WriteFile(path, []byte("old status with a long trailing message\n123456789\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := writeAppInfo(path, test.scan, test.err); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(path)
			if err != nil || string(got) != test.want {
				t.Fatalf("app-info = %q, error %v; want %q", got, err, test.want)
			}
		})
	}
	if err := writeAppInfo("", nil, errors.New("disabled")); err != nil {
		t.Fatalf("disabled app-info returned error: %v", err)
	}
	if err := writeAppInfo(filepath.Join(t.TempDir(), "missing", "app-info"), nil, nil); err == nil {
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
	go func() { result <- writeAppInfo(path, nil, errors.New("new status")) }()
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
				} else if want := strconv.Itoa(100+previous) + "\n0\n"; err != nil || string(data) != want {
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
			} else if want := strconv.Itoa(100+count/10*10) + "\n0\n"; err != nil || string(data) != want {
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
		} else if readErr != nil || string(data) != "error: LiDAR disconnected\nnone\n" {
			t.Fatalf("read error was not reported immediately: %q, %v", data, readErr)
		}
	}
}
