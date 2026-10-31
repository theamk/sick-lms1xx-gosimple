#!/bin/bash
# Builds and installs the LiDAR reader and servo rotator with their systemd units.
host=rpi-laser
binfile=output.rpi
servofile=servo_rotator.rpi
unit=sick-lms1xx-gosimple.service
servounit=servo_rotator/servo-rotator.service
set -e -u -o pipefail -x
env GOOS=linux GOARCH=arm GOARM=6 go build -o "$binfile" .
env CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=6 go build -o "$servofile" ./servo_rotator
tar czf - "$binfile" "$servofile" "$unit" "$servounit" roi.json | ssh "$host" "
    set -e -u -x
    cd /tmp && tar xzf -
    sudo systemctl stop $unit || true
    sudo systemctl stop servo-rotator.service || true
    sudo install -m 755 $binfile /usr/local/bin/sick-lms1xx-gosimple
    sudo install -m 755 $servofile /usr/local/bin/servo-rotator
    sudo install -m 644 $unit /etc/systemd/system/$unit
    sudo install -m 644 $servounit /etc/systemd/system/servo-rotator.service
    if [[ ! -e /home/dietpi/roi.json ]]; then
        sudo install -o dietpi -g dietpi -m 644 roi.json /home/dietpi/roi.json
    fi
    sudo systemctl daemon-reload
    sudo systemctl enable $unit
    sudo systemctl enable servo-rotator.service
    sudo systemctl start servo-rotator.service
    sudo systemctl start $unit
    sudo systemctl --no-pager status $unit
    sudo systemctl --no-pager status servo-rotator.service
"
