//go:build darwin || linux

package providerapi

import "syscall"

func providerGroupAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true}
}
