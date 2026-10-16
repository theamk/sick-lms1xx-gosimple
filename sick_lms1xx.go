package main

import (
	"bufio"
	"fmt"
	"io"
	"log"
	"net"
	"strings"
)

const startStream = "\x02sEN LMDscandata 1\x03"

type SickLMS1xx struct {
	conn   net.Conn
	reader *bufio.Reader
}

func newSickLMS1xx(address string) (*SickLMS1xx, error) {
	conn, err := net.Dial("tcp", address)
	if err != nil {
		return nil, fmt.Errorf("connect to LMS1xx: %w", err)
	}
	if _, err := io.WriteString(conn, startStream); err != nil {
		conn.Close()
		return nil, fmt.Errorf("enable scan data stream: %w", err)
	}
	return &SickLMS1xx{conn: conn, reader: bufio.NewReader(conn)}, nil
}

func (lidar *SickLMS1xx) Close() error {
	return lidar.conn.Close()
}

func (lidar *SickLMS1xx) readScanData() (*ScanData, error) {
	for {
		data, err := lidar.reader.ReadString('\x03')
		if err != nil {
			return nil, fmt.Errorf("read scan telegram: %w", err)
		}
		start := strings.LastIndexByte(data, '\x02')
		if start == -1 {
			log.Printf("Ignoring invalid telegram (missing STX): %q", data)
			continue
		}
		payload := data[start+1 : len(data)-1]
		if payload == "sSN LMDscandata" || strings.HasPrefix(payload, "sSN LMDscandata ") {
			return parseLMDscandata(payload)
		}
		log.Printf("Ignoring non-scan telegram: %q", payload)
	}
}
