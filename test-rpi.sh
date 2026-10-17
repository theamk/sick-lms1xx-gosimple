#!/bin/bash
binfile=output.rpi
set -e -u -o pipefail -x
env GOOS=linux GOARCH=arm GOARM=6 go build -o $binfile
tar cf - $binfile | ssh rpi-laser \
    "sudo systemctl stop sick-lms1xx-gosimple; cd /tmp && tar xvf - && ./$binfile"
