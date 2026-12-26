package app

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"panelyth/sidecar/internal/index"
	"panelyth/sidecar/internal/query"
	"panelyth/sidecar/internal/rpc"
)

// Files dropped from other apps (ADR-0049) become a selection that jobs take.

func TestDragTake(t *testing.T) {
	ctx := context.Background()
	svc := newContextService(t, t.TempDir())
	src, dst := t.TempDir(), t.TempDir()
	putAt(t, filepath.Join(src, "a.jpg"), "x", 0)
	putAt(t, filepath.Join(src, "notes.txt"), "text", 1)
	putAt(t, filepath.Join(src, "sub", "inner.txt"), "inner", 2)

	got, err := svc.dragTake(ctx, dragTakeParams{Paths: []string{
		filepath.Join(src, "a.jpg"),
		filepath.Join(src, "notes.txt"),
		filepath.Join(src, "sub"),
		filepath.Join(src, "a.jpg"), // twice: once
		filepath.Join(src, "gone.txt"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Count != 3 || got.Missing != 1 || got.Folder == nil || got.Folder.Path != src {
		t.Fatalf("result %+v, folder %+v", got, got.Folder)
	}
	paths, err := svc.selectionPaths(ctx, selectionPathsParams{Selection: got.Selection})
	if err != nil || len(paths.Paths) != 3 || paths.Paths[2] != filepath.Join(src, "sub") {
		t.Fatalf("paths %v %v", paths.Paths, err)
	}

	// A job takes the selection as any other, folders and all.
	if _, err := svc.jobsStart(ctx, jobStartParams{Kind: "copy", Source: jobSourceWire{Selection: got.Selection},
		Destination: dst, Conflict: "keepBoth"}); err != nil {
		t.Fatal(err)
	}
	inner := filepath.Join(dst, "sub", "inner.txt")
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if b, err := os.ReadFile(inner); err == nil && string(b) == "inner" && jobsIdle(svc) {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("the dropped folder was not copied: %+v", svc.jobs.List())
		}
	}
	for _, name := range []string{"a.jpg", "notes.txt"} {
		if _, err := os.Stat(filepath.Join(dst, name)); err != nil {
			t.Error(err)
		}
		if _, err := os.Stat(filepath.Join(src, name)); err != nil {
			t.Errorf("a copy removed its source: %v", err)
		}
	}

	// Items of several folders have no folder in common.
	mixed, err := svc.dragTake(ctx, dragTakeParams{Paths: []string{filepath.Join(src, "a.jpg"), filepath.Join(src, "sub", "inner.txt")}})
	if err != nil || mixed.Folder != nil || mixed.Count != 2 {
		t.Errorf("mixed: %+v %v", mixed, err)
	}
}

func jobsIdle(svc *indexService) bool {
	for _, j := range svc.jobs.List() {
		if j.State.Active() {
			return false
		}
	}
	return true
}

func TestDragTakeRefuses(t *testing.T) {
	ctx := context.Background()
	svc := newContextService(t, t.TempDir())
	root := filepath.VolumeName(t.TempDir()) + string(filepath.Separator)
	for name, c := range map[string]struct {
		paths []string
		code  rpc.ErrorCode
	}{
		"nothing":         {nil, rpc.CodeNotFound},
		"gone":            {[]string{filepath.Join(t.TempDir(), "gone")}, rpc.CodeNotFound},
		"a whole drive":   {[]string{root}, rpc.CodeNotFound},
		"a relative path": {[]string{"a.txt"}, rpc.CodeInvalidPath},
		"too many":        {make([]string, MaxDropPaths+1), rpc.CodeInvalidArgument},
	} {
		if _, err := svc.dragTake(ctx, dragTakeParams{Paths: c.paths}); rpcCode(err) != c.code {
			t.Errorf("%s: %v, want %s", name, err, c.code)
		}
	}
}

// A drop never closes a folder of the app it lands on.
func TestDragTakeKeepsAppSessions(t *testing.T) {
	ctx := context.Background()
	svc := newContextService(t, t.TempDir())
	dir := t.TempDir()
	putAt(t, filepath.Join(dir, "a.jpg"), "x", 0)
	d, err := svc.store.EnsureDir(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	folder, err := svc.queries.Open(ctx, query.OwnerViewer, index.Descriptor{DirID: d.ID})
	if err != nil {
		t.Fatal(err)
	}
	for range 30 {
		if _, err := svc.dragTake(ctx, dragTakeParams{Paths: []string{filepath.Join(dir, "a.jpg")}}); err != nil {
			t.Fatal(err)
		}
	}
	if n := svc.queries.Count(query.OwnerDrop); n != query.Budgets[query.OwnerDrop] {
		t.Errorf("%d drop sessions are kept", n)
	}
	if _, _, err := svc.queries.Current(folder.QueryID); err != nil {
		t.Errorf("the open folder's session is gone: %v", err)
	}
}

// BenchmarkDragTake is a drop of 1,000 files.
func BenchmarkDragTake(b *testing.B) {
	ctx := context.Background()
	svc := newContextService(b, b.TempDir())
	dir := b.TempDir()
	paths := make([]string, 1000)
	for i := range paths {
		paths[i] = filepath.Join(dir, "file"+strconv.Itoa(i)+".txt")
		if err := os.WriteFile(paths[i], []byte("x"), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	for b.Loop() {
		if _, err := svc.dragTake(ctx, dragTakeParams{Paths: paths}); err != nil {
			b.Fatal(err)
		}
	}
}
