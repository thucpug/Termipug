package sshx

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

func TestProbe(t *testing.T) {
	serve := func(fn func(net.Conn)) int {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ln.Close() })
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go fn(c)
			}
		}()
		return ln.Addr().(*net.TCPAddr).Port
	}
	say := func(s string) func(net.Conn) {
		return func(c net.Conn) { _, _ = c.Write([]byte(s)); c.Close() }
	}
	for name, s := range map[string]string{"plain": "SSH-2.0-OpenSSH_9.6\r\n", "with a banner": "Xin chao\r\nhang hai\r\nSSH-2.0-x\r\n"} {
		if d, err := Probe(t.Context(), "127.0.0.1", serve(say(s))); err != nil || d < 0 {
			t.Errorf("%s: %v %v", name, d, err)
		}
	}
	for name, s := range map[string]string{"web": "HTTP/1.1 400 Bad Request\r\n\r\n", "hangs up": ""} {
		if _, err := Probe(t.Context(), "127.0.0.1", serve(say(s))); !errors.Is(err, ErrUnreachable) {
			t.Errorf("%s: %v", name, err)
		}
	}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	if _, err := Probe(t.Context(), "127.0.0.1", port); !errors.Is(err, ErrRefused) {
		t.Errorf("closed port: %v", err)
	}
	silent := serve(func(c net.Conn) { time.Sleep(3 * time.Second); c.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := Probe(ctx, "127.0.0.1", silent); !errors.Is(err, ErrTimeout) || time.Since(start) > 2*time.Second {
		t.Errorf("silent: %v after %v", err, time.Since(start))
	}
}
