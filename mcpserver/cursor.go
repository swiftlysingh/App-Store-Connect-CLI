package mcpserver

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"time"
)

const (
	cursorVersion = 1
	cursorTTL     = 15 * time.Minute
	maxCursorSize = 4096
)

type cursorPayload struct {
	Version      int       `json:"version"`
	Subject      string    `json:"subject"`
	Organization string    `json:"organization"`
	Operation    string    `json:"operation"`
	NextURL      string    `json:"next_url"`
	ExpiresAt    time.Time `json:"expires_at"`
}

type cursorCodec struct {
	key   []byte
	clock func() time.Time
}

func (c cursorCodec) seal(principal Principal, operation, nextURL string) (string, error) {
	if nextURL == "" {
		return "", fmt.Errorf("cursor next URL is required")
	}
	payload, err := json.Marshal(cursorPayload{
		Version:      cursorVersion,
		Subject:      principal.Subject,
		Organization: principal.Organization,
		Operation:    operation,
		NextURL:      nextURL,
		ExpiresAt:    c.clock().UTC().Add(cursorTTL),
	})
	if err != nil {
		return "", fmt.Errorf("encode cursor: %w", err)
	}
	block, err := aes.NewCipher(c.key)
	if err != nil {
		return "", fmt.Errorf("create cursor cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("create cursor cipher mode: %w", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("create cursor nonce: %w", err)
	}
	encoded := base64.RawURLEncoding.EncodeToString(gcm.Seal(nonce, nonce, payload, nil))
	if len(encoded) > maxCursorSize {
		return "", fmt.Errorf("cursor exceeds maximum size")
	}
	return encoded, nil
}

func (c cursorCodec) open(principal Principal, operation, encoded string) (string, error) {
	if encoded == "" || len(encoded) > maxCursorSize {
		return "", fmt.Errorf("cursor is invalid")
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("decode cursor: %w", err)
	}
	block, err := aes.NewCipher(c.key)
	if err != nil {
		return "", fmt.Errorf("create cursor cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("create cursor cipher mode: %w", err)
	}
	if len(raw) < gcm.NonceSize()+gcm.Overhead() {
		return "", fmt.Errorf("cursor is invalid")
	}
	payload, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], nil)
	if err != nil {
		return "", fmt.Errorf("open cursor: %w", err)
	}
	var decoded cursorPayload
	if err := json.Unmarshal(payload, &decoded); err != nil {
		return "", fmt.Errorf("parse cursor: %w", err)
	}
	if decoded.Version != cursorVersion || decoded.Subject != principal.Subject || decoded.Organization != principal.Organization || decoded.Operation != operation || decoded.NextURL == "" || !c.clock().Before(decoded.ExpiresAt) {
		return "", fmt.Errorf("cursor is invalid")
	}
	return decoded.NextURL, nil
}
