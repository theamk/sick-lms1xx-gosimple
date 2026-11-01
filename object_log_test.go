package main

import (
	"bytes"
	"log"
	"strings"
	"testing"
	"time"
)

func TestObjectLoggingTransitions(t *testing.T) {
	var output bytes.Buffer
	objects := objectLogger{logger: log.New(&output, "", 0)}
	start := time.Unix(1000, 0)
	objects.observe(nil, start)
	angle := 12.5
	objects.observe(&angle, start)
	if output.Len() != 0 {
		t.Fatal("object appearance should not be logged")
	}
	angle = -3.25
	objects.observe(&angle, start.Add(500*time.Millisecond))
	angle = 99
	objects.observe(nil, start.Add(1250*time.Millisecond))
	want := "Object ended: duration=1.25s final=-3.25deg initial=12.5deg\n"
	if output.String() != want {
		t.Fatalf("log = %q, want %q", output.String(), want)
	}
	objects.observe(nil, start.Add(2*time.Second))
	if output.String() != want {
		t.Fatal("repeated absence produced duplicate log")
	}
	angle = 0
	objects.observe(&angle, start.Add(3*time.Second))
	if output.String() != want {
		t.Fatal("new zero-degree object appearance was logged")
	}
	angle = 4
	objects.observe(&angle, start.Add(4*time.Second))
	objects.observe(nil, start.Add(5*time.Second))
	want += "Object ended: duration=2s final=4deg initial=0deg\n"
	if output.String() != want {
		t.Fatalf("new object did not reset logging state: %q", output.String())
	}
}

func TestObjectLoggingEveryMinute(t *testing.T) {
	var output bytes.Buffer
	objects := objectLogger{logger: log.New(&output, "", 0)}
	start := time.Unix(1000, 0)
	angle := 10.0
	objects.observe(&angle, start)
	angle = 20
	objects.observe(&angle, start.Add(time.Minute-time.Nanosecond))
	if output.Len() != 0 {
		t.Fatal("progress logged before one minute")
	}
	objects.observe(&angle, start.Add(time.Minute))
	want := "Object ongoing: duration=1m0s current=20deg initial=10deg\n"
	if output.String() != want {
		t.Fatalf("minute log = %q, want %q", output.String(), want)
	}
	objects.observe(&angle, start.Add(time.Minute+time.Second))
	if output.String() != want {
		t.Fatal("progress was logged repeatedly within a minute")
	}
	angle = 30
	objects.observe(&angle, start.Add(2*time.Minute))
	want += "Object ongoing: duration=2m0s current=30deg initial=10deg\n"
	objects.observe(nil, start.Add(2*time.Minute+time.Second))
	want += "Object ended: duration=2m1s final=30deg initial=10deg\n"
	if output.String() != want {
		t.Fatalf("progress/end logs = %q, want %q", output.String(), want)
	}
}

func TestObjectLoggingDelayedScan(t *testing.T) {
	var output bytes.Buffer
	objects := objectLogger{logger: log.New(&output, "", 0)}
	start := time.Unix(1000, 0)
	angle := 1.0
	objects.observe(&angle, start)
	objects.observe(&angle, start.Add(5*time.Minute))
	objects.observe(&angle, start.Add(5*time.Minute+time.Millisecond))
	if strings.Count(output.String(), "Object ongoing:") != 1 {
		t.Fatalf("delayed scans produced catch-up log spam: %q", output.String())
	}
}
