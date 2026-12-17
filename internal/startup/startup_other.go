//go:build !windows

package startup

import "errors"

// Registry has no startup entries outside Windows.
func Registry() Store { return noStore{} }

type noStore struct{}

func (noStore) Get(string) (string, bool, error) { return "", false, nil }
func (noStore) Set(string, string) error {
	return errors.New("startup: only supported on Windows")
}
func (noStore) Delete(string) error   { return nil }
func (noStore) TurnedOff(string) bool { return false }
