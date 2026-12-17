//go:build windows

package auth

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/oauth2"
	"golang.org/x/sys/windows"
)

const (
	clientTarget = "Cinemoire client"
	tokenTarget  = "Cinemoire token"

	credTypeGeneric       = 1
	credPersistLocalMach  = 2 // CRED_PERSIST_LOCAL_MACHINE
	maxCredentialBlobSize = 5 * 512
)

var (
	advapi32       = windows.NewLazySystemDLL("advapi32.dll")
	procCredWriteW = advapi32.NewProc("CredWriteW")
	procCredReadW  = advapi32.NewProc("CredReadW")
	procCredDelete = advapi32.NewProc("CredDeleteW")
	procCredFree   = advapi32.NewProc("CredFree")
)

// credential mirrors CREDENTIALW.
type credential struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        windows.Filetime
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         uintptr
	TargetAlias        *uint16
	UserName           *uint16
}

// WindowsStore keeps the client and token as generic credentials in the
// Windows Credential Manager.
type WindowsStore struct {
	clientTarget, tokenTarget string
}

// NewWindowsStore uses the target names "Cinemoire client" and "Cinemoire token".
func NewWindowsStore() *WindowsStore {
	return &WindowsStore{clientTarget: clientTarget, tokenTarget: tokenTarget}
}

// NewWindowsStoreSuffix appends suffix to both target names (for tests).
func NewWindowsStoreSuffix(suffix string) *WindowsStore {
	return &WindowsStore{clientTarget: clientTarget + " " + suffix, tokenTarget: tokenTarget + " " + suffix}
}

// NewStore returns the platform store.
func NewStore() Store { return NewWindowsStore() }

func credWrite(target string, blob []byte) error {
	if len(blob) == 0 || len(blob) > maxCredentialBlobSize {
		return fmt.Errorf("auth: credential size %d is outside 1..%d bytes", len(blob), maxCredentialBlobSize)
	}
	name, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	user, _ := windows.UTF16PtrFromString("Cinemoire")
	c := credential{
		Type:               credTypeGeneric,
		TargetName:         name,
		CredentialBlobSize: uint32(len(blob)),
		CredentialBlob:     &blob[0],
		Persist:            credPersistLocalMach,
		UserName:           user,
	}
	r, _, e := procCredWriteW.Call(uintptr(unsafe.Pointer(&c)), 0)
	if r == 0 {
		return fmt.Errorf("auth: write credential: %w", e)
	}
	return nil
}

func credRead(target string) ([]byte, error) {
	name, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return nil, err
	}
	var p *credential
	r, _, e := procCredReadW.Call(uintptr(unsafe.Pointer(name)), credTypeGeneric, 0, uintptr(unsafe.Pointer(&p)))
	if r == 0 {
		if errors.Is(e, windows.ERROR_NOT_FOUND) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("auth: read credential: %w", e)
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(p)))
	out := make([]byte, p.CredentialBlobSize)
	if p.CredentialBlobSize > 0 {
		copy(out, unsafe.Slice(p.CredentialBlob, p.CredentialBlobSize))
	}
	return out, nil
}

func credDelete(target string) error {
	name, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	r, _, e := procCredDelete.Call(uintptr(unsafe.Pointer(name)), credTypeGeneric, 0)
	if r == 0 {
		if errors.Is(e, windows.ERROR_NOT_FOUND) {
			return nil
		}
		return fmt.Errorf("auth: delete credential: %w", e)
	}
	return nil
}

func (w *WindowsStore) SaveClient(c Client) error {
	b, err := encodeClient(c)
	if err != nil {
		return err
	}
	return credWrite(w.clientTarget, b)
}

func (w *WindowsStore) LoadClient() (Client, error) {
	b, err := credRead(w.clientTarget)
	if err != nil {
		return Client{}, err
	}
	return decodeClient(b)
}

func (w *WindowsStore) SaveToken(t *oauth2.Token) error {
	b, err := encodeToken(t)
	if err != nil {
		return err
	}
	return credWrite(w.tokenTarget, b)
}

func (w *WindowsStore) LoadToken() (*oauth2.Token, error) {
	b, err := credRead(w.tokenTarget)
	if err != nil {
		return nil, err
	}
	return decodeToken(b)
}

func (w *WindowsStore) Delete() error {
	return errors.Join(credDelete(w.clientTarget), credDelete(w.tokenTarget))
}
