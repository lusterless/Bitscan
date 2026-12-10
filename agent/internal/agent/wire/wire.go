// Package wire holds the agent side of the frozen agent wire contract: TS §6.5
// and the agent components of manager/openapi.json (#60 field table).
//
// Every key is always sent: nullable keys are pointers that encode as null,
// and no json tag drops empty values. Tag `wire` carries the schema bounds
// that Validate checks: min/max (code points for strings, items for arrays,
// value for integers), nul (U+0000 allowed), uniq, only=<kind> (key present
// only for that job kind), opt (key may be absent) and null (with opt, the
// key may also be null: the tri-state inventory members).
package wire

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// 9007199254740991 below is 2^53 − 1, the bound of every 64-bit counter
// (decisions 2026-10-23).

type EnrolRequest struct {
	Hostname     string    `json:"hostname" wire:"min=1,max=255"`
	MachineID    MachineID `json:"machine_id"`
	AgentVersion string    `json:"agent_version" wire:"min=1,max=32"`
	OsID         *string   `json:"os_id" wire:"max=32"`
	OsVersionID  *string   `json:"os_version_id" wire:"max=16"`
	OsPrettyName *string   `json:"os_pretty_name" wire:"max=128"`
}

type EnrolResponse struct {
	AgentID    UUID        `json:"agent_id"`
	AgentToken AgentToken  `json:"agent_token"`
	IssuedAt   Time        `json:"issued_at"`
	ExpiresAt  Time        `json:"expires_at"`
	Status     EnrolStatus `json:"status"`
}

type HeartbeatRequest struct {
	AgentVersion  string       `json:"agent_version" wire:"min=1,max=32"`
	UptimeS       int64        `json:"uptime_s" wire:"min=0,max=9007199254740991"`
	LastPullAt    *Time        `json:"last_pull_at"`
	CurrentJobID  *UUID        `json:"current_job_id"`
	SpoolBytes    int64        `json:"spool_bytes" wire:"min=0,max=9007199254740991"`
	LastError     *string      `json:"last_error" wire:"max=1024"`
	RunnerHelpers []HelperName `json:"runner_helpers" wire:"max=8,uniq"`
	Clock         Time         `json:"clock"`
}

type HeartbeatResponse struct {
	JobPullSeconds     int `json:"job_pull_seconds" wire:"min=60,max=3600"`
	MaxParallelPlugins int `json:"max_parallel_plugins" wire:"min=1,max=8"`
	// MaxParallelJobs is sent only to agents 0.5.0 or later (TS §3.3,
	// §6.5; owner decision 2026-11-14); absent from older managers.
	MaxParallelJobs *int `json:"max_parallel_jobs" wire:"opt,min=1,max=4"`
	ServerTime      Time `json:"server_time"`
	// ServerVersion is the manager's version, sent only to agents 0.7.0 or
	// later (TS §3.3, §6.5; #165); absent from older managers.
	ServerVersion *ServerVersion `json:"server_version" wire:"opt,max=32"`
}

type JobsResponse struct {
	Jobs []Job `json:"jobs" wire:"max=10"`
}

// Job is an InventoryJob or a ComplianceJob; an inventory job has no plugins
// or redaction_patterns key (TS §6.5 L1182).
type Job struct {
	JobID             UUID         `json:"job_id"`
	AgentID           UUID         `json:"agent_id"`
	Kind              JobKind      `json:"kind"`
	PickupBy          Time         `json:"pickup_by"`
	Plugins           []PluginSpec `json:"plugins" wire:"max=5000,only=compliance"`
	Cmax              *CmaxJob     `json:"cmax" wire:"only=cluster_audit"`
	RedactionPatterns []string     `json:"redaction_patterns" wire:"max=50,nul,only=compliance|cluster_audit"`
}

// MarshalJSON writes only the keys of the job's kind (TS §6.5), so a
// compliance job carries no cmax key and an inventory job no plugins.
func (j Job) MarshalJSON() ([]byte, error) {
	type head struct {
		JobID    UUID    `json:"job_id"`
		AgentID  UUID    `json:"agent_id"`
		Kind     JobKind `json:"kind"`
		PickupBy Time    `json:"pickup_by"`
	}
	h := head{j.JobID, j.AgentID, j.Kind, j.PickupBy}
	var v any
	switch j.Kind {
	case KindCompliance:
		v = struct {
			head
			Plugins           []PluginSpec `json:"plugins"`
			RedactionPatterns []string     `json:"redaction_patterns"`
		}{h, j.Plugins, j.RedactionPatterns}
	case KindClusterAudit:
		v = struct {
			head
			Cmax              *CmaxJob `json:"cmax"`
			RedactionPatterns []string `json:"redaction_patterns"`
		}{h, j.Cmax, j.RedactionPatterns}
	default:
		v = h
	}
	return encodePlain(v)
}

// encodePlain is JSON without HTML escaping and without a trailing newline.
func encodePlain(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("wire: encode: %w", err)
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// CmaxJob is a cluster_audit job's fixed audit inputs (TS §3.8, §6.5; owner
// decision 2026-11-23). Kubeconfig only says whether the job has one to fetch.
type CmaxJob struct {
	Target     string      `json:"target"`
	Kubeconfig bool        `json:"kubeconfig"`
	Vars       CmaxVars    `json:"vars"`
	Checks     []CmaxCheck `json:"checks" wire:"min=1,max=5000"`
}

// CmaxVars holds only the TS §3.8 allow-listed variables (null when unset).
// The manager checks each value; cmax-helper checks them again.
type CmaxVars struct {
	GPUDRA            *string `json:"CLUSTERMAX_K8S_GPU_DRA"`
	GPUDRADeviceClass *string `json:"CLUSTERMAX_K8S_GPU_DRA_DEVICE_CLASS"`
	GPUDRADriver      *string `json:"CLUSTERMAX_K8S_GPU_DRA_DRIVER"`
	AuditK8sNamespace *string `json:"CLUSTERMAX_AUDIT_K8S_NAMESPACE"`
	TenantNamespace   *string `json:"CLUSTERMAX_AUDIT_TENANT_NAMESPACE"`
}

// Map is the set variables by name, for the helper request.
func (v CmaxVars) Map() map[string]string {
	out := map[string]string{}
	for name, val := range map[string]*string{
		"CLUSTERMAX_K8S_GPU_DRA":              v.GPUDRA,
		"CLUSTERMAX_K8S_GPU_DRA_DEVICE_CLASS": v.GPUDRADeviceClass,
		"CLUSTERMAX_K8S_GPU_DRA_DRIVER":       v.GPUDRADriver,
		"CLUSTERMAX_AUDIT_K8S_NAMESPACE":      v.AuditK8sNamespace,
		"CLUSTERMAX_AUDIT_TENANT_NAMESPACE":   v.TenantNamespace,
	} {
		if val != nil {
			out[name] = *val
		}
	}
	return out
}

type CmaxCheck struct {
	PluginUUID UUID   `json:"plugin_uuid"`
	CheckID    string `json:"check_id" wire:"min=1,max=128"`
}

// CmaxRun goes once, in the final batch of a cluster_audit job (TS §6.5).
type CmaxRun struct {
	ExitCode   int64   `json:"exit_code" wire:"min=-2147483648,max=2147483647"`
	ErrorLine  *string `json:"error_line" wire:"max=512"`
	StartedAt  Time    `json:"started_at"`
	FinishedAt Time    `json:"finished_at"`
}

type PluginSpec struct {
	PluginUUID UUID   `json:"plugin_uuid"`
	Execute    string `json:"execute" wire:"min=1,nul"`
	TimeoutS   int    `json:"timeout_s" wire:"min=1,max=600"`
}

type ResultsRequest struct {
	Results []ResultItem `json:"results" wire:"max=50"`
	Final   bool         `json:"final"`
	CmaxRun *CmaxRun     `json:"cmax_run" wire:"opt"`
}

// MarshalJSON leaves cmax_run out when it is nil: it goes only in the final
// batch of a cluster_audit job, and a manager before 0.6.0 refuses the key
// (TS §6.5, §8.7).
func (r ResultsRequest) MarshalJSON() ([]byte, error) {
	var v any = struct {
		Results []ResultItem `json:"results"`
		Final   bool         `json:"final"`
	}{r.Results, r.Final}
	if r.CmaxRun != nil {
		type full ResultsRequest // no MarshalJSON method
		v = full(r)
	}
	return encodePlain(v)
}

// ResultItem: stdout and stderr may hold U+0000 until M9 (TASK-048 plan).
type ResultItem struct {
	PluginUUID UUID         `json:"plugin_uuid"`
	ExitCode   *int64       `json:"exit_code" wire:"min=-2147483648,max=2147483647"`
	Stdout     string       `json:"stdout" wire:"nul"`
	Stderr     string       `json:"stderr" wire:"nul"`
	StartedAt  Time         `json:"started_at"`
	FinishedAt Time         `json:"finished_at"`
	TimedOut   bool         `json:"timed_out"`
	Truncated  bool         `json:"truncated"`
	Error      *ResultError `json:"error"`
}

type ResultsResponse struct {
	Accepted   int64 `json:"accepted" wire:"min=0"`
	Duplicates int64 `json:"duplicates" wire:"min=0"`
}

// InventoryBody: ListenSockets and Processes are tri-state (TS §6.5 L1416):
// absent (the key is not sent; a manager before 0.7.0 refuses it), failed
// (null, the source failed) or present.
type InventoryBody struct {
	OsInfo        OsInfo                   `json:"os_info"`
	Packages      []PackageItem            `json:"packages" wire:"max=50000"`
	ListSHA256    SHA256Hex                `json:"list_sha256"`
	ListenSockets Member[ListenSocketItem] `json:"listen_sockets" wire:"opt,null,max=2000"`
	Processes     Member[ProcessItem]      `json:"processes" wire:"opt,null,max=5000"`
}

// MarshalJSON writes only the members that are not absent, so a body with
// both absent is byte-identical to the 0.6.0 body.
func (b InventoryBody) MarshalJSON() ([]byte, error) {
	type head struct {
		OsInfo     OsInfo        `json:"os_info"`
		Packages   []PackageItem `json:"packages"`
		ListSHA256 SHA256Hex     `json:"list_sha256"`
	}
	h := head{b.OsInfo, b.Packages, b.ListSHA256}
	socks, procs := b.ListenSockets.State != MemberAbsent, b.Processes.State != MemberAbsent
	var v any
	switch {
	case socks && procs:
		v = struct {
			head
			ListenSockets Member[ListenSocketItem] `json:"listen_sockets"`
			Processes     Member[ProcessItem]      `json:"processes"`
		}{h, b.ListenSockets, b.Processes}
	case socks:
		v = struct {
			head
			ListenSockets Member[ListenSocketItem] `json:"listen_sockets"`
		}{h, b.ListenSockets}
	case procs:
		v = struct {
			head
			Processes Member[ProcessItem] `json:"processes"`
		}{h, b.Processes}
	default:
		v = h
	}
	return encodePlain(v)
}

// MemberState is the state of an optional inventory member. The zero value
// is MemberAbsent, which is also what decoding a missing key leaves.
type MemberState uint8

const (
	MemberAbsent  MemberState = iota // key not sent
	MemberFailed                     // null: the source failed
	MemberPresent                    // {"truncated", "items"}
)

// Member is an optional inventory member. Truncated and Items count only
// when State is MemberPresent; Items must then not be nil.
type Member[T any] struct {
	State     MemberState `json:"-"`
	Truncated bool        `json:"truncated"`
	Items     []T         `json:"items"`
}

// presence lets Validate skip a member that is not present and bound the
// items of one that is.
func (m Member[T]) presence() (bool, int) { return m.State == MemberPresent, len(m.Items) }

func (m Member[T]) MarshalJSON() ([]byte, error) {
	switch m.State {
	case MemberFailed:
		return []byte("null"), nil
	case MemberPresent:
		type plain Member[T] // no MarshalJSON method
		return encodePlain(plain(m))
	}
	return nil, errors.New("wire: an absent member has no JSON value")
}

func (m *Member[T]) UnmarshalJSON(b []byte) error {
	if string(bytes.TrimSpace(b)) == "null" {
		*m = Member[T]{State: MemberFailed}
		return nil
	}
	type plain Member[T] // no UnmarshalJSON method
	var p plain
	if err := json.Unmarshal(b, &p); err != nil {
		return fmt.Errorf("member: %w", err)
	}
	*m = Member[T](p)
	m.State = MemberPresent
	return nil
}

// ListenSocketItem bounds follow the agent_listen_socket columns (TS §5.2)
// and #162: the address carries no zone; inode is bounded at 2^53 − 1
// (decisions 2026-12-10), not the column's 2^63 − 1.
type ListenSocketItem struct {
	Protocol SocketProtocol `json:"protocol"`
	Address  SocketAddress  `json:"address"`
	Port     int64          `json:"port" wire:"min=0,max=65535"`
	UID      int64          `json:"uid" wire:"min=0,max=4294967295"`
	UserName *string        `json:"user_name" wire:"min=1,max=64"`
	Inode    int64          `json:"inode" wire:"min=0,max=9007199254740991"`
}

// ProcessItem bounds follow the agent_process columns (TS §5.2) and #162.
// There is no command line or environment field, by design (TS §3.4).
type ProcessItem struct {
	PID         int64   `json:"pid" wire:"min=0,max=2147483647"`
	PPID        int64   `json:"ppid" wire:"min=0,max=2147483647"`
	UID         int64   `json:"uid" wire:"min=0,max=4294967295"`
	UserName    *string `json:"user_name" wire:"min=1,max=64"`
	Comm        string  `json:"comm" wire:"min=1,max=16"`
	StartedAt   Time    `json:"started_at"`
	SystemdUnit *string `json:"systemd_unit" wire:"min=1,max=255"`
}

// OsInfo.Raw holds only map[string]any, []any, string, json.Number, float64,
// int, int64, bool and nil (RawValue); see validateRaw.
type OsInfo struct {
	OsID          *string        `json:"os_id" wire:"max=32"`
	OsVersionID   *string        `json:"os_version_id" wire:"max=16"`
	OsPrettyName  *string        `json:"os_pretty_name" wire:"max=128"`
	KernelRelease *string        `json:"kernel_release" wire:"max=64"`
	Architecture  *string        `json:"architecture" wire:"max=16"`
	CPUCount      *int64         `json:"cpu_count" wire:"min=0,max=2147483647"`
	MemoryMB      *int64         `json:"memory_mb" wire:"min=0,max=2147483647"`
	IPAddresses   []IPAddress    `json:"ip_addresses" wire:"max=256"`
	UptimeS       *int64         `json:"uptime_s" wire:"min=0,max=9007199254740991"`
	Raw           map[string]any `json:"raw"`
}

type PackageItem struct {
	Name            string  `json:"name" wire:"min=1,max=255"`
	Version         string  `json:"version" wire:"min=1,max=255"`
	Architecture    string  `json:"architecture" wire:"min=1,max=16"`
	Status          string  `json:"status" wire:"min=1,max=64"`
	Source          *string `json:"source" wire:"max=255"`
	InstalledSizeKB *int64  `json:"installed_size_kb" wire:"min=0,max=2147483647"`
}

// RotateRequest is the empty object: rotate takes no body (#60).
type RotateRequest struct{}

type RotateResponse struct {
	AgentToken AgentToken `json:"agent_token"`
	IssuedAt   Time       `json:"issued_at"`
	ExpiresAt  Time       `json:"expires_at"`
}

// Problem is an RFC 9457 body; it is decoded leniently (DecodeProblem).
type Problem struct {
	Type     string `json:"type"`
	Title    string `json:"title"`
	Status   int    `json:"status"`
	Detail   string `json:"detail"`
	Instance string `json:"instance"`
}

var (
	uuidRe    = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	machineRe = regexp.MustCompile(`^[0-9a-f]{32}$`)
	tokenRe   = regexp.MustCompile(`^bsa_[A-Za-z0-9_-]{43}$`)
	sha256Re  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	helperRe  = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	// The ListenSocketItem.address pattern of manager/openapi.json, verbatim:
	// IPv4 or IPv6 without prefix or zone (#162 (d)).
	sockAddrRe = regexp.MustCompile(`^(((25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])([.](25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])){3})|(([0-9A-Fa-f]{1,4}:){7}[0-9A-Fa-f]{1,4}|([0-9A-Fa-f]{1,4}:){1,7}:|([0-9A-Fa-f]{1,4}:){1,6}:[0-9A-Fa-f]{1,4}|([0-9A-Fa-f]{1,4}:){1,5}(:[0-9A-Fa-f]{1,4}){1,2}|([0-9A-Fa-f]{1,4}:){1,4}(:[0-9A-Fa-f]{1,4}){1,3}|([0-9A-Fa-f]{1,4}:){1,3}(:[0-9A-Fa-f]{1,4}){1,4}|([0-9A-Fa-f]{1,4}:){1,2}(:[0-9A-Fa-f]{1,4}){1,5}|[0-9A-Fa-f]{1,4}:(:[0-9A-Fa-f]{1,4}){1,6}|:((:[0-9A-Fa-f]{1,4}){1,7}|:)|([0-9A-Fa-f]{1,4}:){6}(25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])([.](25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])){3}|::([Ff]{4}(:0{1,4})?:)?(25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])([.](25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])){3}|([0-9A-Fa-f]{1,4}:){1,4}:(25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])([.](25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])){3}))$`)
	// The #165 (a) server_version pattern.
	serverVersionRe = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+([.+~-][0-9A-Za-z.+~-]*)?$`)
	timeRe          = regexp.MustCompile(`^[0-9]{4}-(0[1-9]|1[0-2])-(0[1-9]|[12][0-9]|3[01])[Tt]([01][0-9]|2[0-3]):[0-5][0-9]:[0-5][0-9]([.][0-9]{1,9})?([Zz]|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)
	// The OsInfo.ip_addresses item pattern of manager/openapi.json, verbatim.
	ipRe = regexp.MustCompile(`^(((25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])([.](25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])){3})(/(3[0-2]|[12]?[0-9]))?|(([0-9A-Fa-f]{1,4}:){7}[0-9A-Fa-f]{1,4}|([0-9A-Fa-f]{1,4}:){1,7}:|([0-9A-Fa-f]{1,4}:){1,6}:[0-9A-Fa-f]{1,4}|([0-9A-Fa-f]{1,4}:){1,5}(:[0-9A-Fa-f]{1,4}){1,2}|([0-9A-Fa-f]{1,4}:){1,4}(:[0-9A-Fa-f]{1,4}){1,3}|([0-9A-Fa-f]{1,4}:){1,3}(:[0-9A-Fa-f]{1,4}){1,4}|([0-9A-Fa-f]{1,4}:){1,2}(:[0-9A-Fa-f]{1,4}){1,5}|[0-9A-Fa-f]{1,4}:(:[0-9A-Fa-f]{1,4}){1,6}|:((:[0-9A-Fa-f]{1,4}){1,7}|:)|([0-9A-Fa-f]{1,4}:){6}(25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])([.](25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])){3}|::([Ff]{4}(:0{1,4})?:)?(25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])([.](25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])){3}|([0-9A-Fa-f]{1,4}:){1,4}:(25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])([.](25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9]?[0-9])){3})(/(12[0-8]|1[01][0-9]|[1-9]?[0-9]))?)$`)

	errFormat = errors.New("bad format")
	errEnum   = errors.New("not an allowed value")
)

func match(re *regexp.Regexp, s string) error {
	if !re.MatchString(s) {
		return errFormat
	}
	return nil
}

func oneOf(s string, allowed ...string) error {
	if slices.Contains(allowed, s) {
		return nil
	}
	return errEnum
}

// UUID is hyphenated 8-4-4-4-12 hex; either case is accepted on input and it
// is held and sent in lowercase.
type UUID string

func (u UUID) check() error { return match(uuidRe, string(u)) }

func (u UUID) MarshalJSON() ([]byte, error) { return json.Marshal(strings.ToLower(string(u))) }

func (u *UUID) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("uuid: %w", err)
	}
	*u = UUID(strings.ToLower(s))
	return nil
}

// Time is an RFC 3339 timestamp with an offset (fractions allowed). A decoded
// value keeps its text so it re-encodes unchanged; NewTime values are sent in
// UTC with "Z".
type Time struct {
	t    time.Time
	text string
}

func NewTime(t time.Time) Time { return Time{t: t} }

func (t Time) Time() time.Time { return t.t }

func (t Time) MarshalJSON() ([]byte, error) {
	if t.text != "" {
		return json.Marshal(t.text)
	}
	return json.Marshal(t.t.UTC().Format(time.RFC3339Nano))
}

func (t *Time) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("timestamp: %w", err)
	}
	if !timeRe.MatchString(s) {
		return errors.New("timestamp: not RFC 3339 with an offset")
	}
	p, err := time.Parse(time.RFC3339Nano, strings.ToUpper(s))
	if err != nil {
		return fmt.Errorf("timestamp: %w", err)
	}
	*t = Time{t: p, text: s}
	return nil
}

// AgentToken is a bsa_ token. It never prints: fmt and log verbs show a fixed
// placeholder; use string(tok) only to build the Authorization header or the
// state file.
type AgentToken string

func (a AgentToken) check() error     { return match(tokenRe, string(a)) }
func (AgentToken) String() string     { return "bsa_[redacted]" }
func (a AgentToken) GoString() string { return a.String() }
func (m MachineID) check() error      { return match(machineRe, string(m)) }
func (h SHA256Hex) check() error      { return match(sha256Re, string(h)) }
func (h HelperName) check() error     { return match(helperRe, string(h)) }
func (a IPAddress) check() error      { return match(ipRe, string(a)) }
func (s EnrolStatus) check() error    { return oneOf(string(s), "enrolled", "awaiting_approval") }
func (k JobKind) check() error        { return oneOf(string(k), "inventory", "compliance", "cluster_audit") }
func (e ResultError) check() error    { return oneOf(string(e), "spool_overflow", "runner_unavailable") }
func (v ServerVersion) check() error  { return match(serverVersionRe, string(v)) }
func (p SocketProtocol) check() error { return oneOf(string(p), "tcp", "udp") }

func (a SocketAddress) check() error { return match(sockAddrRe, string(a)) }

func (j Job) check() error {
	switch j.Kind {
	case KindCompliance:
		if len(j.Plugins) == 0 || j.RedactionPatterns == nil || j.Cmax != nil {
			return errors.New("compliance job needs plugins (at least 1) and redaction_patterns, and no cmax")
		}
	case KindClusterAudit:
		if j.Cmax == nil || j.RedactionPatterns == nil || j.Plugins != nil {
			return errors.New("cluster_audit job needs cmax and redaction_patterns, and no plugins")
		}
	default:
		if j.Plugins != nil || j.RedactionPatterns != nil || j.Cmax != nil {
			return errors.New("inventory job has no plugins, cmax or redaction_patterns")
		}
	}
	return nil
}

func (c CmaxJob) check() error {
	if c.Kubeconfig && c.Target != "k8s" {
		return errors.New("a kubeconfig needs target k8s")
	}
	return oneOf(c.Target, "auto", "standalone", "slurm", "k8s")
}

func checkIDRune(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return true
	}
	return r == '_' || r == '.' || r == '-'
}

func (c CmaxCheck) check() error {
	for _, r := range c.CheckID {
		if !checkIDRune(r) {
			return errors.New("check_id: [A-Za-z0-9_.-] only")
		}
	}
	return nil
}

type (
	MachineID   string // 32 lowercase hex characters, the machine-id(5) form
	SHA256Hex   string // 64 lowercase hex characters
	HelperName  string
	IPAddress   string // address with an optional prefix length, no zone
	EnrolStatus string
	JobKind     string
	ResultError string
	// ServerVersion is the manager's version as sent (#165 (a)); the agent
	// compares only its leading MAJOR.MINOR.PATCH.
	ServerVersion  string
	SocketProtocol string // "tcp" or "udp"
	SocketAddress  string // canonical IPv4 or IPv6 text, no zone
)

const (
	StatusEnrolled         EnrolStatus = "enrolled"
	StatusAwaitingApproval EnrolStatus = "awaiting_approval"
	KindInventory          JobKind     = "inventory"
	KindCompliance         JobKind     = "compliance"
	KindClusterAudit       JobKind     = "cluster_audit"
	ErrSpoolOverflow       ResultError = "spool_overflow"
	ErrRunnerUnavailable   ResultError = "runner_unavailable"
)
