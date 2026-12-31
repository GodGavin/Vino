// Package xnetsock is the compile-time API of the platform module myos/siloplat/xnetsock.
package xnetsock

import "net"


func Recvmsg(s uintptr, buffers [][]byte, oob []byte, flags int, network string) (n, oobn, recvflags int, from net.Addr, err error) { return 0, 0, 0, nil, nil }

func Sendmsg(s uintptr, buffers [][]byte, oob []byte, to net.Addr, flags int) (int, error) { return 0, nil }

func Getsockopt(s uintptr, level, name int, b []byte) (int, error) { return 0, nil }

func Setsockopt(s uintptr, level, name int, b []byte) error { return nil }

func ProbeProtocolStack() int { return 0 }

const (
	AF_INET6 = 23
	IP_TOS = 3
	IP_TTL = 4
	IP_MULTICAST_TTL = 10
	IP_MULTICAST_IF = 9
	IP_MULTICAST_LOOP = 11
	IP_HDRINCL = 2
	IP_ADD_MEMBERSHIP = 12
	IP_DROP_MEMBERSHIP = 13
	IPV6_UNICAST_HOPS = 4
	IPV6_MULTICAST_IF = 9
	IPV6_MULTICAST_HOPS = 10
	IPV6_MULTICAST_LOOP = 11
	IPV6_JOIN_GROUP = 12
	IPV6_LEAVE_GROUP = 13
)
