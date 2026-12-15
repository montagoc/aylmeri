package main

import (
	"errors"
	"sync"

	"github.com/zalando/go-keyring"
)

// keyringSecrets keeps tokens in the desktop's keyring (the Secret
// Service: GNOME Keyring, KWallet, KeePassXC). If the desktop has none,
// a token cannot be saved, and Aylmeri says so; it is never written to
// a file instead.
type keyringSecrets struct {
	mu     sync.Mutex
	memory map[string]string // used only by test builds
	test   bool
}

func (k *keyringSecrets) Get(key string) (string, error) {
	if k.test {
		k.mu.Lock()
		defer k.mu.Unlock()
		return k.memory[key], nil
	}
	v, err := keyring.Get(AppID, key)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", nil
	}
	return v, err
}

func (k *keyringSecrets) Set(key, value string) error {
	if k.test {
		k.mu.Lock()
		defer k.mu.Unlock()
		k.memory[key] = value
		return nil
	}
	return keyring.Set(AppID, key, value)
}

func (k *keyringSecrets) Delete(key string) error {
	if k.test {
		k.mu.Lock()
		defer k.mu.Unlock()
		delete(k.memory, key)
		return nil
	}
	err := keyring.Delete(AppID, key)
	if errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	return err
}

// Status says, in plain words, where tokens are kept.
func (k *keyringSecrets) Status() map[string]any {
	if k.test {
		return map[string]any{"available": true, "detail": "Test build: tokens are kept in memory only."}
	}
	_, err := keyring.Get(AppID, "probe")
	if err == nil || errors.Is(err, keyring.ErrNotFound) {
		return map[string]any{"available": true,
			"detail": "Stored in your desktop keyring, protected by your login. They are never written to Aylmeri’s settings file, and never shown again after you enter them."}
	}
	return map[string]any{"available": false,
		"detail": "No desktop keyring answered, so a token cannot be saved. Connections without a token work as usual. To store one, start a keyring such as GNOME Keyring or KeePassXC."}
}
