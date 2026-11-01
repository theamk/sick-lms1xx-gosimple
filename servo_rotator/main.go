package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/stianeikeland/go-rpio/v4"
)

const (
	servoGPIO    = 18
	led1GPIO     = 4
	led2GPIO     = 17
	pwmClockHz   = 1000000
	pwmPeriodUS  = 20000
	updatePeriod = 20 * time.Millisecond
	ledPeriod    = 12500 * time.Microsecond
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	socketName := flag.String("objdir-socket", "/lms1xx/objdir", "Abstract objdir datagram socket (optional @ prefix)")
	dryRun := flag.Bool("dry-run", false, "Log servo positions without accessing GPIO")
	testSetAngleValue := flag.String("test-set-angle", "", "Set one servo angle and exit without opening the objdir socket")
	var config servoConfig
	flag.Float64Var(&config.maxAngle, "max-angle", 45, "Maximum angle from center in either direction (degrees)")
	flag.Float64Var(&config.angleScale, "scale-angle", 1, "Multiplier applied to objdir and test angles")
	flag.IntVar(&config.minPulse, "min-pulse-us", 1000, "Pulse width at negative maximum angle (microseconds)")
	flag.IntVar(&config.centerPulse, "center-pulse-us", 1500, "Pulse width at center (microseconds)")
	flag.IntVar(&config.maxPulse, "max-pulse-us", 2000, "Pulse width at positive maximum angle (microseconds)")
	flag.Float64Var(&config.returnSpeed, "return-speed", 10, "Return-to-center speed (degrees per second)")
	flag.DurationVar(&config.timeout, "timeout", time.Second, "Return to center after this long without valid input")
	flag.Parse()
	if err := config.validate(); err != nil {
		return err
	}
	testSetAngle, err := parseTestAngle(*testSetAngleValue)
	if err != nil {
		return err
	}

	writePulse := func(uint32) {}
	var cleanupGPIO func()
	if !*dryRun {
		if os.Geteuid() != 0 {
			return fmt.Errorf("hardware PWM requires root on the Raspberry Pi; use -dry-run to test without GPIO")
		}
		if err := rpio.Open(); err != nil {
			return fmt.Errorf("open Raspberry Pi GPIO: %w", err)
		}
		pin := rpio.Pin(servoGPIO)
		cleanupGPIO = func() {
			pin.DutyCycle(0, pwmPeriodUS)
			pin.Input()
			rpio.Close()
		}
		pin.Pwm()
		pin.Freq(pwmClockHz)
		writePulse = func(pulse uint32) { pin.DutyCycle(pulse, pwmPeriodUS) }
	}
	if testSetAngle != nil {
		setAngleOnce(*testSetAngle, config, writePulse)
		scaledAngle := config.scaledAngle(*testSetAngle)
		angle := max(-config.maxAngle, min(config.maxAngle, scaledAngle))
		if *dryRun {
			log.Printf("test-set-angle=%+.2f pulse=%dus (dry-run)", angle, config.pulse(scaledAngle))
			return nil
		}
		log.Printf("test-set-angle=%+.2f pulse=%dus; leaving PWM active on GPIO%d", angle, config.pulse(scaledAngle), servoGPIO)
		return rpio.Close()
	}
	if cleanupGPIO != nil {
		defer cleanupGPIO()
	}
	if *socketName == "" {
		return fmt.Errorf("objdir-socket must not be empty")
	}
	name := *socketName
	if name[0] != '@' && name[0] != '\x00' {
		name = "@" + name
	}
	receiver, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: name, Net: "unixgram"})
	if err != nil {
		return fmt.Errorf("listen for objdir: %w", err)
	}
	defer receiver.Close()
	writeLEDs := func(bool, bool) {}
	if !*dryRun {
		led1 := rpio.Pin(led1GPIO)
		led2 := rpio.Pin(led2GPIO)
		led1.Low()
		led2.Low()
		led1.Output()
		led2.Output()
		defer func() {
			led1.Low()
			led2.Low()
		}()
		writeLEDs = func(first, second bool) {
			if first {
				led1.High()
			} else {
				led1.Low()
			}
			if second {
				led2.High()
			} else {
				led2.Low()
			}
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	updates := make(chan directionUpdate, 1)
	readResult := make(chan error, 1)
	go func() { readResult <- receiveDirections(ctx, receiver, updates) }()
	controller := servoController{config: config}
	var previousLED1, previousLED2 bool
	applyLEDs := func(now time.Time) {
		first, second := controller.leds(now)
		if first != previousLED1 || second != previousLED2 {
			writeLEDs(first, second)
			previousLED1, previousLED2 = first, second
			if *dryRun {
				log.Printf("LED1=%t LED2=%t", first, second)
			}
		}
	}
	var previousPulse uint32
	apply := func(angle float64) {
		pulse := config.pulse(angle)
		if pulse != previousPulse {
			writePulse(pulse)
			previousPulse = pulse
			if *dryRun {
				log.Printf("servo angle=%+.2f pulse=%dus", angle, pulse)
			}
		}
	}
	apply(0)
	log.Printf("Listening on %s; GPIO18 (physical pin 12); dry-run=%t", name, *dryRun)
	ticker := time.NewTicker(updatePeriod)
	defer ticker.Stop()
	ledTicker := time.NewTicker(ledPeriod)
	defer ledTicker.Stop()
	previousTick := time.Now()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-readResult:
			if ctx.Err() != nil {
				return nil
			}
			return err
		case update := <-updates:
			controller.offset = update.offset
			controller.receive(update.angle, update.received)
			applyLEDs(time.Now())
		case <-ledTicker.C:
			applyLEDs(time.Now())
		case now := <-ticker.C:
			elapsed := min(now.Sub(previousTick), 100*time.Millisecond)
			previousTick = now
			apply(controller.step(now, elapsed))
			applyLEDs(time.Now())
		}
	}
}

type directionUpdate struct {
	angle    *float64
	offset   float64
	received time.Time
}

func receiveDirections(ctx context.Context, receiver *net.UnixConn, updates chan directionUpdate) error {
	buffer := make([]byte, 4096)
	for {
		count, _, flags, _, err := receiver.ReadMsgUnix(buffer, nil)
		if err != nil {
			return fmt.Errorf("receive objdir: %w", err)
		}
		if flags&syscall.MSG_TRUNC != 0 {
			log.Print("Ignoring oversized objdir datagram")
			continue
		}
		angle, offset, err := parseServoMessage(buffer[:count])
		if err != nil {
			log.Printf("Ignoring invalid objdir datagram: %v", err)
			continue
		}
		update := directionUpdate{angle: angle, offset: offset, received: time.Now()}
		select {
		case updates <- update:
		case <-ctx.Done():
			return ctx.Err()
		default:
			select {
			case <-updates:
			default:
			}
			select {
			case updates <- update:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
}
