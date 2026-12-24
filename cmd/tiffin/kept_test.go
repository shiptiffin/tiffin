package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/shiptiffin/tiffin/internal/mod/backup"
	"github.com/shiptiffin/tiffin/internal/mod/portable"
)

// Every database file a module opens is in the backups and in box exports.
// The front desk's and the search history's once were in neither, and
// nothing said so.
func TestEveryDatabaseFileIsKept(t *testing.T) {
	notBackedUp := map[string]string{"observe/traces.db": "a few days of samples"}
	open := regexp.MustCompile(`filepath\.Join\(root, "([a-z]+)", "([a-z-]+\.db)"\)`)
	anyDB := regexp.MustCompile(`"[a-z-]+\.db"`)
	found := 0
	err := filepath.WalkDir("../../internal/mod", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") ||
			strings.Contains(path, "/backup/") || strings.Contains(path, "/portable/") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		opens := open.FindAllStringSubmatch(string(src), -1)
		if n := len(anyDB.FindAllString(string(src), -1)); n != len(opens) {
			t.Errorf("%s names %d database files but this test understands %d: open them as filepath.Join(root, \"module\", \"name.db\")", path, n, len(opens))
		}
		for _, m := range opens {
			found++
			rel := m[1] + "/" + m[2]
			if !portable.Covers(nil, "/var/lib/tiffin/"+rel) {
				t.Errorf("%s is not in box exports: add it to portable's sets", rel)
			}
			if _, ok := notBackedUp[rel]; !ok && !backup.Covers("/var/lib/tiffin/"+rel) {
				t.Errorf("%s is not in the backups: call backup.Include in the module's init", rel)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found < 5 {
		t.Fatalf("found only %d database files: has opening them changed?", found)
	}
}
