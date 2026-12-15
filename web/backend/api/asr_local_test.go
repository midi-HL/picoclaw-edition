package api

import (
	"runtime"
	"testing"
)

func TestASRModelCatalogue(t *testing.T) {
	if len(asrModels) != 3 {
		t.Fatalf("expected 3 models, got %d", len(asrModels))
	}
	// Exactly one recommended default, and it is the small paraformer.
	rec := 0
	for _, m := range asrModels {
		if m.Recommended {
			rec++
			if m.ID != "paraformer-zh-small" {
				t.Fatalf("recommended should be paraformer-zh-small, got %s", m.ID)
			}
		}
		if m.ArchiveURL == "" || m.DirName == "" || m.ModelType == "" {
			t.Fatalf("model %s missing required fields", m.ID)
		}
	}
	if rec != 1 {
		t.Fatalf("expected exactly 1 recommended model, got %d", rec)
	}
}

func TestSherpaArchiveForPlatform(t *testing.T) {
	url, prefix, ok := sherpaArchive()
	if !ok {
		t.Skipf("platform %s/%s unsupported", runtime.GOOS, runtime.GOARCH)
	}
	if url == "" || prefix == "" {
		t.Fatal("empty archive url/prefix")
	}
}

func TestHumanBytes(t *testing.T) {
	cases := map[int64]string{0: "?", 512: "512 B", 2048: "2.0 KB", 5 << 20: "5.0 MB"}
	for in, want := range cases {
		if got := humanBytes(in); got != want {
			t.Fatalf("humanBytes(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestASRRetryKeepsExclusiveAccess(t *testing.T) {
	const key = "model:example"
	tasks := newASRTaskManager()
	first, ok := tasks.begin(key)
	if !ok {
		t.Fatal("first task was rejected")
	}
	// A client may observe the terminal state and retry before the first
	// worker runs its deferred cleanup.
	first.set("error", "retry", 0)
	retry, ok := tasks.begin(key)
	if !ok || first == retry {
		t.Fatal("expected a new task for the retry")
	}
	tasks.finish(key, first)
	if _, ok := tasks.begin("binary"); ok {
		t.Fatal("cleanup of the previous attempt released the running retry")
	}
	if current, ok := tasks.get(key); !ok || current != retry {
		t.Fatal("progress no longer refers to the retry")
	}
	retry.set("done", "", 100)
	tasks.finish(key, retry)
	if _, ok := tasks.begin("binary"); !ok {
		t.Fatal("next task was rejected after completion")
	}
}
