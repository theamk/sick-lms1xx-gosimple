package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

type servoConfig struct {
	maxAngle    float64
	angleScale  float64
	minPulse    int
	centerPulse int
	maxPulse    int
	returnSpeed float64
	timeout     time.Duration
}

func (config servoConfig) validate() error {
	if config.maxAngle <= 0 || math.IsNaN(config.maxAngle) || math.IsInf(config.maxAngle, 0) {
		return fmt.Errorf("max-angle must be finite and positive")
	}
	if math.IsNaN(config.angleScale) || math.IsInf(config.angleScale, 0) {
		return fmt.Errorf("scale-angle must be finite")
	}
	if config.minPulse <= 0 || config.minPulse >= config.centerPulse || config.centerPulse >= config.maxPulse || config.maxPulse >= 20000 {
		return fmt.Errorf("pulse widths must satisfy 0 < min-pulse-us < center-pulse-us < max-pulse-us < 20000")
	}
	if config.returnSpeed <= 0 || math.IsNaN(config.returnSpeed) || math.IsInf(config.returnSpeed, 0) || config.timeout <= 0 {
		return fmt.Errorf("return-speed and timeout must be positive and finite")
	}
	return nil
}

func (config servoConfig) pulse(angle float64) uint32 {
	angle = max(-config.maxAngle, min(config.maxAngle, angle))
	span := float64(config.maxPulse - config.centerPulse)
	if angle < 0 {
		span = float64(config.centerPulse - config.minPulse)
	}
	return uint32(math.Round(float64(config.centerPulse) + angle/config.maxAngle*span))
}

func parseTestAngle(value string) (*float64, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	angle, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(angle) || math.IsInf(angle, 0) {
		return nil, fmt.Errorf("test-set-angle must be a finite number of degrees")
	}
	return &angle, nil
}

func setAngleOnce(angle float64, config servoConfig, writePulse func(uint32)) {
	writePulse(config.pulse(config.scaledAngle(angle)))
}

func (config servoConfig) scaledAngle(angle float64) float64 {
	return angle * config.angleScale
}

func parseObjdir(data []byte) (*float64, error) {
	angle, _, err := parseServoMessage(data)
	return angle, err
}

func parseServoMessage(data []byte) (*float64, float64, error) {
	var message map[string]json.RawMessage
	if err := json.Unmarshal(data, &message); err != nil {
		return nil, 0, fmt.Errorf("decode objdir: %w", err)
	}
	raw, ok := message["objdir"]
	if !ok {
		return nil, 0, fmt.Errorf("message is missing objdir")
	}
	var offset float64
	if rawOffset, ok := message["offset"]; ok {
		if err := json.Unmarshal(rawOffset, &offset); err != nil || bytes.Equal(bytes.TrimSpace(rawOffset), []byte("null")) {
			return nil, 0, fmt.Errorf("offset must be a finite number of degrees")
		}
		if math.IsNaN(offset) || math.IsInf(offset, 0) {
			return nil, 0, fmt.Errorf("offset must be a finite number of degrees")
		}
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, offset, nil
	}
	var angle float64
	if err := json.Unmarshal(raw, &angle); err != nil {
		return nil, 0, fmt.Errorf("decode objdir angle: %w", err)
	}
	if math.IsNaN(angle) || math.IsInf(angle, 0) {
		return nil, 0, fmt.Errorf("objdir angle must be finite")
	}
	return &angle, offset, nil
}

type servoController struct {
	config   servoConfig
	angle    float64
	offset   float64
	target   *float64
	received time.Time
	ledMode  int
	ledSince time.Time
}

func (controller *servoController) receive(target *float64, now time.Time) {
	controller.target = target
	controller.received = now
}

func (controller *servoController) step(now time.Time, elapsed time.Duration) float64 {
	if controller.target != nil && now.Sub(controller.received) < controller.config.timeout {
		angle := controller.config.scaledAngle(*controller.target) + controller.offset
		controller.angle = max(-controller.config.maxAngle, min(controller.config.maxAngle, angle))
		return controller.angle
	}
	step := controller.config.returnSpeed * max(0, elapsed.Seconds())
	center := controller.centerAngle()
	if controller.angle > center {
		controller.angle = max(center, controller.angle-step)
	} else {
		controller.angle = min(center, controller.angle+step)
	}
	if math.Abs(controller.angle-center) < 1e-9 {
		controller.angle = center
	}
	return controller.angle
}

func (controller *servoController) centerAngle() float64 {
	return max(-controller.config.maxAngle, min(controller.config.maxAngle, controller.offset))
}

func (controller *servoController) leds(now time.Time) (bool, bool) {
	mode := 0
	if controller.target != nil && now.Sub(controller.received) < controller.config.timeout {
		mode = 1
	} else if controller.angle != controller.centerAngle() {
		mode = 2
	}
	if mode != controller.ledMode {
		controller.ledMode = mode
		controller.ledSince = now
	}
	elapsed := max(time.Duration(0), now.Sub(controller.ledSince))
	switch mode {
	case 1:
		return true, elapsed%(125*time.Millisecond) < 62500*time.Microsecond
	case 2:
		return elapsed%(250*time.Millisecond) < 125*time.Millisecond, false
	default:
		return false, false
	}
}
