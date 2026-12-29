// Command egress serves the optional split HTTPS proxy for Argus. The loopback
// bridge shares a networkless namespace with the reviewer. The broker has only
// an outbound firewall interface and the private proxy socket.
package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"syscall"
	"time"
)

const (
	socket  = "/run/argus-egress/proxy.sock"
	address = "127.0.0.1:18080"
	// Leave headroom for control traffic alongside 256 workers. Two descriptors
	// per tunnel fit the 1024 descriptor limit in each proxy process.
	limit = 320
)

func serve(l net.Listener, handle func(net.Conn)) error {
	defer l.Close()
	slots := make(chan struct{}, limit)
	for {
		c, err := l.Accept()
		if err != nil {
			return err
		}
		select {
		case slots <- struct{}{}:
			go func() {
				defer func() { <-slots }()
				defer c.Close()
				handle(c)
			}()
		default:
			_ = c.Close()
		}
	}
}

func listen(path string) (net.Listener, error) {
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, errors.New("proxy path is not a socket")
		}
		if peer, err := net.DialTimeout("unix", path, 200*time.Millisecond); err == nil {
			_ = peer.Close()
			return nil, errors.New("proxy socket already in use")
		} else if !errors.Is(err, syscall.ECONNREFUSED) {
			return nil, err
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0600); err != nil {
		_ = l.Close()
		return nil, err
	}
	return l, nil
}

func run(mode string) error {
	switch mode {
	case "resolve", "resolve-heimdallm":
		return resolve(mode == "resolve-heimdallm", net.DefaultResolver.LookupNetIP, os.Stdout)
	case "netns", "install-policy":
		return policyCommand(mode)
	case "broker", "broker-heimdallm", "guarded-broker":
		guarded := mode == "guarded-broker"
		// A reordered Compose overlay must never turn a protected broker
		// into an ordinary proxy on an unrestricted bridge.
		if !guarded && (os.Getenv("ARGUS_GUARD_ID") != "" || os.Getenv("ARGUS_GUARD_PARENT") != "") {
			return errors.New("guarded network requires a policy handshake")
		}
		provider := os.Getenv("ARGUS_GUARD_PROVIDER")
		if guarded && provider != "default" && provider != "heimdallm" {
			return errors.New("missing namespace policy mode")
		}
		pins, err := loadPins(os.Getenv, mode == "broker-heimdallm" || (guarded && provider == "heimdallm"))
		if err != nil {
			return err
		}
		if guarded {
			if err := waitForPolicy(pins); err != nil {
				return err
			}
		}
		l, err := listen(socket)
		if err != nil {
			return err
		}
		d := &net.Dialer{Timeout: 4 * time.Second}
		return serve(l, broker{pins, d.DialContext}.serve)
	case "bridge":
		l, err := net.Listen("tcp4", address)
		if err != nil {
			return err
		}
		return serve(l, bridge)
	case "ready":
		// Confirm the bridge and broker are both serving without an outside request.
		c, err := net.DialTimeout("tcp4", address, time.Second)
		if err != nil {
			return err
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(time.Second))
		_, _ = io.WriteString(c, "GET / HTTP/1.1\r\nHost: localhost\r\n\r\n")
		out, err := io.ReadAll(io.LimitReader(c, int64(len(denied)+1)))
		if err != nil || string(out) != denied {
			return errors.New("egress policy check failed")
		}
		return nil
	default:
		return errors.New("unknown egress command")
	}
}

func main() {
	if len(os.Args) != 2 {
		os.Exit(2)
	}
	if err := run(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
