package main

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
)

type ROI struct {
	Theta float64 `json:"theta"`
	R0    float64 `json:"r0"`
	R1    float64 `json:"r1"`
	W     float64 `json:"w"`
}

type roiSettings struct {
	ROI
	Offset float64 `json:"offset"`
}

func loadROI(path string) (ROI, error) {
	settings, err := loadROISettings(path)
	return settings.ROI, err
}

func loadROISettings(path string) (roiSettings, error) {
	file, err := os.Open(path)
	if err != nil {
		return roiSettings{}, fmt.Errorf("open ROI configuration: %w", err)
	}
	defer file.Close()
	var config struct {
		Theta  *float64 `json:"theta"`
		R0     *float64 `json:"r0"`
		R1     *float64 `json:"r1"`
		W      *float64 `json:"w"`
		Offset float64  `json:"offset"`
	}
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		return roiSettings{}, fmt.Errorf("decode ROI configuration: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return roiSettings{}, fmt.Errorf("ROI configuration must contain exactly one JSON object")
	}
	if config.Theta == nil || config.R0 == nil || config.R1 == nil || config.W == nil {
		return roiSettings{}, fmt.Errorf("ROI configuration requires theta (degrees), r0, r1, and w (metres)")
	}
	roi := ROI{Theta: *config.Theta, R0: *config.R0, R1: *config.R1, W: *config.W}
	if roi.R0 < 0 || roi.R1 <= roi.R0 || roi.W <= 0 {
		return roiSettings{}, fmt.Errorf("ROI requires 0 <= r0 < r1 and w > 0")
	}
	return roiSettings{ROI: roi, Offset: config.Offset}, nil
}

func saveROI(path string, roi ROI) error {
	return saveROISettings(path, roiSettings{ROI: roi})
}

func saveROISettings(path string, settings roiSettings) error {
	data, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return fmt.Errorf("encode ROI configuration: %w", err)
	}
	mode := os.FileMode(0644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect ROI configuration: %w", err)
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".roi-*.json")
	if err != nil {
		return fmt.Errorf("create ROI configuration: %w", err)
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := file.Chmod(mode); err != nil {
		return fmt.Errorf("set ROI configuration permissions: %w", err)
	}
	if _, err := file.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("write ROI configuration: %w", err)
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("flush ROI configuration: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close ROI configuration: %w", err)
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return fmt.Errorf("replace ROI configuration: %w", err)
	}
	return nil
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
		delta := (angle - math.Remainder(roi.Theta, 360)) * math.Pi / 180
		along := metres * math.Cos(delta)
		across := metres * math.Sin(delta)
		const tolerance = 1e-9
		if along >= roi.R0-tolerance && along <= roi.R1+tolerance && math.Abs(across) <= roi.W/2+tolerance {
			indices = append(indices, index)
		}
	}
	return indices
}

func (roi ROI) objectDirection(channel ScanChannel, indices []int) *float64 {
	if len(indices) <= 2 {
		return nil
	}
	angles := make([]float64, len(indices))
	for position, index := range indices {
		angle := float64(channel.StartAngleDegrees) + float64(index)*float64(channel.AngularStepDegrees)
		angles[position] = math.Remainder(angle-roi.Theta, 360)
	}
	slices.Sort(angles)
	middle := len(angles) / 2
	median := angles[middle]
	if len(angles)%2 == 0 {
		median = (angles[middle-1] + angles[middle]) / 2
	}
	return &median
}

func (roi ROI) directionForMode(mode string, channel ScanChannel, indices []int) *float64 {
	switch mode {
	case "none":
		return nil
	case "min", "max":
		angle := math.Atan2(roi.W/2, roi.R0) * 180 / math.Pi
		if mode == "min" {
			angle = -angle
		}
		return &angle
	default:
		return roi.objectDirection(channel, indices)
	}
}
