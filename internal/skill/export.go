package skill

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	adapterskills "tianguan/skills"
)

func ExportAdapters(targetDir string) ([]string, error) {
	if targetDir == "" {
		return nil, fmt.Errorf("export directory is required")
	}
	if err := os.MkdirAll(targetDir, 0o700); err != nil {
		return nil, err
	}
	exported := []string{}
	err := fs.WalkDir(adapterskills.FS, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == "." {
			return err
		}
		target := filepath.Join(targetDir, filepath.FromSlash(path))
		if d.IsDir() {
			if err := os.MkdirAll(target, 0o700); err != nil {
				return err
			}
			if filepath.Dir(path) == "." {
				exported = append(exported, path)
			}
			return nil
		}
		data, err := adapterskills.FS.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o600)
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(exported)
	return exported, nil
}
