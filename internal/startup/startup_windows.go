package startup

import (
	"errors"

	"golang.org/x/sys/windows/registry"
)

// registryStore is the real Store: the per-user Run key and the
// StartupApproved marks, both under HKEY_CURRENT_USER.
type registryStore struct{}

// Registry returns the real Store.
func Registry() Store { return registryStore{} }

func (registryStore) Get(name string) (string, bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, RunKey, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	defer k.Close()
	v, _, err := k.GetStringValue(name)
	if errors.Is(err, registry.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

func (registryStore) Set(name, command string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, RunKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	err = k.SetStringValue(name, command)
	k.Close()
	if err != nil {
		return err
	}
	return deleteValue(ApprovedKey, name)
}

func (registryStore) Delete(name string) error {
	return errors.Join(deleteValue(RunKey, name), deleteValue(ApprovedKey, name))
}

// TurnedOff reads the mark Windows keeps: the first byte is odd when off.
func (registryStore) TurnedOff(name string) bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, ApprovedKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	b, _, err := k.GetBinaryValue(name)
	return err == nil && len(b) > 0 && b[0]&1 == 1
}

func deleteValue(path, name string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.DeleteValue(name); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}
