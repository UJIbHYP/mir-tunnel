//go:build linux

package main

import (
	"syscall"

	"golang.org/x/sys/unix"
)

func linuxBindToDeviceControl(bindIface string) func(network, address string, c syscall.RawConn) error {
	if bindIface == "" {
		return nil
	}
	return func(network, address string, c syscall.RawConn) error {
		var opErr error
		err := c.Control(func(fd uintptr) {
			opErr = unix.SetsockoptString(int(fd), unix.SOL_SOCKET, unix.SO_BINDTODEVICE, bindIface)
		})
		if err != nil {
			return err
		}
		return opErr
	}
}
