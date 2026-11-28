package gateway

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"strings"
)

// ProxyAuth defines the authentication policy for a new proxy connection.
type ProxyAuth struct {
	Enabled  bool
	Username string
	Password string
	Users    map[string]string
}

func (a ProxyAuth) valid(user, password string) bool {
	if !a.Enabled {
		return false
	}
	secret, ok := a.Users[user]
	if !ok {
		if a.Username == "" || a.Password == "" || (user != a.Username && a.leaseID(user) == "") {
			return false
		}
		secret = a.Password
	}
	expected := sha256.Sum256([]byte(secret))
	actual := sha256.Sum256([]byte(password))
	return subtle.ConstantTimeCompare(expected[:], actual[:]) == 1
}

func (a ProxyAuth) leaseID(user string) string {
	if !a.Enabled {
		return ""
	}
	id, ok := strings.CutPrefix(user, a.Username+"+")
	if !ok || len(id) != 32 {
		return ""
	}
	if _, err := hex.DecodeString(id); err != nil {
		return ""
	}
	return id
}

func (s Server) authPolicy() ProxyAuth {
	if s.Auth != nil {
		return s.Auth()
	}
	return ProxyAuth{Enabled: true, Username: "tunoryx", Password: s.Token}
}

func (a ProxyAuth) Authenticate(user, password string) bool {
	return a.valid(user, password)
}
