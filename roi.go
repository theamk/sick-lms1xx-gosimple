package main

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
)

type ROI struct {
	CenterAngle float64 `json:"center_angle"`
	R0          float64 `json:"r0"`
	R1          float64 `json:"r1"`
	W           float64 `json:"w"`
}

func loadROI(path string) (ROI, error) {
	file, err := os.Open(path)
	if err != nil {
		return ROI{}, fmt.Errorf("open ROI configuration: %w", err)
	}
	defer file.Close()
	var config struct {
		CenterAngle *float64 `json:"center_angle"`
		R0          *float64 `json:"r0"`
		R1          *float64 `json:"r1"`
		W           *float64 `json:"w"`
	}
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		return ROI{}, fmt.Errorf("decode ROI configuration: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return ROI{}, fmt.Errorf("ROI configuration must contain exactly one JSON object")
	}
	if config.CenterAngle == nil || config.R0 == nil || config.R1 == nil || config.W == nil {
		return ROI{}, fmt.Errorf("ROI configuration requires center_angle (degrees), r0, r1, and w (metres)")
	}
	roi := ROI{CenterAngle: *config.CenterAngle, R0: *config.R0, R1: *config.R1, W: *config.W}
	if roi.R0 < 0 || roi.R1 <= roi.R0 || roi.W <= 0 {
		return ROI{}, fmt.Errorf("ROI requires 0 <= r0 < r1 and w > 0")
	}
	return roi, nil
}

func (roi ROI) indices(channel ScanChannel) []int {
	indices := make([]int, 0)
	for index, raw := range channel.Data {
		if raw < 16 {
			continue
		}
		metres := (float64(raw)*float64(channel.ScaleFactor) + float64(channel.ScaleOffset)) / 1000
		if metres <= 0 || math.IsNaN(metres) || math.IsInf(metres, 0) {
			continue
		}
		angle := float64(channel.StartAngleDegrees) + float64(index)*float64(channel.AngularStepDegrees)
		delta := (angle - math.Remainder(roi.CenterAngle, 360)) * math.Pi / 180
		along := metres * math.Cos(delta)
		across := metres * math.Sin(delta)
		const tolerance = 1e-9
		if along >= roi.R0-tolerance && along <= roi.R1+tolerance && math.Abs(across) <= roi.W/2+tolerance {
			indices = append(indices, index)
		}
	}
	return indices
}
