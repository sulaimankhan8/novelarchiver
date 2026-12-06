package fetch

import (
	"errors"
	"fmt"
	"net"
	"runtime"
	"strings"
	"syscall"
)

// CheckError means a site wants the person to confirm they are human. Only
// they can do that, in the site window, so the work that met it stops until
// they have.
type CheckError struct {
	URL string // the page that showed the check
}

func (e *CheckError) Error() string {
	return fmt.Sprintf("%s wants you to verify you are human", e.URL)
}

// ErrOffline means there is no internet connection.
var ErrOffline = errors.New("you're offline")

// ErrDiskFull means there is no space left to save to.
var ErrDiskFull = errors.New("storage is full")

// IsDiskFull recognises a failed write on a full disk.
func IsDiskFull(err error) bool {
	if errors.Is(err, ErrDiskFull) {
		return true
	}
	var no syscall.Errno
	if !errors.As(err, &no) {
		return false
	}
	if runtime.GOOS == "windows" {
		return no == 39 || no == 112 // ERROR_HANDLE_DISK_FULL, ERROR_DISK_FULL
	}
	return no == syscall.ENOSPC
}

// MaybeOffline reports whether err is what a missing connection looks like.
// A site that is down can look the same, so check the connection as well.
func MaybeOffline(err error) bool {
	if err == nil {
		return false
	}
	var dns *net.DNSError
	var op *net.OpError
	if errors.As(err, &dns) || errors.As(err, &op) {
		return true
	}
	m := strings.ToLower(err.Error())
	for _, s := range []string{"err_internet_disconnected", "err_name_not_resolved", "err_address_unreachable",
		"err_network_changed", "err_proxy_connection_failed", "failed to fetch", "no such host", "network is unreachable"} {
		if strings.Contains(m, s) {
			return true
		}
	}
	return false
}
