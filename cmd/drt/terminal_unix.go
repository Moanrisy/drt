//go:build !windows

package main

import (
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"
	"golang.org/x/sys/unix"
)

// askTerminal sends query and returns the raw answer, "" if none comes. It
// must run before anything else reads the keyboard.
func askTerminal() string {
	in := os.Stdin.Fd()
	old, err := term.MakeRaw(in)
	if err != nil {
		return ""
	}
	defer term.Restore(in, old)
	if _, err := os.Stdout.WriteString(query); err != nil {
		return ""
	}
	var answer strings.Builder
	buf := make([]byte, 256)
	for end := time.Now().Add(time.Second); time.Now().Before(end); {
		// Waiting first keeps a silent terminal from blocking the read.
		ready := []unix.PollFd{{Fd: int32(in), Events: unix.POLLIN}}
		n, err := unix.Poll(ready, 300) // long enough for a remote session
		if err == unix.EINTR {
			continue
		}
		if err != nil || n == 0 {
			break
		}
		if n, err = unix.Read(int(in), buf); err != nil || n == 0 {
			break
		}
		answer.Write(buf[:n])
		if answered(answer.String()) {
			break
		}
	}
	return answer.String()
}
