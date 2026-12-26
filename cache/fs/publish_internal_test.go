package fs

import (
	"errors"
	iofs "io/fs"
	"os"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/port"
)

func TestAFailedWriteKeepsTheStoredEntryAndRemovesTheTemporaryFile(t *testing.T) {
	key := strings.Repeat("a", 64)
	for name, open := range map[string]func(t *testing.T, path string) *os.File{
		"write fails": func(t *testing.T, path string) *os.File {
			t.Helper()
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			return f
		},
		"write and close fail": func(t *testing.T, path string) *os.File {
			t.Helper()
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			return f
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := Cache{Root: t.TempDir()}
			if err := c.Put(key, port.CacheEntry{Step: "good"}); err != nil {
				t.Fatal(err)
			}
			path, err := c.Path(key)
			if err != nil {
				t.Fatal(err)
			}
			tmp := path + ".tmp"
			if err := os.WriteFile(tmp, []byte(`{"key":`), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := publish(open(t, tmp), []byte(`{"key":"x"}`), path); err == nil {
				t.Fatal("a failed write was reported as a success")
			}
			if e, found, err := c.Get(key); err != nil || !found || e.Step != "good" {
				t.Fatalf("the stored entry after a failed write: %+v, found %v, %v", e, found, err)
			}
			if _, err := os.Stat(tmp); !errors.Is(err, iofs.ErrNotExist) {
				t.Fatalf("the temporary file was left behind: %v", err)
			}
		})
	}
}
