// Windows socket option constants used by golang.org/x/net/ipv4 and ipv6.
package xnetsock

import "golang.org/x/sys/windows"

const (
	AF_INET6 = int(windows.AF_INET6)
	IP_TOS = int(windows.IP_TOS)
	IP_TTL = int(windows.IP_TTL)
	IP_MULTICAST_TTL = int(windows.IP_MULTICAST_TTL)
	IP_MULTICAST_IF = int(windows.IP_MULTICAST_IF)
	IP_MULTICAST_LOOP = int(windows.IP_MULTICAST_LOOP)
	IP_HDRINCL = int(windows.IP_HDRINCL)
	IP_ADD_MEMBERSHIP = int(windows.IP_ADD_MEMBERSHIP)
	IP_DROP_MEMBERSHIP = int(windows.IP_DROP_MEMBERSHIP)
	IPV6_UNICAST_HOPS = int(windows.IPV6_UNICAST_HOPS)
	IPV6_MULTICAST_IF = int(windows.IPV6_MULTICAST_IF)
	IPV6_MULTICAST_HOPS = int(windows.IPV6_MULTICAST_HOPS)
	IPV6_MULTICAST_LOOP = int(windows.IPV6_MULTICAST_LOOP)
	IPV6_JOIN_GROUP = int(windows.IPV6_JOIN_GROUP)
	IPV6_LEAVE_GROUP = int(windows.IPV6_LEAVE_GROUP)
)
