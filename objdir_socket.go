package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"syscall"
)

type objdirSender struct {
	fd      int
	address syscall.SockaddrUnix
	status  string
	logger  *log.Logger
}

func newObjdirSender(path string) (*objdirSender, error) {
	if path == "" {
		return nil, nil
	}
	if path[0] != '@' && path[0] != '\x00' {
		path = "@" + path
	}
	fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_DGRAM|syscall.SOCK_NONBLOCK|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open objdir socket: %w", err)
	}
	return &objdirSender{fd: fd, address: syscall.SockaddrUnix{Name: path}, logger: log.Default()}, nil
}

func (sender *objdirSender) Close() error {
	if sender == nil {
		return nil
	}
	return syscall.Close(sender.fd)
}

func (sender *objdirSender) failed() bool {
	return sender != nil && sender.status != "" && sender.status != "ok"
}

func (sender *objdirSender) send(direction *float64, offset float64) {
	if sender == nil {
		return
	}
	message := struct {
		ObjDir *float64 `json:"objdir"`
		Offset float64  `json:"offset"`
	}{ObjDir: direction, Offset: offset}
	data, err := json.Marshal(message)
	if err == nil {
		err = syscall.Sendto(sender.fd, append(data, '\n'), syscall.MSG_DONTWAIT, &sender.address)
	}
	status := "ok"
	if errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED) {
		status = "not found"
	} else if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.ENOBUFS) {
		status = "receiver busy"
	} else if err != nil {
		status = err.Error()
	}
	if status != sender.status {
		sender.logger.Printf("objdir socket %s: %s", sender.address.Name, status)
		sender.status = status
	}
}
