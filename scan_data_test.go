package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func sampleTelegrams(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile("sample-telegrams.txt")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func TestParseLMDscandataSamples(t *testing.T) {
	samples := sampleTelegrams(t)
	if len(samples) != 2 {
		t.Fatalf("expected 2 sample telegrams, got %d", len(samples))
	}
	for index, telegram := range samples {
		scan, err := parseLMDscandata(telegram)
		if err != nil {
			t.Fatalf("sample %d: %v", index+1, err)
		}
		meta := scan.Meta
		if meta.CommandType != "sSN" || meta.Version != 1 || meta.DeviceNumber != 1 || meta.SerialNumber != 0xCC2A05 {
			t.Errorf("sample %d: unexpected device header: %+v", index+1, scan)
		}
		if meta.TelegramCounter != uint16(0xF46C+index) || meta.ScanCounter != uint16(0xF46F+index) {
			t.Errorf("sample %d: unexpected counters", index+1)
		}
		if meta.DeviceStatus != [2]uint8{} || meta.DigitalInputs != [2]uint8{} || meta.DigitalOutputs != [2]uint8{7, 0} {
			t.Errorf("sample %d: unexpected status bytes", index+1)
		}
		if meta.ScanFrequencyHz != 50 || meta.MeasurementFrequencyHz != 36000 {
			t.Errorf("sample %d: unexpected frequencies", index+1)
		}
		startupTimes := []uint32{0x9AECCB68, 0x9AED1A1C}
		transmissionTimes := []uint32{0x9AED24F9, 0x9AED73BC}
		if meta.TimeSinceStartupUS != startupTimes[index] || meta.TransmissionTimeUS != transmissionTimes[index] {
			t.Errorf("sample %d: unexpected timestamps", index+1)
		}
		if meta.DeviceName != nil || meta.Timestamp != nil {
			t.Errorf("sample %d: unexpected optional data", index+1)
		}
		if len(scan.OtherChannels) != 0 {
			t.Fatalf("sample %d: unexpected other channels: %+v", index+1, scan.OtherChannels)
		}
		channels := []ScanChannel{scan.DIST1, scan.RSSI1}
		for channelIndex, channel := range channels {
			if channel.ScaleFactor != 1 || channel.ScaleOffset != 0 || channel.StartAngleDegrees != -45 || channel.AngularStepDegrees != 0.5 {
				t.Errorf("sample %d channel %d: unexpected channel metadata", index+1, channelIndex)
			}
			if len(channel.Data) != 541 {
				t.Fatalf("sample %d channel %d: expected 541 samples, got %d", index+1, channelIndex, len(channel.Data))
			}
		}
		if scan.DIST1.Content != "DIST1" || scan.DIST1.Bits != 16 || scan.RSSI1.Content != "RSSI1" || scan.RSSI1.Bits != 8 {
			t.Errorf("sample %d: unexpected channel types", index+1)
		}
		firstDistance := []uint16{0x31B, 0x32F}[index]
		if scan.DIST1.Data[0] != firstDistance {
			t.Errorf("sample %d: unexpected first distance", index+1)
		}
		lastRSSI := []uint16{0x19, 0x1A}[index]
		if scan.RSSI1.Data[540] != lastRSSI {
			t.Errorf("sample %d: unexpected final RSSI", index+1)
		}
		fields := strings.Fields(telegram)
		for channelIndex, offset := range []int{26, 574} {
			for sampleIndex, actual := range channels[channelIndex].Data {
				expected, err := strconv.ParseUint(fields[offset+sampleIndex], 16, 16)
				if err != nil {
					t.Fatal(err)
				}
				if uint64(actual) != expected {
					t.Fatalf("sample %d channel %d value %d: got %X, want %X", index+1, channelIndex, sampleIndex, actual, expected)
				}
			}
		}
	}
}

func TestParseLMDscandataOptionalFields(t *testing.T) {
	fields := strings.Fields(sampleTelegrams(t)[0])
	fields[0] = "sRA"
	fields[21] = "40000000"
	fields[22] = "BF800000"
	fields = append(fields[:len(fields)-5], strings.Fields("0 1 5 LMS1x 0 1 7EA A F C 22 38 F423F 0")...)
	scan, err := parseLMDscandata("\x02" + strings.Join(fields, " \t") + "\x03\n")
	if err != nil {
		t.Fatal(err)
	}
	if scan.Meta.CommandType != "sRA" || scan.Meta.DeviceName == nil || *scan.Meta.DeviceName != "LMS1x" {
		t.Fatalf("unexpected optional name or command type: %+v", scan)
	}
	wantTime := &ScanTimestamp{Year: 2026, Month: 10, Day: 15, Hour: 12, Minute: 34, Second: 56, Microsecond: 999999}
	if !reflect.DeepEqual(scan.Meta.Timestamp, wantTime) {
		t.Errorf("timestamp = %+v, want %+v", scan.Meta.Timestamp, wantTime)
	}
	if scan.DIST1.ScaleFactor != 2 || scan.DIST1.ScaleOffset != -1 {
		t.Errorf("unexpected IEEE-754 scale values: %+v", scan.DIST1)
	}
}

func TestParseLMDscandataChannelSelection(t *testing.T) {
	header := strings.Join(strings.Fields(sampleTelegrams(t)[0])[:19], " ")
	cases := []struct {
		name     string
		channels string
		dist     ScanChannel
		rssi     ScanChannel
		others   []ScanChannel
	}{
		{name: "no channels", channels: "0 0"},
		{
			name: "duplicates and other channels",
			channels: "3 DIST1 3F800000 0 0 1 1 11 DIST1 3F800000 0 0 1 1 12 DIST2 3F800000 0 0 1 1 13 " +
				"3 RSSI1 3F800000 0 0 1 1 21 RSSI1 3F800000 0 0 1 1 22 RSSI2 3F800000 0 0 1 1 23",
			dist: ScanChannel{Content: "DIST1", Bits: 16, ScaleFactor: 1, AngularStepDegrees: 0.0001, Data: []uint16{0x11}},
			rssi: ScanChannel{Content: "RSSI1", Bits: 8, ScaleFactor: 1, AngularStepDegrees: 0.0001, Data: []uint16{0x21}},
			others: []ScanChannel{
				{Content: "DIST1", Bits: 16, ScaleFactor: 1, AngularStepDegrees: 0.0001, Data: []uint16{0x12}},
				{Content: "DIST2", Bits: 16, ScaleFactor: 1, AngularStepDegrees: 0.0001, Data: []uint16{0x13}},
				{Content: "RSSI1", Bits: 8, ScaleFactor: 1, AngularStepDegrees: 0.0001, Data: []uint16{0x22}},
				{Content: "RSSI2", Bits: 8, ScaleFactor: 1, AngularStepDegrees: 0.0001, Data: []uint16{0x23}},
			},
		},
		{
			name:     "first RSSI1 across bit widths",
			channels: "1 RSSI1 3F800000 0 0 1 0 1 RSSI1 3F800000 0 0 1 1 42",
			rssi:     ScanChannel{Content: "RSSI1", Bits: 16, ScaleFactor: 1, AngularStepDegrees: 0.0001, Data: []uint16{}},
			others: []ScanChannel{
				{Content: "RSSI1", Bits: 8, ScaleFactor: 1, AngularStepDegrees: 0.0001, Data: []uint16{0x42}},
			},
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			scan, err := parseLMDscandata(header + " " + test.channels + " 0 0 0 0 0")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(scan.DIST1, test.dist) || !reflect.DeepEqual(scan.RSSI1, test.rssi) || !reflect.DeepEqual(scan.OtherChannels, test.others) {
				t.Fatalf("unexpected channel selection: %+v", scan)
			}
		})
	}
}

func TestParseLMDscandataInvalid(t *testing.T) {
	sample := sampleTelegrams(t)[0]
	cases := []struct {
		name  string
		field int
		value string
		want  string
	}{
		{"wrong command", 0, "sEA", "expected sSN or sRA"},
		{"bad hex", 2, "ZZ", "invalid version"},
		{"overflow", 2, "10000", "invalid version"},
		{"encoder", 18, "1", "encoder data is not supported"},
		{"channel count", 19, "FFFF", "truncated 16-bit channel headers"},
		{"scale", 21, "invalid", "invalid scale factor"},
		{"data count", 25, "FFFF", "truncated channel DIST1"},
		{"16-bit sample", 26, "10000", "invalid channel DIST1 sample"},
		{"8-bit sample", 574, "100", "invalid channel RSSI1 sample"},
		{"name flag", 1116, "2", "invalid device name presence flag"},
		{"time flag", 1118, "2", "invalid timestamp presence flag"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			fields := strings.Fields(sample)
			fields[test.field] = test.value
			scan, err := parseLMDscandata(strings.Join(fields, " "))
			if err == nil || !strings.Contains(err.Error(), test.want) || scan != nil {
				t.Fatalf("got scan %v, error %v; want error containing %q", scan, err, test.want)
			}
		})
	}
	fields := strings.Fields(sample)
	for length := 0; length < len(fields); length++ {
		if _, err := parseLMDscandata(strings.Join(fields[:length], " ")); err == nil {
			t.Fatalf("accepted telegram truncated to %d fields", length)
		}
	}
	if _, err := parseLMDscandata(sample + " 0"); err == nil {
		t.Fatal("accepted unexpected trailing fields")
	}
}

func TestReadScanData(t *testing.T) {
	samples := sampleTelegrams(t)
	stream := "invalid\x03\x02sEA LMDscandata 1\x03"
	for _, sample := range samples {
		stream += "\x02" + sample + "\x03"
	}
	lidar := &SickLMS1xx{reader: bufio.NewReader(strings.NewReader(stream))}
	for index, sample := range samples {
		want, err := parseLMDscandata(sample)
		if err != nil {
			t.Fatal(err)
		}
		scan, err := lidar.readScanData()
		if err != nil {
			t.Fatalf("sample %d: %v", index+1, err)
		}
		if !reflect.DeepEqual(scan, want) {
			t.Errorf("sample %d: reader returned unexpected scan data", index+1)
		}
	}
	if scan, err := lidar.readScanData(); scan != nil || !errors.Is(err, io.EOF) {
		t.Fatalf("expected nil scan and EOF, got %v, %v", scan, err)
	}
}

func TestReadScanDataParseError(t *testing.T) {
	lidar := &SickLMS1xx{reader: bufio.NewReader(strings.NewReader("\x02sSN LMDscandata invalid\x03"))}
	if scan, err := lidar.readScanData(); scan != nil || err == nil || !strings.Contains(err.Error(), "invalid version") {
		t.Fatalf("expected nil scan and parse error, got %v, %v", scan, err)
	}
}

func TestFileReplayLoops(t *testing.T) {
	replay, err := newFileReplay(context.Background(), "sample-telegrams.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer replay.Close()
	samples := sampleTelegrams(t)
	for index := 0; index < len(samples)*2+1; index++ {
		want, err := parseLMDscandata(samples[index%len(samples)])
		if err != nil {
			t.Fatal(err)
		}
		before := time.Now()
		scan, err := replay.readScanData()
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(scan, want) {
			t.Fatalf("scan %d did not match replay order", index)
		}
		if replay.nextRead.Before(before.Add(20 * time.Millisecond)) {
			t.Fatal("replay did not schedule the next scan")
		}
		replay.nextRead = time.Time{}
	}
}

func TestFileReplayInput(t *testing.T) {
	sample := sampleTelegrams(t)[0]
	cases := []struct {
		name    string
		content string
		wantErr string
	}{
		{"no trailing newline", sample, ""},
		{"framed and non-scan lines", "\n\x02sEA LMDscandata 1\x03\r\n\x02" + sample + "\x03\r\n", ""},
		{"empty", "", "no scan telegrams"},
		{"non-scan only", "\nsEA LMDscandata 1\n", "no scan telegrams"},
		{"invalid scan", "sSN LMDscandata invalid\n", "parse replay line 1"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "telegrams.txt")
			if err := os.WriteFile(path, []byte(test.content), 0600); err != nil {
				t.Fatal(err)
			}
			replay, err := newFileReplay(context.Background(), path)
			if err != nil {
				t.Fatal(err)
			}
			defer replay.Close()
			for index := 0; index < 2; index++ {
				scan, err := replay.readScanData()
				if test.wantErr != "" {
					if err == nil || !strings.Contains(err.Error(), test.wantErr) {
						t.Fatalf("expected %q, got %v", test.wantErr, err)
					}
					return
				}
				if err != nil || scan == nil || scan.Meta.ScanCounter != 0xF46F {
					t.Fatalf("unexpected replay scan: %v, error: %v", scan, err)
				}
				replay.nextRead = time.Time{}
			}
		})
	}
}

func TestFileReplayCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	replay, err := newFileReplay(ctx, "sample-telegrams.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer replay.Close()
	replay.nextRead = time.Now().Add(time.Hour)
	result := make(chan error, 1)
	go func() {
		_, err := replay.readScanData()
		result <- err
	}()
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected cancellation, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("replay did not stop on cancellation")
	}
}
