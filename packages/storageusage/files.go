package storageusage

import (
	"context"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
)

// FileBytes counts regular files without following symlinks outside an owner's root.
func FileBytes(ctx context.Context, root string) (int64, error) {
	var n int64
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Size() > math.MaxInt64-n {
			return errors.New("workspace size overflow")
		}
		n += info.Size()
		return nil
	})
	return n, err
}
