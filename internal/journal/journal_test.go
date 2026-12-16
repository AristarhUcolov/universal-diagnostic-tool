package journal

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func lines(t *testing.T, path string) int {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	n := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		n++
	}
	return n
}

// Entries reach the file once it is closed, and a full file continues
// in the next part.
func TestFileBufferAndParts(t *testing.T) {
	old := MaxFileSize
	MaxFileSize = 4096
	defer func() { MaxFileSize = old }()
	dir := t.TempDir()
	path := filepath.Join(dir, "udt-test.jsonl")
	j := New(100)
	if err := j.OpenFile(path); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		Infof(j, "test", "entry %d %s", i, strings.Repeat("x", 40))
	}
	Errorf(j, "test", "failure")
	if err := j.CloseFile(); err != nil {
		t.Fatal(err)
	}
	parts, _ := filepath.Glob(filepath.Join(dir, "udt-test*.jsonl"))
	if len(parts) < 3 {
		t.Fatalf("expected several parts, got %v", parts)
	}
	total := 0
	for _, p := range parts {
		st, _ := os.Stat(p)
		if st.Size() > MaxFileSize+512 {
			t.Errorf("%s is %d bytes", p, st.Size())
		}
		total += lines(t, p)
	}
	if total != 201 {
		t.Fatalf("%d entries in the files, want 201", total)
	}
}

// A slow disk must not hold up the vehicle link: logging returns at
// once while the file waits, and nothing is lost when the queue has room.
func TestSlowDisk(t *testing.T) {
	release := make(chan struct{})
	diskDelay = func() { <-release }
	defer func() { diskDelay = nil }()
	path := filepath.Join(t.TempDir(), "udt-slow.jsonl")
	j := New(100)
	if err := j.OpenFile(path); err != nil {
		t.Fatal(err)
	}
	Warnf(j, "test", "this flushes, and the disk hangs")
	start := time.Now()
	for i := 0; i < 50; i++ {
		Rx(j, "isotp", "7E9", []byte{0x10, 0x0B, 0x41, 0x0C}, "")
	}
	if d := time.Since(start); d > 200*time.Millisecond {
		t.Fatalf("logging waited %v for the disk", d)
	}
	close(release)
	if err := j.CloseFile(); err != nil {
		t.Fatal(err)
	}
	if n := lines(t, path); n != 51 {
		t.Fatalf("%d entries in the file, want 51", n)
	}
}

// When the disk hangs for long, entries beyond the queue are left out
// of the file, and the file says so.
func TestFileQueueFull(t *testing.T) {
	old := fileQueue
	fileQueue = 8
	defer func() { fileQueue = old }()
	release := make(chan struct{})
	diskDelay = func() { <-release }
	defer func() { diskDelay = nil }()
	path := filepath.Join(t.TempDir(), "udt-full.jsonl")
	j := New(1000)
	if err := j.OpenFile(path); err != nil {
		t.Fatal(err)
	}
	Errorf(j, "test", "the disk hangs from here")
	time.Sleep(50 * time.Millisecond) // the writer is now stuck in the disk
	for i := 0; i < 100; i++ {
		Infof(j, "test", "entry %d", i)
	}
	close(release)
	if err := j.CloseFile(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "entries are missing from this file") {
		t.Fatalf("the file does not tell about the missing entries:\n%s", data)
	}
	if got := len(j.Since(0, 0)); got != 101 {
		t.Fatalf("the ring keeps %d entries, want 101", got)
	}
}
