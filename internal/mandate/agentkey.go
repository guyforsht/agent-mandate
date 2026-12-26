package mandate

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
)

// confirmation is the standard way to write in a JWT which key its owner must have (RFC 7800).
type confirmation struct {
	Key agentJWK `json:"jwk"`
}

// agentJWK is an Ed25519 public key in the standard JSON form (RFC 8037).
type agentJWK struct {
	Type  string `json:"kty"`
	Curve string `json:"crv"`
	X     string `json:"x"`
}

func confirm(key ed25519.PublicKey) *confirmation {
	return &confirmation{agentJWK{Type: "OKP", Curve: "Ed25519", X: FormatAgentKey(key)}}
}

// agentKey returns the key, or nil if there is none that we understand. Check denies without a key.
func (c *confirmation) agentKey() ed25519.PublicKey {
	if c == nil || c.Key.Type != "OKP" || c.Key.Curve != "Ed25519" {
		return nil
	}
	key, err := ParseAgentKey(c.Key.X)
	if err != nil {
		return nil
	}
	return key
}

// FormatAgentKey writes a public key as one short line of text.
func FormatAgentKey(key ed25519.PublicKey) string {
	return base64.RawURLEncoding.EncodeToString(key)
}

// ParseAgentKey reads the text that FormatAgentKey wrote.
func ParseAgentKey(text string) (ed25519.PublicKey, error) {
	key, err := base64.RawURLEncoding.Strict().DecodeString(text)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return nil, errors.New("the agent key is not an Ed25519 public key")
	}
	return key, nil
}
