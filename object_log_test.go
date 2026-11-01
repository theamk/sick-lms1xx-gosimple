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
	if output.Len() != 0 {
		t.Fatal("object ended before debounce confirmation")
	}
	objects.observe(nil, start.Add(1750*time.Millisecond))
	want := "Object ended: duration=1.25s final=-3.25deg initial=12.5deg idle_time=none\n"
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
	objects.observe(nil, start.Add(5500*time.Millisecond))
	want += "Object ended: duration=2s final=4deg initial=0deg idle_time=1.75s\n"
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
	want := "Object ongoing: duration=1m0s current=20deg initial=10deg idle_time=none\n"
	if output.String() != want {
		t.Fatalf("minute log = %q, want %q", output.String(), want)
	}
	objects.observe(&angle, start.Add(time.Minute+time.Second))
	if output.String() != want {
		t.Fatal("progress was logged repeatedly within a minute")
	}
	angle = 30
	objects.observe(&angle, start.Add(2*time.Minute))
	want += "Object ongoing: duration=2m0s current=30deg initial=10deg idle_time=none\n"
	objects.observe(nil, start.Add(2*time.Minute+time.Second))
	objects.observe(nil, start.Add(2*time.Minute+1500*time.Millisecond))
	want += "Object ended: duration=2m1s final=30deg initial=10deg idle_time=none\n"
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

func TestObjectLoggingDebounce(t *testing.T) {
	var output bytes.Buffer
	objects := objectLogger{logger: log.New(&output, "", 0)}
	start := time.Unix(1000, 0)
	angle := 10.0
	objects.observe(&angle, start)
	objects.observe(nil, start.Add(time.Second))
	angle = 20
	objects.observe(&angle, start.Add(1499*time.Millisecond))
	if output.Len() != 0 || objects.initial != 10 || objects.started != start {
		t.Fatal("brief null gap split the object")
	}
	objects.observe(nil, start.Add(2*time.Second))
	objects.observe(nil, start.Add(2499*time.Millisecond))
	if output.Len() != 0 {
		t.Fatal("ending logged before 0.5 seconds of continuous null")
	}
	objects.observe(nil, start.Add(2500*time.Millisecond))
	want := "Object ended: duration=2s final=20deg initial=10deg idle_time=none\n"
	if output.String() != want {
		t.Fatalf("debounced ending = %q, want %q", output.String(), want)
	}
	objects.observe(nil, start.Add(3*time.Second))
	if output.String() != want {
		t.Fatal("confirmed ending was logged twice")
	}
}

func TestObjectLoggingResumeAfterDebounce(t *testing.T) {
	var output bytes.Buffer
	objects := objectLogger{logger: log.New(&output, "", 0)}
	start := time.Unix(1000, 0)
	angle := 10.0
	objects.observe(&angle, start)
	objects.observe(nil, start.Add(time.Second))
	angle = 30
	objects.observe(&angle, start.Add(1500*time.Millisecond))
	if objects.initial != 30 || objects.started != start.Add(1500*time.Millisecond) || objects.idleTime != "500ms" {
		t.Fatal("new object after debounce did not reset start/idle state")
	}
	want := "Object ended: duration=1s final=10deg initial=10deg idle_time=none\n"
	if output.String() != want {
		t.Fatalf("previous object was not logged: %q", output.String())
	}
	angle = 40
	objects.observe(&angle, start.Add(time.Minute+1500*time.Millisecond))
	want += "Object ongoing: duration=1m0s current=40deg initial=30deg idle_time=500ms\n"
	if output.String() != want {
		t.Fatalf("ongoing log did not include idle time: %q", output.String())
	}
}
