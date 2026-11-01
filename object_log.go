package main

import (
	"log"
	"time"
)

type objectLogger struct {
	logger      *log.Logger
	active      bool
	started     time.Time
	nextReport  time.Time
	initial     float64
	current     float64
	absentSince time.Time
	lastEnded   time.Time
	idleTime    string
}

func (objects *objectLogger) observe(direction *float64, now time.Time) {
	if objects.active && !objects.absentSince.IsZero() && now.Sub(objects.absentSince) >= 500*time.Millisecond {
		objects.logger.Printf("Object ended: duration=%s final=%gdeg initial=%gdeg idle_time=%s", objects.absentSince.Sub(objects.started).Round(time.Millisecond), objects.current, objects.initial, objects.idleTime)
		objects.lastEnded = objects.absentSince
		objects.active = false
		objects.absentSince = time.Time{}
	}
	if direction == nil {
		if objects.active && objects.absentSince.IsZero() {
			objects.absentSince = now
		}
		return
	}
	if !objects.active {
		objects.active = true
		objects.started = now
		objects.nextReport = now.Add(time.Minute)
		objects.initial = *direction
		objects.current = *direction
		objects.idleTime = "none"
		if !objects.lastEnded.IsZero() {
			objects.idleTime = now.Sub(objects.lastEnded).Round(time.Millisecond).String()
		}
		return
	}
	objects.absentSince = time.Time{}
	objects.current = *direction
	if !now.Before(objects.nextReport) {
		objects.logger.Printf("Object ongoing: duration=%s current=%gdeg initial=%gdeg idle_time=%s", now.Sub(objects.started).Round(time.Millisecond), objects.current, objects.initial, objects.idleTime)
		objects.nextReport = now.Add(time.Minute)
	}
}
