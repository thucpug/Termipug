package sshx

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestRun(t *testing.T) {
	checkLeaks(t)
	srv := newServer(t)
	hang := make(chan struct{})
	srv.exec = func(cmd string, ch ssh.Channel) uint32 {
		switch cmd {
		case "cat":
			io.Copy(ch, ch)
			return 0
		case "ignore-stdin":
			io.WriteString(ch, "done")
			return 0
		case "fail":
			io.WriteString(ch, "partial")
			io.WriteString(ch.Stderr(), "Permission denied\x1b[0m\n")
			return 3
		}
		<-hang
		return 0
	}
	srv.start()
	t.Cleanup(func() { close(hang) })
	ctx := context.Background()

	if out, err := Run(ctx, srv.target(), newHandler(), "cat", []byte("key\n")); err != nil || string(out) != "key\n" {
		t.Errorf("cat: %q %v", out, err)
	}
	if out, err := Run(ctx, srv.target(), newHandler(), "ignore-stdin", make([]byte, 1<<20)); err != nil || string(out) != "done" {
		t.Errorf("ignore-stdin: %q %v", out, err)
	}
	out, err := Run(ctx, srv.target(), newHandler(), "fail", nil)
	if err == nil || !strings.Contains(err.Error(), "Permission denied") || strings.Contains(err.Error(), "\x1b") || string(out) != "partial" {
		t.Errorf("fail: %q %v", out, err)
	}

	short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	if _, err := Run(short, srv.target(), newHandler(), "hang", []byte{}); !errors.Is(err, ErrTimeout) {
		t.Errorf("deadline: %v", err)
	}
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := Run(gone, srv.target(), newHandler(), "cat", nil); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
	// Without a handler nothing can be trusted.
	if _, err := Run(ctx, srv.target(), nil, "cat", nil); !errors.Is(err, ErrHostKeyRejected) {
		t.Errorf("nil handler: %v", err)
	}
}
