package nestfs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/sudeatesoglu/pixmagpie/internal/core/nest"
	"github.com/sudeatesoglu/pixmagpie/internal/core/nest/nesttest"
)

func TestStoreIsAStore(t *testing.T) {
	nesttest.Run(t, func(t *testing.T) nest.Store {
		return &Store{Dir: filepath.Join(t.TempDir(), "nest")}
	})
}

func TestAHostileNameNeverReachesAPath(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "nest")
	s := &Store{Dir: dir}
	it := nest.Item{GalleryID: 12, FileID: "../../evil", Name: "../../../escape", Author: `..\..\x/y`, Kept: time.Now()}
	if err := s.Add(context.Background(), it, []byte("data")); err != nil {
		t.Fatal(err)
	}
	var found []string
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(root, p)
			found = append(found, filepath.ToSlash(rel))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"nest/index.json": true, "nest/12.bin": true}
	if len(found) != 2 || !want[found[0]] || !want[found[1]] {
		t.Fatalf("files = %v; want only index.json and 12.bin in the nest folder", found)
	}
	got, _, err := s.Get(context.Background(), 12)
	if err != nil || got.Name != it.Name {
		t.Fatalf("Get = %+v, %v; the name should come back as it was given", got, err)
	}
}

func TestACorruptIndexIsKeptAndReported(t *testing.T) {
	dir := t.TempDir()
	bad := []byte(`{"version":1,"items":[`)
	index := filepath.Join(dir, "index.json")
	if err := os.WriteFile(index, bad, 0o600); err != nil {
		t.Fatal(err)
	}
	s := &Store{Dir: dir}
	ctx := context.Background()
	if _, err := s.List(ctx); !errors.Is(err, nest.ErrInvalid) {
		t.Fatalf("List = %v; want ErrInvalid", err)
	}
	if err := s.Add(ctx, nest.Item{GalleryID: 1}, []byte("x")); !errors.Is(err, nest.ErrInvalid) {
		t.Fatalf("Add = %v; want ErrInvalid", err)
	}
	if err := s.Remove(ctx, 1); !errors.Is(err, nest.ErrInvalid) {
		t.Fatalf("Remove = %v; want ErrInvalid", err)
	}
	if got, _ := os.ReadFile(index); string(got) != string(bad) {
		t.Fatalf("index was changed to %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "1.bin")); err == nil {
		t.Fatal("Add wrote a file although the index is damaged")
	}
}

func TestIndexesThatLieAreInvalid(t *testing.T) {
	for name, content := range map[string]string{
		"unknown version": `{"version":9,"items":[]}`,
		"zero id":         `{"version":1,"items":[{"gallery_id":0}]}`,
		"negative id":     `{"version":1,"items":[{"gallery_id":-4}]}`,
		"twice":           `{"version":1,"items":[{"gallery_id":3},{"gallery_id":3}]}`,
		"not json":        `hello`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "index.json"), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := (&Store{Dir: dir}).List(context.Background()); !errors.Is(err, nest.ErrInvalid) {
				t.Fatalf("List = %v; want ErrInvalid", err)
			}
		})
	}
}

func TestAMissingFileIsInvalidNotNotFound(t *testing.T) {
	dir := t.TempDir()
	s := &Store{Dir: dir}
	ctx := context.Background()
	if err := s.Add(ctx, nest.Item{GalleryID: 8, Name: "x"}, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "8.bin")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Get(ctx, 8); !errors.Is(err, nest.ErrInvalid) {
		t.Fatalf("Get = %v; want ErrInvalid", err)
	}
	if err := s.Remove(ctx, 8); err != nil { // the user can still clear it out
		t.Fatalf("Remove = %v", err)
	}
}

func TestAddRejectsANumberBelowOne(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	for _, id := range []int64{0, -1} {
		if err := s.Add(context.Background(), nest.Item{GalleryID: id}, []byte("x")); err == nil {
			t.Fatalf("Add(%d) = nil; want an error", id)
		}
	}
}

func TestFilesAreOnlyForThisUser(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Unix modes")
	}
	dir := filepath.Join(t.TempDir(), "nest")
	s := &Store{Dir: dir}
	if err := s.Add(context.Background(), nest.Item{GalleryID: 2}, []byte("x")); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]os.FileMode{dir: 0o700, filepath.Join(dir, "index.json"): 0o600, filepath.Join(dir, "2.bin"): 0o600} {
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != want {
			t.Errorf("%s has mode %o; want %o", filepath.Base(path), fi.Mode().Perm(), want)
		}
	}
}

func TestACancelledContextDoesNothing(t *testing.T) {
	s := &Store{Dir: filepath.Join(t.TempDir(), "nest")}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Add(ctx, nest.Item{GalleryID: 1}, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("Add = %v", err)
	}
	if _, err := os.Stat(s.Dir); err == nil {
		t.Fatal("the folder was made")
	}
}

func TestDefaultDir(t *testing.T) {
	d, err := DefaultDir()
	if err != nil {
		t.Skip("no config folder here")
	}
	if !strings.HasSuffix(filepath.ToSlash(d), "pixmagpie/nest") {
		t.Fatalf("DefaultDir = %q", d)
	}
}
