package wire_test

// TASK-267 TEST (TP-M12-12): the M12 inventory members and the heartbeat
// server_version on the agent side. Checks CHK-M12-230 to CHK-M12-234 of
// tests/m12/test-plan.md, from TS §6.5 L1377, L1415-L1416, #162, #165 and
// the lead decisions of 2026-12-10 (inode 0..2^53-1; a server_version that
// breaks the pattern makes the whole answer invalid). The 0.6.0 goldens in
// testdata/ were produced by the 0.6.0 wire package (HEAD of main before M12)
// from the shared fixtures named in their file names; they are the oracle
// for "byte-identical to the 0.6.0 body".

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"bitscan.local/agent/internal/agent/wire"
)

func readFixture(t *testing.T, rel string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Clean(filepath.Join(fixturesDir, filepath.FromSlash(rel))))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func decodeInventory(t *testing.T, b []byte) wire.InventoryBody {
	t.Helper()
	var v wire.InventoryBody
	if err := wire.DecodeStrict(b, &v); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return v
}

func jsonEqual(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatal(err)
	}
	return reflect.DeepEqual(x, y)
}

func strp(s string) *string { return &s }

// ---------------------------------------------------------------- CHK-M12-231

// Both members absent: the body is byte for byte what 0.6.0 sent.
func TestMembersAbsentBodyIsThe060Body(t *testing.T) {
	for fx, golden := range map[string]string{
		"inventory/request_valid_multi_arch.json":            "testdata/inventory_v060_multi_arch.json",
		"inventory/request_valid_raw_emoji_and_escapes.json": "testdata/inventory_v060_raw_emoji_and_escapes.json",
	} {
		v := decodeInventory(t, readFixture(t, fx))
		if v.ListenSockets.State != wire.MemberAbsent || v.Processes.State != wire.MemberAbsent {
			t.Fatalf("%s: a 0.6.0 body must decode with both members absent", fx)
		}
		got, err := wire.Encode(v)
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(filepath.Clean(golden))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s: body differs from the 0.6.0 encoding\n got %s\nwant %s", fx, got, want)
		}
		if bytes.Contains(got, []byte("listen_sockets")) || bytes.Contains(got, []byte("processes")) {
			t.Errorf("%s: an absent member must not be a key", fx)
		}
	}
}

func TestMemberStatesEncode(t *testing.T) {
	base := decodeInventory(t, readFixture(t, "inventory/request_valid_zero_packages.json"))
	sock := wire.ListenSocketItem{Protocol: "tcp", Address: "0.0.0.0", Port: 22, UID: 0, UserName: strp("root"), Inode: 1}
	cases := []struct {
		name      string
		socks     wire.Member[wire.ListenSocketItem]
		procs     wire.Member[wire.ProcessItem]
		wantSocks string // "" = key absent
		wantProcs string
	}{
		{"both failed", wire.Member[wire.ListenSocketItem]{State: wire.MemberFailed}, wire.Member[wire.ProcessItem]{State: wire.MemberFailed}, "null", "null"},
		{"failed and absent", wire.Member[wire.ListenSocketItem]{State: wire.MemberFailed}, wire.Member[wire.ProcessItem]{}, "null", ""},
		{"absent and present empty", wire.Member[wire.ListenSocketItem]{}, wire.Member[wire.ProcessItem]{State: wire.MemberPresent, Items: []wire.ProcessItem{}}, "", `{"truncated":false,"items":[]}`},
		{"present truncated", wire.Member[wire.ListenSocketItem]{State: wire.MemberPresent, Truncated: true, Items: []wire.ListenSocketItem{sock}}, wire.Member[wire.ProcessItem]{State: wire.MemberFailed},
			`{"truncated":true,"items":[{"protocol":"tcp","address":"0.0.0.0","port":22,"uid":0,"user_name":"root","inode":1}]}`, "null"},
		// A failed member still sends its key as null, even when Truncated or
		// Items were set by mistake: nothing of a failed source is sent.
		{"failed ignores leftovers", wire.Member[wire.ListenSocketItem]{State: wire.MemberFailed, Truncated: true, Items: []wire.ListenSocketItem{sock}}, wire.Member[wire.ProcessItem]{}, "null", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := base
			b.ListenSockets, b.Processes = c.socks, c.procs
			out, err := wire.Encode(b)
			if err != nil {
				t.Fatalf("encode: %v", err)
			}
			var m map[string]json.RawMessage
			if err := json.Unmarshal(out, &m); err != nil {
				t.Fatal(err)
			}
			for key, want := range map[string]string{"listen_sockets": c.wantSocks, "processes": c.wantProcs} {
				got, ok := m[key]
				switch {
				case want == "" && ok:
					t.Errorf("%s: absent member sent as %s", key, got)
				case want != "" && !ok:
					t.Errorf("%s: key missing, want %s", key, want)
				case want != "" && string(got) != want:
					t.Errorf("%s = %s, want %s", key, got, want)
				}
			}
			// The keys come after the three 0.6.0 keys, in this order.
			if i, j := bytes.Index(out, []byte(`"list_sha256"`)), bytes.Index(out, []byte(`"listen_sockets"`)); j >= 0 && j < i {
				t.Errorf("listen_sockets before list_sha256: %s", out)
			}
		})
	}
}

// A present member with nil items is refused before sending; so is a
// direct Marshal of an absent member.
func TestPresentNilItemsAndAbsentMarshalRefused(t *testing.T) {
	b := decodeInventory(t, readFixture(t, "inventory/request_valid_zero_packages.json"))
	b.Processes = wire.Member[wire.ProcessItem]{State: wire.MemberPresent}
	if _, err := wire.Encode(b); err == nil {
		t.Error("present member with nil items accepted")
	}
	if _, err := json.Marshal(wire.Member[wire.ProcessItem]{}); err == nil {
		t.Error("an absent member marshalled to a value")
	}
}

// ---------------------------------------------------------------- CHK-M12-230

func TestMemberFixturesDecodeToTheirStates(t *testing.T) {
	cases := map[string][2]wire.MemberState{
		"inventory/request_valid_members_present.json":                        {wire.MemberPresent, wire.MemberPresent},
		"inventory/request_valid_members_null.json":                           {wire.MemberFailed, wire.MemberFailed},
		"inventory/request_valid_members_sockets_present_processes_null.json": {wire.MemberPresent, wire.MemberFailed},
		"inventory/request_valid_members_processes_only.json":                 {wire.MemberAbsent, wire.MemberPresent},
		"inventory/request_valid_members_empty_items.json":                    {wire.MemberPresent, wire.MemberPresent},
		"inventory/request_valid_zero_packages.json":                          {wire.MemberAbsent, wire.MemberAbsent},
	}
	for fx, want := range cases {
		raw := readFixture(t, fx)
		v := decodeInventory(t, raw)
		if got := [2]wire.MemberState{v.ListenSockets.State, v.Processes.State}; got != want {
			t.Errorf("%s: states %v, want %v", fx, got, want)
		}
		out, err := wire.Encode(v)
		if err != nil {
			t.Fatalf("%s: encode: %v", fx, err)
		}
		if !jsonEqual(t, raw, out) {
			t.Errorf("%s: re-encoded body differs\n got %s", fx, out)
		}
	}
}

func TestPresentFixtureValues(t *testing.T) {
	v := decodeInventory(t, readFixture(t, "inventory/request_valid_members_present.json"))
	s := v.ListenSockets.Items
	if len(s) != 5 || v.ListenSockets.Truncated {
		t.Fatalf("sockets: %d items, truncated %v", len(s), v.ListenSockets.Truncated)
	}
	if s[1].Inode != 9007199254740991 || s[1].UID != 4294967295 || s[1].Port != 0 || s[1].UserName != nil {
		t.Errorf("socket bounds not kept: %+v", s[1])
	}
	p := v.Processes.Items
	if len(p) != 4 || p[1].PID != 2147483647 || p[1].SystemdUnit != nil || p[2].Comm != "a) (b é" {
		t.Errorf("process values not kept: %+v", p)
	}
	if got := p[1].StartedAt.Time().UTC().Format("2006-01-02T15:04:05Z07:00"); got != "2026-12-10T07:00:00Z" {
		t.Errorf("started_at offset not applied: %s", got)
	}
}

// ---------------------------------------------------------------- CHK-M12-232

func TestHeartbeatServerVersion(t *testing.T) {
	base := `{"job_pull_seconds":300,"max_parallel_plugins":2,"max_parallel_jobs":2,"server_time":"2026-12-10T08:00:00Z"`
	for _, c := range []struct {
		name, tail string
		ok         bool
		want       string // "" = nil
	}{
		{"absent", ``, true, ""},
		{"0.7.0", `,"server_version":"0.7.0"`, true, "0.7.0"},
		{"suffix", `,"server_version":"0.7.0-1+b2~x.y"`, true, "0.7.0-1+b2~x.y"},
		{"32 chars", `,"server_version":"10.20.30-rc.1+b2~x.yz-0123456789"`, true, "10.20.30-rc.1+b2~x.yz-0123456789"},
		{"33 chars", `,"server_version":"1.2.3-aaaaaaaaaaaaaaaaaaaaaaaaaaa"`, false, ""},
		{"null", `,"server_version":null`, false, ""},
		{"banana (whole answer refused, lead 2026-12-10)", `,"server_version":"banana"`, false, ""},
		{"two parts", `,"server_version":"0.7"`, false, ""},
		{"v prefix", `,"server_version":"v0.7.0"`, false, ""},
		{"empty", `,"server_version":""`, false, ""},
		{"number", `,"server_version":7`, false, ""},
		{"command still refused", `,"server_version":"0.7.0","command":"id"`, false, ""},
		{"processes key refused", `,"processes":[]`, false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			var r wire.HeartbeatResponse
			err := wire.DecodeStrict([]byte(base+c.tail+"}"), &r)
			if (err == nil) != c.ok {
				t.Fatalf("err = %v, want ok=%v", err, c.ok)
			}
			if !c.ok {
				return
			}
			if c.want == "" {
				if r.ServerVersion != nil {
					t.Errorf("absent key decoded as %q", *r.ServerVersion)
				}
				return
			}
			if r.ServerVersion == nil || string(*r.ServerVersion) != c.want {
				t.Errorf("server_version = %v, want %q", r.ServerVersion, c.want)
			}
		})
	}
}

// ---------------------------------------------------------------- CHK-M12-234

// Encode (the agent's own check before sending) refuses every value the
// manager would refuse, so an agent bug fails here, not as a 422.
func TestEncodeRefusesOutOfContractItems(t *testing.T) {
	base := decodeInventory(t, readFixture(t, "inventory/request_valid_zero_packages.json"))
	okSock := wire.ListenSocketItem{Protocol: "udp", Address: "::", Port: 0, UID: 4294967295, UserName: nil, Inode: 9007199254740991}
	okProc := wire.ProcessItem{PID: 1, PPID: 0, UID: 0, UserName: strp(strings.Repeat("é", 64)), Comm: strings.Repeat("é", 16),
		StartedAt: decodeInventory(t, readFixture(t, "inventory/request_valid_members_present.json")).Processes.Items[0].StartedAt}
	socks := func(s wire.ListenSocketItem) wire.InventoryBody {
		b := base
		b.ListenSockets = wire.Member[wire.ListenSocketItem]{State: wire.MemberPresent, Items: []wire.ListenSocketItem{s}}
		return b
	}
	procs := func(p wire.ProcessItem) wire.InventoryBody {
		b := base
		b.Processes = wire.Member[wire.ProcessItem]{State: wire.MemberPresent, Items: []wire.ProcessItem{p}}
		return b
	}
	if _, err := wire.Encode(socks(okSock)); err != nil {
		t.Fatalf("maximal socket refused: %v", err)
	}
	if _, err := wire.Encode(procs(okProc)); err != nil {
		t.Fatalf("maximal process refused: %v", err)
	}
	bad := map[string]wire.InventoryBody{}
	mutS := func(name string, f func(*wire.ListenSocketItem)) {
		s := okSock
		f(&s)
		bad["socket "+name] = socks(s)
	}
	mutP := func(name string, f func(*wire.ProcessItem)) {
		p := okProc
		f(&p)
		bad["process "+name] = procs(p)
	}
	mutS("inode 2^53", func(s *wire.ListenSocketItem) { s.Inode = 9007199254740992 })
	mutS("inode -1", func(s *wire.ListenSocketItem) { s.Inode = -1 })
	mutS("port 65536", func(s *wire.ListenSocketItem) { s.Port = 65536 })
	mutS("port -1", func(s *wire.ListenSocketItem) { s.Port = -1 })
	mutS("uid 2^32", func(s *wire.ListenSocketItem) { s.UID = 4294967296 })
	mutS("protocol sctp", func(s *wire.ListenSocketItem) { s.Protocol = "sctp" })
	mutS("address zone", func(s *wire.ListenSocketItem) { s.Address = "fe80::1%eth0" })
	mutS("address prefix", func(s *wire.ListenSocketItem) { s.Address = "10.0.0.0/8" })
	mutS("address words", func(s *wire.ListenSocketItem) { s.Address = "localhost" })
	mutS("user_name 65", func(s *wire.ListenSocketItem) { s.UserName = strp(strings.Repeat("u", 65)) })
	mutS("user_name empty", func(s *wire.ListenSocketItem) { s.UserName = strp("") })
	mutS("user_name NUL", func(s *wire.ListenSocketItem) { s.UserName = strp("r\x00t") })
	mutP("pid 2^31", func(p *wire.ProcessItem) { p.PID = 2147483648 })
	mutP("ppid -1", func(p *wire.ProcessItem) { p.PPID = -1 })
	mutP("comm empty", func(p *wire.ProcessItem) { p.Comm = "" })
	mutP("comm 17", func(p *wire.ProcessItem) { p.Comm = strings.Repeat("é", 17) })
	mutP("comm NUL", func(p *wire.ProcessItem) { p.Comm = "a\x00b" })
	mutP("unit 256", func(p *wire.ProcessItem) { p.SystemdUnit = strp(strings.Repeat("x", 256)) })
	mutP("unit empty", func(p *wire.ProcessItem) { p.SystemdUnit = strp("") })
	b := base
	b.ListenSockets = wire.Member[wire.ListenSocketItem]{State: wire.MemberPresent, Items: make([]wire.ListenSocketItem, 2001)}
	for i := range b.ListenSockets.Items {
		b.ListenSockets.Items[i] = okSock
	}
	bad["2001 sockets"] = b
	b2 := base
	b2.Processes = wire.Member[wire.ProcessItem]{State: wire.MemberPresent, Items: make([]wire.ProcessItem, 5001)}
	for i := range b2.Processes.Items {
		b2.Processes.Items[i] = okProc
	}
	bad["5001 processes"] = b2
	for name, body := range bad {
		if out, err := wire.Encode(body); err == nil {
			t.Errorf("%s: encoded %d bytes, want a refusal", name, len(out))
		}
	}
	// The caps themselves pass.
	b3 := base
	b3.ListenSockets = wire.Member[wire.ListenSocketItem]{State: wire.MemberPresent, Items: b.ListenSockets.Items[:2000]}
	b3.Processes = wire.Member[wire.ProcessItem]{State: wire.MemberPresent, Items: b2.Processes.Items[:5000]}
	if _, err := wire.Encode(b3); err != nil {
		t.Errorf("2000 sockets and 5000 processes refused: %v", err)
	}
}

// The item types carry no command-line, environment or owning-process field
// (TS §3.4 L241-L242), whatever the tags say.
func TestItemTypesHaveNoForbiddenFields(t *testing.T) {
	for _, typ := range []reflect.Type{reflect.TypeFor[wire.ListenSocketItem](), reflect.TypeFor[wire.ProcessItem]()} {
		for i := range typ.NumField() {
			f := typ.Field(i)
			name := strings.ToLower(f.Name + " " + f.Tag.Get("json"))
			for _, bad := range []string{"cmd", "cmdline", "args", "argv", "environ", "env", "exe", "cwd"} {
				for _, word := range strings.Fields(strings.NewReplacer("_", " ").Replace(name)) {
					if word == bad {
						t.Errorf("%s.%s looks like a forbidden field (%s)", typ.Name(), f.Name, bad)
					}
				}
			}
		}
		if typ.Name() == "ListenSocketItem" {
			for i := range typ.NumField() {
				if n := strings.ToLower(typ.Field(i).Name); n == "pid" || n == "comm" {
					t.Errorf("socket item names its owning process: %s", n)
				}
			}
		}
	}
}
