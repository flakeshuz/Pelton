//go:build !js || !wasm

package credentials

import (
	"errors"

	keyring "github.com/zalando/go-keyring"
)

func keyringGet(service, name string) (string, error) {
	value, err := keyring.Get(service, name)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrNotFound
	}
	return value, err
}

func keyringSet(service, name, value string) error {
	return keyring.Set(service, name, value)
}

func keyringDelete(service, name string) error {
	err := keyring.Delete(service, name)
	if errors.Is(err, keyring.ErrNotFound) {
		return ErrNotFound
	}
	return err
}
