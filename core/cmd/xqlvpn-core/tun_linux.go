package main

import (
	"errors"
	"net"
	"syscall"
	"time"
)

// receiveTun accepts one connection on the abstract unix socket and takes the descriptor
// the app sends with it.
func receiveTun(name string) (int, error) {
	if name == "" {
		return -1, errors.New("XQL_SOCK not set")
	}
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: "@" + name, Net: "unix"})
	if err != nil {
		return -1, err
	}
	defer l.Close()
	out("LISTENING")
	_ = l.SetDeadline(time.Now().Add(30 * time.Second))
	c, err := l.AcceptUnix()
	if err != nil {
		return -1, err
	}
	defer c.Close()
	buf, oob := make([]byte, 16), make([]byte, syscall.CmsgSpace(4))
	_, oobn, _, _, err := c.ReadMsgUnix(buf, oob)
	if err != nil {
		return -1, err
	}
	msgs, err := syscall.ParseSocketControlMessage(oob[:oobn])
	if err != nil || len(msgs) == 0 {
		return -1, errors.New("no descriptor received")
	}
	fds, err := syscall.ParseUnixRights(&msgs[0])
	if err != nil || len(fds) == 0 {
		return -1, errors.New("no descriptor received")
	}
	return fds[0], nil
}
