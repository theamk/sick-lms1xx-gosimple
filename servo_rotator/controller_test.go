package main

import (
	"bytes"
	"context"
	"math"
	"net"
	"path/filepath"
	"testing"
	"time"
)

func testServoConfig() servoConfig {
	return servoConfig{maxAngle: 90, angleScale: 1, minPulse: 1000, centerPulse: 1500, maxPulse: 2000, returnSpeed: 10, timeout: time.Second}
}

func TestParseObjdir(t *testing.T) {
	for _, test := range []struct {
		data string
		want float64
		none bool
	}{
		{"{\"objdir\":null}\n", 0, true},
		{"{\"objdir\":0}\n", 0, false},
		{"{\"objdir\":-17.25}\n", -17.25, false},
	} {
		angle, err := parseObjdir([]byte(test.data))
		if err != nil || (angle == nil) != test.none {
			t.Fatalf("parse %q: angle %v, error %v", test.data, angle, err)
		}
		if angle != nil && *angle != test.want {
			t.Fatalf("angle = %v, want %v", *angle, test.want)
		}
	}
	for _, invalid := range []string{`{}`, `null`, `{"objdir":"oops"}`, `{"objdir":true}`, `{"objdir":1e999}`, `{"objdir":0} {}`, `not json`} {
		if _, err := parseObjdir([]byte(invalid)); err == nil {
			t.Errorf("accepted invalid message: %s", invalid)
		}
	}
}

func TestServoPulse(t *testing.T) {
	config := testServoConfig()
	if err := config.validate(); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		angle float64
		pulse uint32
	}{{-180, 1000}, {-90, 1000}, {-45, 1250}, {0, 1500}, {45, 1750}, {90, 2000}, {180, 2000}} {
		if got := config.pulse(test.angle); got != test.pulse {
			t.Errorf("pulse(%v) = %d, want %d", test.angle, got, test.pulse)
		}
	}
	config.centerPulse = 1400
	if config.pulse(-45) != 1200 || config.pulse(45) != 1700 {
		t.Fatal("asymmetric calibration was not applied")
	}
}

func TestExtendedServoPulseRange(t *testing.T) {
	previous := testServoConfig()
	previous.maxAngle = 45
	extended := previous
	extended.minPulse = 500
	extended.maxPulse = 2500
	extended.maxAngle = 90
	if err := extended.validate(); err != nil {
		t.Fatal(err)
	}
	for angle := -45.0; angle <= 45; angle++ {
		if got, want := extended.pulse(angle), previous.pulse(angle); got != want {
			t.Fatalf("pulse ratio changed at %v degrees: got %d, previously %d", angle, got, want)
		}
	}
	for _, test := range []struct {
		angle float64
		pulse uint32
	}{{-120, 500}, {-90, 500}, {-45, 1000}, {0, 1500}, {45, 2000}, {90, 2500}, {120, 2500}} {
		if got := extended.pulse(test.angle); got != test.pulse {
			t.Errorf("extended pulse(%v) = %d, want %d", test.angle, got, test.pulse)
		}
	}
}

func TestParseTestAngle(t *testing.T) {
	if angle, err := parseTestAngle(""); err != nil || angle != nil {
		t.Fatalf("empty test angle = %v, %v; want unset", angle, err)
	}
	for _, test := range []struct {
		value string
		want  float64
	}{{"0", 0}, {"30.5", 30.5}, {"-90", -90}} {
		angle, err := parseTestAngle(test.value)
		if err != nil || angle == nil || *angle != test.want {
			t.Errorf("parse test angle %q = %v, %v; want %v", test.value, angle, err, test.want)
		}
	}
	for _, invalid := range []string{"zero", "NaN", "+Inf", "-Inf", "30 degrees"} {
		if _, err := parseTestAngle(invalid); err == nil {
			t.Errorf("accepted invalid test angle %q", invalid)
		}
	}
}

func TestSetAngleOnce(t *testing.T) {
	config := testServoConfig()
	for _, test := range []struct {
		angle float64
		want  uint32
	}{{-180, 1000}, {-30, 1333}, {0, 1500}, {30, 1667}, {180, 2000}} {
		calls := 0
		setAngleOnce(test.angle, config, func(pulse uint32) {
			calls++
			if pulse != test.want {
				t.Errorf("angle %v generated pulse %d, want %d", test.angle, pulse, test.want)
			}
		})
		if calls != 1 {
			t.Errorf("angle %v generated %d pulses, want one", test.angle, calls)
		}
	}
}

func TestScaleAngle(t *testing.T) {
	config := testServoConfig()
	config.angleScale = 2
	for _, test := range []struct {
		input float64
		want  float64
	}{{15, 30}, {-15, -30}, {60, 90}, {-60, -90}, {0, 0}} {
		if got := max(-config.maxAngle, min(config.maxAngle, config.scaledAngle(test.input))); got != test.want {
			t.Errorf("scaled angle %v = %v, want %v", test.input, got, test.want)
		}
	}
	controller := servoController{config: config}
	angle := 20.0
	controller.receive(&angle, time.Now())
	if got := controller.step(time.Now(), 20*time.Millisecond); got != 40 {
		t.Fatalf("controller applied angle scale incorrectly: got %v, want 40", got)
	}
	var pulse uint32
	setAngleOnce(20, config, func(value uint32) { pulse = value })
	if pulse != 1722 {
		t.Fatalf("scaled one-shot pulse = %d, want 1722", pulse)
	}
	config.angleScale = -1
	if got := config.scaledAngle(20); got != -20 {
		t.Fatalf("negative scale angle = %v, want -20", got)
	}
}

func TestServoReturnToCenter(t *testing.T) {
	for _, target := range []float64{-30, 0, 30, 180} {
		controller := servoController{config: testServoConfig()}
		now := time.Now()
		controller.receive(&target, now)
		want := max(-90.0, min(90.0, target))
		if got := controller.step(now, 20*time.Millisecond); got != want {
			t.Fatalf("target %v became %v, want %v", target, got, want)
		}
		controller.receive(nil, now)
		previous := math.Abs(controller.angle)
		for index := 0; index < 500; index++ {
			now = now.Add(20 * time.Millisecond)
			current := math.Abs(controller.step(now, 20*time.Millisecond))
			if current > previous || previous-current > 0.200000001 {
				t.Fatalf("return jumped from %v to %v", previous, current)
			}
			previous = current
		}
		if controller.angle != 0 {
			t.Fatalf("did not return to center: %v", controller.angle)
		}
	}
}

func TestServoTimeout(t *testing.T) {
	controller := servoController{config: testServoConfig()}
	now := time.Now()
	target := 30.0
	controller.receive(&target, now)
	controller.step(now, 20*time.Millisecond)
	if got := controller.step(now.Add(time.Second), 100*time.Millisecond); got != 29 {
		t.Fatalf("stale target did not drift toward center: %v", got)
	}
	target = -20
	controller.receive(&target, now.Add(2*time.Second))
	if got := controller.step(now.Add(2*time.Second), 20*time.Millisecond); got != -20 {
		t.Fatalf("fresh target did not resume tracking: %v", got)
	}
}

func TestServoCalibration(t *testing.T) {
	config := testServoConfig()
	config.angleScale = 2
	controller := servoController{config: config, offset: -5}
	now := time.Now()
	target := 10.0
	controller.receive(&target, now)
	if got := controller.step(now, updatePeriod); got != 15 {
		t.Fatalf("scaled target plus offset = %v, want 15", got)
	}
	controller.receive(nil, now)
	for index := 0; index < 100; index++ {
		now = now.Add(updatePeriod)
		controller.step(now, updatePeriod)
	}
	if controller.angle != -5 {
		t.Fatalf("null did not return to calibrated center: %v", controller.angle)
	}
	if first, second := controller.leds(now); first || second {
		t.Fatal("LEDs did not stop centering at calibrated center")
	}
	controller.offset = 5
	controller.step(now, time.Second)
	if controller.angle != 5 {
		t.Fatal("offset change with null target did not move calibrated center")
	}
	target = 90
	controller.receive(&target, now)
	if got := controller.step(now, updatePeriod); got != 90 {
		t.Fatalf("calibrated target was not clamped: %v", got)
	}
	controller.step(now.Add(2*time.Second), 10*time.Second)
	if controller.angle != 5 {
		t.Fatal("timeout did not return to calibrated center")
	}
}

func TestParseServoCalibration(t *testing.T) {
	for _, test := range []struct {
		data   string
		none   bool
		offset float64
	}{
		{`{"objdir":null,"offset":-3.5}`, true, -3.5},
		{`{"objdir":10,"offset":5}`, false, 5},
		{`{"objdir":null}`, true, 0},
	} {
		angle, offset, err := parseServoMessage([]byte(test.data))
		if err != nil || (angle == nil) != test.none || offset != test.offset {
			t.Fatalf("unexpected calibration parse: %v, %v, %v", angle, offset, err)
		}
	}
	for _, invalid := range []string{`{"objdir":null,"offset":"bad"}`, `{"objdir":null,"offset":null}`, `{"objdir":null,"offset":1e999}`} {
		if _, _, err := parseServoMessage([]byte(invalid)); err == nil {
			t.Errorf("accepted invalid offset: %s", invalid)
		}
	}
}

func TestServoLEDs(t *testing.T) {
	controller := servoController{config: testServoConfig()}
	now := time.Now()
	assertLEDs := func(at time.Time, want1, want2 bool) {
		t.Helper()
		first, second := controller.leds(at)
		if first != want1 || second != want2 {
			t.Fatalf("LEDs at %v: got %t/%t, want %t/%t", at.Sub(now), first, second, want1, want2)
		}
	}
	assertLEDs(now, false, false)
	angle := 30.0
	controller.receive(&angle, now)
	controller.step(now, updatePeriod)
	assertLEDs(now, true, true)
	assertLEDs(now.Add(62500*time.Microsecond-time.Nanosecond), true, true)
	assertLEDs(now.Add(62500*time.Microsecond), true, false)
	controller.receive(&angle, now.Add(100*time.Millisecond))
	assertLEDs(now.Add(125*time.Millisecond), true, true)
	assertLEDs(now.Add(187500*time.Microsecond), true, false)

	lost := now.Add(200 * time.Millisecond)
	controller.receive(nil, lost)
	assertLEDs(lost, true, false)
	assertLEDs(lost.Add(125*time.Millisecond-time.Nanosecond), true, false)
	assertLEDs(lost.Add(125*time.Millisecond), false, false)
	assertLEDs(lost.Add(250*time.Millisecond), true, false)
	controller.step(lost.Add(3*time.Second), 3*time.Second)
	assertLEDs(lost.Add(3*time.Second), false, false)

	angle = 0
	found := lost.Add(4 * time.Second)
	controller.receive(&angle, found)
	controller.step(found, updatePeriod)
	assertLEDs(found, true, true)
	controller.receive(nil, found)
	assertLEDs(found, false, false)
}

func TestServoLEDTimeout(t *testing.T) {
	controller := servoController{config: testServoConfig()}
	now := time.Now()
	angle := -10.0
	controller.receive(&angle, now)
	controller.step(now, updatePeriod)
	controller.leds(now)
	lost := now.Add(controller.config.timeout)
	controller.step(lost, updatePeriod)
	if first, second := controller.leds(lost); !first || second {
		t.Fatalf("timeout did not enter LED1 centering blink: %t/%t", first, second)
	}
	if first, second := controller.leds(lost.Add(125 * time.Millisecond)); first || second {
		t.Fatalf("centering blink did not turn off at half-period: %t/%t", first, second)
	}
	controller.step(lost.Add(time.Second), time.Second)
	if first, second := controller.leds(lost.Add(time.Second)); first || second {
		t.Fatalf("LEDs remained on after centering: %t/%t", first, second)
	}
}

func TestInvalidServoConfig(t *testing.T) {
	for _, change := range []func(*servoConfig){
		func(config *servoConfig) { config.maxAngle = 0 },
		func(config *servoConfig) { config.maxAngle = math.Inf(1) },
		func(config *servoConfig) { config.angleScale = math.NaN() },
		func(config *servoConfig) { config.angleScale = math.Inf(-1) },
		func(config *servoConfig) { config.minPulse = 0 },
		func(config *servoConfig) { config.centerPulse = config.minPulse },
		func(config *servoConfig) { config.maxPulse = config.centerPulse },
		func(config *servoConfig) { config.maxPulse = 20000 },
		func(config *servoConfig) { config.returnSpeed = -1 },
		func(config *servoConfig) { config.returnSpeed = math.NaN() },
		func(config *servoConfig) { config.timeout = 0 },
	} {
		config := testServoConfig()
		change(&config)
		if err := config.validate(); err == nil {
			t.Fatalf("accepted invalid servo configuration: %+v", config)
		}
	}
}

func TestReceiveDirections(t *testing.T) {
	address := &net.UnixAddr{Name: "@" + filepath.Join(t.TempDir(), "objdir"), Net: "unixgram"}
	receiver, err := net.ListenUnixgram("unixgram", address)
	if err != nil {
		t.Fatal(err)
	}
	defer receiver.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	updates := make(chan directionUpdate, 1)
	result := make(chan error, 1)
	go func() { result <- receiveDirections(ctx, receiver, updates) }()
	sender, err := net.DialUnix("unixgram", nil, address)
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	for _, test := range []struct {
		data string
		want float64
		none bool
	}{{"{\"objdir\":-17.25}\n", -17.25, false}, {"{\"objdir\":null}\n", 0, true}, {"{\"objdir\":0}\n", 0, false}} {
		if _, err := sender.Write([]byte("invalid JSON")); err != nil {
			t.Fatal(err)
		}
		if _, err := sender.Write(bytes.Repeat([]byte("x"), 5000)); err != nil {
			t.Fatal(err)
		}
		if _, err := sender.Write([]byte(test.data)); err != nil {
			t.Fatal(err)
		}
		select {
		case update := <-updates:
			if (update.angle == nil) != test.none || (update.angle != nil && *update.angle != test.want) || update.received.IsZero() {
				t.Fatalf("unexpected update for %s: %+v", test.data, update)
			}
		case <-time.After(time.Second):
			t.Fatal("timed out receiving objdir update")
		}
	}
	cancel()
	receiver.Close()
	select {
	case <-result:
	case <-time.After(time.Second):
		t.Fatal("socket receiver did not stop")
	}
}
