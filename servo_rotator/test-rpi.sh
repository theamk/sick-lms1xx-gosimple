#!/bin/bash
set -e -u -o pipefail -x
cd "$(dirname "$0")"
host=${RPI_HOST:-rpi-laser}
binfile=servo_rotator.rpi
env CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=6 go build -o "$binfile" .
arguments=
if (( $# )); then
	printf -v arguments ' %q' "$@"
fi
tar cf - "$binfile" | ssh "$host" "set -e -u; cd /tmp; tar xf -"
ssh -t "$host" "exec sudo -n /tmp/$binfile$arguments"
