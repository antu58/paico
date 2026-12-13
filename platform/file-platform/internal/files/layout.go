package files

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// StorageLayout owns filesystem directory conventions for regular chunks,
// regular objects, and large packed files. It contains no mutable metadata.
type StorageLayout struct {
	root string
}

func NewStorageLayout(root string) (*StorageLayout, error) {
	if root == "" {
		return nil, errors.New("storage root is required")
	}
	for _, relative := range []string{"", "chunks", "objects", "large/staging", "large/objects"} {
		if err := os.MkdirAll(filepath.Join(root, relative), 0o750); err != nil {
			return nil, fmt.Errorf("create storage directory: %w", err)
		}
	}
	return &StorageLayout{root: root}, nil
}

func (l *StorageLayout) Root() string { return l.root }

func (l *StorageLayout) ChunkPath(uploadID string, index int) string {
	return filepath.Join(l.root, "chunks", uploadID, fmt.Sprintf("%08d.part", index))
}

func (l *StorageLayout) ObjectPath(fileID string) string {
	return filepath.Join(l.root, "objects", fileID)
}

func (l *StorageLayout) PackedStagingPath(uploadID string) string {
	return filepath.Join(l.root, "large", "staging", uploadID, "data")
}

func (l *StorageLayout) PackedObjectPath(fileID string) string {
	return filepath.Join(l.root, "large", "objects", fileID)
}

func (l *StorageLayout) ContentPath(fileID string, isPacked bool) string {
	if isPacked {
		return l.PackedObjectPath(fileID)
	}
	return l.ObjectPath(fileID)
}

func (l *StorageLayout) UploadDir(uploadID string, isPacked bool) string {
	if isPacked {
		return filepath.Dir(l.PackedStagingPath(uploadID))
	}
	return filepath.Dir(l.ChunkPath(uploadID, 0))
}

// CheckWritable verifies that the storage volume is mounted and writable.
func (l *StorageLayout) CheckWritable() error {
	probe, err := os.CreateTemp(l.root, ".ready-probe-*")
	if err != nil {
		return fmt.Errorf("storage root not writable: %w", err)
	}
	name := probe.Name()
	closeErr := probe.Close()
	removeErr := os.Remove(name)
	if closeErr != nil {
		return fmt.Errorf("close readiness probe: %w", closeErr)
	}
	if removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
		return fmt.Errorf("cleanup readiness probe: %w", removeErr)
	}
	return nil
}

func syncDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
