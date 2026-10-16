package main

import (
	"flag"
	"fmt"
	"log"
	"net"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	hostname := flag.String("hostname", "192.168.24.14", "LiDAR hostname or IP address")
	count := flag.Int("count", 2, "Number of scan telegrams to print (-1 for unlimited)")
	flag.Parse()
	if *count < -1 {
		return fmt.Errorf("count must be -1 or greater")
	}
	if *count == 0 {
		return nil
	}

	address := net.JoinHostPort(*hostname, "2111")
	lidar, err := newSickLMS1xx(address)
	if err != nil {
		return err
	}
	defer lidar.Close()
	fmt.Printf("Connected to LMS111 at %s\n", address)

	for remaining := *count; remaining != 0; {
		data, err := lidar.readScanData()
		if err != nil {
			return err
		}
		if _, err := fmt.Printf("%+v\n", data); err != nil {
			return fmt.Errorf("print scan telegram: %w", err)
		}
		if remaining > 0 {
			remaining--
		}
	}
	return nil
}
