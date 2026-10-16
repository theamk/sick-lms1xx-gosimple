package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"strings"
	"time"
)

type fileReplay struct {
	ctx         context.Context
	file        *os.File
	reader      *bufio.Reader
	line        int
	scansInPass bool
	nextRead    time.Time
}

func newFileReplay(ctx context.Context, path string) (*fileReplay, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open replay file: %w", err)
	}
	return &fileReplay{ctx: ctx, file: file, reader: bufio.NewReader(file)}, nil
}

func (replay *fileReplay) Close() error {
	return replay.file.Close()
}

func (replay *fileReplay) readScanData() (*ScanData, error) {
	if err := replay.ctx.Err(); err != nil {
		return nil, err
	}
	if delay := time.Until(replay.nextRead); delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-replay.ctx.Done():
			return nil, replay.ctx.Err()
		case <-timer.C:
		}
	}
	for {
		line, err := replay.reader.ReadString('\n')
		if err != nil && err != io.EOF {
			return nil, fmt.Errorf("read replay file: %w", err)
		}
		if err == io.EOF && line == "" {
			if !replay.scansInPass {
				return nil, fmt.Errorf("replay file contains no scan telegrams")
			}
			if _, err := replay.file.Seek(0, io.SeekStart); err != nil {
				return nil, fmt.Errorf("rewind replay file: %w", err)
			}
			replay.reader.Reset(replay.file)
			replay.line = 0
			replay.scansInPass = false
			continue
		}
		replay.line++
		payload := strings.Trim(strings.TrimSpace(line), "\x02\x03")
		fields := strings.Fields(payload)
		if len(fields) == 0 {
			continue
		}
		if len(fields) < 2 || (fields[0] != "sSN" && fields[0] != "sRA") || fields[1] != "LMDscandata" {
			log.Printf("Ignoring non-scan replay telegram at line %d: %q", replay.line, payload)
			continue
		}
		scan, err := parseLMDscandata(payload)
		if err != nil {
			return nil, fmt.Errorf("parse replay line %d: %w", replay.line, err)
		}
		replay.scansInPass = true
		interval := 20 * time.Millisecond
		frequency := float64(scan.Meta.ScanFrequencyHz)
		if frequency > 0 && !math.IsInf(frequency, 0) && !math.IsNaN(frequency) {
			interval = max(time.Nanosecond, time.Duration(float64(time.Second)/frequency))
		}
		replay.nextRead = time.Now().Add(interval)
		return scan, nil
	}
}
