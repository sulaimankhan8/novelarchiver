//go:build windows

package tts

import (
	"os/exec"
	"syscall"
)

// hideWindow keeps the voice program from flashing a console window.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}
