package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

type heldLock struct {
	file   *os.File
	record LockFile
}

// FileDirLocker implements DirLocker using flock(2) + JSON epoch fencing in .harness-lock.json.
type FileDirLocker struct {
	mu   sync.Mutex
	held map[string]*heldLock
}

// NewDirLocker returns a new FileDirLocker.
func NewDirLocker() *FileDirLocker {
	return &FileDirLocker{
		held: make(map[string]*heldLock),
	}
}

// Acquire takes an exclusive non-blocking flock on <dir>/.harness-lock.json and
// enforces monotonic fencing epochs.
func (l *FileDirLocker) Acquire(ctx context.Context, dir string, lf LockFile) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("storage: mkdir lock dir %q: %w", dir, err)
	}
	cleanDir := filepath.Clean(dir)
	lockPath := filepath.Join(cleanDir, LockFileName)

	l.mu.Lock()
	defer l.mu.Unlock()

	if existing, ok := l.held[cleanDir]; ok {
		if lf.Epoch < existing.record.Epoch {
			return fmt.Errorf("%w: got %d < held %d", ErrStaleEpoch, lf.Epoch, existing.record.Epoch)
		}
		if lf.Epoch == existing.record.Epoch && existing.record.Holder != lf.Holder {
			return fmt.Errorf("%w: held by %q", ErrLockHeld, existing.record.Holder)
		}
		if lf.AcquiredAt.IsZero() {
			lf.AcquiredAt = time.Now().UTC()
		}
		if err := writeLockFile(existing.file, lf); err != nil {
			return err
		}
		existing.record = lf
		return nil
	}

	f, err := os.OpenFile(lockPath, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("storage: open lock file %q: %w", lockPath, err)
	}

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			if cur, exists, rerr := readLockFromPath(lockPath); rerr == nil && exists && lf.Epoch < cur.Epoch {
				return fmt.Errorf("%w: got %d < %d", ErrStaleEpoch, lf.Epoch, cur.Epoch)
			}
			return fmt.Errorf("%w: %s", ErrLockHeld, lockPath)
		}
		return fmt.Errorf("storage: flock %q: %w", lockPath, err)
	}

	cur, exists, err := readLockFromFile(f)
	if err != nil {
		_ = unlockAndClose(f)
		return err
	}
	if exists {
		if lf.Epoch < cur.Epoch {
			_ = unlockAndClose(f)
			return fmt.Errorf("%w: got %d < %d", ErrStaleEpoch, lf.Epoch, cur.Epoch)
		}
		if lf.Epoch == cur.Epoch && cur.Holder != "" && cur.Holder != lf.Holder {
			_ = unlockAndClose(f)
			return fmt.Errorf("%w: holder=%q epoch=%d", ErrLockHeld, cur.Holder, cur.Epoch)
		}
	}

	if lf.AcquiredAt.IsZero() {
		lf.AcquiredAt = time.Now().UTC()
	}
	if err := writeLockFile(f, lf); err != nil {
		_ = unlockAndClose(f)
		return err
	}

	l.held[cleanDir] = &heldLock{file: f, record: lf}
	return nil
}

// Renew updates AcquiredAt in the held lock file as a heartbeat.
func (l *FileDirLocker) Renew(ctx context.Context, dir string, now time.Time) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	cleanDir := filepath.Clean(dir)
	l.mu.Lock()
	defer l.mu.Unlock()
	h, ok := l.held[cleanDir]
	if !ok {
		return fmt.Errorf("storage: lock not held for %q", cleanDir)
	}
	h.record.AcquiredAt = now.UTC()
	return writeLockFile(h.file, h.record)
}

// Release clears the active holder while preserving the fencing Epoch on disk,
// then releases the flock and closes the file descriptor.
func (l *FileDirLocker) Release(ctx context.Context, dir string, lf LockFile) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	cleanDir := filepath.Clean(dir)
	l.mu.Lock()
	defer l.mu.Unlock()

	h, ok := l.held[cleanDir]
	if !ok {
		return nil
	}
	if lf.Epoch > h.record.Epoch {
		h.record.Epoch = lf.Epoch
	}
	released := h.record
	released.Holder = ""
	writeErr := writeLockFile(h.file, released)
	closeErr := unlockAndClose(h.file)
	delete(l.held, cleanDir)
	return errors.Join(writeErr, closeErr)
}

// Read returns the current LockFile record from <dir>/.harness-lock.json.
func (l *FileDirLocker) Read(ctx context.Context, dir string) (LockFile, bool, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return LockFile{}, false, err
		}
	}
	return readLockFromPath(filepath.Join(filepath.Clean(dir), LockFileName))
}

func readLockFromPath(path string) (LockFile, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return LockFile{}, false, nil
		}
		return LockFile{}, false, fmt.Errorf("storage: open %q: %w", path, err)
	}
	defer f.Close()
	return readLockFromFile(f)
}

func readLockFromFile(f *os.File) (LockFile, bool, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return LockFile{}, false, fmt.Errorf("storage: seek lock file: %w", err)
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return LockFile{}, false, fmt.Errorf("storage: read lock file: %w", err)
	}
	if len(raw) == 0 {
		return LockFile{}, false, nil
	}
	var lf LockFile
	if err := json.Unmarshal(raw, &lf); err != nil {
		return LockFile{}, false, fmt.Errorf("storage: parse lock file: %w", err)
	}
	return lf, true, nil
}

func writeLockFile(f *os.File, lf LockFile) error {
	raw, err := json.MarshalIndent(lf, "", "  ")
	if err != nil {
		return fmt.Errorf("storage: marshal lock file: %w", err)
	}
	raw = append(raw, '\n')
	if err := f.Truncate(0); err != nil {
		return fmt.Errorf("storage: truncate lock file: %w", err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("storage: seek lock file: %w", err)
	}
	if _, err := f.Write(raw); err != nil {
		return fmt.Errorf("storage: write lock file: %w", err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("storage: sync lock file: %w", err)
	}
	return nil
}

func unlockAndClose(f *os.File) error {
	err1 := syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	err2 := f.Close()
	return errors.Join(err1, err2)
}
