package niri

import (
	"bufio"
	"context"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// fakeNiri serves the given lines after receiving an EventStream request,
// then closes the connection.
func fakeNiri(t *testing.T, lines []string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "niri.sock")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		req, _ := bufio.NewReader(c).ReadString('\n')
		if req != "\"EventStream\"\n" {
			c.Write([]byte(`{"Err":"unexpected request"}` + "\n"))
			return
		}
		for _, line := range lines {
			c.Write([]byte(line + "\n"))
		}
	}()
	return path
}

func readFixture(t *testing.T) []string {
	t.Helper()
	f, err := os.Open("../../testdata/events.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	return lines
}

func id(v uint64) *uint64 { return &v }

func TestStreamDecodesFixture(t *testing.T) {
	path := fakeNiri(t, readFixture(t))
	var got []Event
	err := Stream(context.Background(), path, func(e Event) { got = append(got, e) })
	if err == nil {
		t.Fatal("expected an error when the server closes the stream")
	}
	win := func(i uint64, title, app string, pid int, focused bool) Window {
		return Window{ID: i, Title: title, AppID: app, PID: pid, IsFocused: focused}
	}
	want := []Event{
		WindowsChanged{Windows: []Window{
			win(1, "~/src: tmux", "foot", 100, true),
			win(2, "Example - Brave", "brave-browser", 200, false),
		}},
		OverviewOpenedOrClosed{IsOpen: false},
		WindowFocusChanged{ID: id(2)},
		WindowOpenedOrChanged{Window: win(2, "Other page - Brave", "brave-browser", 200, true)},
		WindowOpenedOrChanged{Window: win(3, "New Private Tab - Brave", "brave-browser", 200, true)},
		WindowFocusChanged{ID: nil},
		OverviewOpenedOrClosed{IsOpen: true},
		OverviewOpenedOrClosed{IsOpen: false},
		WindowFocusChanged{ID: id(3)},
		WindowClosed{ID: 3},
		WindowFocusChanged{ID: id(1)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got\n%#v\nwant\n%#v", got, want)
	}
}

func TestStreamRejectsErrReply(t *testing.T) {
	path := fakeNiri(t, []string{`{"Err":"nope"}`})
	err := Stream(context.Background(), path, func(Event) { t.Fatal("no event expected") })
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestStreamSkipsMalformedEvent(t *testing.T) {
	path := fakeNiri(t, []string{`{"Ok":"Handled"}`, `{"WindowClosed":{"id":"x"}}`, `{"WindowClosed":{"id":4}}`})
	var got []Event
	Stream(context.Background(), path, func(e Event) { got = append(got, e) })
	if len(got) != 1 || got[0] != (WindowClosed{ID: 4}) {
		t.Fatalf("got %#v", got)
	}
}

func TestStreamStopsOnCancel(t *testing.T) {
	path := filepath.Join(t.TempDir(), "niri.sock")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		c, _ := l.Accept()
		if c != nil {
			c.Write([]byte("{\"Ok\":\"Handled\"}\n"))
			select {} // keep open forever
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { done <- Stream(ctx, path, func(Event) {}) }()
	cancel()
	if err := <-done; err != context.Canceled {
		t.Fatalf("got %v", err)
	}
}
