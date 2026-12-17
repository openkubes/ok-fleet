package fleet

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	maxCandidates = 256
	maxSourceSize = 2 << 20
	maxTotalBytes = 32 << 20
	maxContexts   = 1000
)

var (
	errFileType = errors.New("expected a regular file")
	errFileSize = errors.New("file exceeds the configured byte limit")
	errOutside  = errors.New("path is outside the approved locations")
)

func inside(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func canonical(p string) (string, error) {
	absolute, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(absolute)
}

// readRegular anchors the open inside the approved root. A nonblocking open
// and the descriptor check also handle a regular file replaced by a FIFO.
func readRegular(root, target string, limit int64) ([]byte, error) {
	if !inside(root, target) {
		return nil, errOutside
	}
	name, err := filepath.Rel(root, target)
	if err != nil {
		return nil, errOutside
	}
	tree, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer tree.Close()
	listed, err := tree.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !listed.Mode().IsRegular() {
		return nil, errFileType
	}
	f, err := tree.OpenFile(name, os.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || !os.SameFile(listed, info) {
		return nil, errFileType
	}
	if info.Size() > limit {
		return nil, errFileSize
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errFileSize
	}
	return data, nil
}
