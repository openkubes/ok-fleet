package config

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v2"
	"golang.org/x/sys/unix"
)

type Store struct {
	Path string
	Home string
}

func NewStore(path, home string) (Store, error) {
	if path == "" {
		if home == "" {
			return Store{}, errors.New("home directory is unavailable. Use --config to select a fleet file")
		}
		path = filepath.Join(home, ".config", "ok2", "config.yaml")
	}
	if relative, ok := strings.CutPrefix(path, "~/"); ok {
		if home == "" {
			return Store{}, errors.New("home directory is unavailable")
		}
		path = filepath.Join(home, relative)
	}
	if invalidPath(path) {
		return Store{}, errors.New("expected a local fleet configuration path")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return Store{}, errors.New("could not resolve the fleet configuration path")
	}
	return Store{Path: absolute, Home: home}, nil
}

// Load reads an inert configuration. A missing file is distinguishable via
// errors.Is(err, os.ErrNotExist) even when its parent is missing.
func (s Store) Load() (Config, error) {
	f, err := openRegular(s.Path, unix.O_RDONLY)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Config{}, os.ErrNotExist
		}
		return Config{}, errors.New("could not read the fleet configuration as a regular file")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() > maxBytes || info.Mode().Perm()&0022 != 0 {
		return Config{}, errors.New("fleet configuration must be at most 64 KiB and writable only by its owner")
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return Config{}, errors.New("could not read the fleet configuration")
	}
	return Decode(raw)
}

// Init publishes a complete file exclusively. It never replaces existing data.
func (s Store) Init(c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0700); err != nil {
		return errors.New("could not create the fleet configuration directory")
	}
	return s.write(c, true)
}

// Update serializes CLI edits and atomically publishes the new file.
func (s Store) Update(edit func(*Config) error) error {
	if _, err := s.Load(); err != nil {
		return err
	}
	lock, err := openRegular(s.Path+".lock", unix.O_RDWR|unix.O_CREAT)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return os.ErrNotExist
		}
		return errors.New("could not open the fleet configuration lock")
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return errors.New("fleet configuration is locked. Retry the edit")
	}
	c, err := s.Load()
	if err != nil {
		return err
	}
	if err := edit(&c); err != nil {
		return err
	}
	if err := c.Validate(); err != nil {
		return err
	}
	return s.write(c, false)
}

func openRegular(path string, flags int) (*os.File, error) {
	fd, err := unix.Open(path, flags|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, errors.New("expected a regular file")
	}
	return f, nil
}

func (s Store) write(c Config, exclusively bool) error {
	raw, err := yaml.Marshal(c)
	if err != nil || len(raw) > maxBytes {
		return errors.New("could not encode the fleet configuration within 64 KiB")
	}
	f, err := os.CreateTemp(filepath.Dir(s.Path), ".ok2-config-*")
	if err != nil {
		return errors.New("could not stage the fleet configuration")
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err := f.Write(raw); err != nil {
		return errors.New("could not write the fleet configuration")
	}
	if err := f.Sync(); err != nil {
		return errors.New("could not sync the fleet configuration")
	}
	if err := f.Close(); err != nil {
		return errors.New("could not close the fleet configuration")
	}
	if exclusively {
		if err := os.Link(f.Name(), s.Path); err != nil {
			if errors.Is(err, os.ErrExist) {
				return fmt.Errorf("fleet configuration already exists at %s", s.Path)
			}
			return errors.New("could not create the fleet configuration")
		}
		return nil
	}
	if err := os.Rename(f.Name(), s.Path); err != nil {
		return errors.New("could not replace the fleet configuration")
	}
	return nil
}
