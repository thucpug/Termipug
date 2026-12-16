package sshx

import (
	"time"

	"golang.org/x/crypto/ssh"
)

var detectTimeout = 5 * time.Second

// sh -c keeps it working when the login shell is csh or fish.
const detectCommand = `sh -c 'cat /etc/os-release 2>/dev/null || cat /usr/lib/os-release 2>/dev/null || cat /etc/redhat-release 2>/dev/null || uname -s'`

// detectOS returns "" when the server does not answer in time or refuses.
func detectOS(c *ssh.Client) string {
	found := make(chan string, 1)
	go func() {
		id := ""
		if sess, err := c.NewSession(); err == nil {
			defer sess.Close()
			out := capped{max: 64 << 10}
			sess.Stdout = &out
			if sess.Run(detectCommand) == nil && len(out.buf) > 0 {
				id = ParseOSRelease(string(out.buf))
			}
		}
		found <- id
	}()
	select {
	case id := <-found:
		return id
	case <-time.After(detectTimeout):
		return "" // the goroutine ends with the connection
	}
}

// capped keeps the first max bytes written to it.
type capped struct {
	buf  []byte
	max  int
	over bool
}

func (c *capped) Write(p []byte) (int, error) {
	n := min(len(p), c.max-len(c.buf))
	c.buf = append(c.buf, p[:n]...)
	c.over = c.over || n < len(p)
	return len(p), nil
}
