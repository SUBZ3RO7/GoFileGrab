package app

import (
	"errors"
	"os"
	"syscall"
)

func comparisonOpenFlags() int {
	// Refuse symlinks and avoid blocking if a regular file is replaced by a FIFO.
	return syscall.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
}

func lockPublication(root *os.Root) (func(), error) {
	directory, err := root.Open(".")
	if err != nil {
		return nil, errors.New("cannot open output directory for duplicate-check lock")
	}
	if err := syscall.Flock(int(directory.Fd()), syscall.LOCK_EX); err != nil {
		directory.Close()
		// Some filesystems cannot lock directories but can lock a regular file.
		return lockPublicationFile(root)
	}
	// Locking the directory itself needs no lock file and is released by the
	// kernel if the process exits, including after a crash.
	return func() { syscall.Flock(int(directory.Fd()), syscall.LOCK_UN); directory.Close() }, nil
}

func lockPublicationFile(root *os.Root) (func(), error) {
	file, err := root.OpenFile(publicationLockName, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, errors.New("cannot create output directory publication lock")
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		return nil, errors.New("publication lock is not a regular file")
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		file.Close()
		return nil, errors.New("cannot lock output directory for duplicate detection")
	}
	current, err := root.Lstat(publicationLockName)
	if err != nil || !os.SameFile(info, current) {
		syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		file.Close()
		return nil, errors.New("publication lock changed while opening")
	}
	return func() { syscall.Flock(int(file.Fd()), syscall.LOCK_UN); file.Close() }, nil
}
