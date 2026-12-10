package inventory

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"syscall"
)

// Pure codec for the netlink sock_diag dumps of listening sockets (TS §3.4
// L241). Nothing here opens a socket; the transport is sockdiag_linux.go.
// The constants are the kernel ABI values (linux/netlink.h, sock_diag.h,
// inet_diag.h), kept here so this file builds on every platform.
const (
	nlmsgHdrLen    = 16 // struct nlmsghdr
	inetDiagReqLen = 56 // struct inet_diag_req_v2
	inetDiagMsgLen = 72 // struct inet_diag_msg

	nlmsgNoop    = 1
	nlmsgError   = 2
	nlmsgDone    = 3
	nlmsgOverrun = 4

	sockDiagByFamily = 20
	nlmFRequest      = 0x1
	nlmFDump         = 0x300 // NLM_F_ROOT | NLM_F_MATCH

	afInet      = 2
	afInet6     = 10
	ipprotoTCP  = 6
	ipprotoUDP  = 17
	tcpListen   = 10
	tcpClose    = 7 // an unconnected UDP socket ("UNCONN" in ss)
	MaxSockets  = 2000
	protoTCPStr = "tcp"
	protoUDPStr = "udp"
)

// ErrMalformed marks a reply that does not follow the netlink framing or the
// inet_diag_msg layout. No item of a malformed reply is returned.
var ErrMalformed = errors.New("sockdiag: malformed reply")

// Socket is one listening socket. The owning process is not collected
// (TS §3.4 L241).
type Socket struct {
	Protocol string     // "tcp" or "udp"
	Address  netip.Addr // never carries a zone (#162 (d))
	Port     uint16
	UID      uint32
	Inode    uint32
}

// Dump is one sock_diag dump request: its family, its protocol and the
// complete netlink message to send to the kernel.
type Dump struct {
	Family   uint8
	Protocol string
	Seq      uint32
	Message  []byte
}

// BuildRequests returns the four dumps, in this order: TCP over AF_INET and
// AF_INET6 with the LISTEN state, then UDP over AF_INET and AF_INET6 with the
// CLOSE state. No extension is requested: uid and inode are in the base
// inet_diag_msg.
func BuildRequests() []Dump {
	specs := []struct {
		family, proto uint8
		name          string
		state         uint32
	}{
		{afInet, ipprotoTCP, protoTCPStr, tcpListen},
		{afInet6, ipprotoTCP, protoTCPStr, tcpListen},
		{afInet, ipprotoUDP, protoUDPStr, tcpClose},
		{afInet6, ipprotoUDP, protoUDPStr, tcpClose},
	}
	dumps := make([]Dump, 0, len(specs))
	for i, s := range specs {
		seq := uint32(i + 1)
		b := make([]byte, nlmsgHdrLen+inetDiagReqLen)
		ne := binary.NativeEndian
		ne.PutUint32(b[0:4], nlmsgHdrLen+inetDiagReqLen)
		ne.PutUint16(b[4:6], sockDiagByFamily)
		ne.PutUint16(b[6:8], nlmFRequest|nlmFDump)
		ne.PutUint32(b[8:12], seq)
		// b[12:16] pid 0; the kernel fills in the sender.
		b[16] = s.family
		b[17] = s.proto
		// b[18] ext 0, b[19] pad 0.
		ne.PutUint32(b[20:24], 1<<s.state)
		// b[24:72] inet_diag_sockid all zero: no filter on addresses.
		dumps = append(dumps, Dump{Family: s.family, Protocol: s.name, Seq: seq, Message: b})
	}
	return dumps
}

// ParseReplies parses one datagram read for dump d. It may hold several
// messages. done is true once NLMSG_DONE was seen; messages after it are an
// error. On any error no items are returned. An NLMSG_ERROR is returned as a
// wrapped syscall.Errno, so errors.Is(err, fs.ErrPermission) works.
func ParseReplies(b []byte, d Dump) ([]Socket, bool, error) {
	var out []Socket
	ne := binary.NativeEndian
	for off := 0; off < len(b); {
		rest := b[off:]
		if len(rest) < nlmsgHdrLen {
			return nil, false, fmt.Errorf("%w: short header", ErrMalformed)
		}
		n := ne.Uint32(rest[0:4])
		if n < nlmsgHdrLen || uint64(n) > uint64(len(rest)) {
			return nil, false, fmt.Errorf("%w: bad message length", ErrMalformed)
		}
		typ := ne.Uint16(rest[4:6])
		seq := ne.Uint32(rest[8:12])
		payload := rest[nlmsgHdrLen:n]
		// The next message starts at the 4-byte aligned end (NLMSG_ALIGN);
		// the last one may lack its padding.
		off += min(int((n+3)&^3), len(rest))

		if seq != d.Seq {
			return nil, false, fmt.Errorf("%w: unexpected sequence number", ErrMalformed)
		}
		switch typ {
		case nlmsgNoop:
			continue
		case nlmsgDone:
			if len(payload) >= 4 {
				if e := nlInt(payload); e < 0 {
					return nil, false, fmt.Errorf("sockdiag: dump failed: %w", syscall.Errno(-int64(e)))
				}
			}
			if off < len(b) {
				return nil, false, fmt.Errorf("%w: data after NLMSG_DONE", ErrMalformed)
			}
			return out, true, nil
		case nlmsgError:
			if len(payload) < 4 {
				return nil, false, fmt.Errorf("%w: short NLMSG_ERROR", ErrMalformed)
			}
			e := nlInt(payload)
			if e > 0 {
				return nil, false, fmt.Errorf("%w: positive error code", ErrMalformed)
			}
			if e < 0 {
				return nil, false, fmt.Errorf("sockdiag: netlink error: %w", syscall.Errno(-int64(e)))
			}
			continue // an acknowledgement (error 0)
		case nlmsgOverrun:
			return nil, false, fmt.Errorf("%w: NLMSG_OVERRUN", ErrMalformed)
		case sockDiagByFamily:
			s, keep, err := parseDiagMsg(payload, d)
			if err != nil {
				return nil, false, err
			}
			if keep {
				out = append(out, s)
			}
		default:
			return nil, false, fmt.Errorf("%w: unexpected message type", ErrMalformed)
		}
	}
	return out, false, nil
}

// parseDiagMsg decodes one inet_diag_msg. keep is false for sockets outside
// the TS §3.4 L241 set: TCP not in LISTEN, UDP not in UNCONN, UDP on port 0.
func parseDiagMsg(p []byte, d Dump) (Socket, bool, error) {
	if len(p) < inetDiagMsgLen {
		return Socket{}, false, fmt.Errorf("%w: short inet_diag_msg", ErrMalformed)
	}
	if p[0] != d.Family {
		return Socket{}, false, fmt.Errorf("%w: unexpected address family", ErrMalformed)
	}
	var addr netip.Addr
	if d.Family == afInet {
		addr = netip.AddrFrom4([4]byte(p[8:12]))
	} else {
		addr = netip.AddrFrom16([16]byte(p[8:24])) // no zone, even for link-local
	}
	s := Socket{
		Protocol: d.Protocol,
		Address:  addr,
		Port:     binary.BigEndian.Uint16(p[4:6]),
		UID:      binary.NativeEndian.Uint32(p[64:68]),
		Inode:    binary.NativeEndian.Uint32(p[68:72]),
	}
	state := p[1]
	switch d.Protocol {
	case protoTCPStr:
		return s, state == tcpListen, nil
	default:
		return s, state == tcpClose && s.Port != 0, nil
	}
}

// compareSockets is the #163 (e) order: protocol as text, port numerically,
// then the address with every IPv4 address before every IPv6 one and each
// family by its bytes (netip.Addr.Compare), then inode.
func compareSockets(a, b Socket) int {
	return cmp.Or(
		cmp.Compare(a.Protocol, b.Protocol),
		cmp.Compare(a.Port, b.Port),
		a.Address.Compare(b.Address),
		cmp.Compare(a.Inode, b.Inode),
	)
}

// Select sorts a copy of items in the #163 (e) order, drops exact repeats of
// the (protocol, address, port, inode) key (the manager refuses duplicates,
// #162 (f)), and keeps the first limit (TS §3.4 L247). truncated is true only
// when more than limit sockets remain.
func Select(items []Socket, limit int) ([]Socket, bool) {
	s := slices.Clone(items)
	slices.SortFunc(s, compareSockets)
	s = slices.CompactFunc(s, func(a, b Socket) bool { return compareSockets(a, b) == 0 })
	if limit < 0 {
		limit = 0
	}
	if len(s) > limit {
		return s[:limit:limit], true
	}
	if s == nil {
		s = []Socket{}
	}
	return s, false
}

// nlInt reads the kernel's signed int that starts an NLMSG_ERROR or
// NLMSG_DONE payload; the caller has checked len(p) >= 4.
func nlInt(p []byte) int32 {
	var e int32
	_, _ = binary.Decode(p[:4], binary.NativeEndian, &e)
	return e
}
