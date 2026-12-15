package auth

import (
	"crypto/hmac"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

const (
	rotationStateMagic = "gocronR1"
	rotationStateSize  = len(rotationStateMagic) + 8 + 8 + 1 + keySize + keySize
)

type rotationState struct {
	path       string
	generation int64
	staged     bool
	next       [keySize]byte
	unsynced   bool
}

// NewRotatingCommandVerifier loads the authoritative state from a private
// writable sidecar. The bootstrap key is only used for a missing sidecar.
// Run a single node process per sidecar and preserve the state across restarts.
func NewRotatingCommandVerifier(nodeID int64, bootstrapKey, path string) (*CommandVerifier, error) {
	return newRotatingCommandVerifier(nodeID, bootstrapKey, path, time.Now)
}

func newRotatingCommandVerifier(nodeID int64, bootstrapKey, path string, now func() time.Time) (*CommandVerifier, error) {
	if runtime.GOOS == "windows" || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errors.New("rotation state requires an absolute clean path on a Unix filesystem")
	}
	v, err := newCommandVerifier(nodeID, bootstrapKey, replayCapacity, now)
	if err != nil {
		return nil, err
	}
	dir, err := os.Stat(filepath.Dir(path))
	if err != nil || !dir.IsDir() || dir.Mode().Perm()&0o022 != 0 {
		return nil, errors.New("rotation state directory must exist and must not be writable by group or others")
	}
	v.rotation.path = path
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		if _, err := persistRotationState(nodeID, v.key, v.rotation); err != nil {
			return nil, errors.New("could not initialize node key rotation state")
		}
		return v, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 || info.Size() != int64(rotationStateSize) {
		return nil, errors.New("invalid node key rotation state file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("could not read node key rotation state")
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(rotationStateSize+1)))
	defer clear(data)
	if err != nil || !v.loadRotationState(data) {
		return nil, errors.New("invalid node key rotation state contents")
	}
	return v, nil
}

func (v *CommandVerifier) loadRotationState(data []byte) bool {
	if len(data) != rotationStateSize || string(data[:8]) != rotationStateMagic ||
		int64(binary.BigEndian.Uint64(data[8:16])) != v.nodeID || data[24] > 1 {
		return false
	}
	generation := int64(binary.BigEndian.Uint64(data[16:24]))
	var active, next [keySize]byte
	copy(active[:], data[25:25+keySize])
	copy(next[:], data[25+keySize:])
	staged := data[24] == 1
	if generation < 0 || (staged && (generation == math.MaxInt64 || hmac.Equal(active[:], next[:]))) ||
		(!staged && next != [keySize]byte{}) {
		return false
	}
	v.key = active
	v.rotation.generation, v.rotation.next, v.rotation.staged = generation, next, staged
	return true
}

// Persist the complete snapshot before publishing the new in-memory state.
// The bool tracks whether a rename occurred, including on directory sync error.
func persistRotationState(nodeID int64, active [keySize]byte, state rotationState) (bool, error) {
	var data [rotationStateSize]byte
	defer clear(data[:])
	copy(data[:8], rotationStateMagic)
	binary.BigEndian.PutUint64(data[8:16], uint64(nodeID))
	binary.BigEndian.PutUint64(data[16:24], uint64(state.generation))
	if state.staged {
		data[24] = 1
	}
	copy(data[25:25+keySize], active[:])
	copy(data[25+keySize:], state.next[:])

	f, err := os.CreateTemp(filepath.Dir(state.path), ".gocron-rotation-*")
	if err != nil {
		return false, err
	}
	name := f.Name()
	defer os.Remove(name)
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return false, err
	}
	if _, err := f.Write(data[:]); err != nil {
		_ = f.Close()
		return false, err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return false, err
	}
	if err := f.Close(); err != nil {
		return false, err
	}
	if err := os.Rename(name, state.path); err != nil {
		return false, err
	}
	return true, syncRotationDirectory(state.path)
}

func syncRotationDirectory(path string) error {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
