package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	hostname := flag.String("hostname", "192.168.24.14", "LiDAR hostname or IP address")
	count := flag.Int("count", -1, "Number of scan telegrams to read (-1 for unlimited)")
	printScans := flag.Bool("print", false, "Print scan data to stdout")
	port := flag.Int("port", 1080, "Web server port")
	flag.Parse()
	if *count < -1 {
		return fmt.Errorf("count must be -1 or greater")
	}
	if *port < 1 || *port > 65535 {
		return fmt.Errorf("port must be between 1 and 65535")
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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	view := newScanView()
	listener, err := net.Listen("tcp", net.JoinHostPort("", strconv.Itoa(*port)))
	if err != nil {
		return fmt.Errorf("listen for web requests: %w", err)
	}
	server := &http.Server{
		Handler:           view.handler(),
		ReadHeaderTimeout: 5 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	defer server.Close()
	serverResult := make(chan error, 1)
	go func() { serverResult <- server.Serve(listener) }()
	log.Printf("Scan view: http://localhost:%d", *port)

	scanResult := make(chan error, 1)
	go func() { scanResult <- streamScans(lidar, view, *count, *printScans) }()
	select {
	case <-ctx.Done():
		return nil
	case err := <-serverResult:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("web server: %w", err)
	case err := <-scanResult:
		return err
	}
}

func streamScans(lidar *SickLMS1xx, view *scanView, count int, printScans bool) error {
	for remaining := count; remaining != 0; {
		data, err := lidar.readScanData()
		if err != nil {
			return err
		}
		view.publish(data)
		if printScans {
			if _, err := fmt.Printf("%+v\n", data); err != nil {
				return fmt.Errorf("print scan telegram: %w", err)
			}
		}
		if remaining > 0 {
			remaining--
		}
	}
	return nil
}
