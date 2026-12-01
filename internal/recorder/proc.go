package recorder

import (
	"bytes"
	"os"
	"strconv"
	"strings"
)

// ReadProc reads a process's executable, command line and start time from
// /proc. Any failure yields ProcInfo{OK: false}.
func ReadProc(pid int) ProcInfo {
	if pid <= 0 {
		return ProcInfo{}
	}
	dir := "/proc/" + strconv.Itoa(pid)
	stat, err := os.ReadFile(dir + "/stat")
	if err != nil {
		return ProcInfo{}
	}
	start, ok := parseStartTime(stat)
	if !ok {
		return ProcInfo{}
	}
	exe, _ := os.Readlink(dir + "/exe")
	exe = strings.TrimSuffix(exe, " (deleted)")
	raw, _ := os.ReadFile(dir + "/cmdline")
	cmdline := strings.TrimSpace(string(bytes.ReplaceAll(bytes.TrimRight(raw, "\x00"), []byte{0}, []byte{' '})))
	return ProcInfo{OK: true, Exe: exe, Cmdline: cmdline, StartTime: start}
}

// parseStartTime extracts field 22 (starttime, in clock ticks since boot) of
// /proc/<pid>/stat. The command name (field 2) may contain spaces and
// parentheses, so parsing starts after the last ')'.
func parseStartTime(stat []byte) (int64, bool) {
	i := bytes.LastIndexByte(stat, ')')
	if i < 0 {
		return 0, false
	}
	fields := strings.Fields(string(stat[i+1:]))
	// fields[0] is field 3 (state); starttime is field 22 → index 19.
	if len(fields) < 20 {
		return 0, false
	}
	v, err := strconv.ParseInt(fields[19], 10, 64)
	return v, err == nil
}
