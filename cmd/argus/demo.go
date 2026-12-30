package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/anemos-labs/argus/internal/console"
)

func serveDemo(ctx context.Context, out io.Writer) error {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return errors.New("could not open a local port for the sample console")
	}
	defer listener.Close()
	host := listener.Addr().String()
	server := &http.Server{Handler: console.SampleHandler(host), ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
	if _, err := fmt.Fprintf(out, "Open http://%s/ in your browser.\nSample data only. Press Ctrl+C to stop.\n", host); err != nil {
		return errors.New("could not print the local demo address")
	}
	stopped := make(chan error, 1)
	go func() { stopped <- server.Serve(listener) }()
	select {
	case <-ctx.Done():
		_ = server.Close()
		<-stopped
		return nil
	case <-stopped:
		return errors.New("the local demo server stopped unexpectedly")
	}
}
