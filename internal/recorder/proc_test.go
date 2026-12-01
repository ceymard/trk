package recorder

import (
	"os"
	"strings"
	"testing"
)

func TestReadProcSelf(t *testing.T) {
	p := ReadProc(os.Getpid())
	if !p.OK || p.StartTime <= 0 || p.Exe == "" || !strings.Contains(p.Cmdline, "recorder.test") {
		t.Fatalf("got %+v", p)
	}
	if ReadProc(0).OK || ReadProc(1<<30).OK {
		t.Fatal("invalid pid must fail")
	}
}

func TestParseStartTimeWithTrickyComm(t *testing.T) {
	stat := "42 (a) b (c)) S 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 999 20 21"
	if v, ok := parseStartTime([]byte(stat)); !ok || v != 999 {
		t.Fatalf("got %d %v", v, ok)
	}
}
