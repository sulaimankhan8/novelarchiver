//go:build !windows

package tts

import "os/exec"

func hideWindow(cmd *exec.Cmd) {}
