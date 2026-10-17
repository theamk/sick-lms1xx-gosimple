#!/bin/bash
# Builds the LiDAR reader, installs it with its systemd unit on the Pi, and (re)starts it.
host=rpi-laser
binfile=output.rpi
unit=sick-lms1xx-gosimple.service
set -e -u -o pipefail -x
env GOOS=linux GOARCH=arm GOARM=6 go build -o $binfile
tar cf - $binfile $unit roi.json | ssh $host "
    set -e -u -x
    cd /tmp && tar xf -
    sudo systemctl stop $unit || true
    sudo install -m 755 $binfile /usr/local/bin/sick-lms1xx-gosimple
    sudo install -m 644 $unit /etc/systemd/system/$unit
    if [[ ! -e /home/dietpi/roi.json ]]; then
        sudo install -o dietpi -g dietpi -m 644 roi.json /home/dietpi/roi.json
    fi
    sudo systemctl daemon-reload
    sudo systemctl enable $unit
    sudo systemctl start $unit
    sudo systemctl --no-pager status $unit
"
