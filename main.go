package main

import (
	"bufio"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"strings"
)

const (
	lmsAddress  = "192.168.24.14:2111"
	startStream = "\x02sEN LMDscandata 1\x03"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	conn, err := net.Dial("tcp", lmsAddress)
	if err != nil {
		return fmt.Errorf("connect to LMS111: %w", err)
	}
	defer conn.Close()
	fmt.Printf("Connected to LMS111 at %s\n", lmsAddress)
	return streamRawData(conn, os.Stdout)
}

func streamRawData(conn io.ReadWriter, output io.Writer) error {
	if _, err := io.WriteString(conn, startStream); err != nil {
		return fmt.Errorf("enable scan data stream: %w", err)
	}

	reader := bufio.NewReader(conn)
	for telegram := 0; telegram < 2; telegram++ {
		data, err := reader.ReadString('\x03')
		if err != nil {
			return fmt.Errorf("read telegram %d: %w", telegram+1, err)
		}
		if _, err := fmt.Fprintln(output, strings.TrimSuffix(data, "\x03")); err != nil {
			return fmt.Errorf("print telegram %d: %w", telegram+1, err)
		}
	}
	return nil
}
