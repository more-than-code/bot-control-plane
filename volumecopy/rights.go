package volumecopy

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// DropRights gives up, for good, every right of root that the side does not
// need. The old side reads any file; the new one also gives files their
// owners and modes. It needs a program built without cgo.
func DropRights(side string) error {
	hdr := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var has [2]unix.CapUserData
	if err := unix.Capget(&hdr, &has[0]); err != nil {
		return err
	}
	bit := func(c int) uint32 { return 1 << uint(c) } // all of ours are below 32
	var keep uint32
	switch side {
	case SideOld:
		// Docker's usual set has only the second one.
		if keep = bit(unix.CAP_DAC_READ_SEARCH); has[0].Permitted&keep == 0 {
			keep = bit(unix.CAP_DAC_OVERRIDE)
		}
	case SideNew:
		keep = bit(unix.CAP_CHOWN) | bit(unix.CAP_DAC_OVERRIDE) | bit(unix.CAP_FOWNER) | bit(unix.CAP_FSETID)
	}
	keep &= has[0].Permitted
	set := [2]unix.CapUserData{{Effective: keep, Permitted: keep}}
	// Every thread has its own set.
	if _, _, e := syscall.AllThreadsSyscall(syscall.SYS_PRCTL, unix.PR_SET_NO_NEW_PRIVS, 1, 0); e != 0 {
		return e
	}
	if _, _, e := syscall.AllThreadsSyscall(unix.SYS_CAPSET, uintptr(unsafe.Pointer(&hdr)), uintptr(unsafe.Pointer(&set[0])), 0); e != 0 {
		return e
	}
	return nil
}
