//go:build !windows

package main

// askTerminal is only written for Windows. Elsewhere DRT_PICTURES and
// DRT_THEME do the job.
func askTerminal() string { return "" }
