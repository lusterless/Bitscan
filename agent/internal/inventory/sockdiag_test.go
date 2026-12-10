package inventory_test

// TASK-268 TEST (TP-M12-13): the pure sock_diag codec. Checks CHK-M12-238 to
// CHK-M12-244 and CHK-M12-086 of tests/m12/test-plan.md, from TS §3.4 L241,
// L247, #162 (d), (f), (g) and #163 (e). Replies are built here from the
// kernel struct layouts (linux/netlink.h, inet_diag.h), written out
// independently of the code under test, and testdata/sockdiag/ holds replies
// recorded from a 6.18 kernel (with real listeners on 127.0.0.1:47411/tcp
// and 127.0.0.1:47413/udp): the kernel appends 36 bytes of attributes to each
// inet_diag_msg and sends NLMSG_DONE in its own read.

import (
	"encoding/binary"
	"errors"
	"io/fs"
	"math/rand/v2"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"bitscan.local/agent/internal/inventory"
)

// Kernel ABI values, restated from the headers, not from the code.
const (
	tNoop, tError, tDone, tOverrun, tSockDiag = 1, 2, 3, 4, 20
	stListen, stClose, stEstablished          = 10, 7, 1
	af4, af6                                  = 2, 10
)

var ne = binary.NativeEndian

func dumps(t *testing.T) []inventory.Dump {
	t.Helper()
	d := inventory.BuildRequests()
	if len(d) != 4 {
		t.Fatalf("BuildRequests: %d dumps, want 4", len(d))
	}
	return d
}

// dumpFor returns the dump for a family and protocol.
func dumpFor(t *testing.T, fam uint8, proto string) inventory.Dump {
	t.Helper()
	for _, d := range dumps(t) {
		if d.Family == fam && d.Protocol == proto {
			return d
		}
	}
	t.Fatalf("no dump for %d/%s", fam, proto)
	return inventory.Dump{}
}

func nlmsg(typ uint16, seq uint32, payload []byte) []byte {
	b := make([]byte, 16+len(payload))
	ne.PutUint32(b[0:], uint32(len(b))) //nolint:gosec // test messages are a few hundred bytes
	ne.PutUint16(b[4:], typ)
	ne.PutUint16(b[6:], 0x2) // NLM_F_MULTI
	ne.PutUint32(b[8:], seq)
	copy(b[16:], payload)
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	return b
}

type msg struct {
	fam, state uint8
	addr       string
	port       uint16
	uid, inode uint32
	extra      int // attribute bytes after the 72-byte struct
}

func diag(m msg) []byte {
	p := make([]byte, 72+m.extra)
	p[0], p[1] = m.fam, m.state
	binary.BigEndian.PutUint16(p[4:], m.port)
	binary.BigEndian.PutUint16(p[6:], 0)
	a := netip.MustParseAddr(m.addr)
	if m.fam == af4 {
		a4 := a.As4()
		copy(p[8:12], a4[:])
	} else {
		a16 := a.As16()
		copy(p[8:24], a16[:])
	}
	ne.PutUint32(p[40:], 7) // idiag_if: an interface index must never become a zone
	ne.PutUint32(p[64:], m.uid)
	ne.PutUint32(p[68:], m.inode)
	for i := 72; i < len(p); i++ {
		p[i] = 0xAA
	}
	return p
}

func done(seq uint32, code int32) []byte {
	p := make([]byte, 4)
	ne.PutUint32(p, uint32(code)) //nolint:gosec // the kernel writes the signed code as raw 32 bits
	return nlmsg(tDone, seq, p)
}

func nlerr(seq uint32, code int32) []byte {
	p := make([]byte, 20)         // int error + the offending nlmsghdr
	ne.PutUint32(p, uint32(code)) //nolint:gosec // the kernel writes the signed code as raw 32 bits
	return nlmsg(tError, seq, p)
}

func cat(parts ...[]byte) []byte { return slices.Concat(parts...) }

func sock(proto, addr string, port uint16, uid, inode uint32) inventory.Socket {
	return inventory.Socket{Protocol: proto, Address: netip.MustParseAddr(addr), Port: port, UID: uid, Inode: inode}
}

// ---------------------------------------------------------------- CHK-M12-238

func TestBuildRequests(t *testing.T) {
	ds := dumps(t)
	want := []struct {
		fam, proto uint8
		name       string
		states     uint32
	}{
		{af4, 6, "tcp", 1 << 10}, {af6, 6, "tcp", 1 << 10}, {af4, 17, "udp", 1 << 7}, {af6, 17, "udp", 1 << 7},
	}
	seqs := map[uint32]bool{}
	for i, d := range ds {
		m := d.Message
		if len(m) != 16+56 {
			t.Fatalf("dump %d: %d bytes, want 72", i, len(m))
		}
		if got := ne.Uint32(m[0:]); got != 72 {
			t.Errorf("dump %d: nlmsg_len %d", i, got)
		}
		if got := ne.Uint16(m[4:]); got != tSockDiag {
			t.Errorf("dump %d: type %d, want SOCK_DIAG_BY_FAMILY", i, got)
		}
		if got := ne.Uint16(m[6:]); got != 0x1|0x300 {
			t.Errorf("dump %d: flags %#x, want NLM_F_REQUEST|NLM_F_DUMP", i, got)
		}
		seq := ne.Uint32(m[8:])
		if seq != d.Seq || seq == 0 || seqs[seq] {
			t.Errorf("dump %d: seq %d (field %d) not distinct and matching", i, seq, d.Seq)
		}
		seqs[seq] = true
		w := want[i]
		if m[16] != w.fam || m[17] != w.proto || d.Family != w.fam || d.Protocol != w.name {
			t.Errorf("dump %d: family/proto %d/%d (%d/%s), want %d/%d", i, m[16], m[17], d.Family, d.Protocol, w.fam, w.proto)
		}
		if m[18] != 0 {
			t.Errorf("dump %d: extension bits %#x requested", i, m[18])
		}
		if got := ne.Uint32(m[20:]); got != w.states {
			t.Errorf("dump %d: states %#x, want %#x", i, got, w.states)
		}
		for j := 24; j < 72; j++ {
			if m[j] != 0 {
				t.Fatalf("dump %d: sockid byte %d is %#x, want an unfiltered dump", i, j, m[j])
			}
		}
	}
	// Each call is a fresh copy: changing one does not change the next.
	ds[0].Message[16] = 99
	if inventory.BuildRequests()[0].Message[16] != af4 {
		t.Error("BuildRequests shares its buffers between calls")
	}
}

// ---------------------------------------------------------------- CHK-M12-239

func TestParseRecordedKernelReplies(t *testing.T) {
	read := func(n string) []byte {
		b, err := os.ReadFile(filepath.Join("testdata", "sockdiag", n)) //nolint:gosec // fixed testdata names
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	tcp4, udp4 := dumpFor(t, af4, "tcp"), dumpFor(t, af4, "udp")
	items, fin, err := inventory.ParseReplies(read("seq1_tcp4_read0.bin"), tcp4)
	if err != nil || fin {
		t.Fatalf("tcp4 read 0: done=%v err=%v", fin, err)
	}
	want := []inventory.Socket{
		sock("tcp", "127.0.0.1", 33255, 0, 67),
		sock("tcp", "127.0.0.1", 44003, 0, 2263),
		sock("tcp", "0.0.0.0", 2024, 0, 2247),
		sock("tcp", "127.0.0.1", 47411, 0, 31631),
	}
	if !slices.Equal(items, want) {
		t.Errorf("tcp4 items\n got %v\nwant %v", items, want)
	}
	if items, fin, err := inventory.ParseReplies(read("seq1_tcp4_read1.bin"), tcp4); err != nil || !fin || len(items) != 0 {
		t.Errorf("tcp4 read 1 (DONE): %v %v %v", items, fin, err)
	}
	items, fin, err = inventory.ParseReplies(read("seq3_udp4_read0.bin"), udp4)
	if err != nil || fin || !slices.Equal(items, []inventory.Socket{sock("udp", "127.0.0.1", 47413, 0, 31633)}) {
		t.Errorf("udp4: %v %v %v", items, fin, err)
	}
	for _, c := range []struct {
		file string
		d    inventory.Dump
	}{{"seq3_udp4_read1.bin", udp4}, {"seq2_tcp6_read0.bin", dumpFor(t, af6, "tcp")}, {"seq4_udp6_read0.bin", dumpFor(t, af6, "udp")}} {
		if items, fin, err := inventory.ParseReplies(read(c.file), c.d); err != nil || !fin || len(items) != 0 {
			t.Errorf("%s: %v %v %v", c.file, items, fin, err)
		}
	}
	// A recorded reply read for the wrong dump is refused: seq 1 is not seq 3.
	if items, _, err := inventory.ParseReplies(read("seq1_tcp4_read0.bin"), udp4); !errors.Is(err, inventory.ErrMalformed) || items != nil {
		t.Errorf("tcp4 reply parsed as the udp4 dump: %v %v", items, err)
	}
}

func TestParseBuiltReplies(t *testing.T) {
	cases := []struct {
		name  string
		fam   uint8
		proto string
		m     msg
		want  inventory.Socket
	}{
		{"v4 tcp", af4, "tcp", msg{af4, stListen, "192.0.2.10", 8443, 1000, 42, 0}, sock("tcp", "192.0.2.10", 8443, 1000, 42)},
		{"v6 tcp", af6, "tcp", msg{af6, stListen, "2001:db8::1", 443, 0, 4294967295, 0}, sock("tcp", "2001:db8::1", 443, 0, 4294967295)},
		{"v4 udp", af4, "udp", msg{af4, stClose, "0.0.0.0", 53, 101, 7, 0}, sock("udp", "0.0.0.0", 53, 101, 7)},
		{"v6 udp", af6, "udp", msg{af6, stClose, "::", 5353, 4294967295, 8, 0}, sock("udp", "::", 5353, 4294967295, 8)},
		{"v4-mapped", af6, "tcp", msg{af6, stListen, "::ffff:10.1.2.3", 22, 0, 9, 0}, sock("tcp", "::ffff:10.1.2.3", 22, 0, 9)},
		{"port 65535 big-endian", af4, "tcp", msg{af4, stListen, "127.0.0.1", 0xFF01, 0, 1, 0}, sock("tcp", "127.0.0.1", 0xFF01, 0, 1)},
		{"attributes after the struct", af4, "udp", msg{af4, stClose, "10.0.0.1", 123, 0, 3, 36}, sock("udp", "10.0.0.1", 123, 0, 3)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := dumpFor(t, c.fam, c.proto)
			items, fin, err := inventory.ParseReplies(nlmsg(tSockDiag, d.Seq, diag(c.m)), d)
			if err != nil || fin || len(items) != 1 || items[0] != c.want {
				t.Fatalf("got %v done=%v err=%v, want %v", items, fin, err, c.want)
			}
			if items[0].Address.Zone() != "" {
				t.Errorf("zone %q", items[0].Address.Zone())
			}
		})
	}
	// Text forms the upload uses (netip.Addr.String) for the wildcards and a
	// v4-mapped bind.
	for addr, text := range map[string]string{"0.0.0.0": "0.0.0.0", "::": "::", "::ffff:10.1.2.3": "::ffff:10.1.2.3"} {
		if got := netip.MustParseAddr(addr).String(); got != text {
			t.Errorf("%s text %q", addr, got)
		}
	}
}

// ---------------------------------------------------------------- CHK-M12-240

func TestParseMultiMessageAndSplitDumps(t *testing.T) {
	d := dumpFor(t, af4, "tcp")
	a := nlmsg(tSockDiag, d.Seq, diag(msg{af4, stListen, "10.0.0.1", 1, 0, 1, 0}))
	b := nlmsg(tSockDiag, d.Seq, diag(msg{af4, stListen, "10.0.0.2", 2, 0, 2, 36}))
	c := nlmsg(tSockDiag, d.Seq, diag(msg{af4, stListen, "10.0.0.3", 3, 0, 3, 0}))
	items, fin, err := inventory.ParseReplies(cat(a, nlmsg(tNoop, d.Seq, nil), b), d)
	if err != nil || fin || len(items) != 2 || items[1].Port != 2 {
		t.Fatalf("read 1: %v %v %v", items, fin, err)
	}
	items, fin, err = inventory.ParseReplies(cat(c, done(d.Seq, 0)), d)
	if err != nil || !fin || len(items) != 1 || items[0].Port != 3 {
		t.Fatalf("read 2: %v %v %v", items, fin, err)
	}
	// DONE without a payload is still the end.
	if _, fin, err := inventory.ParseReplies(nlmsg(tDone, d.Seq, nil), d); err != nil || !fin {
		t.Errorf("bare DONE: %v %v", fin, err)
	}
	// Anything after DONE is refused, and the items before it are not returned.
	items, fin, err = inventory.ParseReplies(cat(a, done(d.Seq, 0), b), d)
	if !errors.Is(err, inventory.ErrMalformed) || items != nil || fin {
		t.Errorf("data after DONE: %v %v %v", items, fin, err)
	}
	// An empty read is no items, not done, no error.
	if items, fin, err := inventory.ParseReplies(nil, d); err != nil || fin || len(items) != 0 {
		t.Errorf("empty: %v %v %v", items, fin, err)
	}
	// nlmsg_len excludes trailing padding (netlink ABI): a message whose
	// length is not a multiple of 4 is followed by its padding, and the last
	// message may lack it.
	odd := diag(msg{af4, stListen, "10.0.0.9", 9, 0, 9, 1}) // 73-byte payload
	m := nlmsg(tSockDiag, d.Seq, odd)                       // padded to 92, length field 89
	items, _, err = inventory.ParseReplies(cat(m, c), d)
	if err != nil || len(items) != 2 || items[0].Port != 9 || items[1].Port != 3 {
		t.Errorf("unaligned length then a message: %v %v", items, err)
	}
	if items, _, err := inventory.ParseReplies(m[:89], d); err != nil || len(items) != 1 {
		t.Errorf("unaligned last message without padding: %v %v", items, err)
	}
}

// ---------------------------------------------------------------- CHK-M12-241

func TestParseNetlinkErrors(t *testing.T) {
	d := dumpFor(t, af6, "udp")
	ok := nlmsg(tSockDiag, d.Seq, diag(msg{af6, stClose, "::1", 9, 0, 1, 0}))
	for _, c := range []struct {
		name  string
		b     []byte
		errno syscall.Errno
		is    error
	}{
		{"EPERM", nlerr(d.Seq, -1), syscall.EPERM, fs.ErrPermission},
		{"EACCES", nlerr(d.Seq, -13), syscall.EACCES, fs.ErrPermission},
		{"ENOENT after an item", cat(ok, nlerr(d.Seq, -2)), syscall.ENOENT, fs.ErrNotExist},
		{"DONE carrying -EINTR", done(d.Seq, -4), syscall.EINTR, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			items, fin, err := inventory.ParseReplies(c.b, d)
			if !errors.Is(err, c.errno) || items != nil || fin {
				t.Fatalf("got %v %v %v, want errors.Is %v and no items", items, fin, err, c.errno)
			}
			if c.is != nil && !errors.Is(err, c.is) {
				t.Errorf("%v is not %v", err, c.is)
			}
			if errors.Is(err, inventory.ErrMalformed) {
				t.Errorf("a kernel error reported as malformed: %v", err)
			}
		})
	}
	// Error 0 is an ack: skipped, the dump goes on.
	items, fin, err := inventory.ParseReplies(cat(nlerr(d.Seq, 0), ok, done(d.Seq, 0)), d)
	if err != nil || !fin || len(items) != 1 {
		t.Errorf("ack: %v %v %v", items, fin, err)
	}
	// A positive code, a short NLMSG_ERROR and an overrun are malformed.
	for name, b := range map[string][]byte{
		"positive": nlerr(d.Seq, 5),
		"short":    nlmsg(tError, d.Seq, []byte{1, 2}),
		"overrun":  cat(ok, nlmsg(tOverrun, d.Seq, nil)),
	} {
		if items, _, err := inventory.ParseReplies(b, d); !errors.Is(err, inventory.ErrMalformed) || items != nil {
			t.Errorf("%s: %v %v", name, items, err)
		}
	}
}

// ---------------------------------------------------------------- CHK-M12-242

func TestParseMalformed(t *testing.T) {
	d := dumpFor(t, af4, "tcp")
	good := nlmsg(tSockDiag, d.Seq, diag(msg{af4, stListen, "10.0.0.1", 80, 0, 1, 0}))
	withLen := func(n uint32) []byte {
		b := slices.Clone(good)
		ne.PutUint32(b[0:], n)
		return b
	}
	cases := map[string][]byte{
		"header 15 bytes":       good[:15],
		"nlmsg_len 15":          withLen(15),
		"nlmsg_len 0":           withLen(0),
		"nlmsg_len past buffer": withLen(uint32(len(good) + 4)), //nolint:gosec // a small test buffer length
		"payload 71 bytes":      nlmsg(tSockDiag, d.Seq, diag(msg{af4, stListen, "10.0.0.1", 80, 0, 1, 0})[:71]),
		"family AF_INET6 in v4": nlmsg(tSockDiag, d.Seq, diag(msg{af6, stListen, "::1", 80, 0, 1, 0})),
		"family 0":              nlmsg(tSockDiag, d.Seq, make([]byte, 72)),
		"unknown type 99":       nlmsg(99, d.Seq, nil),
		"wrong seq":             nlmsg(tSockDiag, d.Seq+1, diag(msg{af4, stListen, "10.0.0.1", 80, 0, 1, 0})),
		"trailing 3 bytes":      cat(good, []byte{1, 2, 3}),
	}
	for name, b := range cases {
		// Valid messages first: none of them may come back (CHK-M12-390).
		for _, prefix := range [][]byte{nil, good, cat(good, good)} {
			items, fin, err := inventory.ParseReplies(cat(prefix, b), d)
			if !errors.Is(err, inventory.ErrMalformed) {
				t.Errorf("%s (after %d bytes): err %v, want ErrMalformed", name, len(prefix), err)
			}
			if items != nil || fin {
				t.Errorf("%s (after %d bytes): items %v done %v from a malformed reply", name, len(prefix), items, fin)
			}
		}
	}
}

// ---------------------------------------------------------------- CHK-M12-243

func TestParseFilters(t *testing.T) {
	tcp, udp := dumpFor(t, af4, "tcp"), dumpFor(t, af6, "udp")
	tcpIn := cat(
		nlmsg(tSockDiag, tcp.Seq, diag(msg{af4, stListen, "10.0.0.1", 22, 0, 1, 0})),
		nlmsg(tSockDiag, tcp.Seq, diag(msg{af4, stEstablished, "10.0.0.1", 22, 0, 2, 0})),
		nlmsg(tSockDiag, tcp.Seq, diag(msg{af4, stClose, "10.0.0.1", 23, 0, 3, 0})),
		nlmsg(tSockDiag, tcp.Seq, diag(msg{af4, stListen, "0.0.0.0", 0, 0, 4, 0})), // a TCP listener is kept even on port 0
	)
	items, _, err := inventory.ParseReplies(tcpIn, tcp)
	if err != nil || !slices.Equal(items, []inventory.Socket{sock("tcp", "10.0.0.1", 22, 0, 1), sock("tcp", "0.0.0.0", 0, 0, 4)}) {
		t.Errorf("tcp filter: %v %v", items, err)
	}
	udpIn := cat(
		nlmsg(tSockDiag, udp.Seq, diag(msg{af6, stClose, "fe80::1", 546, 0, 1, 0})),
		nlmsg(tSockDiag, udp.Seq, diag(msg{af6, stClose, "::", 0, 0, 2, 0})),         // port 0: dropped (#162 (g))
		nlmsg(tSockDiag, udp.Seq, diag(msg{af6, stEstablished, "::1", 53, 0, 3, 0})), // connected: dropped
		nlmsg(tSockDiag, udp.Seq, diag(msg{af6, stListen, "::1", 54, 0, 4, 0})),
	)
	items, _, err = inventory.ParseReplies(udpIn, udp)
	if err != nil || !slices.Equal(items, []inventory.Socket{sock("udp", "fe80::1", 546, 0, 1)}) {
		t.Fatalf("udp filter: %v %v", items, err)
	}
	if z := items[0].Address.Zone(); z != "" || strings.Contains(items[0].Address.String(), "%") {
		t.Errorf("link-local carries a zone: %q", items[0].Address.String())
	}
}

// ---------------------------------------------------------------- CHK-M12-244

func TestSelectOrderAndCut(t *testing.T) {
	ordered := []inventory.Socket{
		sock("tcp", "10.0.0.2", 9, 0, 1),
		sock("tcp", "10.0.0.10", 9, 0, 1),
		sock("tcp", "255.255.255.255", 9, 0, 1),
		sock("tcp", "::", 9, 0, 1),
		sock("tcp", "::1", 9, 0, 0),
		sock("tcp", "::1", 9, 0, 5),
		sock("tcp", "0.0.0.0", 10, 0, 1),
		sock("udp", "0.0.0.0", 1, 0, 1),
		sock("udp", "::ffff:0.0.0.1", 1, 0, 1),
	}
	rng := rand.New(rand.NewPCG(268, 2026)) //nolint:gosec // a seeded shuffle for repeatable order tests, not a secret
	for range 50 {
		in := slices.Clone(ordered)
		rng.Shuffle(len(in), func(i, j int) { in[i], in[j] = in[j], in[i] })
		got, tr := inventory.Select(in, inventory.MaxSockets)
		if tr || !slices.Equal(got, ordered) {
			t.Fatalf("order\n got %v\nwant %v", got, ordered)
		}
	}
	if inventory.MaxSockets != 2000 {
		t.Fatalf("MaxSockets = %d", inventory.MaxSockets)
	}
	mk := func(n int) []inventory.Socket {
		s := make([]inventory.Socket, n)
		for i := range s {
			s[i] = sock("tcp", "10.0.0.1", uint16(i+1), 0, uint32(i))
		}
		rng.Shuffle(n, func(i, j int) { s[i], s[j] = s[j], s[i] })
		return s
	}
	got, tr := inventory.Select(mk(2000), inventory.MaxSockets)
	if tr || len(got) != 2000 {
		t.Errorf("2000: %d %v", len(got), tr)
	}
	got, tr = inventory.Select(mk(2001), inventory.MaxSockets)
	if !tr || len(got) != 2000 || got[0].Port != 1 || got[1999].Port != 2000 {
		t.Errorf("2001: %d %v first %v last %v", len(got), tr, got[0], got[len(got)-1])
	}
	// Repeats of the (protocol, address, port, inode) key are dropped before
	// the cut: 2,001 inputs with one repeat are 2,000, not truncated.
	in := mk(2000)
	in = append(in, in[17])
	got, tr = inventory.Select(in, inventory.MaxSockets)
	if tr || len(got) != 2000 {
		t.Errorf("repeat: %d %v", len(got), tr)
	}
	// Same port and address, different inode: both kept.
	got, _ = inventory.Select([]inventory.Socket{sock("udp", "::", 53, 0, 2), sock("udp", "::", 53, 0, 1)}, 10)
	if len(got) != 2 || got[0].Inode != 1 {
		t.Errorf("inode tie: %v", got)
	}
	// Empty and nil give an empty, non-nil slice; the input is not reordered.
	if got, tr := inventory.Select(nil, 10); got == nil || len(got) != 0 || tr {
		t.Errorf("nil: %#v %v", got, tr)
	}
	in = []inventory.Socket{sock("udp", "::", 1, 0, 1), sock("tcp", "::", 1, 0, 1)}
	inventory.Select(in, 10)
	if in[0].Protocol != "udp" {
		t.Error("Select reordered its input")
	}
	if got, tr := inventory.Select(in, 0); len(got) != 0 || !tr {
		t.Errorf("limit 0: %v %v", got, tr)
	}
}

// ---------------------------------------------------------------- CHK-M12-086

// FuzzParseReplies: no panic on any bytes, an error never comes with items or
// done, and every item is inside the TS §3.4 set for its dump.
func FuzzParseReplies(f *testing.F) {
	files, _ := filepath.Glob(filepath.Join("testdata", "sockdiag", "*.bin"))
	for _, p := range files {
		b, err := os.ReadFile(p) //nolint:gosec // paths from Glob over testdata
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b, uint8(0))
	}
	seq := uint32(1)
	f.Add(cat(nlmsg(tSockDiag, seq, diag(msg{af4, stListen, "10.0.0.1", 80, 0, 1, 36})), done(seq, 0)), uint8(0))
	f.Add(nlerr(seq, -1), uint8(0))
	f.Fuzz(func(t *testing.T, b []byte, which uint8) {
		ds := inventory.BuildRequests()
		d := ds[int(which)%len(ds)]
		items, fin, err := inventory.ParseReplies(b, d)
		if err != nil {
			if items != nil || fin {
				t.Fatalf("error %v with items %v done %v", err, items, fin)
			}
			return
		}
		for _, s := range items {
			if s.Protocol != d.Protocol || s.Address.Zone() != "" || (s.Address.Is4() != (d.Family == af4)) {
				t.Fatalf("item %v outside dump %d/%s", s, d.Family, d.Protocol)
			}
			if s.Protocol == "udp" && s.Port == 0 {
				t.Fatalf("udp port 0 kept: %v", s)
			}
		}
		got, _ := inventory.Select(items, inventory.MaxSockets)
		if len(got) > inventory.MaxSockets {
			t.Fatalf("Select kept %d", len(got))
		}
	})
}
