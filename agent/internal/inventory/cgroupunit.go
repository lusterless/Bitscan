package inventory

import "strings"

// maxUnitBytes is the agent_process.systemd_unit bound (TS §5.2 VARCHAR(255)).
const maxUnitBytes = 255

// UnitFromCgroup returns the systemd unit of a process from the content of
// its proc cgroup file (TS §3.4, #164): the last segment of the cgroup v2
// path ("0::<path>") that ends in ".service" or ".scope". A host without a
// v2 line uses the cgroup v1 "name=systemd" line instead. It returns nil when
// no line or segment matches, or when that segment is longer than 255 bytes.
func UnitFromCgroup(content string) *string {
	path, ok := "", false
	for line := range strings.SplitSeq(content, "\n") {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 {
			continue
		}
		if parts[0] == "0" && parts[1] == "" {
			path, ok = parts[2], true
			break // the v2 line wins over any v1 line
		}
		if parts[1] == "name=systemd" && !ok {
			path, ok = parts[2], true // keep looking for a v2 line
		}
	}
	if !ok {
		return nil
	}
	segs := strings.Split(path, "/")
	for i := len(segs) - 1; i >= 0; i-- {
		s := segs[i]
		if strings.HasSuffix(s, ".service") || strings.HasSuffix(s, ".scope") {
			if len(s) > maxUnitBytes {
				return nil
			}
			return &s
		}
	}
	return nil
}
