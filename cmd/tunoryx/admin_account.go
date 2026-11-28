package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const adminPasswordMin = 6

type adminAccount struct {
	Version  int    `json:"version"`
	Username string `json:"username"`
	Salt     string `json:"salt"`
	Hash     string `json:"hash"`
}

func randomSecret(size int) (string, error) {
	b := make([]byte, size)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func writePrivate(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".admin-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func cliSecret(dir string) (string, error) {
	path := filepath.Join(dir, "cli-token")
	b, err := os.ReadFile(path)
	if err == nil {
		value := strings.TrimSpace(string(b))
		raw, e := hex.DecodeString(value)
		if e != nil || len(raw) != 32 {
			return "", errors.New("invalid CLI token file")
		}
		return value, nil
	}
	if !os.IsNotExist(err) {
		return "", err
	}
	value, err := randomSecret(32)
	if err != nil {
		return "", err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if os.IsExist(err) {
		return cliSecret(dir)
	}
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(value + "\n")
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		os.Remove(path)
		return "", err
	}
	return value, nil
}

func validAdminUsername(name string) bool {
	if len(name) < 1 || len(name) > 64 {
		return false
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.') {
			return false
		}
	}
	return true
}

func validAdminPassword(password string) bool {
	return utf8.ValidString(password) && utf8.RuneCountInString(password) >= adminPasswordMin && len(password) <= 256 && !strings.ContainsAny(password, "\x00\r\n")
}

func adminHash(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 3, 64*1024, 1, 32)
}

func makeAdminAccount(name, password string) (*adminAccount, error) {
	if !validAdminUsername(name) || !validAdminPassword(password) {
		return nil, errors.New("invalid admin credentials")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	return &adminAccount{Version: 1, Username: name, Salt: hex.EncodeToString(salt), Hash: hex.EncodeToString(adminHash(password, salt))}, nil
}

func (a *adminAccount) valid(name, password string) bool {
	if a == nil || len(password) > 256 {
		return false
	}
	salt, _ := hex.DecodeString(a.Salt)
	hash, _ := hex.DecodeString(a.Hash)
	return subtle.ConstantTimeCompare(adminHash(password, salt), hash) == 1 && subtle.ConstantTimeCompare([]byte(name), []byte(a.Username)) == 1
}

func readAdminAccount(dir string) (*adminAccount, error) {
	b, err := os.ReadFile(filepath.Join(dir, "admin.json"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var a adminAccount
	if json.Unmarshal(b, &a) != nil || a.Version != 1 || !validAdminUsername(a.Username) {
		return nil, errors.New("invalid admin account file")
	}
	salt, e := hex.DecodeString(a.Salt)
	hash, f := hex.DecodeString(a.Hash)
	if e != nil || f != nil || len(salt) != 16 || len(hash) != 32 {
		return nil, errors.New("invalid admin account hash")
	}
	return &a, nil
}

func saveAdminAccount(dir string, a *adminAccount) error {
	data, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return writePrivate(filepath.Join(dir, "admin.json"), data)
}

func newSetupCode(dir string) (string, error) {
	code, err := randomSecret(24)
	if err != nil {
		return "", err
	}
	if err = writePrivate(filepath.Join(dir, "setup-code"), []byte(code+"\n")); err != nil {
		return "", err
	}
	return code, nil
}

func initialProxyPassword(dir string) (string, error) {
	if _, err := os.Stat(filepath.Join(dir, "proxy-settings.json")); err == nil {
		return "", nil
	} else if !os.IsNotExist(err) {
		return "", err
	}
	b, err := os.ReadFile(filepath.Join(dir, "token"))
	if err == nil {
		old := strings.TrimSpace(string(b))
		if validProxyCredentials("tunoryx", old) && len(old) == 48 {
			return old, nil
		}
		return "", errors.New("invalid legacy proxy token")
	}
	if !os.IsNotExist(err) {
		return "", err
	}
	return randomSecret(24)
}
