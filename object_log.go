package main

import (
	"log"
	"time"
)

type objectLogger struct {
	logger     *log.Logger
	active     bool
	started    time.Time
	nextReport time.Time
	initial    float64
	current    float64
}

func (objects *objectLogger) observe(direction *float64, now time.Time) {
	if direction == nil {
		if objects.active {
			objects.logger.Printf("Object ended: duration=%s final=%gdeg initial=%gdeg", now.Sub(objects.started).Round(time.Millisecond), objects.current, objects.initial)
			objects.active = false
		}
		return
	}
	if !objects.active {
		objects.active = true
		objects.started = now
		objects.nextReport = now.Add(time.Minute)
		objects.initial = *direction
		objects.current = *direction
		return
	}
	objects.current = *direction
	if !now.Before(objects.nextReport) {
		objects.logger.Printf("Object ongoing: duration=%s current=%gdeg initial=%gdeg", now.Sub(objects.started).Round(time.Millisecond), objects.current, objects.initial)
		objects.nextReport = now.Add(time.Minute)
	}
}
