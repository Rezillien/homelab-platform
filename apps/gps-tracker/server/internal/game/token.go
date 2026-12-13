package game

// Signed session tokens for admin and team access -- an HMAC-SHA256-signed
// JSON payload, base64url encoded, not a full JWT. There's no need for a
// library dependency to sign two small, fixed-shape payloads, and the only
// JWT library in this module's dependency graph was pulled in transitively
// by webpush-go, which is being removed along with the rest of Web Push.

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

const tokenTTL = 12 * time.Hour

type claims struct {
	Admin  bool   `json:"admin,omitempty"`
	GameID string `json:"gameId,omitempty"`
	TeamID string `json:"teamId,omitempty"`
	Role   string `json:"role,omitempty"`
	Exp    int64  `json:"exp"`
}

// Signer issues and verifies session tokens with a fixed HMAC secret.
type Signer struct {
	secret []byte
}

func NewSigner(secret string) *Signer {
	return &Signer{secret: []byte(secret)}
}

// RandomSecret generates a fresh, high-entropy string suitable for use as
// SESSION_SECRET or ADMIN_PASSWORD when neither is configured -- so the
// server still runs out of the box in dev, same reasoning as the old VAPID
// key auto-generation this replaces.
func RandomSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (s *Signer) sign(c claims) (string, error) {
	payload, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	encPayload := base64.RawURLEncoding.EncodeToString(payload)

	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(encPayload))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))

	return encPayload + "." + sig, nil
}

func (s *Signer) verify(token string) (claims, error) {
	dot := strings.LastIndexByte(token, '.')
	if dot < 0 {
		return claims{}, fmt.Errorf("malformed token")
	}
	encPayload, sig := token[:dot], token[dot+1:]

	mac := hmac.New(sha256.New, s.secret)
	mac.Write([]byte(encPayload))
	wantSig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if subtle.ConstantTimeCompare([]byte(sig), []byte(wantSig)) != 1 {
		return claims{}, fmt.Errorf("invalid signature")
	}

	payload, err := base64.RawURLEncoding.DecodeString(encPayload)
	if err != nil {
		return claims{}, fmt.Errorf("invalid payload: %w", err)
	}
	var c claims
	if err := json.Unmarshal(payload, &c); err != nil {
		return claims{}, fmt.Errorf("invalid payload: %w", err)
	}
	if time.Now().Unix() > c.Exp {
		return claims{}, fmt.Errorf("token expired")
	}
	return c, nil
}

// IssueAdmin returns a token asserting admin access.
func (s *Signer) IssueAdmin() (string, error) {
	return s.sign(claims{Admin: true, Exp: time.Now().Add(tokenTTL).Unix()})
}

// VerifyAdmin returns nil if token is a valid, unexpired admin token.
func (s *Signer) VerifyAdmin(token string) error {
	c, err := s.verify(token)
	if err != nil {
		return err
	}
	if !c.Admin {
		return fmt.Errorf("not an admin token")
	}
	return nil
}

// IssueTeam returns a token asserting membership of teamID (in gameID)
// with role.
func (s *Signer) IssueTeam(gameID, teamID, role string) (string, error) {
	return s.sign(claims{GameID: gameID, TeamID: teamID, Role: role, Exp: time.Now().Add(tokenTTL).Unix()})
}

// TeamClaims is what a valid team token asserts.
type TeamClaims struct {
	GameID string
	TeamID string
	Role   string
}

// VerifyTeam returns the token's claims if it's a valid, unexpired team
// token.
func (s *Signer) VerifyTeam(token string) (TeamClaims, error) {
	c, err := s.verify(token)
	if err != nil {
		return TeamClaims{}, err
	}
	if c.Admin || c.TeamID == "" {
		return TeamClaims{}, fmt.Errorf("not a team token")
	}
	return TeamClaims{GameID: c.GameID, TeamID: c.TeamID, Role: c.Role}, nil
}
