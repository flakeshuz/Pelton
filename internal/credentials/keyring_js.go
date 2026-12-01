//go:build js && wasm

package credentials

import (
	"encoding/json"
	"errors"
	"fmt"
	"syscall/js"
)

type hostCredentialResult struct {
	Value string `json:"value"`
	Found bool   `json:"found"`
	Error string `json:"error"`
}

func keyringGet(service, name string) (string, error) {
	result, err := callCredentialHost("peltonCredentialGet", service, name)
	if err != nil {
		return "", err
	}
	if !result.Found {
		return "", ErrNotFound
	}
	return result.Value, nil
}

func keyringSet(service, name, value string) error {
	_, err := callCredentialHost("peltonCredentialSet", service, name, value)
	return err
}

func keyringDelete(service, name string) error {
	result, err := callCredentialHost("peltonCredentialDelete", service, name)
	if err != nil {
		return err
	}
	if !result.Found && result.Error != "" {
		return errors.New(result.Error)
	}
	return nil
}

func callCredentialHost(function string, args ...any) (result hostCredentialResult, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("credentials: host callback %s failed: %v", function, recovered)
		}
	}()
	callback := js.Global().Get(function)
	if callback.Type() != js.TypeFunction {
		return result, fmt.Errorf("credentials: host callback %s is unavailable", function)
	}
	response := callback.Invoke(args...)
	if response.Type() != js.TypeString {
		return result, fmt.Errorf("credentials: host callback %s returned a non-string result", function)
	}
	if err := json.Unmarshal([]byte(response.String()), &result); err != nil {
		return result, fmt.Errorf("credentials: decode host callback %s: %w", function, err)
	}
	if result.Error != "" {
		return result, errors.New(result.Error)
	}
	return result, nil
}
