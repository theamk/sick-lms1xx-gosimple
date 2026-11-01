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
	hostname := flag.String("hostname", "192.168.1.121", "LiDAR hostname or IP address")
	count := flag.Int("count", -1, "Number of scan telegrams to read (-1 for unlimited)")
	printScans := flag.Bool("print", false, "Print scan data to stdout")
	port := flag.Int("port", 1080, "Web server port (0 for automatic assignment)")
	inputFile := flag.String("input-file", "", "Replay scan telegrams from a text file instead of connecting to LiDAR")
	roiFile := flag.String("roi-file", "roi.json", "ROI configuration file to load and save")
	appInfo := flag.String("app-info", "/dev/shm/app-info", "App-info output file (empty to disable)")
	objdirSocket := flag.String("objdir-socket", "/lms1xx/objdir", "Abstract Unix datagram receiver name (optional @ prefix; empty to disable)")
	flag.Parse()
	if *count < -1 {
		return fmt.Errorf("count must be -1 or greater")
	}
	if *port < 0 || *port > 65535 {
		return fmt.Errorf("port must be between 0 and 65535")
	}
	if *count == 0 {
		return nil
	}
	settings, err := loadROISettings(*roiFile)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var source scanSource
	if *inputFile != "" {
		replay, err := newFileReplay(ctx, *inputFile)
		if err != nil {
			return err
		}
		source = replay
		log.Printf("Replaying telegrams from %s", *inputFile)
	} else {
		address := net.JoinHostPort(*hostname, "2111")
		lidar, err := newSickLMS1xx(address)
		if err != nil {
			if infoErr := writeAppInfo(*appInfo, nil, err, false); infoErr != nil {
				return errors.Join(err, infoErr)
			}
			return err
		}
		source = lidar
		fmt.Printf("Connected to LMS111 at %s\n", address)
	}
	defer source.Close()

	view := newScanView(settings.ROI)
	view.offset = settings.Offset
	view.roiPath = *roiFile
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
	log.Printf("Scan view: http://localhost:%d", listener.Addr().(*net.TCPAddr).Port)

	scanResult := make(chan error, 1)
	go func() { scanResult <- streamScans(source, view, *count, *printScans, *appInfo, *objdirSocket) }()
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

type scanSource interface {
	readScanData() (*ScanData, error)
	Close() error
}

func streamScans(source scanSource, view *scanView, count int, printScans bool, appInfo, objdirSocket string) error {
	sender, err := newObjdirSender(objdirSocket)
	if err != nil {
		return err
	}
	defer sender.Close()
	objects := objectLogger{logger: log.Default()}
	framesUntilInfo := 10
	for remaining := count; remaining != 0; {
		data, err := source.readScanData()
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				if infoErr := writeAppInfo(appInfo, nil, err, sender.failed()); infoErr != nil {
					return errors.Join(err, infoErr)
				}
			}
			return err
		}
		message := view.publish(data)
		objects.observe(message.ObjDir, time.Now())
		sender.send(message.ObjDir, message.Offset)
		framesUntilInfo--
		if framesUntilInfo == 0 {
			if err := writeAppInfo(appInfo, message, nil, sender.failed()); err != nil {
				return err
			}
			framesUntilInfo = 10
		}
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
