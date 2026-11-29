package auth

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/ljammula/agent-approval-gate/core/gate"
)

// MinTokenLen is the shortest bearer token DevTokens accepts, in bytes.
const MinTokenLen = 32

type devToken struct {
	token []byte
	who   gate.Principal
}

// DevTokens is an Authenticator over a fixed list of bearer tokens. It is for development: the
// tokens sit in a file, with no expiry and no revocation.
type DevTokens struct{ tokens []devToken }

var _ Authenticator = (*DevTokens)(nil)

type devTokenFile struct {
	Tokens []struct {
		Token string `json:"token"`
		ID    string `json:"id"`
		Role  string `json:"role"`
	} `json:"tokens"`
}

// ParseDevTokens reads {"tokens":[{"token":"...","id":"a1","role":"agent"}]}. It refuses an empty
// id, a role other than agent, person or outside, a token under MinTokenLen bytes, a token used twice, an id used twice (whatever its role)
// and a file with no tokens.
func ParseDevTokens(r io.Reader) (*DevTokens, error) {
	var f devTokenFile
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("dev tokens: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("dev tokens: the file must hold one JSON object and nothing after it")
	}
	if len(f.Tokens) == 0 {
		return nil, fmt.Errorf("dev tokens: no tokens")
	}
	d := &DevTokens{}
	for i, t := range f.Tokens {
		who := gate.Principal{ID: t.ID, Role: gate.Role(t.Role)}
		if err := checkDevToken(t.Token, who); err != nil {
			return nil, fmt.Errorf("dev tokens: entry %d: %w", i, err)
		}
		for _, have := range d.tokens {
			if bytes.Equal(have.token, []byte(t.Token)) {
				return nil, fmt.Errorf("dev tokens: entry %d: token used twice", i)
			}
			if have.who.ID == who.ID {
				return nil, fmt.Errorf("dev tokens: entry %d: id %q used twice", i, who.ID)
			}
		}
		d.tokens = append(d.tokens, devToken{token: []byte(t.Token), who: who})
	}
	return d, nil
}

func checkDevToken(token string, who gate.Principal) error {
	switch {
	case strings.TrimSpace(who.ID) == "":
		return fmt.Errorf("empty id")
	case who.Role != gate.RoleAgent && who.Role != gate.RolePerson && who.Role != RoleOutside:
		return fmt.Errorf("unknown role %q", who.Role)
	case len(token) < MinTokenLen:
		return fmt.Errorf("token is shorter than %d bytes", MinTokenLen)
	}
	return nil
}

// Authenticate matches the request's bearer token against every known token in constant time.
func (d *DevTokens) Authenticate(r *http.Request) (gate.Principal, error) {
	scheme, token, found := strings.Cut(r.Header.Get("Authorization"), " ")
	if !found || !strings.EqualFold(scheme, "Bearer") || token == "" {
		return gate.Principal{}, ErrUnauthenticated
	}
	var who gate.Principal
	matched := 0
	for _, t := range d.tokens {
		// No early exit: the time taken does not depend on which token matched.
		if subtle.ConstantTimeCompare(t.token, []byte(token)) == 1 {
			who = t.who
			matched = 1
		}
	}
	if matched == 0 {
		return gate.Principal{}, ErrUnauthenticated
	}
	return who, nil
}

// Agents lists the IDs of the agent principals, so a caller can build the gate's allow-list.
func (d *DevTokens) Agents() []string {
	var ids []string
	for _, t := range d.tokens {
		if t.who.Role == gate.RoleAgent {
			ids = append(ids, t.who.ID)
		}
	}
	return ids
}

// HasAgent reports whether id names an agent principal in these tokens.
func (d *DevTokens) HasAgent(id string) bool {
	for _, t := range d.tokens {
		if t.who.ID == id && t.who.Role == gate.RoleAgent {
			return true
		}
	}
	return false
}
