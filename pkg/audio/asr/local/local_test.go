package local

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestParseJSONText(t *testing.T) {
	for _, tc := range []struct {
		name, output, want string
		wantErr            bool
	}{
		{"ignore metadata", "{\"text\":\"first\"}\n{\"text\":\"  最后  \"}\n{\"duration\":1}\n{\"text\":null}", "最后", false},
		{"no transcript", "debug\n{}\n{\"text\":null}", "", true},
		{"silence", "{\"text\":\"\"}", "", false},
		{"truncated output", "{\"text\":\"earlier\"}\n" + strings.Repeat("x", 4*1024*1024+1), "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseJSONText(tc.output)
			if got != tc.want || (err != nil) != tc.wantErr {
				t.Fatalf("got %q, %v", got, err)
			}
		})
	}
}

func TestTranscribeTimeoutIncludesConversion(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a POSIX test executable")
	}
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(dir, "ffmpeg"), []byte("#!/bin/sh\nexec sleep 2\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "input.oga")
	if err := os.WriteFile(path, []byte("OggS"), 0o600); err != nil {
		t.Fatal(err)
	}
	tr := &Transcriber{timeout: 50 * time.Millisecond}
	_, err := tr.Transcribe(context.Background(), path)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected conversion deadline, got %v", err)
	}
	if files, _ := filepath.Glob(filepath.Join(dir, "picoclaw-asr-*.wav")); len(files) > 0 {
		t.Fatalf("temporary files left after timeout: %v", files)
	}
}
