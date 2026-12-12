package auth

import (
	"errors"
	"fmt"

	"github.com/golang-jwt/jwt/v5"
)

// EdgeAudience is the audience value every execution token must carry.
const EdgeAudience = "edge-gateway"

// Validator verifies execution tokens and returns their claims.
type Validator interface {
	Validate(tokenString string) (*ExecutionClaims, error)
}

// HMACValidator validates HS256-signed execution tokens.
type HMACValidator struct {
	secret []byte
}

// NewHMACValidator builds a validator bound to the given HMAC secret.
func NewHMACValidator(secret []byte) *HMACValidator {
	return &HMACValidator{secret: secret}
}

// Validate parses and verifies an execution token. It rejects tokens with a
// missing or invalid signature, wrong audience, missing expiration, or a
// missing jti (token replay identifier).
func (v *HMACValidator) Validate(tokenString string) (*ExecutionClaims, error) {
	claims := &ExecutionClaims{}

	_, err := jwt.ParseWithClaims(
		tokenString,
		claims,
		func(t *jwt.Token) (any, error) {
			if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
				return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
			}
			return v.secret, nil
		},
		jwt.WithValidMethods([]string{"HS256"}),
		jwt.WithAudience(EdgeAudience),
		jwt.WithExpirationRequired(),
	)
	if err != nil {
		return nil, fmt.Errorf("parse token: %w", err)
	}

	if claims.ID == "" {
		return nil, errors.New("token missing jti claim")
	}

	return claims, nil
}
