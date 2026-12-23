// Package secrets stores credentials in the OS credential store
// (Windows Credential Manager, macOS Keychain, Secret Service on Linux).
// Secrets must never be written to config files, the database or logs.
package secrets

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/zalando/go-keyring"
)

// ErrNotFound is returned when no secret exists for a key.
var ErrNotFound = errors.New("secrets: not found")

// Key names a secret slot. Declare every key as a constant here.
type Key string

const (
	// KeyRemoteAuthToken is the token used by client mode to reach a remote server.
	KeyRemoteAuthToken Key = "remote_auth_token"
)

// Store is the credential storage abstraction used by services.
type Store interface {
	Get(key Key) (string, error)
	Set(key Key, value string) error
	Delete(key Key) error
}

// Keyring implements Store with the OS credential store, scoped by service name.
var keyringMu sync.RWMutex

type Keyring struct{ service string }

// NewKeyring creates a keyring-backed store; service is normally the AppID.
func NewKeyring(service string) *Keyring { return &Keyring{service: service} }

// keyringChunk keeps every keyring entry well below the Windows Credential Manager blob limit
// (2560 bytes); larger values (e.g. service-account JSON) are split over several entries.
const keyringChunk = 1000

// chunkMarker prefixes the head entry of a chunked value: "<marker><generation>:<count>". Chunks of a
// generation are written before the head points at them and the previous generation is removed only
// afterwards, so a failed write never corrupts the value already stored.
const chunkMarker = "dezuxk-chunked-secret:"

func chunkKey(key Key, gen string, i int) string { return fmt.Sprintf("%s#%s#%d", key, gen, i) }

type chunkHead struct {
	gen string
	n   int
}

func parseHead(v string) (chunkHead, bool) {
	if !strings.HasPrefix(v, chunkMarker) {
		return chunkHead{}, false
	}
	gen, count, ok := strings.Cut(strings.TrimPrefix(v, chunkMarker), ":")
	n, err := strconv.Atoi(count)
	if !ok || gen == "" || err != nil || n <= 0 {
		return chunkHead{}, false
	}
	return chunkHead{gen: gen, n: n}, true
}

func (k *Keyring) Get(key Key) (string, error) {
	keyringMu.RLock()
	defer keyringMu.RUnlock()
	v, err := keyring.Get(k.service, string(key))
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("secrets: get %s: %w", key, err)
	}
	head, ok := parseHead(v)
	if !ok {
		return v, nil
	}
	var b strings.Builder
	for i := 0; i < head.n; i++ {
		part, err := keyring.Get(k.service, chunkKey(key, head.gen, i))
		if errors.Is(err, keyring.ErrNotFound) {
			return "", ErrNotFound // damaged chunked value: treat as missing so the user re-enters it
		}
		if err != nil {
			return "", fmt.Errorf("secrets: get %s part %d: %w", key, i, err)
		}
		b.WriteString(part)
	}
	return b.String(), nil
}

func (k *Keyring) currentHead(key Key) (chunkHead, bool) {
	v, err := keyring.Get(k.service, string(key))
	if err != nil {
		return chunkHead{}, false
	}
	return parseHead(v)
}

func (k *Keyring) deleteGeneration(key Key, h chunkHead) {
	for i := 0; i < h.n; i++ {
		_ = keyring.Delete(k.service, chunkKey(key, h.gen, i))
	}
}

func (k *Keyring) Set(key Key, value string) error {
	if value == "" {
		return k.Delete(key)
	}
	keyringMu.Lock()
	defer keyringMu.Unlock()
	old, hadOld := k.currentHead(key)
	if len(value) <= keyringChunk {
		if err := keyring.Set(k.service, string(key), value); err != nil {
			return fmt.Errorf("secrets: set %s: %w", key, err)
		}
		if hadOld {
			k.deleteGeneration(key, old)
		}
		return nil
	}
	var rnd [6]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return fmt.Errorf("secrets: chunk generation: %w", err)
	}
	gen := hex.EncodeToString(rnd[:])
	head := chunkHead{gen: gen}
	for off := 0; off < len(value); off += keyringChunk {
		end := min(off+keyringChunk, len(value))
		if err := keyring.Set(k.service, chunkKey(key, gen, head.n), value[off:end]); err != nil {
			k.deleteGeneration(key, head)
			return fmt.Errorf("secrets: set %s part %d: %w", key, head.n, err)
		}
		head.n++
	}
	if err := keyring.Set(k.service, string(key), chunkMarker+gen+":"+strconv.Itoa(head.n)); err != nil {
		k.deleteGeneration(key, head)
		return fmt.Errorf("secrets: set %s: %w", key, err)
	}
	if hadOld && old.gen != gen {
		k.deleteGeneration(key, old)
	}
	return nil
}

func (k *Keyring) Delete(key Key) error {
	keyringMu.Lock()
	defer keyringMu.Unlock()
	h, ok := k.currentHead(key)
	err := keyring.Delete(k.service, string(key))
	if err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return fmt.Errorf("secrets: delete %s: %w", key, err)
	}
	if ok {
		k.deleteGeneration(key, h)
	}
	return nil
}

// Memory is an in-process Store for tests and platforms without a credential store.
type Memory struct {
	mu   sync.Mutex
	data map[Key]string
}

// NewMemory creates an empty in-memory store.
func NewMemory() *Memory { return &Memory{data: map[Key]string{}} }

func (m *Memory) Get(key Key) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.data[key]
	if !ok {
		return "", ErrNotFound
	}
	return v, nil
}

func (m *Memory) Set(key Key, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if value == "" {
		delete(m.data, key)
		return nil
	}
	m.data[key] = value
	return nil
}

func (m *Memory) Delete(key Key) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.data, key)
	return nil
}
