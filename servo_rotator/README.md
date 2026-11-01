# Servo Rotator

Receives newline-terminated `{"objdir": angle}` JSON on the Linux abstract Unix
datagram socket `@/lms1xx/objdir`. The name matches the LiDAR application's
default. Run only one receiver for this name.

Messages may include a calibration offset in degrees:
`{"objdir": 15, "offset": -3}`. The main app forwards offset unchanged and saves
it alongside its ROI settings. The servo target is `objdir * scale-angle + offset`,
clamped to the configured range. On null or timeout it drifts toward `offset`
instead of zero. Old messages without offset use zero. LEDs stop indicating
centering once this calibrated center is reached.

The servo signal is **physical pin 12 / BCM GPIO18**, controlled with
`github.com/stianeikeland/go-rpio/v4` hardware PWM at 50 Hz. Hardware mode
requires root and a BCM2835/2836/2837/2711-based Raspberry Pi (not Pi 5/RP1).
Disable conflicting audio/PWM overlays or other programs using this PWM channel.

Zero degrees is the servo's center. Defaults map -90, 0, and +90 degrees to
500, 1500, and 2500 microseconds. This extends the previous 1000-2000 microsecond
range over +/-45 degrees while preserving the same microseconds-per-degree ratio.
Out-of-range angles are clamped. Check the
servo's pulse limits and use `-min-pulse-us`, `-center-pulse-us`,
`-max-pulse-us`, and `-max-angle` to calibrate before attaching a load.
Use `-scale-angle` to multiply incoming `objdir` and `-test-set-angle` values
before clamping to the configured servo range. Its default is `1`; negative
values reverse direction and zero disables movement from received angles.

`null` input returns gradually to center at 10 degrees/second. A lack of valid
input for one second does the same. Configure these with `-return-speed` and
`-timeout`. PWM stops when the app exits.

LED driver inputs use active-high **BCM GPIO4 (physical pin 7)** for LED1 and
**BCM GPIO17 (physical pin 11)** for LED2. During valid non-null objdir tracking,
LED1 stays on and LED2 blinks at 8 Hz. While returning to center after null or
timeout, LED1 blinks at 4 Hz and LED2 is off. Once centered, both are off.
Blinking uses a 50% duty cycle and is not reset by repeated tracking messages.
Both LEDs are switched off on normal shutdown. `-dry-run` logs LED changes;
`-test-set-angle` does not configure the LED pins.

Power the servo from a suitable external supply with a common ground to the Pi.
Do not power it from a GPIO output or the Pi's 3.3 V rail.

## Test on the Pi

From the repository root:

```sh
bash servo_rotator/test-rpi.sh -dry-run
bash servo_rotator/test-rpi.sh
bash servo_rotator/test-rpi.sh -test-set-angle 30
```

The script uses SSH host `rpi-laser` (`RPI_HOST` overrides it), builds an ARMv6
binary and runs it with passwordless `sudo -n`. It deliberately leaves the LiDAR
service running so that it continues to send objdir data. Stop any other servo
receiver first. Flags are forwarded, for example:

```sh
bash servo_rotator/test-rpi.sh -return-speed 5 -timeout 2s
```

`-test-set-angle` skips socket setup, writes one calibrated pulse, and exits.
In hardware mode PWM is left active at that pulse for the servo to move/hold;
use `-dry-run -test-set-angle 30` to inspect the pulse without GPIO.

To test logic locally without GPIO:

```sh
go run ./servo_rotator -dry-run -objdir-socket /lms1xx/objdir-test
```

Configure the LiDAR app with the same `-objdir-socket` name to feed this receiver.
