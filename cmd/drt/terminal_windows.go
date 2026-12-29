package main

import (
	"os"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// askTerminal sends query and returns the raw answer,
// "" if none comes. It must run before anything else reads the keyboard.
func askTerminal() string {
	in, out := windows.Handle(os.Stdin.Fd()), windows.Handle(os.Stdout.Fd())
	var inMode, outMode uint32
	if windows.GetConsoleMode(in, &inMode) != nil || windows.GetConsoleMode(out, &outMode) != nil {
		return ""
	}
	defer windows.SetConsoleMode(in, inMode)
	defer windows.SetConsoleMode(out, outMode)
	if windows.SetConsoleMode(in, windows.ENABLE_VIRTUAL_TERMINAL_INPUT) != nil ||
		windows.SetConsoleMode(out, outMode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) != nil {
		return ""
	}
	if _, err := os.Stdout.WriteString(query); err != nil {
		return ""
	}
	var answer strings.Builder
	buf := make([]byte, 64)
	for end := time.Now().Add(time.Second); time.Now().Before(end); {
		// Waiting first keeps a silent terminal from blocking the read.
		if ev, err := windows.WaitForSingleObject(in, 200); err != nil || ev != windows.WAIT_OBJECT_0 {
			break
		}
		var n uint32
		if windows.ReadFile(in, buf, &n, nil) != nil || n == 0 {
			break
		}
		answer.Write(buf[:n])
		if s := answer.String(); strings.Contains(s, "\x1b[?") && strings.HasSuffix(s, "c") {
			break
		}
	}
	return answer.String()
}
