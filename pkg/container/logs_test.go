package container

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestReadLinesSplitsAndTruncates(t *testing.T) {
	var got []string
	long := strings.Repeat("x", maxLogLine+5000)
	readLines(strings.NewReader("a\r\nb\n"+long+"\nlast"), func(l string) { got = append(got, l) })
	if len(got) != 4 {
		t.Fatalf("lines = %d, want 4", len(got))
	}
	if got[0] != "a" || got[1] != "b" || got[3] != "last" {
		t.Errorf("lines = %q %q ... %q", got[0], got[1], got[3])
	}
	if len(got[2]) < maxLogLine || len(got[2]) > maxLogLine+4096 {
		t.Errorf("long line kept %d bytes, want about %d", len(got[2]), maxLogLine)
	}
}

func TestFollowCmdStreamsAndReportsExit(t *testing.T) {
	var mu sync.Mutex
	var got []string
	send := func(l string) { mu.Lock(); got = append(got, l); mu.Unlock() }

	err := followCmd(context.Background(), exec.Command("sh", "-c", "echo one; echo two"), send)
	if err != nil || strings.Join(got, ",") != "one,two" {
		t.Errorf("got %v err %v", got, err)
	}

	err = followCmd(context.Background(), exec.Command("sh", "-c", "echo 'no such container' >&2; exit 1"), send)
	if err == nil || !strings.Contains(err.Error(), "no such container") {
		t.Errorf("stderr must be the error, got %v", err)
	}
}

func TestFollowCmdStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	started := make(chan struct{}, 1)
	go func() {
		done <- followCmd(ctx, exec.CommandContext(ctx, "sh", "-c", "echo up; sleep 30"), func(string) {
			select {
			case started <- struct{}{}:
			default:
			}
		})
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("no output")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("cancel is not an error, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("follow did not stop after cancel")
	}
}

func TestParseListStartedAt(t *testing.T) {
	cs, err := ParseList([]byte(`[{"status":{"state":"running","startedDate":"2026-12-05T21:14:05Z"},"configuration":{"id":"a","image":{"reference":"x"}}}]`))
	if err != nil || cs[0].StartedAt != "2026-12-05T21:14:05Z" {
		t.Errorf("%+v %v", cs, err)
	}
}
